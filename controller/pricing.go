package controller

import (
	"maps"
	"slices"
	"strconv"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/ratio_setting"

	"github.com/gin-gonic/gin"
)

func filterPricingByUsableGroups(pricing []model.Pricing, usableGroup map[string]string) []model.Pricing {
	if len(pricing) == 0 {
		return pricing
	}
	if len(usableGroup) == 0 {
		return []model.Pricing{}
	}

	filtered := make([]model.Pricing, 0, len(pricing))
	for _, item := range pricing {
		if common.StringsContains(item.EnableGroup, "all") {
			filtered = append(filtered, item)
			continue
		}
		for _, group := range item.EnableGroup {
			if _, ok := usableGroup[group]; ok {
				filtered = append(filtered, item)
				break
			}
		}
	}
	return filtered
}

func GetPricing(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	pricing := model.GetPricing()
	acuCatalog, acuCatalogErr := loadACUPricingCatalog(c.Request.Context())
	if acuCatalogErr != nil {
		c.JSON(503, gin.H{"success": false, "message": "Published model prices are temporarily unavailable"})
		return
	}
	if acuCatalog != nil {
		pricing = overlayACUPricing(acuCatalog, pricing)
	}
	userId, exists := c.Get("id")
	usableGroup := map[string]string{}
	groupRatio := map[string]float64{}
	for s, f := range ratio_setting.GetGroupRatioCopy() {
		groupRatio[s] = f
	}
	var group string
	if exists {
		user, err := model.GetUserCache(userId.(int))
		if err == nil {
			group = user.Group
			for g := range groupRatio {
				ratio, ok := ratio_setting.GetGroupGroupRatio(group, g)
				if ok {
					groupRatio[g] = ratio
				}
			}
		}
	}

	usableGroup = service.GetUserUsableGroups(group)
	pricing = filterPricingByUsableGroups(pricing, usableGroup)
	groups := make([]string, 0, len(usableGroup))
	for group := range usableGroup {
		groups = append(groups, group)
	}
	enabledModels := service.GetGroupsEnabledModels(groups)
	globalScope, scopeErr := service.GetACUGlobalRoutingScope()
	published := map[string]bool{}
	var hiddenModelIDs map[string]struct{}
	if acuCatalog != nil {
		hiddenModelIDs = service.ACUHiddenPriceModelIDs(acuCatalog.HiddenModelIDs)
		published[acuCatalog.Auto.ModelID] = true
		for _, row := range acuCatalog.Responses {
			published[row.ModelID] = true
		}
	}
	visiblePricing := make([]model.Pricing, 0, len(pricing))
	for _, item := range pricing {
		id := item.ModelName
		if _, hidden := hiddenModelIDs[id]; hidden {
			continue
		}
		if id == model.ACUMemLocalEmbeddingModel {
			continue
		}
		if scopeErr == nil && globalScope.ModelAccess[id] == service.ACUModelAccessDisabled {
			continue
		}
		if !published[id] {
			if !slices.Contains(enabledModels, id) {
				continue
			}
			if isEmbeddingPricing(item) && !setFixedEmbeddingPrice(&item, group, usableGroup, groupRatio) {
				continue
			}
		}
		visiblePricing = append(visiblePricing, item)
	}
	pricing = visiblePricing
	if acuCatalog != nil {
		listed := make(map[string]bool, len(pricing))
		for _, item := range pricing {
			listed[item.ModelName] = true
		}
		acuCatalog.CurveModelStatuses = slices.DeleteFunc(acuCatalog.CurveModelStatuses, func(item acuCurveModelStatus) bool {
			return !listed[item.ModelID]
		})
	}
	if c.Query("view") == "runtime" {
		// The desktop table does not need quality curves or per-protocol duplicates.
		type runtimePrice struct {
			ModelName           string                            `json:"model_name"`
			DisplayName         string                            `json:"display_name,omitempty"`
			Payable             *model.PricingPayable             `json:"payable,omitempty"`
			Reference           *model.PricingReference           `json:"reference,omitempty"`
			OfficialReference   *model.PricingReference           `json:"official_reference,omitempty"`
			PricingVersion      string                            `json:"pricing_version,omitempty"`
			Media               *runtimeMediaPricing              `json:"media_pricing,omitempty"`
			Endpoints           []constant.EndpointType           `json:"supported_endpoint_types,omitempty"`
			CapabilityBenchmark *model.PricingCapabilityBenchmark `json:"capability_benchmark,omitempty"`
		}
		rows := make([]runtimePrice, 0, len(pricing))
		for _, item := range pricing {
			row := runtimePrice{
				ModelName:           item.ModelName,
				DisplayName:         item.DisplayName,
				Payable:             item.Payable,
				Reference:           item.Reference,
				OfficialReference:   item.OfficialReference,
				PricingVersion:      item.PricingVersion,
				Media:               runtimeMediaPrice(item, usableGroup, groupRatio),
				CapabilityBenchmark: item.CapabilityBenchmark,
			}
			if isEmbeddingPricing(item) {
				row.Endpoints = item.SupportedEndpointTypes
			}
			rows = append(rows, row)
		}
		c.JSON(200, gin.H{"success": true, "data": rows})
		return
	}
	// check groupRatio contains usableGroup
	for group := range ratio_setting.GetGroupRatioCopy() {
		if _, ok := usableGroup[group]; !ok {
			delete(groupRatio, group)
		}
	}

	acuCatalogVersion := ""
	if acuCatalog != nil {
		acuCatalogVersion = acuCatalog.SourceCatalogVersion
	}
	supportedEndpoints := make(map[string]common.EndpointInfo)
	maps.Copy(supportedEndpoints, model.GetSupportedEndpointMap())
	for _, item := range pricing {
		for _, endpoint := range item.SupportedEndpointTypes {
			if _, exists := supportedEndpoints[string(endpoint)]; !exists {
				if info, ok := common.GetDefaultEndpointInfo(endpoint); ok {
					supportedEndpoints[string(endpoint)] = info
				}
			}
		}
	}
	c.JSON(200, gin.H{
		"success":             true,
		"data":                pricing,
		"vendors":             model.GetVendors(),
		"group_ratio":         groupRatio,
		"usable_group":        usableGroup,
		"supported_endpoint":  supportedEndpoints,
		"auto_groups":         service.GetUserAutoGroup(group),
		"pricing_version":     "a42d372ccf0b5dd13ecf71203521f9d2",
		"acu_catalog_version": acuCatalogVersion,
		"acu_catalog_error":   "",
		"acu_pricing_display_mode": func() string {
			if acuCatalog == nil || acuCatalog.DisplayMode == "" {
				return "comparison"
			}
			return acuCatalog.DisplayMode
		}(),
		"acu_curve_model_statuses": sortedCurveStatuses(acuCatalog),
		"acu_curve_status_counts":  acuCurveStatusCounts(acuCatalog),
	})
}

