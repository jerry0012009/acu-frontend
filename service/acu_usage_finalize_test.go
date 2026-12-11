package service

import (
	"fmt"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/glebarez/sqlite"
	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestFinalizeACUUsageRecoversIndependentPostgresLogWithoutDuplicate(t *testing.T) {
	dsn := os.Getenv("TEST_CONSOLE_ADMISSION_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("set TEST_CONSOLE_ADMISSION_POSTGRES_DSN to a disposable loopback PostgreSQL fixture")
	}
	address, err := url.Parse(dsn)
	require.NoError(t, err)
	require.Equal(t, "127.0.0.1", address.Hostname())
	require.Equal(t, "/acu_admission_fixture", address.Path)
	setupACUFinalizeTestDB(t)
	schema := "fixture_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	admin, err := gorm.Open(postgres.Open(address.String()), &gorm.Config{})
	require.NoError(t, err)
	adminPool, err := admin.DB()
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, adminPool.Close()) })
	require.NoError(t, admin.Exec("CREATE SCHEMA "+schema).Error)
	t.Cleanup(func() { assert.NoError(t, admin.Exec("DROP SCHEMA "+schema+" CASCADE").Error) })
	query := address.Query()
	query.Set("search_path", schema)
	address.RawQuery = query.Encode()
	primary, err := gorm.Open(postgres.Open(address.String()), &gorm.Config{})
	require.NoError(t, err)
	primaryPool, err := primary.DB()
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, primaryPool.Close()) })
	logs, err := gorm.Open(postgres.Open(address.String()), &gorm.Config{})
	require.NoError(t, err)
	logPool, err := logs.DB()
	require.NoError(t, err)
	require.NoError(t, primary.AutoMigrate(&model.User{}, &model.Token{}, &model.ACUUsageFinalize{}))
	require.NoError(t, logs.AutoMigrate(&model.Log{}))
	model.DB, model.LOG_DB = primary, logs
	previousDialect := common.MainDatabaseType()
	common.SetMainDatabaseType(common.DatabaseTypePostgreSQL)
	t.Cleanup(func() { common.SetMainDatabaseType(previousDialect) })
	user := model.User{Username: "fixture-settlement", Status: common.UserStatusEnabled, Quota: 10_000}
	require.NoError(t, primary.Create(&user).Error)
	token := model.Token{UserId: user.Id, Key: "fixture-settlement-key", Status: common.TokenStatusEnabled, RemainQuota: 10_000}
	require.NoError(t, primary.Create(&token).Error)
	request := dto.ACUUsageFinalizeRequest{
		ReportIdempotencyKey: "fixture-report", LogicalRequestID: "fixture-logical", NewAPILogID: "fixture-log",
		NewAPIUserID: fmt.Sprint(user.Id), NewAPITokenID: fmt.Sprint(token.Id), ActualModel: "fixture-model",
		Provider: "fixture-provider", Channel: "fixture-channel", ProviderCostUSD: "0.001", FinalUserCostUSD: "0.001",
	}
	payloadHash := strings.Repeat("a", 64)
	require.NoError(t, logPool.Close())
	_, err = FinalizeACUUsage(request, payloadHash)
	require.ErrorIs(t, err, ErrACUFinalizeRetry)
	var record model.ACUUsageFinalize
	require.NoError(t, primary.First(&record).Error)
	assert.Equal(t, model.ACUFinalizeStatusCharged, record.Status)
	logs, err = gorm.Open(postgres.Open(address.String()), &gorm.Config{})
	require.NoError(t, err)
	logPool, err = logs.DB()
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, logPool.Close()) })
	model.LOG_DB = logs
	barrier := logs.Begin()
	require.NoError(t, barrier.Error)
	require.NoError(t, barrier.Exec("LOCK TABLE logs IN SHARE MODE").Error)
	type response struct {
		result dto.ACUUsageFinalizeResponse
		err    error
	}
	retryResults := make(chan response, 2)
	remaining := 2
	t.Cleanup(func() {
		_ = barrier.Rollback().Error
		for range remaining {
			<-retryResults
		}
	})
	for range 2 {
		go func() {
			result, err := FinalizeACUUsage(request, payloadHash)
			retryResults <- response{result, err}
		}()
	}
	require.Eventually(t, func() bool {
		var blocked int64
		err := admin.Raw("SELECT count(*) FROM pg_stat_activity WHERE datname=current_database() AND wait_event_type='Lock' AND (query LIKE 'INSERT INTO \"logs\"%' OR query LIKE 'SELECT % FROM \"acu_usage_finalizes\"%FOR UPDATE%')").Scan(&blocked).Error
		return err == nil && blocked >= 2
	}, 5*time.Second, 20*time.Millisecond)
	require.NoError(t, barrier.Rollback().Error)
	for range 2 {
		replay := <-retryResults
		remaining--
		require.NoError(t, replay.err)
		assert.True(t, replay.result.AlreadyProcessed)
	}
	require.NoError(t, primary.First(&record).Error)
	assert.Equal(t, model.ACUFinalizeStatusFinalized, record.Status)
	require.NoError(t, primary.First(&user, user.Id).Error)
	require.NoError(t, primary.First(&token, token.Id).Error)
	assert.Equal(t, 9_500, user.Quota)
	assert.Equal(t, 1, user.RequestCount)
	assert.Equal(t, 9_500, token.RemainQuota)
	var written []model.Log
	require.NoError(t, logs.Where("request_id = ?", request.NewAPILogID).Find(&written).Error)
	require.Len(t, written, 1)
	assert.Equal(t, 500, written[0].Quota)
}

