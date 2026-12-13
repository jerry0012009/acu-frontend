package controller

import (
	"fmt"
	"net/http"
	"strconv"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"
)

func GetACURetailPricing(c *gin.Context) {
	days, err := strconv.Atoi(c.DefaultQuery("days", "30"))
	if err != nil {
		common.ApiError(c, err)
		return
	}
	result, err := service.GetACURetailPricing(c.Request.Context(), days, c.Query("view"))
	if err != nil {
		common.ApiError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": result})
}

func GetACURetailPricingReport(c *gin.Context) {
	result, err := service.GetACURetailPricingReport(c.Request.Context())
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if result == nil {
		result = map[string]interface{}{"profiles": []any{}}
	}
	var channels []model.Channel
	err = model.DB.WithContext(c.Request.Context()).Select("id", "name", "models", "base_url", "priority", "group").
		Where("status = ?", common.ChannelStatusEnabled).Order("priority DESC, id ASC").Find(&channels).Error
	if err != nil {
		common.ApiError(c, err)
		return
	}
	result["mediaCosts"] = reportMediaCosts(channels)
	c.JSON(http.StatusOK, gin.H{"success": true, "data": result})
}

func GetACURetailProbeCost(c *gin.Context) {
	days, err := strconv.Atoi(c.DefaultQuery("days", "7"))
	if err != nil {
		common.ApiError(c, err)
		return
	}
	result, err := service.GetACURetailProbeCost(c.Request.Context(), days, c.Query("model"))
	if err != nil {
		common.ApiError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": result})
}

func GetACURetailMediaEconomics(c *gin.Context) {
	days, err := strconv.Atoi(c.DefaultQuery("days", "30"))
	if err != nil {
		common.ApiError(c, err)
		return
	}
	rows, err := service.GetACURetailMediaCosts(c.Request.Context(), days)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	result := make([]gin.H, 0, len(rows))
	for _, row := range rows {
		var reference, comparableCost decimal.Decimal
		var units float64
		var quota, images int64
		unit := "image"
		if row.Kind == "video" {
			unit, units, quota = "second", row.Seconds, row.SecondQuota
		} else if officialRuntimeMediaReference(row.Model, "million_image_tokens") != nil {
			unit, units, quota = "million_image_tokens", float64(row.OutputTokens)/1e6, row.OutputTokenQuota
		} else {
			units, quota, images = float64(row.PricedImages), row.PricedImageQuota, row.PricedImages
		}
		if tariff := officialRuntimeMediaReference(row.Model, unit); tariff != nil && units > 0 {
			comparableCost = row.ComparableCost(quota, images)
			if comparableCost.IsPositive() {
				reference = decimal.NewFromFloat(tariff.OutputUSD).Mul(decimal.NewFromFloat(tariff.FX)).Mul(decimal.NewFromFloat(units))
			}
		}
		result = append(result, gin.H{"modelId": row.Model, "kind": row.Kind, "calls": row.Calls,
			"revenueCny": row.Revenue, "costCny": row.Cost, "comparableCostCny": comparableCost, "referenceCny": reference})
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": gin.H{"rows": result}})
}

func GetACURetailProfileRanks(c *gin.Context) {
	result, err := service.GetACURetailProfileRanks(c.Request.Context())
	if err != nil {
		common.ApiError(c, err)
		return
	}
	// Keep the wire shape compact even though the ranking service reuses the monitor DTO.
	profiles := make([]gin.H, 0, len(result.Profiles))
	for _, profile := range result.Profiles {
		profiles = append(profiles, gin.H{
			"executionProfileId": profile.ExecutionProfileID, "modelId": profile.CanonicalModel,
			"channel": profile.Channel, "protocols": profile.Protocol, "rank": profile.ProfileRank,
			"costMultiplier": profile.SupplierCostFactor, "state": profile.EffectiveState,
			"eligibility": profile.RoutingEligibility, "cooldownUntil": profile.ActiveCooldownUntil,
			"weight": profile.RoutingWeight,
		})
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": gin.H{"profiles": profiles, "generatedAt": result.GeneratedAt}})
}

func PreviewACURetailPricing(c *gin.Context) {
	var input map[string]interface{}
	if err := c.ShouldBindJSON(&input); err != nil {
		common.ApiError(c, err)
		return
	}
	days, err := strconv.Atoi(c.DefaultQuery("days", "30"))
	if err != nil {
		common.ApiError(c, err)
		return
	}
	result, err := service.PreviewACURetailPricing(c.Request.Context(), input, fmt.Sprintf("console-user:%d", c.GetInt("id")), c.Query("view"), days)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if input["publish"] == true || input["cancelVersion"] != nil {
		model.RecordOperationAuditLog(c.GetInt("id"), "Updated ACU retail price book", c.ClientIP(), "acu_retail.publish", result, auditOperatorInfo(c), nil)
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": result})
}
