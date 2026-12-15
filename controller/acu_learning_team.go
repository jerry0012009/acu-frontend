package controller

import (
	"net/http"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

func TapNowCapabilities(c *gin.Context) {
	team, err := service.ResolveTapNowTeam(c.Request.Context(), common.GetContextKeyInt(c, constant.ContextKeyUserId), common.GetContextKeyInt(c, constant.ContextKeyTokenId))
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "capabilities unavailable"})
		return
	}
	if team == nil {
		c.JSON(http.StatusOK, gin.H{"version": 1, "team": nil, "canWrite": false})
		return
	}
	c.JSON(http.StatusOK, gin.H{"version": 1, "team": team.Team, "canWrite": team.CanWrite, "model": service.TapNowModel, "effort": "high"})
}

func ResolveACULearningTeam(c *gin.Context) {
	var input struct {
		UserID  int    `json:"userId"`
		TokenID int    `json:"tokenId"`
		Purpose string `json:"purpose"`
	}
	if common.DecodeJson(c.Request.Body, &input) != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid team context"})
		return
	}
	var team *service.ACULearningTeamContext
	var err error
	switch input.Purpose {
	case "":
		team, err = service.ResolveACULearningTeam(input.UserID, input.TokenID)
	case service.TapNowPurpose:
		team, err = service.ResolveTapNowTeam(c.Request.Context(), input.UserID, input.TokenID)
	default:
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid team purpose"})
		return
	}
	if err != nil {
		c.JSON(http.StatusForbidden, gin.H{"error": "team unavailable"})
		return
	}
	result := gin.H{"team": team}
	if input.Purpose != "" {
		result["purpose"] = input.Purpose
	}
	c.JSON(http.StatusOK, result)
}
