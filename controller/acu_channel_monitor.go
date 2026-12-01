package controller

import (
	"fmt"
	"net/http"
	"strconv"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

func GetACUChannelMonitor(c *gin.Context) {
	result, err := service.GetACUChannelMonitorView(
		c.Request.Context(),
		c.DefaultQuery("range", "24h"),
		c.DefaultQuery("supplyStrategy", "balanced"),
		c.DefaultQuery("scenario", "standard"),
		c.DefaultQuery("probeRange", "48h"),
		c.DefaultQuery("protocol", "responses"),
		c.Query("view"), c.Query("profile"), c.Query("cursor"),
	)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if c.Query("view") == "probe-summary" {
		c.JSON(http.StatusOK, gin.H{"success": true, "data": gin.H{"probeSummary": result.ProbeSummary}})
		return
	}
	if result.View == "overview" {
		c.JSON(http.StatusOK, gin.H{"success": true, "data": dto.ACUCompactOverview(result)})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "message": "", "data": result})
}

func TriggerACUFullPoolProbe(c *gin.Context) {
	if err := service.TriggerACUFullPoolProbe(c.Request.Context()); err != nil {
		common.ApiError(c, err)
		return
	}
	c.JSON(http.StatusAccepted, gin.H{
		"success": true,
		"message": "Full pool probe triggered",
	})
}

func RunACUProfileVeridrop(c *gin.Context) {
	var input map[string]interface{}
	if err := c.ShouldBindJSON(&input); err != nil {
		common.ApiError(c, err)
		return
	}
	result, err := service.RunACUProfileVeridrop(c.Request.Context(), c.GetInt("id"), input)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "message": "", "data": result})
}

func RunACUProfileGpttesticu(c *gin.Context) {
	var input map[string]interface{}
	if err := c.ShouldBindJSON(&input); err != nil {
		common.ApiError(c, err)
		return
	}
	if c.GetInt("role") < common.RoleAdminUser {
		if _, ok := input["tokenId"]; !ok {
			common.ApiError(c, fmt.Errorf("tokenId is required for user-paid SVG checks"))
			return
		}
	}
	result, err := service.StartACUProfileGpttesticu(c.Request.Context(), c.GetInt("id"), input)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	c.JSON(http.StatusAccepted, gin.H{"success": true, "message": "", "data": result})
}

func GetACUProfileGpttesticu(c *gin.Context) {
	result, err := service.GetACUProfileGpttesticu(
		c.GetInt("id"),
		c.Param("jobId"),
	)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "message": "", "data": result})
}

func GetACUProfileGpttesticuHistory(c *gin.Context) {
	result, err := service.GetACUProfileGpttesticuHistory(
		c.Param("executionProfileId"),
		c.GetInt("id"),
	)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "message": "", "data": result})
}

func GetACURoutingCatalog(c *gin.Context) {
	result, err := service.GetACURoutingCatalog(c.Request.Context())
	if err != nil {
		common.ApiError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "message": "", "data": result})
}

func GetACUTokenProfileRouting(c *gin.Context) {
	tokenID, err := strconv.Atoi(c.Param("id"))
	if err != nil || tokenID <= 0 {
		common.ApiError(c, fmt.Errorf("invalid API key ID"))
		return
	}
	result, err := service.GetACUTokenProfileRoutingScope(
		c.Request.Context(),
		c.GetInt("id"),
		tokenID,
	)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "message": "", "data": result})
}

func UpdateACUTokenProfileRouting(c *gin.Context) {
	tokenID, err := strconv.Atoi(c.Param("id"))
	if err != nil || tokenID <= 0 {
		common.ApiError(c, fmt.Errorf("invalid API key ID"))
		return
	}
	var input dto.ACUTokenProfileRoutingUpdate
	if err := c.ShouldBindJSON(&input); err != nil {
		common.ApiError(c, err)
		return
	}
	result, err := service.UpdateACUTokenProfileRouting(
		c.Request.Context(),
		c.GetInt("id"),
		tokenID,
		input,
	)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	model.RecordOperationAuditLog(
		c.GetInt("id"),
		"Updated API key ACU Profile settings",
		c.ClientIP(),
		"acu_token_profile.update",
		map[string]interface{}{
			"token_id":             tokenID,
			"execution_profile_id": input.ExecutionProfileID,
			"enabled":              input.Enabled,
			"weight":               input.Weight,
			"inherit_weight":       input.InheritWeight,
			"model_id":             input.ModelID,
			"profile_states":       input.ProfileStates,
		},
		auditOperatorInfo(c),
		nil,
	)
	c.JSON(http.StatusOK, gin.H{"success": true, "message": "", "data": result})
}