func setupACUFinalizeTestDB(t *testing.T) {
	t.Helper()
	previousDB, previousLogDB := model.DB, model.LOG_DB
	previousRedis := common.RedisEnabled
	previousLogConsume := common.LogConsumeEnabled
	previousQuotaPerUnit := common.QuotaPerUnit
	previousUSDExchangeRate := operation_setting.USDExchangeRate
	dsn := fmt.Sprintf("file:acu-finalize-%d?mode=memory&cache=shared", time.Now().UnixNano())
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.User{}, &model.Token{}, &model.Log{}, &model.QuotaData{}, &model.ACUUsageFinalize{}))
	model.DB, model.LOG_DB = db, db
	common.RedisEnabled = false
	common.LogConsumeEnabled = true
	common.QuotaPerUnit = 500_000
	operation_setting.USDExchangeRate = 5
	t.Cleanup(func() {
		model.DB, model.LOG_DB = previousDB, previousLogDB
		common.RedisEnabled = previousRedis
		common.LogConsumeEnabled = previousLogConsume
		common.QuotaPerUnit = previousQuotaPerUnit
		operation_setting.USDExchangeRate = previousUSDExchangeRate
	})
}

func TestFinalizeACUUsageChargesRouterFinalUserChargeExactlyOnce(t *testing.T) {
	setupACUFinalizeTestDB(t)
	user := model.User{Username: "acu-actual-cash-user", Password: "test-only-password", Status: common.UserStatusEnabled, Quota: 10_000}
	require.NoError(t, model.DB.Create(&user).Error)
	token := model.Token{UserId: user.Id, Key: "test-only-actual-cash-token", Name: "acu-actual-cash", Status: common.TokenStatusEnabled, RemainQuota: 10_000}
	require.NoError(t, model.DB.Create(&token).Error)

	request := dto.ACUUsageFinalizeRequest{
		ReportIdempotencyKey: "report_actual_cash_1", NewAPIUserID: fmt.Sprint(user.Id), NewAPITokenID: fmt.Sprint(token.Id),
		NewAPILogID: "req_actual_cash_1", LogicalRequestID: "logical_actual_cash_1", ActualModel: "gpt-5.6-luna",
		Provider: "lucen", Channel: "cx006", JudgeCostUSD: "0.0020000000", ProviderCostUSD: "0.1393640000",
		FailedBilledCostUSD: "0.0000000000", FinalUserCostUSD: "0.0000000000",
		NominalProviderCostUSD: "0.1393640000", ProviderBalanceCharge: "0.0083618400",
		ProviderBalanceCurrency: "USD-denominated credits", ProviderCreditCashCostCNY: "1.0000000000",
		EffectiveProviderCashCostCNY: "0.0083618400", JudgeCashCostCNY: "0.0001200000",
		JudgeInputTokens: 1000, JudgeOutputTokens: 100,
		JudgeOfficialPaygEquivalentCost: "0.0006500000", JudgeCostCurrency: "CNY",
		JudgeCostStatus: "estimated_blended",
		JudgeCostSource: "midpoint_openrouter_payg_and_mimo99_plan_v1",
		JudgeProvider:   "xiaomi_mimo", JudgeModel: "mimo-v2.5-pro",
		FailedAttemptCashCostCNY: "0.0010000000", ActualTotalCashCostCNY: "0.0094818400", UserChargeCNY: "0.0106023000",
	}

	result, err := FinalizeACUUsage(request, "dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd")
	require.NoError(t, err)
	require.False(t, result.AlreadyProcessed)

	var updated model.User
	require.NoError(t, model.DB.First(&updated, user.Id).Error)
	require.Equal(t, 8_940, updated.Quota)
	var finalized model.ACUUsageFinalize
	require.NoError(t, model.DB.First(&finalized).Error)
	require.Equal(t, 1060, finalized.FinalQuota)
	require.True(t, decimal.RequireFromString("0.0094818400").Equal(
		decimal.RequireFromString(finalized.ActualTotalCashCostCny),
	))
	require.True(t, decimal.RequireFromString("0.0106023000").Equal(
		decimal.RequireFromString(finalized.UserChargeCny),
	))
	require.True(t, decimal.RequireFromString("0.0083618400").Equal(
		decimal.RequireFromString(finalized.ProviderBalanceCharge),
	))
	require.Equal(t, "USD-denominated credits", finalized.ProviderBalanceCurrency)
	require.True(t, decimal.RequireFromString("1.0000000000").Equal(
		decimal.RequireFromString(finalized.ProviderCreditCashCostCny),
	))
	require.EqualValues(t, 1000, finalized.JudgeInputTokens)
	require.EqualValues(t, 100, finalized.JudgeOutputTokens)
	require.Equal(t, "estimated_blended", finalized.JudgeCostStatus)
	require.Equal(t, "midpoint_openrouter_payg_and_mimo99_plan_v1", finalized.JudgeCostSource)
	require.Equal(t, "mimo-v2.5-pro", finalized.JudgeModel)
}

