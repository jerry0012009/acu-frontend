package controller

import (
	"math"

	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

func ConsoleUserIDMigration(c *gin.Context) {
	var input struct {
		OldUserID int  `json:"old_user_id"`
		NewUserID int  `json:"new_user_id"`
		Execute   bool `json:"execute"`
	}
	if !bindConsoleMigration(c, &input) {
		return
	}
	if input.OldUserID <= 1 || input.OldUserID > math.MaxInt32 || input.NewUserID <= 1 || input.NewUserID >= math.MaxInt32 || input.OldUserID == input.NewUserID {
		consoleMigrationResponse(c, nil, model.ErrConsoleMigrationInvalid)
		return
	}
	result, err := service.RunConsoleUserIDMigration(c.Request.Context(), input.OldUserID, input.NewUserID, c.GetInt("id"), input.Execute)
	consoleMigrationResponse(c, result, err)
}
