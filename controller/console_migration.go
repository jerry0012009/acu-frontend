package controller

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
)

type consoleMigrationSelection struct {
	UserIDs []int `json:"user_ids"`
	Start   int64 `json:"start,omitempty"`
	End     int64 `json:"end,omitempty"`
}

func bindConsoleMigration(c *gin.Context, input any) bool {
	c.Header("Cache-Control", "no-store")
	if err := common.DecodeStrictJson(http.MaxBytesReader(c.Writer, c.Request.Body, model.ConsoleMigrationMaxBytes), input); err != nil {
		consoleMigrationResponse(c, nil, model.ErrConsoleMigrationInvalid)
		return false
	}
	return true
}

func consoleMigrationResponse(c *gin.Context, data any, err error) {
	if err == nil {
		c.JSON(http.StatusOK, gin.H{"success": true, "data": data})
		return
	}
	code := "migration_failed"
	switch {
	case errors.Is(err, model.ErrConsoleMigrationInvalid):
		code = "migration_invalid"
	case errors.Is(err, model.ErrConsoleMigrationConflict):
		code = "migration_conflict"
	case errors.Is(err, model.ErrConsoleMigrationUnsupported):
		code = "migration_log_database"
	case errors.Is(err, model.ErrConsoleMigrationExplicitID):
		code = "migration_explicit_id_unsupported"
	}
	c.JSON(http.StatusOK, gin.H{"success": false, "code": code})
}

func ExportConsoleMigrationUsers(c *gin.Context) {
	var input consoleMigrationSelection
	if !bindConsoleMigration(c, &input) {
		return
	}
	result, err := model.ExportConsoleMigrationUsers(c.Request.Context(), input.UserIDs)
	consoleMigrationResponse(c, result, err)
}

func ImportConsoleMigrationUsers(c *gin.Context) {
	var input struct {
		Package model.ConsoleMigrationUsers        `json:"package"`
		Targets []model.ConsoleMigrationUserTarget `json:"targets"`
	}
	if !bindConsoleMigration(c, &input) {
		return
	}
	result, err := model.ImportConsoleMigrationUsers(c.Request.Context(), input.Package, input.Targets)
	consoleMigrationResponse(c, result, err)
}

func ExportConsoleMigrationHistory(c *gin.Context) {
	var input consoleMigrationSelection
	if !bindConsoleMigration(c, &input) {
		return
	}
	result, err := model.ExportConsoleMigrationHistory(c.Request.Context(), input.UserIDs, input.Start, input.End)
	if err != nil {
		consoleMigrationResponse(c, nil, err)
		return
	}
	encoded, err := common.Marshal(result)
	if err == nil && len(encoded) > model.ConsoleMigrationMaxBytes {
		err = model.ErrConsoleMigrationInvalid
	}
	consoleMigrationResponse(c, json.RawMessage(encoded), err)
}

func ImportConsoleMigrationHistory(c *gin.Context) {
	var input model.ConsoleMigrationHistory
	if !bindConsoleMigration(c, &input) {
		return
	}
	count, err := model.ImportConsoleMigrationHistory(c.Request.Context(), input)
	consoleMigrationResponse(c, gin.H{"imported": count}, err)
}