func UpdateACUProfilePublicNote(c *gin.Context) {
	var input dto.ACUProfilePublicNoteUpdate
	if err := c.ShouldBindJSON(&input); err != nil {
		common.ApiError(c, err)
		return
	}
	result, err := service.UpdateACUProfilePublicNote(c.Request.Context(), input)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	model.RecordOperationAuditLog(
		c.GetInt("id"),
		"Updated ACU Profile public note",
		c.ClientIP(),
		"acu_profile_public_note.update",
		map[string]interface{}{
			"execution_profile_id": input.ExecutionProfileID,
			"note_length":          len(result.Note),
		},
		auditOperatorInfo(c),
		nil,
	)
	c.JSON(http.StatusOK, gin.H{"success": true, "message": "", "data": result})
}

func PauseACUChannel(c *gin.Context) {
	var input dto.ACUChannelPauseRequest
	if err := c.ShouldBindJSON(&input); err != nil {
		common.ApiError(c, err)
		return
	}
	result, err := service.PauseACUChannel(c.Request.Context(), input, fmt.Sprintf("new-api-user:%d", c.GetInt("id")))
	if err != nil {
		common.ApiError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "message": "", "data": result})
}

func GetACUExecutionProfiles(c *gin.Context) {
	result, err := service.GetACUExecutionProfiles(c.Request.Context())
	if err != nil {
		common.ApiError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "message": "", "data": result})
}

func CreateACUExecutionProfile(c *gin.Context) {
	var input map[string]interface{}
	if err := c.ShouldBindJSON(&input); err != nil {
		common.ApiError(c, err)
		return
	}
	result, err := service.CreateACUExecutionProfile(c.Request.Context(), input)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "message": "", "data": result})
}

func UpdateACUExecutionProfile(c *gin.Context) {
	var input map[string]interface{}
	if err := c.ShouldBindJSON(&input); err != nil {
		common.ApiError(c, err)
		return
	}
	result, err := service.UpdateACUExecutionProfile(c.Request.Context(), c.Param("id"), input)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "message": "", "data": result})
}

func UpdateACUChannelConnection(c *gin.Context) {
	var input map[string]interface{}
	if err := c.ShouldBindJSON(&input); err != nil {
		common.ApiError(c, err)
		return
	}
	result, err := service.UpdateACUChannelConnection(c.Request.Context(), c.Param("id"), input)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "message": "", "data": result})
}

func ProbeACUExecutionProfile(c *gin.Context) {
	var input map[string]interface{}
	if err := c.ShouldBindJSON(&input); err != nil {
		common.ApiError(c, err)
		return
	}
	result, err := service.ProbeACUExecutionProfile(c.Request.Context(), input)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "message": "", "data": result})
}

func ReconcileACUExecutionProfileCalibration(c *gin.Context) {
	var input map[string]interface{}
	if err := c.ShouldBindJSON(&input); err != nil {
		common.ApiError(c, err)
		return
	}
	result, err := service.ReconcileACUExecutionProfileCalibration(
		c.Request.Context(),
		c.Param("id"),
		input,
	)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	model.RecordOperationAuditLog(
		c.GetInt("id"),
		"Updated ACU Profile calibration",
		c.ClientIP(),
		"acu_profile_calibration.update",
		map[string]interface{}{
			"execution_profile_id": c.Param("id"),
			"routing_weight":       input["routingWeight"],
			"cost_multiplier":      input["observedBillingMultiplier"],
			"credits_per_cny":      input["creditsPerCny"],
			"previous_profile":     result["previousProfile"],
			"current_profile":      result["profile"],
		},
		auditOperatorInfo(c),
		nil,
	)
	c.JSON(http.StatusOK, gin.H{"success": true, "message": "", "data": result})
}

func QuickAddACUProviderDiscover(c *gin.Context) {
	var input map[string]interface{}
	if err := c.ShouldBindJSON(&input); err != nil {
		common.ApiError(c, err)
		return
	}
	result, err := service.QuickAddACUProviderDiscover(c.Request.Context(), input)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "message": "", "data": result})
}

func QuickAddACUProviderProbe(c *gin.Context) {
	var input map[string]interface{}
	if err := c.ShouldBindJSON(&input); err != nil {
		common.ApiError(c, err)
		return
	}
	result, err := service.QuickAddACUProviderProbe(c.Request.Context(), input)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "message": "", "data": result})
}

func QuickAddACUProviderSave(c *gin.Context) {
	var input map[string]interface{}
	if err := c.ShouldBindJSON(&input); err != nil {
		common.ApiError(c, err)
		return
	}
	result, err := service.QuickAddACUProviderSave(c.Request.Context(), input)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "message": "", "data": result})
}
