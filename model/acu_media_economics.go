package model

import (
	"context"
	"strings"
	"time"
)

type ACUMediaEconomicsRow struct {
	Kind  string
	Model string
	Calls int64
	Quota int64
}

// Read only aggregate billing journals. Submission, adjustments and refunds
// are separate events, but only submissions count as calls.
func ACUMediaEconomics(ctx context.Context, days int) ([]ACUMediaEconomicsRow, error) {
	var channels []Channel
	if err := DB.WithContext(ctx).Select("models").Find(&channels).Error; err != nil {
		return nil, err
	}
	models := make(map[string]string)
	for _, channel := range channels {
		for _, name := range channel.GetModels() {
			switch {
			case strings.HasPrefix(name, "gpt-image-"), strings.HasPrefix(name, "grok-imagine-image"), strings.HasPrefix(name, "imagen-"), strings.HasPrefix(name, "gemini-") && strings.Contains(name, "-image"):
				models[name] = "image"
			case strings.HasPrefix(name, "doubao-seedance-"), strings.HasPrefix(name, "grok-imagine-video"), strings.HasPrefix(name, "veo"), strings.HasPrefix(name, "sora"), strings.HasPrefix(name, "kling"), strings.HasPrefix(name, "wan2"):
				models[name] = "video"
			}
		}
	}
	return acuMediaEconomicsForModels(ctx, days, models)
}

func acuMediaEconomicsForModels(ctx context.Context, days int, models map[string]string) ([]ACUMediaEconomicsRow, error) {
	rows := make([]ACUMediaEconomicsRow, 0)
	if len(models) == 0 {
		return rows, nil
	}
	names := make([]string, 0, len(models))
	for name := range models {
		names = append(names, name)
	}
	until := time.Now().UTC().Truncate(24 * time.Hour)
	// Exact model IDs let PostgreSQL use the existing model-name index before reading metadata.
	err := LOG_DB.WithContext(ctx).Table("logs").
		Select(`model_name AS model,
		SUM(CASE WHEN type = ? AND COALESCE(other, '') NOT LIKE '%"actual_quota"%' THEN 1 ELSE 0 END) AS calls,
		SUM(CASE WHEN type = ? THEN -quota ELSE quota END) AS quota`, LogTypeConsume, LogTypeRefund).
		Where("created_at >= ? AND created_at < ? AND type IN ?", until.AddDate(0, 0, -days).Unix(), until.Unix(), []int{LogTypeConsume, LogTypeRefund}).
		Where("model_name IN ?", names).
		Where(`(other IS NULL OR other NOT LIKE '%"acu_logical_request_id"%')`).
		Group("model_name").Scan(&rows).Error
	for i := range rows {
		rows[i].Kind = models[rows[i].Model]
	}
	return rows, err
}
