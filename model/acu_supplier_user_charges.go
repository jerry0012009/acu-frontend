package model

import (
	"context"
	"time"
)

type ACUSupplierUserChargesRow struct {
	ChannelID           string `json:"channelId"`
	ChargeCny           string `json:"chargeCny"`
	MissingCnySnapshots int64  `json:"missingCnySnapshots"`
}

func ACUSupplierUserCharges(ctx context.Context, days int) ([]ACUSupplierUserChargesRow, error) {
	// Private settlements carry a service channel label and record the billing
	// channel separately in the JSON snapshot written by the finalize service.
	var privateChannel string
	switch DB.Dialector.Name() {
	case "postgres":
		privateChannel = "(cost_breakdown_json::json ->> 'channel_id')"
	case "mysql":
		privateChannel = "NULLIF(JSON_UNQUOTE(JSON_EXTRACT(cost_breakdown_json, '$.channel_id')), 'null')"
	default:
		privateChannel = "json_extract(cost_breakdown_json, '$.channel_id')"
	}
	settlements := DB.WithContext(ctx).Model(&ACUUsageFinalize{}).
		Select("CASE WHEN channel LIKE 'private-acu-%' THEN COALESCE(NULLIF("+privateChannel+", ''), '') ELSE channel END AS channel_id, user_charge_cny").
		Where("status = ? AND final_quota > 0", ACUFinalizeStatusFinalized)
	until := time.Now().UTC().Truncate(24 * time.Hour)
	settlements = settlements.Where("created_at >= ? AND created_at < ?", until.AddDate(0, 0, -days).Unix(), until.Unix())
	rows := make([]ACUSupplierUserChargesRow, 0)
	err := DB.WithContext(ctx).Table("(?) AS settlements", settlements).
		Select("channel_id, SUM(user_charge_cny) AS charge_cny, COUNT(CASE WHEN user_charge_cny = 0 THEN 1 END) AS missing_cny_snapshots").
		Group("channel_id").Scan(&rows).Error
	return rows, err
}
