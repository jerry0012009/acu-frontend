package controller

import (
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

var acuMemAdminUserID = regexp.MustCompile(`^[1-9][0-9]{0,17}$`)
var acuMemAdminEntryID = regexp.MustCompile(`^[0-9]{1,18}$`)
var acuMemAdminOffset = regexp.MustCompile(`^[0-9]{1,6}$`)

func GetACUMemAdminMemory(ctx *gin.Context) {
	operatorID := ctx.GetInt("id")
	if operatorID <= 0 || ctx.GetInt("role") != common.RoleRootUser {
		ctx.AbortWithStatus(http.StatusForbidden)
		return
	}

	userID, username, readerQuery, err := parseACUMemAdminQuery(ctx.Request.URL.RawQuery)
	if err != nil {
		ctx.AbortWithStatus(http.StatusBadRequest)
		return
	}

	account := model.User{}
	lookup := model.DB.WithContext(ctx.Request.Context()).Select("id", "username")
	if userID != 0 {
		lookup = lookup.Where("id = ?", userID)
	} else {
		lookup = lookup.Where("username = ?", username)
	}
	err = lookup.Take(&account).Error
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound), err == nil && username != "" && username != account.Username:
		ctx.AbortWithStatusJSON(http.StatusNotFound, gin.H{
			"success": false,
			"code":    "ACU_MEM_ACCOUNT_NOT_FOUND",
		})
		return
	case err != nil:
		ctx.AbortWithStatus(http.StatusServiceUnavailable)
		return
	}

	memory, status := readACUPreferences(ctx.Request.Context(), account.Id, readerQuery.Encode())
	params := map[string]any{"target_user_id": account.Id}
	auditInfo := map[string]any{
		"method":     ctx.Request.Method,
		"route":      ctx.FullPath(),
		"request_id": ctx.GetString(common.RequestIdKey),
		"status":     status,
	}
	if status == http.StatusOK {
		auditInfo["available"] = memory["available"] == true
	}
	const action = "acu_mem.memory_read"
	if err := model.RecordOperationAuditLog(operatorID, auditContentEN(action, params), ctx.ClientIP(), action, params, auditOperatorInfo(ctx), auditInfo); err != nil {
		ctx.AbortWithStatus(http.StatusServiceUnavailable)
		return
	}
	if status != http.StatusOK {
		ctx.AbortWithStatus(status)
		return
	}
	common.ApiSuccess(ctx, gin.H{
		"user":   gin.H{"id": account.Id, "username": account.Username},
		"memory": memory,
	})
}

func parseACUMemAdminQuery(rawQuery string) (int, string, url.Values, error) {
	invalid := errors.New("invalid ACU memory inspection query")
	if len(rawQuery) > 8192 {
		return 0, "", nil, invalid
	}
	query, err := url.ParseQuery(rawQuery)
	if err != nil || query.Has("user_id") == query.Has("username") {
		return 0, "", nil, invalid
	}
	var userID int
	var username string
	readerQuery := make(url.Values, 4)
	for key, values := range query {
		if len(values) != 1 || !utf8.ValidString(values[0]) || strings.ContainsRune(values[0], 0) {
			return 0, "", nil, invalid
		}
		value := values[0]
		switch key {
		case "user_id":
			if !acuMemAdminUserID.MatchString(value) {
				return 0, "", nil, invalid
			}
			userID, err = strconv.Atoi(value)
			if err != nil {
				return 0, "", nil, invalid
			}
			continue
		case "username":
			if strings.TrimSpace(value) == "" || utf8.RuneCountInString(value) > 20 {
				return 0, "", nil, invalid
			}
			username = value
			continue
		case "project":
			if utf8.RuneCountInString(value) > 512 {
				return 0, "", nil, invalid
			}
		case "q":
			if utf8.RuneCountInString(value) > 120 {
				return 0, "", nil, invalid
			}
		case "kind":
			if value != "semantic" && value != "procedural" && value != "episodic" {
				return 0, "", nil, invalid
			}
		case "offset":
			offset, _ := strconv.Atoi(value)
			if !acuMemAdminOffset.MatchString(value) || offset > 100000 {
				return 0, "", nil, invalid
			}
		case "entry":
			if !acuMemAdminEntryID.MatchString(value) {
				return 0, "", nil, invalid
			}
		default:
			return 0, "", nil, invalid
		}
		readerQuery.Set(key, value)
	}
	return userID, username, readerQuery, nil
}
