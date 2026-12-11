package model

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestACUSupplierDailyChargesPostgres(t *testing.T) {
	dsn := os.Getenv("TEST_SUPPLIER_CHARGE_DISPOSABLE_DSN")
	if dsn == "" {
		t.Skip("requires a dedicated empty PostgreSQL fixture")
	}
	db, err := gorm.Open(postgres.New(postgres.Config{DSN: dsn, PreferSimpleProtocol: true}), &gorm.Config{})
	require.NoError(t, err)
	require.False(t, db.Migrator().HasTable(&ACUUsageFinalize{}))
	previous := DB
	DB = db
	t.Cleanup(func() { DB = previous })
	require.NoError(t, db.Exec(`CREATE TABLE acu_usage_finalizes (
		id bigint PRIMARY KEY,created_at bigint,status text,final_quota bigint,channel text,
		actual_model text,user_charge_cny numeric(20,10),cost_breakdown_json text,report_idempotency_key text NOT NULL DEFAULT '')`).Error)
	sql, err := os.ReadFile("../deploy/acu-supplier-charge-days.sql")
	require.NoError(t, err)
	require.NoError(t, db.Exec(string(sql)).Error)
	ctx := context.Background()
	until := time.Now().UTC().Truncate(24 * time.Hour)
	previousSecond := until.Unix() - 1
	require.NoError(t, db.Exec(`INSERT INTO acu_usage_finalizes (id,created_at,status,final_quota,channel,actual_model,user_charge_cny,cost_breakdown_json) VALUES
		(1,?,'finalized',1,'private-acu-observer','fallback',1.0000000001,'{"channel_id":"actual","canonical_model":"canonical"}'),
		(2,?,'charged',1,'private-acu-unknown','fallback',0,'{}'),
		(3,?,'finalized',1,'today','fallback',100,'{}')`, previousSecond, previousSecond, until.Unix()).Error)
	_, ready, err := ACUSupplierDailyCharges(ctx, until, 7, true)
	require.NoError(t, err)
	require.False(t, ready)
	for range 30 {
		worked, err := RefreshACUSupplierChargeDay(ctx)
		require.NoError(t, err)
		require.True(t, worked)
	}
	require.NoError(t, db.Exec(`INSERT INTO acu_usage_finalizes VALUES
		(4,?,'finalized',100,'private-acu-observer','fallback',50,'{"channel_id":"actual","canonical_model":"canonical"}','migration:fixture')`, previousSecond).Error)
	worked, err := RefreshACUSupplierChargeDay(ctx)
	require.NoError(t, err)
	require.False(t, worked)
	require.NoError(t, db.Exec(`UPDATE acu_usage_finalizes SET status='finalized' WHERE id=2`).Error)
	require.NoError(t, db.Exec(`UPDATE acu_usage_finalizes SET status='finalized' WHERE id=2`).Error)
	worked, err = RefreshACUSupplierChargeDay(ctx)
	require.NoError(t, err)
	require.True(t, worked)
	worked, err = RefreshACUSupplierChargeDay(ctx)
	require.NoError(t, err)
	require.False(t, worked)
	for _, days := range []int{7, 30} {
		for _, models := range []bool{false, true} {
			want, err := ACUSupplierChargesInRange(ctx, until.AddDate(0, 0, -days), until, models)
			require.NoError(t, err)
			got, ready, err := ACUSupplierDailyCharges(ctx, until, days, models)
			require.NoError(t, err)
			require.True(t, ready)
			require.ElementsMatch(t, want, got)
		}
	}
	var paid int64
	require.NoError(t, db.Raw(`SELECT sum(paid_count) FROM acu_supplier_charge_daily`).Scan(&paid).Error)
	require.EqualValues(t, 2, paid)
}
