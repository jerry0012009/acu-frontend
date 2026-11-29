package model

import (
	"context"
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
	var rows []ACUMediaEconomicsRow
	until := time.Now().UTC().Truncate(24 * time.Hour)
	const kind = `CASE WHEN model_name LIKE 'gpt-image-%' OR other LIKE '%"image":true%' OR other LIKE '%/images/generations%' OR other LIKE '%/images/edits%' THEN 'image' ELSE 'video' END`
	err := LOG_DB.WithContext(ctx).Table("logs").
		Select(kind+` AS kind, model_name AS model,
		SUM(CASE WHEN type = ? AND COALESCE(other, '') NOT LIKE '%"actual_quota"%' THEN 1 ELSE 0 END) AS calls,
		SUM(CASE WHEN type = ? THEN -quota ELSE quota END) AS quota`, LogTypeConsume, LogTypeRefund).
		Where("created_at >= ? AND created_at < ? AND type IN ?", until.AddDate(0, 0, -days).Unix(), until.Unix(), []int{LogTypeConsume, LogTypeRefund}).
		Where(`(model_name LIKE 'gpt-image-%' OR other LIKE '%"image":true%' OR other LIKE '%/images/generations%' OR other LIKE '%/images/edits%' OR model_name LIKE '%seedance%' OR model_name LIKE 'veo%' OR model_name LIKE 'sora%' OR model_name LIKE 'kling%' OR other LIKE '%/v1/videos%')`).
		Where(`(other IS NULL OR other NOT LIKE '%"acu_logical_request_id"%')`).
		Group(kind + ", model_name").Scan(&rows).Error
	return rows, err
}
