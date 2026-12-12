package controller

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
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
	if c.Request.URL.Query().Has("target_user_id") || c.Request.URL.Query().Has("confirmation") {
		c.Header("Cache-Control", "no-store")
		id, err := strconv.Atoi(c.Query("target_user_id"))
		if err != nil {
			consoleMigrationResponse(c, nil, model.ErrConsoleMigrationInvalid)
			return
		}
		digest := sha256.New()
		body := http.MaxBytesReader(c.Writer, c.Request.Body, model.ConsoleMigrationMaxBytes)
		if err := common.DecodeStrictJson(io.TeeReader(body, digest), &input); err != nil {
			consoleMigrationResponse(c, nil, model.ErrConsoleMigrationInvalid)
			return
		}
		count, err := model.ImportConsoleMigrationHistoryToTarget(c.Request.Context(), input,
			model.ConsoleMigrationHistoryTarget{ID: id, Confirmation: c.Query("confirmation")})
		if err != nil {
			consoleMigrationResponse(c, nil, err)
			return
		}
		logger.LogInfo(c, fmt.Sprintf("console call history import operator=%d target=%d attachment_sha256=%x imported=%d skipped=%d",
			c.GetInt("id"), id, digest.Sum(nil), count, len(input.Events)-count))
		consoleMigrationResponse(c, gin.H{"imported": count, "skipped": len(input.Events) - count}, nil)
		return
	}
	if !bindConsoleMigration(c, &input) {
		return
	}
	count, err := model.ImportConsoleMigrationHistory(c.Request.Context(), input)
	consoleMigrationResponse(c, gin.H{"imported": count, "skipped": len(input.Events) - count}, err)
}

func GetConsoleMigrationHistoryTarget(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	id, err := strconv.Atoi(c.Query("target_user_id"))
	if err != nil {
		consoleMigrationResponse(c, nil, model.ErrConsoleMigrationInvalid)
		return
	}
	target, err := model.GetConsoleMigrationHistoryTarget(c.Request.Context(), id)
	consoleMigrationResponse(c, target, err)
}
