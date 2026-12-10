package controller

import (
	"context"
	"io"
	"net"
	"net/http"
	"strconv"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/gin-gonic/gin"
)

const acuPreferencesSocket = "/app/acu-catalog/.acu-preferences/wiki.sock"

var acuPreferencesReader = &http.Client{
	Timeout: 5 * time.Second,
	Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", acuPreferencesSocket)
		},
		DisableKeepAlives: true,
	},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func GetACUPreferenceWiki(c *gin.Context) {
	userID := c.GetInt("id")
	if userID <= 0 {
		c.AbortWithStatus(http.StatusUnauthorized)
		return
	}
	if len(c.Request.URL.RawQuery) > 4000 {
		c.AbortWithStatus(http.StatusBadRequest)
		return
	}
	data, status := readACUPreferences(c.Request.Context(), userID, c.Request.URL.RawQuery)
	if status != http.StatusOK {
		c.AbortWithStatus(status)
		return
	}
	common.ApiSuccess(c, data)
}

func readACUPreferences(ctx context.Context, userID int, rawQuery string) (map[string]any, int) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://acu-preferences/preferences", nil)
	if err != nil {
		return nil, http.StatusServiceUnavailable
	}
	req.URL.RawQuery = rawQuery
	req.Header.Set("X-ACU-User-ID", strconv.Itoa(userID))
	response, err := acuPreferencesReader.Do(req)
	if err != nil {
		return nil, http.StatusServiceUnavailable
	}
	defer response.Body.Close()
	switch response.StatusCode {
	case http.StatusOK:
	case http.StatusBadRequest, http.StatusNotFound:
		return nil, response.StatusCode
	default:
		return nil, http.StatusServiceUnavailable
	}
	const maxBytes = 2 << 20
	body, err := io.ReadAll(io.LimitReader(response.Body, maxBytes+1))
	var data map[string]any
	if err != nil || len(body) > maxBytes || common.Unmarshal(body, &data) != nil || data["version"] != float64(1) {
		return nil, http.StatusServiceUnavailable
	}
	return data, http.StatusOK
}