func TestFinalizeACUUsageDebitsPublishedDeepSeekCNYRate(t *testing.T) {
	setupACUFinalizeTestDB(t)
	user := model.User{Username: "deepseek-retail-fixture", Status: common.UserStatusEnabled, Quota: 10_000}
	require.NoError(t, model.DB.Create(&user).Error)
	token := model.Token{UserId: user.Id, Key: "test-only-deepseek-retail-token", Status: common.TokenStatusEnabled, RemainQuota: 10_000}
	require.NoError(t, model.DB.Create(&token).Error)

	request := dto.ACUUsageFinalizeRequest{
		ReportIdempotencyKey: "report_deepseek_retail", LogicalRequestID: "logical_deepseek_retail", NewAPILogID: "req_deepseek_retail",
		NewAPIUserID: fmt.Sprint(user.Id), NewAPITokenID: fmt.Sprint(token.Id), ActualModel: "deepseek-v4-pro",
		Provider: "fixture", Channel: "fixture", Usage: dto.ACUUsage{InputTokens: 1500, CachedInputTokens: 200, OutputTokens: 50},
		ProviderCostUSD: "0.0000300000", NominalProviderCostUSD: "0.0000300000",
		ProviderBalanceCharge: "0.0000300000", ProviderBalanceCurrency: "USD-denominated credits",
		ProviderCreditCashCostCNY: "6.7400000000", EffectiveProviderCashCostCNY: "0.0002022000", ActualTotalCashCostCNY: "0.0002022000",
		UserChargeCNY: "0.0002595780",
		CostBreakdown: map[string]interface{}{
			"retail_price_version":        "retail-settlement-fixture",
			"retail_model_multiplier":     "0.45",
			"retail_reference_currency":   "CNY",
			"retail_reference_amount_cny": "0.0005768400",
			"retail_fx_cny_per_usd":       "6.74",
		},
	}
	payloadHash := strings.Repeat("d", 64)
	wrongCharge := request
	wrongCharge.UserChargeCNY = "0.0058995000"
	_, err := FinalizeACUUsage(wrongCharge, payloadHash)
	require.ErrorContains(t, err, "invalid fixed model retail charge")

	first, err := FinalizeACUUsage(request, payloadHash)
	require.NoError(t, err)
	assert.False(t, first.AlreadyProcessed)
	retry, err := FinalizeACUUsage(request, payloadHash)
	require.NoError(t, err)
	assert.True(t, retry.AlreadyProcessed)

	var finalized model.ACUUsageFinalize
	require.NoError(t, model.DB.First(&finalized).Error)
	assert.Equal(t, 19, finalized.FinalQuota)
	assert.True(t, decimal.RequireFromString(request.UserChargeCNY).Equal(decimal.RequireFromString(finalized.UserChargeCny)))
	var updatedUser model.User
	require.NoError(t, model.DB.First(&updatedUser, user.Id).Error)
	assert.Equal(t, 9_981, updatedUser.Quota)
	var updatedToken model.Token
	require.NoError(t, model.DB.First(&updatedToken, token.Id).Error)
	assert.Equal(t, 9_981, updatedToken.RemainQuota)
}

func TestFinalizeACUUsageAcceptsRoundedProviderCreditsConversion(t *testing.T) {
	setupACUFinalizeTestDB(t)
	user := model.User{Username: "acu-rounded-cash-user", Password: "test-only-password", Status: common.UserStatusEnabled, Quota: 10_000}
	require.NoError(t, model.DB.Create(&user).Error)
	token := model.Token{UserId: user.Id, Key: "test-only-rounded-cash-token", Name: "acu-rounded-cash", Status: common.TokenStatusEnabled, RemainQuota: 10_000}
	require.NoError(t, model.DB.Create(&token).Error)

	request := dto.ACUUsageFinalizeRequest{
		ReportIdempotencyKey: "report_rounded_cash_1", NewAPIUserID: fmt.Sprint(user.Id), NewAPITokenID: fmt.Sprint(token.Id),
		NewAPILogID: "req_rounded_cash_1", LogicalRequestID: "logical_rounded_cash_1", ActualModel: "gpt-5.6-sol",
		Provider: "akrouter", Channel: "akrouter-default", ProviderCostUSD: "0.0000538230",
		NominalProviderCostUSD: "0.0000538230", ProviderBalanceCharge: "0.0000538230",
		ProviderBalanceCurrency: "USD-denominated credits", ProviderCreditCashCostCNY: "6.7400000000",
		EffectiveProviderCashCostCNY: "0.0003627670", ActualTotalCashCostCNY: "0.0003627670",
		UserChargeCNY: "0.0004534588",
	}

	result, err := FinalizeACUUsage(request, "ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff")
	require.NoError(t, err)
	require.False(t, result.AlreadyProcessed)

	var finalized model.ACUUsageFinalize
	require.NoError(t, model.DB.First(&finalized).Error)
	require.True(t, decimal.RequireFromString("6.7400000000").Equal(
		decimal.RequireFromString(finalized.ProviderCreditCashCostCny),
	))
	require.True(t, decimal.RequireFromString("0.0003627670").Equal(
		decimal.RequireFromString(finalized.EffectiveProviderCashCostCny),
	))
}

