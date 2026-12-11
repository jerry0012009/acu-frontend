package middleware

import (
	"net/http"
	"strings"
	"sync"

	"github.com/gin-gonic/gin"
)

func ConsoleIDMaintenance() gin.HandlerFunc {
	var write sync.Mutex
	return func(ctx *gin.Context) {
		path, method := ctx.Request.URL.Path, ctx.Request.Method
		if method == http.MethodPost && (path == "/api/user/id-migration" || path == "/internal/acu/usage/finalize" ||
			path == "/internal/acu/advisor-events" ||
			path == "/api/user/auth/refresh" || path == "/api/user/login" || path == "/api/user/login/2fa") {
			write.Lock()
			defer write.Unlock()
			ctx.Next()
			return
		}
		if method == http.MethodGet && (strings.HasPrefix(path, "/static/") || path == "/users" || path == "/sign-in" || path == "/favicon.ico" ||
			path == "/api/status" || path == "/api/user/" || path == "/api/user/self" || path == "/api/user/search" || path == "/api/user/groups") {
			ctx.Next()
			return
		}
		ctx.AbortWithStatusJSON(http.StatusServiceUnavailable, gin.H{"success": false, "code": "console_id_maintenance"})
	}
}
