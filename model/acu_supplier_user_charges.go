package model

import (
	"context"
	"time"
)

type ACUSupplierUserChargesRow struct {
	ChannelID           string `json:"channelId"`
	Provider            string `json:"provider,omitempty"`
	Model               string `json:"model,omitempty"`
	ChargeCny           string `json:"chargeCny"`
	MissingCnySnapshots int64  `json:"missingCnySnapshots"`
	TokenCount          int64  `json:"tokenCount,omitempty"`
	RequestCount        int64  `json:"requestCount,omitempty"`
	LatestAt            int64  `json:"latestAt,omitempty"`
}

func ACUSupplierUserCharges(ctx context.Context, days int) ([]ACUSupplierUserChargesRow, error) {
	until := time.Now().UTC().Truncate(24 * time.Hour)
	return ACUSupplierChargesInRange(ctx, until.AddDate(0, 0, -days), until, false)
}

func ACUSupplierChargesInRange(ctx context.Context, since, until time.Time, models bool) ([]ACUSupplierUserChargesRow, error) {
	return ACUSupplierChargesInRangeWithTokens(ctx, since, until, models, false)
}

func ACUSupplierChargesInRangeWithTokens(ctx context.Context, since, until time.Time, models, includeTokens bool) ([]ACUSupplierUserChargesRow, error) {
	// Private settlements carry a service channel label and record the billing
	// channel separately in the JSON snapshot written by the finalize service.
	var privateChannel, canonicalModel string
	switch DB.Dialector.Name() {
	case "postgres":
		privateChannel = "(cost_breakdown_json::json ->> 'channel_id')"
		canonicalModel = "(cost_breakdown_json::json ->> 'canonical_model')"
	case "mysql":
		privateChannel = "NULLIF(JSON_UNQUOTE(JSON_EXTRACT(cost_breakdown_json, '$.channel_id')), 'null')"
		canonicalModel = "NULLIF(JSON_UNQUOTE(JSON_EXTRACT(cost_breakdown_json, '$.canonical_model')), 'null')"
	default:
		privateChannel = "json_extract(cost_breakdown_json, '$.channel_id')"
		canonicalModel = "json_extract(cost_breakdown_json, '$.canonical_model')"
	}
	modelSelect, modelGroup := "", ""
	if models {
		modelSelect = ", COALESCE(NULLIF(" + canonicalModel + ", ''), actual_model) AS model"
		modelGroup = ", model"
	}
	providerSelect, providerGroup := "", ""
	if includeTokens {
		providerSelect = ", provider, input_tokens, output_tokens, created_at"
		providerGroup = ", provider"
	}
	settlements := DB.WithContext(ctx).Model(&ACUUsageFinalize{}).
		Select("CASE WHEN channel LIKE 'private-acu-%' THEN COALESCE(NULLIF("+privateChannel+", ''), '') ELSE channel END AS channel_id, user_charge_cny"+modelSelect+providerSelect).
		Where("status = ? AND final_quota > 0 AND report_idempotency_key NOT LIKE ?", ACUFinalizeStatusFinalized, consoleMigrationPrefix+"%")
	settlements = settlements.Where("created_at >= ? AND created_at < ?", since.Unix(), until.Unix())
	rows := make([]ACUSupplierUserChargesRow, 0)
	selectFields := "channel_id, SUM(user_charge_cny) AS charge_cny, COUNT(CASE WHEN user_charge_cny = 0 THEN 1 END) AS missing_cny_snapshots"
	if includeTokens {
		selectFields += ", provider, SUM(input_tokens + output_tokens) AS token_count, COUNT(*) AS request_count, MAX(created_at) AS latest_at"
	}
	err := DB.WithContext(ctx).Table("(?) AS settlements", settlements).
		Select(selectFields + modelGroup + providerGroup).
		Group("channel_id" + modelGroup + providerGroup).Scan(&rows).Error
	return rows, err
}
