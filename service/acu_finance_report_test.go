package service

import (
	"testing"

	"github.com/QuantumNous/new-api/model"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFinanceEstimatesUseComparableCallsThenScopeRevenueRatio(t *testing.T) {
	d := decimal.NewFromInt
	rows := []model.FinanceReportUsage{
		{Model: "text", Kind: "token", Protocol: "responses", Revenue: d(15), Cost: d(4), KnownCost: d(4), KnownRevenue: d(10), KnownCalls: 2, MissingCalls: 1, MissingRevenue: d(5)},
		{Model: "video", Kind: "video", Revenue: d(100), Cost: d(8), KnownCost: d(8), KnownRevenue: d(20), KnownCalls: 2, MissingCalls: 2, MissingRevenue: d(80)},
		{Model: "unmatched", Kind: "token", Revenue: d(30), MissingCalls: 1, MissingRevenue: d(30)},
	}
	models, total, available, uncovered := financeEconomics(rows)
	require.Len(t, models, 3)
	assert.True(t, available)
	assert.False(t, uncovered)
	assert.Equal(t, "145", total.Revenue.String())
	assert.Equal(t, "34", total.Cost.String())
	assert.Equal(t, "video", models[0].Model)
	assert.Equal(t, "16", models[0].Cost.String())
	assert.Equal(t, "unmatched", models[1].Model)
	assert.Equal(t, "12", models[1].Cost.String())
	assert.Equal(t, "6", models[2].Cost.String())
}
