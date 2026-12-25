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
		channel, provider, details, charge, status string
		at                                         int64
		quota, input, output                       int
	}{
		{"relay-a", "provider-a", `{}`, "1.25", "finalized", until - 1, 5, 10, 4},
		{"private-acu-observer", "provider-a", `{"channel_id":"relay-a"}`, "0.25", "finalized", until - 7*86400, 1, 2, 1},
		{"private-acu-acontext", "provider-a", `{}`, "0.5", "finalized", until - 1, 2, 3, 2},
		{"", "provider-a", `{}`, "0", "finalized", until - 1, 2, 1, 1},
		{"relay-b", "provider-b", `{}`, "2.5", "finalized", until - 8*86400, 10, 5, 5},
		{"relay-a", "provider-a", `{}`, "4", "charged", until - 1, 16, 8, 8},
		{"relay-a", "provider-a", `{}`, "8", "finalized", until - 1, 0, 0, 0},
		{"relay-a", "provider-a", `{}`, "16", "finalized", until, 64, 20, 10},
	}
	for index, fixture := range fixtures {
		id := string(rune('a' + index))
		require.NoError(t, db.Create(&ACUUsageFinalize{
			ReportIdempotencyKey: id, LogicalRequestId: id,
			JudgeCostUsd: "0", ProviderCostUsd: "0", FailedBilledCostUsd: "0", FinalUserCostUsd: "0",
			UserChargeCny: fixture.charge, Channel: fixture.channel, Provider: fixture.provider, CostBreakdownJson: fixture.details,
			Status: fixture.status, CreatedAt: fixture.at, FinalQuota: fixture.quota,
			InputTokens: int64(fixture.input), OutputTokens: int64(fixture.output),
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

	tokenRows, err := ACUSupplierChargesInRangeWithTokens(
		context.Background(), time.Unix(until-7*86400, 0).UTC(), time.Unix(until, 0).UTC(), false, true,
	)
	require.NoError(t, err)
	var relayA ACUSupplierUserChargesRow
	for _, row := range tokenRows {
		if row.ChannelID == "relay-a" {
			relayA = row
			break
		}
	}
	require.Equal(t, "provider-a", relayA.Provider)
	require.Equal(t, int64(17), relayA.TokenCount)
	require.Equal(t, int64(2), relayA.RequestCount)
	require.Equal(t, until-1, relayA.LatestAt)
}
