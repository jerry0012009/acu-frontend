package model

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestACUSupplierUserChargesGroupsFinalizedUsageByActualChannel(t *testing.T) {
	db := setupLogStatTestDB(t)
	oldDB := DB
	DB = db
	t.Cleanup(func() { DB = oldDB })
	require.NoError(t, db.AutoMigrate(&ACUUsageFinalize{}))

	until := time.Now().UTC().Truncate(24 * time.Hour).Unix()
	fixtures := []struct {
		channel, details, charge, status string
		at                               int64
		quota                            int
	}{
		{"relay-a", `{}`, "1.25", "finalized", until - 1, 5},
		{"private-acu-observer", `{"channel_id":"relay-a"}`, "0.25", "finalized", until - 7*86400, 1},
		{"private-acu-acontext", `{}`, "0.5", "finalized", until - 1, 2},
		{"", `{}`, "0", "finalized", until - 1, 2},
		{"relay-b", `{}`, "2.5", "finalized", until - 8*86400, 10},
		{"relay-a", `{}`, "4", "charged", until - 1, 16},
		{"relay-a", `{}`, "8", "finalized", until - 1, 0},
		{"relay-a", `{}`, "16", "finalized", until, 64},
	}
	for index, fixture := range fixtures {
		id := string(rune('a' + index))
		require.NoError(t, db.Create(&ACUUsageFinalize{
			ReportIdempotencyKey: id, LogicalRequestId: id,
			JudgeCostUsd: "0", ProviderCostUsd: "0", FailedBilledCostUsd: "0", FinalUserCostUsd: "0",
			UserChargeCny: fixture.charge, Channel: fixture.channel, CostBreakdownJson: fixture.details,
			Status: fixture.status, CreatedAt: fixture.at, FinalQuota: fixture.quota,
		}).Error)
	}
	expected := []ACUSupplierUserChargesRow{
		{ChannelID: "relay-a", ChargeCny: "1.5"},
		{ChannelID: "", ChargeCny: "0.5", MissingCnySnapshots: 1},
	}
	rows, err := ACUSupplierUserCharges(context.Background(), 7)
	require.NoError(t, err)
	require.ElementsMatch(t, expected, rows)

	rows, err = ACUSupplierUserCharges(context.Background(), 30)
	require.NoError(t, err)
	require.ElementsMatch(t, append(expected, ACUSupplierUserChargesRow{ChannelID: "relay-b", ChargeCny: "2.5"}), rows)
}