func TestFinalizeACUUsageAcceptsLastDigitProviderCreditsRounding(t *testing.T) {
	setupACUFinalizeTestDB(t)
	user := model.User{Username: "acu-last-digit-cash-user", Password: "test-only-password", Status: common.UserStatusEnabled, Quota: 200_000}
	require.NoError(t, model.DB.Create(&user).Error)
	token := model.Token{UserId: user.Id, Key: "test-only-last-digit-cash-token", Name: "acu-last-digit-cash", Status: common.TokenStatusEnabled, RemainQuota: 200_000}
	require.NoError(t, model.DB.Create(&token).Error)

	request := dto.ACUUsageFinalizeRequest{
		ReportIdempotencyKey: "report_last_digit_cash_1", NewAPIUserID: fmt.Sprint(user.Id), NewAPITokenID: fmt.Sprint(token.Id),
		NewAPILogID: "req_last_digit_cash_1", LogicalRequestID: "logical_last_digit_cash_1", ActualModel: "gpt-5.6-sol",
		Provider: "blackai", Channel: "blackai-default", ProviderCostUSD: "1.1615110000",
		NominalProviderCostUSD: "1.1615110000", ProviderBalanceCharge: "1.1615110000",
		ProviderBalanceCurrency: "USD-denominated credits", ProviderCreditCashCostCNY: "0.1515151515",
		EffectiveProviderCashCostCNY: "0.1759865152", ActualTotalCashCostCNY: "0.1759865152",
		UserChargeCNY: "0.2199831439",
	}

	result, err := FinalizeACUUsage(request, "abababababababababababababababababababababababababababababababab")
	require.NoError(t, err)
	require.False(t, result.AlreadyProcessed)
}

func TestFinalizeACUUsageAcceptsJudgeCostSourceUpToBusinessLimit(t *testing.T) {
	setupACUFinalizeTestDB(t)
	user := model.User{Username: "acu-long-source-user", Password: "test-only-password", Status: common.UserStatusEnabled, Quota: 10_000}
	require.NoError(t, model.DB.Create(&user).Error)
	token := model.Token{UserId: user.Id, Key: "test-only-long-source-token", Name: "acu-long-source", Status: common.TokenStatusEnabled, RemainQuota: 10_000}
	require.NoError(t, model.DB.Create(&token).Error)

	request := dto.ACUUsageFinalizeRequest{
		ReportIdempotencyKey: "report_long_source_1", NewAPIUserID: fmt.Sprint(user.Id), NewAPITokenID: fmt.Sprint(token.Id),
		NewAPILogID: "req_long_source_1", LogicalRequestID: "logical_long_source_1", ActualModel: "gpt-5.6-luna",
		Provider: "lucen", Channel: "cx006", JudgeCostUSD: "0.001", ProviderCostUSD: "0.001",
		FailedBilledCostUSD: "0", FinalUserCostUSD: "0.002",
		JudgeCostSource: strings.Repeat("source-component+", 15),
	}

	_, err := FinalizeACUUsage(request, strings.Repeat("a", 64))
	require.NoError(t, err)

	var finalized model.ACUUsageFinalize
	require.NoError(t, model.DB.First(&finalized).Error)
	require.Equal(t, request.JudgeCostSource, finalized.JudgeCostSource)
}

