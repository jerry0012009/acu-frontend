package controller

import (
	"context"
	"net/http"
	"strconv"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

func ACUSupplierDetails(c *gin.Context) {
	days, since, until, err := supplierPeriod(c, time.Now())
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
		return
	}
	result, err := service.ACUSupplierModelDetails(c.Request.Context(), c.Param("wallet"), days, since, until)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": result})
}

func ACUSupplierCalibrations(c *gin.Context) {
	result, err := service.ACUSupplierCalibrations(c.Request.Context(), c.Param("wallet"), c.Query("before"))
	if err != nil {
		common.ApiError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": result})
}

func ACUSupplierPeriodCosts(c *gin.Context) {
	days, since, until, err := supplierPeriod(c, time.Now())
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
		return
	}
	if !since.IsZero() && !since.Before(until) {
		c.JSON(http.StatusOK, gin.H{"success": true, "data": []any{}})
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 26*time.Second)
	defer cancel()
	rows, err := service.ACUSupplierPeriodCosts(ctx, days, since, until)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": rows})
}

func ACUSupplierEconomics(c *gin.Context) {
	days, err := strconv.Atoi(c.DefaultQuery("days", "7"))
	if err != nil || (days != 7 && days != 30) {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "Range must be 7 or 30 days"})
		return
	}
	result, err := service.ACUSupplierEconomics(c.Request.Context(), days)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": result})
}

func ACUSupplierUserCharges(c *gin.Context) {
	days, since, until, err := supplierPeriod(c, time.Now())
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
		return
	}
	if !since.IsZero() && !since.Before(until) {
		c.JSON(http.StatusOK, gin.H{"success": true, "data": []any{}})
		return
	}
	result, err := service.ACUSupplierUserCharges(c.Request.Context(), days, since, until, c.Query("include_tokens") == "true")
	if err != nil {
		common.ApiError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": result})
}

func ACUSupplierBalances(c *gin.Context) {
	var input map[string]any
	if c.Request.Method == http.MethodPut {
		if err := common.DecodeJson(http.MaxBytesReader(c.Writer, c.Request.Body, 8192), &input); err != nil || input == nil {
			c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "Invalid supplier wallet form"})
			return
		}
	}
	result, err := service.ACUSupplierBalances(c.Request.Context(), c.Request.Method, input)
	if err != nil {
		switch err {
		case service.ErrCalibrationReload:
			common.ApiErrorCode(c, "calibration_reload", err)
		case service.ErrCalibrationNotSaved:
			common.ApiErrorCode(c, "calibration_not_saved", err)
		case service.ErrCalibrationChanged:
			common.ApiErrorCode(c, "calibration_changed", err)
		case service.ErrCalibrationUnknown:
			common.ApiErrorCode(c, "calibration_unknown", err)
		default:
			common.ApiError(c, err)
		}
		return
	}
	if input != nil {
		model.RecordOperationAuditLog(c.GetInt("id"), "Updated ACU supplier wallet", c.ClientIP(), "acu_supplier_wallet.update",
			map[string]interface{}{"action": input["action"], "wallet_id": input["id"], "channel_id": input["channelId"], "bound_wallet_id": input["walletId"], "model": input["model"], "cost_factor": input["factor"], "multiplier": input["multiplier"], "credits_per_cny": input["creditsPerCny"]}, auditOperatorInfo(c), nil)
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": result})
}

func ACUSupplierProfiles(c *gin.Context) {
	var input map[string]any
	if c.Request.Method == http.MethodPut {
		if err := common.DecodeJson(http.MaxBytesReader(c.Writer, c.Request.Body, 8192), &input); err != nil || input == nil {
			c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "Invalid Profile cost settings"})
			return
		}
	}
	channel := c.Query("channel")
	rows, err := service.ACUSupplierProfiles(c.Request.Context(), c.Request.Method, channel, input)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if input != nil {
		model.RecordOperationAuditLog(c.GetInt("id"), "Updated ACU supplier Profile cost", c.ClientIP(), "acu_supplier_profile.update",
			map[string]any{"channel_id": channel, "profile_id": input["id"], "multiplier": input["multiplier"], "credits_per_cny": input["creditsPerCny"]}, auditOperatorInfo(c), nil)
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": rows})
}
