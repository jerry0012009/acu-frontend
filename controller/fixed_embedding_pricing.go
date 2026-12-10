package controller

import (
	"math"
	"slices"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/billing_setting"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
)

func isEmbeddingPricing(item model.Pricing) bool {
	return len(item.SupportedEndpointTypes) == 1 && item.SupportedEndpointTypes[0] == constant.EndpointTypeEmbeddings
}

func setFixedEmbeddingPrice(item *model.Pricing, userGroup string, usableGroups map[string]string, groupRatios map[string]float64) bool {
	name := item.ModelName
	ratio, configured := ratio_setting.GetConfiguredModelRatio(name)
	if !configured || ratio < 0 || billing_setting.GetBillingMode(name) == billing_setting.BillingModeTieredExpr {
		return false
	}
	if _, perRequest := ratio_setting.GetModelPrice(name, false); perRequest {
		return false
	}
	if common.QuotaPerUnit <= 0 || operation_setting.USDExchangeRate <= 0 {
		return false
	}
	baseCredits := ratio * 1_000_000 / common.QuotaPerUnit
	minCNY := math.Inf(1)
	activeGroups := make([]string, 0, len(item.EnableGroup))
	endpoint, _ := common.GetDefaultEndpointInfo(constant.EndpointTypeEmbeddings)
	for group := range usableGroups {
		if !model.HasEnabledChannelAbilityForGroupModel(group, name, endpoint.Path) {
			continue
		}
		groupRatio, ok := groupRatios[group]
		if !ok {
			groupRatio = service.GetUserGroupRatio(userGroup, group)
		}
		cny := baseCredits * groupRatio * operation_setting.USDExchangeRate
		if cny < 0 || math.IsNaN(cny) || math.IsInf(cny, 0) {
			continue
		}
		groupRatios[group] = groupRatio
		activeGroups = append(activeGroups, group)
		minCNY = math.Min(minCNY, cny)
	}
	if len(activeGroups) == 0 {
		return false
	}
	slices.Sort(activeGroups)
	item.EnableGroup = activeGroups
	item.QuotaType = 0
	item.ModelRatio = ratio
	item.ModelPrice = 0
	item.CompletionRatio = 0
	item.BillingMode, item.BillingExpr = "", ""
	item.CacheRatio, item.CreateCacheRatio = nil, nil
	item.ImageRatio, item.AudioRatio, item.AudioCompletionRatio = nil, nil, nil
	item.InputPricePerMillion = &baseCredits
	item.PriceCurrency = "USD"
	item.PriceSemantics = "fixed_input_token_price"
	item.Payable = &model.PricingPayable{InputCNYPerMillion: minCNY, Status: "verified"}
	if name == "text-embedding-3-small" {
		fx := operation_setting.USDExchangeRate
		item.OfficialReference = &model.PricingReference{
			InputCNYPerMillion: 0.02 * fx,
			SourceType:         "official", SourceName: "https://developers.openai.com/api/docs/pricing#embeddings",
			ObservedAt: "2026-12-10", OriginalCurrency: "USD", FXCNYPerUSD: &fx,
		}
	}
	return true
}