func TestFinalizeACUUsageChargesAndUpdatesLogExactlyOnce(t *testing.T) {
	setupACUFinalizeTestDB(t)
	user := model.User{Username: "acu-alpha-user", Password: "test-only-password", Status: common.UserStatusEnabled, Quota: 10_000}
	require.NoError(t, model.DB.Create(&user).Error)
	token := model.Token{UserId: user.Id, Key: "test-only-token-key", Name: "acu-alpha-token", Status: common.TokenStatusEnabled, RemainQuota: 10_000}
	require.NoError(t, model.DB.Create(&token).Error)
	require.NoError(t, model.LOG_DB.Create(&model.Log{
		UserId: user.Id, TokenId: token.Id, RequestId: "req_usage_1", Type: model.LogTypeConsume,
		ModelName: "acu-auto", ChannelId: 42, Quota: 0, Other: `{"acu_pending_finalize":true}`,
	}).Error)
	request := dto.ACUUsageFinalizeRequest{
		ReportIdempotencyKey: "report_key_1",
		NewAPIUserID:         fmt.Sprintf("%d", user.Id),
		NewAPITokenID:        fmt.Sprintf("%d", token.Id),
		NewAPILogID:          "req_usage_1",
		LogicalRequestID:     "logical_request_1",
		ActualModel:          "claude-sonnet-test",
		Provider:             "closeai",
		Channel:              "closeai-anthropic-primary",
		Usage:                dto.ACUUsage{InputTokens: 100, CachedInputTokens: 20, OutputTokens: 30, ReasoningTokens: 5},
		JudgeCostUSD:         "0.0002000000",
		ProviderCostUSD:      "0.0008000000",
		FailedBilledCostUSD:  "0.0000000000",
		FinalUserCostUSD:     "0.0010000000",
		CostBreakdown: map[string]interface{}{
			"judge":                                "0.0002000000",
			"provider":                             "0.0008000000",
			"official_catalog_cost_usd":            "0.0048250000",
			"official_input_price_per_million_usd": 5.0,
			"first_model_event_latency_ms":         420,
			"channel_attempts": []interface{}{
				map[string]interface{}{
					"attempt_index": 1, "provider": "one", "channel_id": "7737",
					"execution_profile_id": "secret-profile", "network_endpoint": "https://secret.example",
					"status": "error", "latency_ms": 100,
				},
				map[string]interface{}{
					"attempt_index": 2, "provider": "lucen", "channel_id": "1537",
					"execution_profile_id": "secret-success-profile", "status": "success",
					"latency_ms": 500, "first_model_event_latency_ms": 420,
				},
			},
		},
	}

	first, err := FinalizeACUUsage(request, "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa")
	require.NoError(t, err)
	require.False(t, first.AlreadyProcessed)
	second, err := FinalizeACUUsage(request, "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa")
	require.NoError(t, err)
	require.True(t, second.AlreadyProcessed)

	var updatedUser model.User
	require.NoError(t, model.DB.First(&updatedUser, user.Id).Error)
	require.Equal(t, 9_500, updatedUser.Quota)
	require.Equal(t, 500, updatedUser.UsedQuota)
	require.Equal(t, 1, updatedUser.RequestCount)
	var updatedToken model.Token
	require.NoError(t, model.DB.First(&updatedToken, token.Id).Error)
	require.Equal(t, 9_500, updatedToken.RemainQuota)
	require.Equal(t, 500, updatedToken.UsedQuota)
	var reports int64
	require.NoError(t, model.DB.Model(&model.ACUUsageFinalize{}).Count(&reports).Error)
	require.EqualValues(t, 1, reports)
	var finalized model.ACUUsageFinalize
	require.NoError(t, model.DB.First(&finalized).Error)
	require.Equal(t, model.ACUFinalizeStatusFinalized, finalized.Status)
	var logEntry model.Log
	require.NoError(t, model.LOG_DB.Where("request_id = ?", "req_usage_1").First(&logEntry).Error)
	require.Equal(t, "claude-sonnet-test", logEntry.ModelName)
	require.Equal(t, 42, logEntry.ChannelId)
	require.Equal(t, 500, logEntry.Quota)
	require.Equal(t, 100, logEntry.PromptTokens)
	require.Equal(t, 30, logEntry.CompletionTokens)
	var logOther map[string]interface{}
	require.NoError(t, common.Unmarshal([]byte(logEntry.Other), &logOther))
	require.NotContains(t, logOther, "actual_channel")
	adminInfo, ok := logOther["admin_info"].(map[string]interface{})
	require.True(t, ok)
	require.Equal(t, "closeai-anthropic-primary", adminInfo["actual_channel"])
	require.Contains(t, logOther, "user_charge_cny")
	publicBreakdown, ok := logOther["acu_cost_breakdown"].(map[string]interface{})
	require.True(t, ok)
	require.Equal(t, 420.0, publicBreakdown["first_model_event_latency_ms"])
	require.Equal(t, "0.0048250000", publicBreakdown["official_catalog_cost_usd"])
	require.Equal(t, 5.0, publicBreakdown["official_input_price_per_million_usd"])
	require.NotContains(t, publicBreakdown, "channel_multiplier")
	require.NotContains(t, publicBreakdown, "billing_multiplier")
	require.NotContains(t, publicBreakdown, "actual_total_cash_cost_cny")
	require.NotContains(t, publicBreakdown, "retail_markup_multiplier")
	require.NotContains(t, publicBreakdown, "billing_source")
	require.NotContains(t, publicBreakdown, "billing_note")
	publicAttempts, ok := publicBreakdown["channel_attempts"].([]interface{})
	require.True(t, ok)
	require.Len(t, publicAttempts, 2)
	firstAttempt, ok := publicAttempts[0].(map[string]interface{})
	require.True(t, ok)
	require.Equal(t, "error", firstAttempt["status"])
	require.Equal(t, "one", firstAttempt["provider"])
	require.Equal(t, "7737", firstAttempt["channel_id"])
	require.NotContains(t, firstAttempt, "execution_profile_id")
	require.NotContains(t, firstAttempt, "network_endpoint")
	require.NotContains(t, firstAttempt, "billing_multiplier")
	secondAttempt, ok := publicAttempts[1].(map[string]interface{})
	require.True(t, ok)
	require.Equal(t, "lucen", secondAttempt["provider"])
	require.Equal(t, "1537", secondAttempt["channel_id"])
	require.NotContains(t, secondAttempt, "execution_profile_id")
	require.NotContains(t, secondAttempt, "network_endpoint")
	require.NotContains(t, secondAttempt, "billing_multiplier")
	data, err := model.GetQuotaDataByUserId(user.Id, 0, time.Now().Unix()+1)
	require.NoError(t, err)
	require.Len(t, data, 1)
	require.Equal(t, 500, data[0].Quota)
}

