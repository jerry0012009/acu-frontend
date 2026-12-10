package controller

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

type preferenceWikiTransport func(*http.Request) (*http.Response, error)

func (transport preferenceWikiTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	return transport(request)
}

func TestPreferenceWikiReadsOnlyForAuthenticatedAccount(t *testing.T) {
	original := acuPreferencesReader
	t.Cleanup(func() { acuPreferencesReader = original })
	calls := 0
	acuPreferencesReader = &http.Client{Transport: preferenceWikiTransport(func(req *http.Request) (*http.Response, error) {
		calls++
		if req.Method != http.MethodGet || req.Header.Get("X-ACU-User-ID") != "3" || req.URL.Query().Get("kind") != "procedural" {
			t.Fatalf("unexpected request to preference reader")
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"version":1,"available":false}`))}, nil
	})}
	for _, tc := range []struct{ id, status, calls int }{{0, http.StatusUnauthorized, 0}, {3, http.StatusOK, 1}} {
		result := httptest.NewRecorder()
		ctx, _ := gin.CreateTestContext(result)
		ctx.Request = httptest.NewRequest(http.MethodGet, "/?kind=procedural", nil)
		ctx.Request.Header.Set("X-ACU-User-ID", "42")
		ctx.Set("id", tc.id)
		GetACUPreferenceWiki(ctx)
		if result.Code != tc.status || calls != tc.calls {
			t.Fatalf("status=%d calls=%d", result.Code, calls)
		}
	}
}