func GetACUSelectionCorridor(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	inputTokens, _ := strconv.Atoi(c.DefaultQuery("input_tokens", "100000"))
	expectedOutputTokens, _ := strconv.Atoi(c.DefaultQuery("output_tokens", "4000"))
	protocol := c.DefaultQuery("protocol", "responses")
	if protocol != "responses" && protocol != "messages" && protocol != "chat_completions" && protocol != "gemini" {
		c.JSON(400, gin.H{"success": false, "message": "invalid protocol"})
		return
	}
	policy, err := service.ResolveACUEffectiveRoutingPolicy(nil)
	if err != nil {
		c.JSON(400, gin.H{"success": false, "message": err.Error()})
		return
	}
	result, err := service.GetACUSelectionCorridor(c.Request.Context(), inputTokens, expectedOutputTokens, &policy, protocol)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if err := service.PublicACUPricingCorridor(result); err != nil {
		common.ApiError(c, err)
		return
	}
	c.JSON(200, gin.H{"success": true, "data": result})
}

func GetACUTokenSelectionCorridor(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	inputTokens, _ := strconv.Atoi(c.DefaultQuery("input_tokens", "100000"))
	expectedOutputTokens, _ := strconv.Atoi(c.DefaultQuery("output_tokens", "4000"))
	protocol := c.DefaultQuery("protocol", "responses")
	if protocol != "responses" && protocol != "messages" && protocol != "chat_completions" && protocol != "gemini" {
		c.JSON(400, gin.H{"success": false, "message": "invalid protocol"})
		return
	}
	tokenID, err := strconv.Atoi(c.Param("tokenId"))
	if err != nil {
		c.JSON(400, gin.H{"success": false, "message": "invalid token id"})
		return
	}
	token, err := model.GetTokenByIds(tokenID, c.GetInt("id"))
	if err != nil || token == nil {
		c.JSON(404, gin.H{"success": false, "message": "token not found"})
		return
	}
	if token.Status != common.TokenStatusEnabled {
		c.JSON(400, gin.H{"success": false, "message": "token is not enabled"})
		return
	}
	policy, err := service.ResolveACUEffectiveRoutingPolicy(token)
	if err != nil {
		c.JSON(400, gin.H{"success": false, "message": err.Error()})
		return
	}
	result, err := service.GetACUSelectionCorridor(c.Request.Context(), inputTokens, expectedOutputTokens, &policy, protocol)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if err := service.PublicACUPricingCorridor(result); err != nil {
		common.ApiError(c, err)
		return
	}
	c.JSON(200, gin.H{"success": true, "data": result, "token_id": token.Id, "routing_preference": policy.RoutingPreference})
}

func ResetModelRatio(c *gin.Context) {
	defaultStr := ratio_setting.DefaultModelRatio2JSONString()
	err := model.UpdateOption("ModelRatio", defaultStr)
	if err != nil {
		c.JSON(200, gin.H{
			"success": false,
			"message": err.Error(),
		})
		return
	}
	err = ratio_setting.UpdateModelRatioByJSONString(defaultStr)
	if err != nil {
		c.JSON(200, gin.H{
			"success": false,
			"message": err.Error(),
		})
		return
	}
	c.JSON(200, gin.H{
		"success": true,
		"message": "重置模型倍率成功",
	})
}