func TestFinalizeACUUsageRejectsIdempotencyPayloadMismatchWithoutSecondCharge(t *testing.T) {
	setupACUFinalizeTestDB(t)
	user := model.User{Username: "acu-idempotency-user", Password: "test-only-password", Status: common.UserStatusEnabled, Quota: 10_000}
	require.NoError(t, model.DB.Create(&user).Error)
	token := model.Token{UserId: user.Id, Key: "test-only-token-two", Name: "acu-token-two", Status: common.TokenStatusEnabled, RemainQuota: 10_000}
	require.NoError(t, model.DB.Create(&token).Error)
	request := dto.ACUUsageFinalizeRequest{
		ReportIdempotencyKey: "report_key_mismatch", NewAPIUserID: fmt.Sprint(user.Id), NewAPITokenID: fmt.Sprint(token.Id),
		NewAPILogID: "req_usage_mismatch", LogicalRequestID: "logical_request_mismatch", ActualModel: "model-a", Provider: "closeai", Channel: "channel-a",
		JudgeCostUSD: "0", ProviderCostUSD: "0.001", FailedBilledCostUSD: "0", FinalUserCostUSD: "0.001",
	}
	_, err := FinalizeACUUsage(request, "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb")
	require.NoError(t, err)
	_, err = FinalizeACUUsage(request, "cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc")
	require.ErrorContains(t, err, "payload mismatch")
	var updated model.User
	require.NoError(t, model.DB.First(&updated, user.Id).Error)
	require.Equal(t, 9_500, updated.Quota)
}

func TestFinalizeACUUsageRecordsUnsettledSnapshotThenFinalizesSameLog(t *testing.T) {
	setupACUFinalizeTestDB(t)
	user := model.User{Username: "acu-unsettled", Password: "test-password", Status: common.UserStatusEnabled, Quota: 499}
	require.NoError(t, model.DB.Create(&user).Error)
	token := model.Token{UserId: user.Id, Key: "unsettled-token", Name: "acu-unsettled", Status: common.TokenStatusEnabled, RemainQuota: 10_000}
	require.NoError(t, model.DB.Create(&token).Error)
	require.NoError(t, model.LOG_DB.Create(&model.Log{
		UserId: user.Id, TokenId: token.Id, RequestId: "req-unsettled", Type: model.LogTypeConsume,
		ModelName: "acu-auto", Other: `{"acu_pending_finalize":true,"preserved":"value"}`,
	}).Error)
	request := dto.ACUUsageFinalizeRequest{
		ReportIdempotencyKey: "report-unsettled", NewAPIUserID: fmt.Sprint(user.Id), NewAPITokenID: fmt.Sprint(token.Id),
		NewAPILogID: "req-unsettled", LogicalRequestID: "logical-unsettled", ActualModel: "gpt-5.6-luna",
		Provider: "lucen", Channel: "cx006", Usage: dto.ACUUsage{InputTokens: 100, CachedInputTokens: 20, OutputTokens: 30, ReasoningTokens: 5},
		JudgeCostUSD: "0.0002", ProviderCostUSD: "0.0008", FailedBilledCostUSD: "0", FinalUserCostUSD: "0.001",
		CostBreakdown: map[string]interface{}{"logical_request_status": "success", "decision_summary": map[string]interface{}{"selected_model": "gpt-5.6-luna"}},
	}
	payloadHash := "eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee"

	_, err := FinalizeACUUsage(request, payloadHash)
	require.ErrorIs(t, err, model.ErrACUInsufficientWallet)
	var logEntry model.Log
	require.NoError(t, model.LOG_DB.Where("request_id = ?", "req-unsettled").First(&logEntry).Error)
	assert.Contains(t, logEntry.Other, `"acu_billing_status":"unsettled"`)
	assert.Contains(t, logEntry.Other, `"acu_finalize_error_code":"insufficient_quota"`)
	assert.Contains(t, logEntry.Other, `"acu_logical_request_id":"logical-unsettled"`)
	assert.Contains(t, logEntry.Other, `"acu_cost_breakdown"`)
	assert.Contains(t, logEntry.Other, `"preserved":"value"`)
	assert.Equal(t, 100, logEntry.PromptTokens)
	var finalizeCount int64
	require.NoError(t, model.DB.Model(&model.ACUUsageFinalize{}).Count(&finalizeCount).Error)
	assert.Zero(t, finalizeCount)

	require.NoError(t, model.DB.Model(&model.User{}).Where("id = ?", user.Id).Update("quota", 2_000).Error)
	result, err := FinalizeACUUsage(request, payloadHash)
	require.NoError(t, err)
	assert.False(t, result.AlreadyProcessed)
	result, err = FinalizeACUUsage(request, payloadHash)
	require.NoError(t, err)
	assert.True(t, result.AlreadyProcessed)
	require.NoError(t, model.LOG_DB.Where("request_id = ?", "req-unsettled").First(&logEntry).Error)
	assert.Contains(t, logEntry.Other, `"acu_billing_status":"finalized"`)
	assert.NotContains(t, logEntry.Other, "acu_finalize_error_code")
	require.NoError(t, model.DB.Model(&model.ACUUsageFinalize{}).Count(&finalizeCount).Error)
	assert.EqualValues(t, 1, finalizeCount)
	var logCount int64
	require.NoError(t, model.LOG_DB.Model(&model.Log{}).Where("request_id = ?", "req-unsettled").Count(&logCount).Error)
	assert.EqualValues(t, 1, logCount)
	require.NoError(t, model.DB.First(&user, user.Id).Error)
	assert.Equal(t, 1_500, user.Quota)
}

