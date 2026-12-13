package controller

import (
	"encoding/json"
	"testing"

	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/stretchr/testify/require"
)

func TestReportMediaCostsPreserveChannelOrderAndNativeUnits(t *testing.T) {
	oldPrices := ratio_setting.ModelPrice2JSONString()
	t.Cleanup(func() { require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(oldPrices)) })
	require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(`{"doubao-seedance-2.0":0.05970445103857956,"doubao-seedance-2.0-fast":0.04802314540059087,"doubao-seedance-2.0-mini":0.029852225519285232,"doubao-seedance-2.5":0.09085459940652817}`))
	sub, heju, grok := "http://sub2api:8080", "https://www.hejuapi.com", "https://wawazz.xyz"
	costs := reportMediaCosts([]model.Channel{
		{BaseURL: &sub, Models: "gpt-image-2.6-flare"},
		{BaseURL: &heju, Models: "gpt-image-2.6-flare,gpt-image-2.6-4k"},
		{BaseURL: &heju, Models: "doubao-seedance-2.0,doubao-seedance-2.0-fast,doubao-seedance-2.0-mini,doubao-seedance-2.5"},
		{BaseURL: &grok, Models: "grok-imagine-video,unknown"},
	})
	require.Len(t, costs["gpt-image-2.6-flare"], 2)
	require.InDelta(t, 0.0603, costs["gpt-image-2.6-flare"][0].CostCny, 1e-10)
	require.Equal(t, 0.05, costs["gpt-image-2.6-flare"][1].CostCny)
	require.Equal(t, 0.1, costs["gpt-image-2.6-4k"][0].CostCny)
	require.Equal(t, "second", costs["grok-imagine-video"][0].Unit)
	require.InDelta(t, 1/mediaFX, costs["grok-imagine-video"][0].OfficialMultiplier, 1e-10)
	require.InDelta(t, 0.05970445103857956*operation_setting.USDExchangeRate, costs["doubao-seedance-2.0"][0].CostCny, 1e-10)
	require.InDelta(t, 0.029852225519285232*operation_setting.USDExchangeRate, costs["doubao-seedance-2.0-mini"][0].CostCny, 1e-10)
	require.InDelta(t, 0.99, costs["doubao-seedance-2.0"][0].ReferenceCny, 1e-10)
	_, err := json.Marshal(costs)
	require.NoError(t, err)
	require.NotContains(t, costs, "unknown")
}
