package controller

import (
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestACUSupplierPeriodUTC(t *testing.T) {
	now := time.Date(2026, 12, 1, 1, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		query        string
		days         int
		start, until string
	}{
		{"days=7", 7, "", ""},
		{"days=30", 30, "", ""},
		{"start=2026-11-30&end=2026-11-30", 7, "2026-11-30", "2026-12-01"},
		{"start=2026-10-31&end=2026-11-02", 7, "2026-10-31", "2026-11-03"},
		{"start=2026-11-30&end=2026-12-01", 7, "2026-11-30", "2026-12-01"},
		{"start=2026-11-30&end=2026-12-05", 7, "2026-11-30", "2026-12-01"},
		{"start=2026-12-01&end=2026-12-01", 7, "2026-12-01", "2026-12-01"},
		{"start=2026-12-02&end=2026-12-05", 7, "2026-12-02", "2026-12-01"},
		{"start=2026-11-30", 0, "", ""},
		{"start=2026-01-01&end=2026-11-30", 0, "", ""},
	} {
		t.Run(tc.query, func(t *testing.T) {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest("GET", "/?"+tc.query, nil)
			days, since, until, err := supplierPeriod(c, now)
			if tc.days == 0 {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.days, days)
			if tc.start == "" {
				require.True(t, since.IsZero() && until.IsZero())
				return
			}
			require.Equal(t, tc.start+"T00:00:00Z", since.Format(time.RFC3339))
			require.Equal(t, tc.until+"T00:00:00Z", until.Format(time.RFC3339))
		})
	}
}
