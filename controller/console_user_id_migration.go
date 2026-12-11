package controller

import (
	"math"

	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

func ConsoleUserIDMigration(c *gin.Context) {
	var input struct {
		OldUserID        int    `json:"old_user_id"`
		NewUserID        int    `json:"new_user_id"`
		Execute          bool   `json:"execute"`
		OperationID      string `json:"operation_id"`
		AbortOperationID string `json:"abort_operation_id"`
		FindActive       bool   `json:"find_active"`
	}
	if !bindConsoleMigration(c, &input) {
		return
	}
	if input.FindActive {
		if input.OldUserID != 0 || input.NewUserID != 0 || input.Execute || input.OperationID != "" || input.AbortOperationID != "" {
			consoleMigrationResponse(c, nil, model.ErrConsoleMigrationInvalid)
			return
		}
		result, err := service.FindConsoleUserIDMigration(c.Request.Context())
		consoleMigrationResponse(c, result, err)
		return
	}
	if input.OldUserID <= 1 || input.OldUserID > math.MaxInt32 || input.NewUserID <= 1 || input.NewUserID >= math.MaxInt32 || input.OldUserID == input.NewUserID {
		consoleMigrationResponse(c, nil, model.ErrConsoleMigrationInvalid)
		return
	}
	if input.AbortOperationID != "" {
		id, err := uuid.Parse(input.AbortOperationID)
		if err != nil || id == uuid.Nil || id.String() != input.AbortOperationID || input.Execute {
			consoleMigrationResponse(c, nil, model.ErrConsoleMigrationInvalid)
			return
		}
	}
	if input.Execute {
		id, err := uuid.Parse(input.OperationID)
		if err != nil || id == uuid.Nil || id.String() != input.OperationID {
			consoleMigrationResponse(c, nil, model.ErrConsoleMigrationInvalid)
			return
		}
	} else if input.OperationID != "" {
		consoleMigrationResponse(c, nil, model.ErrConsoleMigrationInvalid)
		return
	}
	result, err := service.RunConsoleUserIDMigration(c.Request.Context(), input.OldUserID, input.NewUserID, c.GetInt("id"), input.Execute, input.OperationID, input.AbortOperationID)
	consoleMigrationResponse(c, result, err)
}
