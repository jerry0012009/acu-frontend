package controller

import (
	"errors"
	"net/http"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

func FinalizeACUUsage(c *gin.Context) {
	var request dto.ACUUsageFinalizeRequest
	if err := common.DecodeJson(c.Request.Body, &request); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid ACU usage report"})
		return
	}
	if allowed, err := model.ConsoleIDMigrationAllowsCallback(c.Request.Context(), request.NewAPIUserID); err != nil || !allowed {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "Console user ID change in progress"})
		return
	}
	response, err := service.FinalizeACUUsage(request, c.GetString(middleware.ACUFinalizePayloadHashKey))
	if errors.Is(err, service.ErrACUFinalizeRetry) {
		c.Header("Retry-After", "1")
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": service.ErrACUFinalizeRetry.Error()})
		return
	}
	if err != nil {
		c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, response)
}