func TestFinalizeACUUsagePreservesDifficultyInPublicBreakdown(t *testing.T) {
	setupACUFinalizeTestDB(t)
	user := model.User{Username: "acu-difficulty-user", Password: "test-only-password", Status: common.UserStatusEnabled, Quota: 10_000}
	require.NoError(t, model.DB.Create(&user).Error)
	token := model.Token{UserId: user.Id, Key: "difficulty-token", Name: "acu-difficulty", Status: common.TokenStatusEnabled, RemainQuota: 10_000}
	require.NoError(t, model.DB.Create(&token).Error)
	require.NoError(t, model.LOG_DB.Create(&model.Log{
		UserId: user.Id, TokenId: token.Id, RequestId: "req-difficulty", Type: model.LogTypeConsume,
		ModelName: "acu-auto", Other: `{"acu_pending_finalize":true,"acu_cost_breakdown":{"difficulty":67,"difficultyScore":67,"requested_model":"acu-auto","canonical_model":"gpt-5.6-terra","billing_status":"finalized","logical_request_status":"completed","billing_multiplier":1.25,"actual_provider":"lucen","actual_channel":"cx006","actual_total_cash_cost_cny":"0.0100000000","user_charge_cny":"0.0125000000"}}`,
	}).Error)
	request := dto.ACUUsageFinalizeRequest{
		ReportIdempotencyKey: "report-difficulty",
		NewAPIUserID:         fmt.Sprint(user.Id),
		NewAPITokenID:        fmt.Sprint(token.Id),
		NewAPILogID:          "req-difficulty",
		LogicalRequestID:     "logical-difficulty",
		ActualModel:          "gpt-5.6-terra",
		Provider:             "lucen",
		Channel:              "cx006",
		Usage:                dto.ACUUsage{InputTokens: 100, CachedInputTokens: 20, OutputTokens: 30, ReasoningTokens: 5},
		JudgeCostUSD:         "0",
		ProviderCostUSD:      "0.0010000000",
		FailedBilledCostUSD:  "0",
		FinalUserCostUSD:     "0.0010000000",
		CostBreakdown:        map[string]interface{}{"requested_model": "acu-auto", "canonical_model": "gpt-5.6-terra"},
	}

	_, err := FinalizeACUUsage(request, "ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff")
	require.NoError(t, err)
	var logEntry model.Log
	require.NoError(t, model.LOG_DB.Where("request_id = ?", "req-difficulty").First(&logEntry).Error)
	var other map[string]interface{}
	require.NoError(t, common.Unmarshal([]byte(logEntry.Other), &other))
	breakdown, ok := other["acu_cost_breakdown"].(map[string]interface{})
	require.True(t, ok)
	assert.Equal(t, 67.0, breakdown["difficulty"])
	assert.Equal(t, 67.0, breakdown["difficultyScore"])
	assert.Equal(t, "acu-auto", breakdown["requested_model"])
	assert.NotContains(t, breakdown, "actual_provider")
}

