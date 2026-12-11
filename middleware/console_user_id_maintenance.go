package middleware

import (
	"net/http"
	"strings"

	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
)

func ConsoleIDMaintenance() gin.HandlerFunc {
	return func(ctx *gin.Context) {
		path, method := ctx.Request.URL.Path, ctx.Request.Method
		write := method == http.MethodPost && (path == "/api/user/id-migration" || path == "/internal/acu/usage/finalize" ||
			path == "/internal/acu/advisor-events" ||
			path == "/api/user/auth/refresh" || path == "/api/user/login" || path == "/api/user/login/2fa")
		userRead := method == http.MethodGet && (path == "/api/user/" || path == "/api/user/self" || path == "/api/user/search" || path == "/api/user/groups")
		if write || userRead {
			finish, ok := model.BeginConsoleIDMaintenanceWork()
			if !ok {
				ctx.AbortWithStatusJSON(http.StatusServiceUnavailable, gin.H{"success": false, "code": "console_id_admission_unavailable"})
				return
			}
			defer finish()
			ctx.Next()
			return
		}
		if method == http.MethodGet && (strings.HasPrefix(path, "/static/") || path == "/users" || path == "/sign-in" || path == "/favicon.ico" ||
			path == "/api/status") {
			ctx.Next()
			return
		}
		ctx.AbortWithStatusJSON(http.StatusServiceUnavailable, gin.H{"success": false, "code": "console_id_maintenance"})
	}
}
