package controller

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/middleware"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFinanceReportDateScope(t *testing.T) {
	filter, err := financeReportFilter("", "", "")
	require.NoError(t, err)
	assert.Equal(t, "all", filter.Scope)
	assert.Zero(t, filter.Start)
	assert.Zero(t, filter.End)
	filter, err = financeReportFilter("enabled", "2026-12-03", "2026-12-03")
	require.NoError(t, err)
	assert.Equal(t, "enabled", filter.Scope)
	assert.Equal(t, time.Date(2026, 12, 2, 16, 0, 0, 0, time.UTC).Unix(), filter.Start)
	assert.EqualValues(t, 86400, filter.End-filter.Start)
	_, err = financeReportFilter("all", "2026-12-04", "2026-12-03")
	assert.Error(t, err)
}

func TestFinancePDFRequiresRootAndJobOwner(t *testing.T) {
	engine := gin.New()
	engine.GET("/auth/:id", middleware.RootAuth(), GetACUFinanceReport)
	engine.GET("/owner/:id", func(c *gin.Context) { c.Set("id", 2) }, GetACUFinanceReport)
	engine.GET("/different-root/:id", func(c *gin.Context) { c.Set("id", 3) }, GetACUFinanceReport)
	financeJobs.Lock()
	financeJobs.jobs["example"] = &financeJob{
		id: "example", status: "ready", owner: 2, filename: "report.pdf",
		expires: time.Now().Add(time.Minute), pdf: []byte("%PDF-fixture"),
	}
	financeJobs.Unlock()
	t.Cleanup(func() {
		financeJobs.Lock()
		delete(financeJobs.jobs, "example")
		financeJobs.Unlock()
	})
	for _, tc := range []struct {
		path string
		code int
	}{
		{"/auth/example", http.StatusUnauthorized},
		{"/different-root/example", http.StatusNotFound},
		{"/owner/example", http.StatusOK},
	} {
		recorder := httptest.NewRecorder()
		engine.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, tc.path+"?download=1", nil))
		assert.Equal(t, tc.code, recorder.Code)
		if tc.code == http.StatusOK {
			assert.Equal(t, "application/pdf", recorder.Header().Get("Content-Type"))
			assert.Equal(t, "%PDF-fixture", recorder.Body.String())
		} else {
			assert.NotContains(t, recorder.Body.String(), "%PDF")
		}
	}
}
