package model

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestACUMediaEconomicsNetsAdjustmentsAndExcludesRouterSettlement(t *testing.T) {
	db := setupLogStatTestDB(t)
	now := time.Now().UTC().Truncate(24*time.Hour).Unix() - 1
	require.NoError(t, db.Create(&[]Log{
		{Type: LogTypeConsume, ModelName: "gpt-image-2", ChannelId: 4, CreatedAt: now, Quota: 100, Other: `{"image_count":2}`},
		{Type: LogTypeConsume, ModelName: "gpt-image-2", ChannelId: 5, CreatedAt: now, Quota: 30, Other: `broken legacy JSON`},
		{Type: LogTypeConsume, ModelName: "gpt-image-2", CreatedAt: now, Quota: 99, Other: `{"acu_logical_request_id":"req"}`},
		{Type: LogTypeConsume, ModelName: "doubao-seedance-2.5", CreatedAt: now, Quota: 400, Other: `{"is_task":true}`},
		{Type: LogTypeConsume, ModelName: "doubao-seedance-2.5", CreatedAt: now, Quota: 20, Other: `{"actual_quota":420}`},
		{Type: LogTypeRefund, ModelName: "doubao-seedance-2.5", CreatedAt: now, Quota: 60, Other: `{}`},
		{Type: LogTypeConsume, ModelName: "gpt-image-2", CreatedAt: now - 8*86400, Quota: 99, Other: `{}`},
	}).Error)
	until := time.Unix(now+1, 0)
	rows, err := acuMediaEconomicsForModels(context.Background(), until.Add(-7*24*time.Hour), until, map[string]string{"gpt-image-2": "image", "doubao-seedance-2.5": "video"})
	require.NoError(t, err)
	require.ElementsMatch(t, []ACUMediaEconomicsRow{
		{Kind: "image", Model: "gpt-image-2", ChannelID: 4, Calls: 1, Quota: 100, PricedImages: 2, PricedImageQuota: 100},
		{Kind: "image", Model: "gpt-image-2", ChannelID: 5, Calls: 1, Quota: 30},
		{Kind: "video", Model: "doubao-seedance-2.5", Calls: 1, Quota: 360},
	}, rows)
}
