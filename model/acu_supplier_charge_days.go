package model

import (
	"context"
	"time"

	"gorm.io/gorm"
)

// The generation is sampled before reading the source. A concurrent change
// can only leave the day dirty, even if it arrives while the job is committing.
func RefreshACUSupplierChargeDay(ctx context.Context) (bool, error) {
	worked := false
	err := DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("SET LOCAL statement_timeout='12s'").Error; err != nil {
			return err
		}
		if err := tx.Exec("SET LOCAL lock_timeout='2s'").Error; err != nil {
			return err
		}
		const today = "(now() AT TIME ZONE 'UTC')::date"
		if err := tx.Exec(`INSERT INTO acu_supplier_charge_days(utc_day)
			SELECT ` + today + `-i FROM generate_series(1,30) i ON CONFLICT DO NOTHING`).Error; err != nil {
			return err
		}
		var day struct {
			Day        string
			Generation int64
		}
		if err := tx.Raw(`SELECT utc_day::text AS "day",generation FROM acu_supplier_charge_days
			WHERE utc_day < ` + today + ` AND generation<>applied_generation
			ORDER BY (utc_day >= ` + today + `-30) DESC, utc_day DESC LIMIT 1`).Scan(&day).Error; err != nil || day.Day == "" {
			return err
		}
		if err := tx.Exec(`DELETE FROM acu_supplier_charge_daily WHERE utc_day=CAST(? AS date)`, day.Day).Error; err != nil {
			return err
		}
		if err := tx.Exec(`INSERT INTO acu_supplier_charge_daily
			SELECT CAST(? AS date),
			CASE WHEN channel LIKE 'private-acu-%' THEN coalesce(nullif(cost_breakdown_json::json->>'channel_id',''),'') ELSE channel END,
			coalesce(nullif(cost_breakdown_json::json->>'canonical_model',''),actual_model),
			sum(user_charge_cny),count(*),count(*) FILTER (WHERE user_charge_cny=0)
			FROM acu_usage_finalizes WHERE status='finalized' AND final_quota>0 AND report_idempotency_key NOT LIKE ?
			AND created_at>=extract(epoch FROM CAST(? AS date)::timestamp AT TIME ZONE 'UTC')::bigint
			AND created_at<extract(epoch FROM (CAST(? AS date)+1)::timestamp AT TIME ZONE 'UTC')::bigint
			GROUP BY 2,3`, day.Day, consoleMigrationPrefix+"%", day.Day, day.Day).Error; err != nil {
			return err
		}
		worked = true
		return tx.Exec(`UPDATE acu_supplier_charge_days SET applied_generation=?,refreshed_at=clock_timestamp() WHERE utc_day=CAST(? AS date)`, day.Generation, day.Day).Error
	})
	return worked, err
}

func ACUSupplierDailyCharges(ctx context.Context, until time.Time, days int, models bool) ([]ACUSupplierUserChargesRow, bool, error) {
	model := "''"
	group := "channel_id"
	if models {
		model, group = "model", "channel_id,model"
	}
	start, end := until.AddDate(0, 0, -days).Format(time.DateOnly), until.Format(time.DateOnly)
	var result []struct {
		ACUSupplierUserChargesRow `gorm:"embedded"`
		Ready                     bool
	}
	err := DB.WithContext(ctx).Raw(`WITH ready AS (
		SELECT count(*)=? AND coalesce(bool_and(refreshed_at IS NOT NULL),false) ready
		FROM acu_supplier_charge_days WHERE utc_day>=CAST(? AS date) AND utc_day<CAST(? AS date)
	), totals AS (
		SELECT channel_id,`+model+` model,sum(charge_cny) charge_cny,sum(missing_count) missing_cny_snapshots
		FROM acu_supplier_charge_daily WHERE utc_day>=CAST(? AS date) AND utc_day<CAST(? AS date) GROUP BY `+group+`
	) SELECT ready,coalesce(channel_id,'') channel_id,coalesce(model,'') model,
		coalesce(charge_cny::text,'') charge_cny,coalesce(missing_cny_snapshots,0) missing_cny_snapshots
		FROM ready LEFT JOIN totals ON ready`, days, start, end, start, end).Scan(&result).Error
	rows := make([]ACUSupplierUserChargesRow, 0, len(result))
	if err != nil || len(result) == 0 || !result[0].Ready {
		return rows, false, err
	}
	for _, row := range result {
		if row.ChargeCny != "" {
			rows = append(rows, row.ACUSupplierUserChargesRow)
		}
	}
	return rows, true, nil
}
