package model

import (
	"context"
	"net/url"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
)

type ACUMediaEconomicsRow struct {
	Kind             string
	Model            string
	Calls            int64
	Quota            int64
	ChannelID        int
	Endpoint         string
	PricedImages     int64
	PricedImageQuota int64
	Seconds          float64
	SecondQuota      int64
	OutputTokens     int64
	OutputTokenQuota int64
}

// Read only aggregate billing journals. Submission, adjustments and refunds
// are separate events, but only submissions count as calls.
func ACUMediaEconomics(ctx context.Context, days int) ([]ACUMediaEconomicsRow, error) {
	until := time.Now().UTC().Truncate(24 * time.Hour)
	return ACUMediaEconomicsInRange(ctx, until.AddDate(0, 0, -days), until)
}

func ACUMediaEconomicsInRange(ctx context.Context, since, until time.Time) ([]ACUMediaEconomicsRow, error) {
	var channels []Channel
	if err := DB.WithContext(ctx).Select("id", "models", "base_url", "type").Find(&channels).Error; err != nil {
		return nil, err
	}
	models := make(map[string]string)
	for _, channel := range channels {
		for _, name := range channel.GetModels() {
			switch {
			case strings.HasPrefix(name, "gpt-image-"), strings.HasPrefix(name, "grok-imagine-image"), strings.HasPrefix(name, "imagen-"), strings.HasPrefix(name, "gemini-") && strings.Contains(name, "-image"), strings.Contains(name, "nano-banana"):
				models[name] = "image"
			case strings.HasPrefix(name, "doubao-seedance-"), strings.HasPrefix(name, "grok-imagine-video"), strings.HasPrefix(name, "veo"), strings.HasPrefix(name, "sora"), strings.HasPrefix(name, "kling"), strings.HasPrefix(name, "wan2"):
				models[name] = "video"
			}
		}
	}
	rows, err := acuMediaEconomicsForModels(ctx, since, until, models)
	endpoints := make(map[int]string, len(channels))
	for _, channel := range channels {
		endpoint, parseErr := url.Parse(channel.GetBaseURL())
		if parseErr == nil && endpoint.Host != "" {
			endpoints[channel.Id] = endpoint.Scheme + "://" + endpoint.Host
		}
	}
	for i := range rows {
		rows[i].Endpoint = endpoints[rows[i].ChannelID]
	}
	return rows, err
}

func acuMediaEconomicsForModels(ctx context.Context, since, until time.Time, models map[string]string) ([]ACUMediaEconomicsRow, error) {
	rows := make([]ACUMediaEconomicsRow, 0)
	if len(models) == 0 {
		return rows, nil
	}
	names := make([]string, 0, len(models))
	for name := range models {
		names = append(names, name)
	}
	// Read only the requested media models and period; legacy metadata is text
	// and may not be valid JSON on all supported databases.
	logs, err := LOG_DB.WithContext(ctx).Table("logs").
		Select("model_name, channel_id, type, quota, other").
		Where("created_at >= ? AND created_at < ? AND type IN ?", since.Unix(), until.Unix(), []int{LogTypeConsume, LogTypeRefund}).
		Where("model_name IN ?", names).
		Where("COALESCE(request_id, '') NOT LIKE ?", consoleMigrationPrefix+"%").
		Where(`(other IS NULL OR other NOT LIKE '%"acu_logical_request_id"%')`).
		Rows()
	if err != nil {
		return nil, err
	}
	defer logs.Close()
	type key struct {
		model   string
		channel int
	}
	indexes := make(map[key]int)
	type taskKey struct {
		key
		id string
	}
	refunds := make(map[taskKey]int64)
	type videoBilling struct {
		key
		seconds float64
		quota   int64
	}
	videos := make(map[taskKey]videoBilling)
	for logs.Next() {
		var k key
		var kind int
		var quota int64
		var other *string
		if err := logs.Scan(&k.model, &k.channel, &kind, &quota, &other); err != nil {
			return nil, err
		}
		i, ok := indexes[k]
		if !ok {
			i = len(rows)
			indexes[k] = i
			rows = append(rows, ACUMediaEconomicsRow{Kind: models[k.model], Model: k.model, ChannelID: k.channel})
		}
		row := &rows[i]
		var facts struct {
			Images            int64   `json:"image_count"`
			Seconds           float64 `json:"seconds"`
			TaskID            string  `json:"task_id"`
			ActualQuota       *int64  `json:"actual_quota"`
			OutputImageTokens int64   `json:"output_image_tokens"`
		}
		if other != nil {
			_ = common.UnmarshalJsonStr(*other, &facts)
		}
		task := taskKey{k, facts.TaskID}
		if row.Kind == "video" && facts.TaskID != "" && (kind == LogTypeRefund || facts.ActualQuota != nil) {
			if kind == LogTypeRefund {
				refunds[task] -= quota
			} else {
				refunds[task] += quota
			}
		}
		if kind == LogTypeRefund {
			row.Quota -= quota
			continue
		}
		row.Quota += quota
		if facts.ActualQuota != nil {
			continue
		}
		row.Calls++
		if quota > 0 && row.Kind == "image" {
			if facts.Images > 0 && facts.Images <= 1024 {
				row.PricedImages += facts.Images
				row.PricedImageQuota += quota
			}
			if facts.OutputImageTokens > 0 {
				row.OutputTokens += facts.OutputImageTokens
				row.OutputTokenQuota += quota
			}
		}
		if row.Kind == "video" && facts.TaskID != "" && facts.Seconds > 0 && facts.Seconds <= 600 {
			videos[task] = videoBilling{k, facts.Seconds, quota}
		}
	}
	for task, entry := range videos {
		row := &rows[indexes[entry.key]]
		if net := entry.quota + refunds[task]; net > 0 {
			row.Seconds += entry.seconds
			row.SecondQuota += net
		} else {
			row.Calls--
		}
	}
	return rows, logs.Err()
}
