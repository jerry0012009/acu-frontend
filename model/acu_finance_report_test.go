package model

import (
	"context"
	"testing"

	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFinanceReportAggregatesActualAndPricedUsageAcrossScopeAndDates(t *testing.T) {
	db := setupLogStatTestDB(t)
	require.NoError(t, db.AutoMigrate(&User{}, &Option{}, &ACUUsageFinalize{}))
	require.NoError(t, db.Create(&[]User{
		{Id: 1, Username: "zero", AffCode: "zero", Status: 1, Quota: 100},
		{Id: 2, Username: "active", AffCode: "active", Status: 1, Quota: 100, UsedQuota: 25},
		{Id: 3, Username: "disabled", AffCode: "disabled", Status: 2, Quota: 10, UsedQuota: 80},
	}).Error)
	require.NoError(t, db.Create(&Option{Key: "ConsoleUserLabelGroups", Value: `{"names":["Pilot"],"assignments":{"2:active":"Pilot"}}`}).Error)
	require.NoError(t, db.Create(&[]Log{
		{UserId: 2, CreatedAt: 100, Type: LogTypeConsume, ModelName: "model", PromptTokens: 100, CompletionTokens: 30,
			Other: `{"acu_cost_breakdown":{"protocol":"responses"},"cached_input_tokens":20,"cache_creation_tokens":10,"user_charge_cny":"2","actual_total_cash_cost_cny":"1"}`},
		{UserId: 2, CreatedAt: 102, Type: LogTypeConsume, ModelName: "model", PromptTokens: 100, CompletionTokens: 15,
			Other: `{"acu_cost_breakdown":{"protocol":"responses"},"cached_input_tokens":20,"cache_creation_tokens":15,"user_charge_cny":3}`},
		{UserId: 2, CreatedAt: 103, Type: LogTypeConsume, ModelName: "model", PromptTokens: 100, CompletionTokens: 10,
			Other: `{"acu_cost_breakdown":{"protocol":"responses"},"migration_estimated_charge_cny":"4","cache_tokens":50}`},
		{UserId: 2, CreatedAt: 104, Type: LogTypeRefund, ModelName: "model", Quota: 50},
		{UserId: 2, CreatedAt: 105, Type: LogTypeConsume, ModelName: "model", Quota: 40, Other: `{"acu_cost_breakdown":{"protocol":"responses"}`},
		{UserId: 2, CreatedAt: 110, Type: LogTypeConsume, ModelName: "model", Quota: 800},
		{UserId: 3, CreatedAt: 100, Type: LogTypeConsume, ModelName: "other", Quota: 90},
	}).Error)
	rates := `{"m|model|responses":{"threshold":110,"standard":{"input":10,"output":20,"read":2,"write":5},"long":{"input":80,"output":100,"read":20,"write":35}}}`
	conversion := decimal.RequireFromString("0.01")
	accounts, rows, err := ReadFinanceReport(context.Background(), FinanceReportFilter{Scope: "enabled", Start: 100, End: 110}, conversion, rates)
	require.NoError(t, err)
	require.Len(t, accounts, 3)
	assert.Equal(t, "disabled", accounts[0].Username)
	assert.Equal(t, "active", accounts[1].Username)
	assert.Equal(t, "Pilot", accounts[1].Label)
	require.Len(t, rows, 3)
	var aggregate FinanceReportUsage
	for _, row := range rows {
		if row.Protocol == "responses" {
			aggregate = row
		}
	}
	assert.Equal(t, 3, aggregate.Cohort)
	assert.EqualValues(t, 3, aggregate.Calls)
	assert.EqualValues(t, 185, aggregate.Input)
	assert.EqualValues(t, 55, aggregate.Output)
	assert.EqualValues(t, 90, aggregate.CacheRead)
	assert.EqualValues(t, 25, aggregate.CacheWrite)
	assert.Equal(t, "9", aggregate.Revenue.String())
	assert.Equal(t, 1.001865, aggregate.Cost.InexactFloat64())
}