func TestFinalizeACUUsageKeepsExplicitModelWithoutInventingDifficulty(t *testing.T) {
	setupACUFinalizeTestDB(t)
	user := model.User{Username: "acu-explicit-user", Password: "test-only-password", Status: common.UserStatusEnabled, Quota: 10_000}
	require.NoError(t, model.DB.Create(&user).Error)
	token := model.Token{UserId: user.Id, Key: "explicit-token", Name: "acu-explicit", Status: common.TokenStatusEnabled, RemainQuota: 10_000}
	require.NoError(t, model.DB.Create(&token).Error)
	require.NoError(t, model.LOG_DB.Create(&model.Log{
		UserId: user.Id, TokenId: token.Id, RequestId: "req-explicit", Type: model.LogTypeConsume,
		ModelName: "gpt-5.6-terra", Other: `{"acu_pending_finalize":true,"acu_cost_breakdown":{"requested_model":"gpt-5.6-terra","canonical_model":"gpt-5.6-terra","logical_request_status":"completed","billing_status":"finalized","billing_multiplier":1.25,"actual_total_cash_cost_cny":"0.0100000000","user_charge_cny":"0.0125000000"}}`,
	}).Error)
	request := dto.ACUUsageFinalizeRequest{
		ReportIdempotencyKey: "report-explicit",
		NewAPIUserID:         fmt.Sprint(user.Id),
		NewAPITokenID:        fmt.Sprint(token.Id),
		NewAPILogID:          "req-explicit",
		LogicalRequestID:     "logical-explicit",
		ActualModel:          "gpt-5.6-terra",
		Provider:             "lucen",
		Channel:              "cx006",
		Usage:                dto.ACUUsage{InputTokens: 100, CachedInputTokens: 20, OutputTokens: 30, ReasoningTokens: 5},
		JudgeCostUSD:         "0",
		ProviderCostUSD:      "0.0010000000",
		FailedBilledCostUSD:  "0",
		FinalUserCostUSD:     "0.0010000000",
		CostBreakdown:        map[string]interface{}{"requested_model": "gpt-5.6-terra", "canonical_model": "gpt-5.6-terra"},
	}

	_, err := FinalizeACUUsage(request, "eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee")
	require.NoError(t, err)
	var logEntry model.Log
	require.NoError(t, model.LOG_DB.Where("request_id = ?", "req-explicit").First(&logEntry).Error)
	var other map[string]interface{}
	require.NoError(t, common.Unmarshal([]byte(logEntry.Other), &other))
	breakdown, ok := other["acu_cost_breakdown"].(map[string]interface{})
	require.True(t, ok)
	_, hasDifficulty := breakdown["difficulty"]
	assert.False(t, hasDifficulty)
	_, hasDifficultyScore := breakdown["difficultyScore"]
	assert.False(t, hasDifficultyScore)
	assert.Equal(t, "gpt-5.6-terra", breakdown["requested_model"])
}

func TestAddACUOfficialReferenceCostUsesUserChargeAndJudgeSemantics(t *testing.T) {
	breakdown := map[string]interface{}{
		"official_catalog_cost_usd": "0.0048250000",
		"judge_user_charge_cny":     "0",
	}
	addACUOfficialReferenceCost(breakdown, "0.0020000000", "0.0005000000", "CNY", 5)
	assert.Equal(t, "0.0048250000", breakdown["official_reference_cost_usd"])
	assert.Equal(t, "0.0829015544", breakdown["channel_discount_multiplier"])
	_, hasJudgeReference := breakdown["official_judge_reference_cost_usd"]
	assert.False(t, hasJudgeReference)

	breakdown = map[string]interface{}{
		"official_catalog_cost_usd": "0.0048250000",
		"judge_user_charge_cny":     "0.0010000000",
	}
	addACUOfficialReferenceCost(breakdown, "0.0030000000", "0.0005000000", "CNY", 5)
	assert.Equal(t, "0.0001000000", breakdown["official_judge_reference_cost_usd"])
	assert.Equal(t, "0.0049250000", breakdown["official_reference_cost_usd"])
	assert.Equal(t, "0.1218274112", breakdown["channel_discount_multiplier"])

	breakdown = map[string]interface{}{
		"official_catalog_cost_usd": "0.0048250000",
		"judge_user_charge_cny":     "0.0010000000",
	}
	addACUOfficialReferenceCost(breakdown, "0.0030000000", "0", "CNY", 5)
	_, hasReference := breakdown["official_reference_cost_usd"]
	_, hasMultiplier := breakdown["channel_discount_multiplier"]
	assert.False(t, hasReference)
	assert.False(t, hasMultiplier)
}

func TestAddACUOfficialReferenceCostUsesUnifiedUsdCnyReference(t *testing.T) {
	breakdown := map[string]interface{}{
		"official_catalog_cost_usd": "0.12423600",
		"judge_user_charge_cny":     "0",
	}

	addACUOfficialReferenceCost(breakdown, "0.00931770", "0", "CNY", 6.74)

	assert.Equal(t, "0.1242360000", breakdown["official_reference_cost_usd"])
	assert.Equal(t, "0.0111275964", breakdown["channel_discount_multiplier"])
}
