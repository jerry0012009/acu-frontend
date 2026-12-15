package service

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

type creativeAssistTransport func(*http.Request) (*http.Response, error)

func (f creativeAssistTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestCreativeAssistReviewBudget(t *testing.T) {
	previousDB, previousRedis, transport := model.DB, common.RedisEnabled, http.DefaultTransport
	common.OptionMapRWMutex.Lock()
	previousOptions := common.OptionMap
	const access = `{"spaces":[{"key":"GYZ","spaceId":"film","memberUserIds":[3],"enabled":true,"tapnowEnabled":true}]}`
	common.OptionMap = map[string]string{acuPrivatePOCAccessOption: access}
	common.OptionMapRWMutex.Unlock()
	t.Cleanup(func() {
		model.DB, common.RedisEnabled, http.DefaultTransport = previousDB, previousRedis, transport
		common.OptionMapRWMutex.Lock()
		common.OptionMap = previousOptions
		common.OptionMapRWMutex.Unlock()
	})
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })
	require.NoError(t, db.AutoMigrate(&model.User{}, &model.Token{}, &model.Option{}))
	require.NoError(t, db.Create(&model.Option{Key: acuPrivatePOCAccessOption, Value: access}).Error)
	for _, id := range []int{3, 4} {
		name := map[int]string{3: "member", 4: "other"}[id]
		require.NoError(t, db.Create(&model.User{Id: id, Username: name, AffCode: name, Quota: 1000, Status: common.UserStatusEnabled}).Error)
		require.NoError(t, db.Create(&model.Token{Id: id, UserId: id, Key: name, Status: common.TokenStatusEnabled, UnlimitedQuota: true, ExpiredTime: -1}).Error)
	}
	model.DB, common.RedisEnabled = db, false
	t.Setenv("ACU_ROUTER_INTERNAL_URL", "http://router.invalid")
	t.Setenv("ACU_ADMIN_TRACE_TOKEN", "fixture")
	const marker = "[ACU TapNow v1]\nreview"
	for _, tc := range []struct {
		name          string
		user          int
		mode, context string
		budget        time.Duration
	}{
		{"verified review", 3, "review", marker, 185 * time.Second},
		{"ordinary review", 4, "review", "", 47 * time.Second},
		{"unmarked member", 3, "review", "", 47 * time.Second},
		{"similar prefix", 3, "review", "[ACU TapNow v1] review", 47 * time.Second},
		{"marked generation", 3, "generate", marker, 47 * time.Second},
		{"forged membership", 4, "review", marker, 0},
		{"parent cancellation", 3, "review", marker, 185 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				forwarded := false
				http.DefaultTransport = creativeAssistTransport(func(req *http.Request) (*http.Response, error) {
					body := `{"film":{"enabled":true,"teamScope":"GYZ","spaceId":"film"}}`
					if req.URL.Path != "/internal/admin/private-acu/film" {
						defer req.Body.Close()
						forwarded = true
						assert.Equal(t, "/internal/admin/private-acu/creative-assist", req.URL.Path)
						deadline, ok := req.Context().Deadline()
						require.True(t, ok)
						assert.Equal(t, tc.budget, time.Until(deadline))
						if tc.name == "parent cancellation" {
							cancel()
							require.ErrorIs(t, req.Context().Err(), context.Canceled)
							return nil, req.Context().Err()
						}
						// A delayed Router reply must survive both the context and HTTP client deadlines.
						if tc.budget == 185*time.Second {
							select {
							case <-time.After(180 * time.Second):
							case <-req.Context().Done():
								return nil, req.Context().Err()
							case <-req.Cancel:
								return nil, context.DeadlineExceeded
							}
						}
						body = `{"status":"no_match","prompt":"original","references":[]}`
					}
					return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
				})
				result, err := AssistCreativeRequest(ctx, tc.user, tc.user, "fixture", CreativeAssistRequest{Prompt: "original", Mode: tc.mode, Context: tc.context})
				assert.Equal(t, tc.budget > 0, forwarded)
				switch tc.name {
				case "forged membership":
					require.Error(t, err)
				case "parent cancellation":
					require.ErrorIs(t, err, context.Canceled)
				default:
					require.NoError(t, err)
					assert.Equal(t, "no_match", result.Status)
					assert.Equal(t, "original", result.Prompt)
				}
			})
		})
	}
}

func TestCreativeAssistValidatesInputBeforeDependencies(t *testing.T) {
	_, err := AssistCreativeRequest(context.Background(), 0, 1, "request", CreativeAssistRequest{Prompt: "draw a car", Mode: "generate"})
	require.Error(t, err)
	_, err = AssistCreativeRequest(context.Background(), 3, 1, "request", CreativeAssistRequest{Prompt: "draw a car", Mode: "unexpected"})
	require.Error(t, err)
}

// Exercise the same internal forwarding contract with the authenticated identity;
// scope computation itself is covered by existing POC membership tests.
func TestCreativeAssistScopesActualUserAndChecksBalance(t *testing.T) {
	previousDB, previousRedis := model.DB, common.RedisEnabled
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.User{}, &model.Token{}))
	model.DB, common.RedisEnabled = db, false
	common.OptionMapRWMutex.Lock()
	previousOptions := common.OptionMap
	if common.OptionMap == nil {
		common.OptionMap = map[string]string{}
	}
	previousAccess := common.OptionMap[acuPrivatePOCAccessOption]
	common.OptionMap[acuPrivatePOCAccessOption] = `{"spaces":[{"key":"GYZ","spaceId":"film","memberUserIds":[3],"enabled":true}]}`
	common.OptionMapRWMutex.Unlock()
	t.Cleanup(func() {
		model.DB, common.RedisEnabled = previousDB, previousRedis
		common.OptionMapRWMutex.Lock()
		common.OptionMap[acuPrivatePOCAccessOption] = previousAccess
		common.OptionMap = previousOptions
		common.OptionMapRWMutex.Unlock()
	})
	require.NoError(t, db.Create(&model.User{Id: 3, Username: "creative-member", AffCode: "creative3", Quota: 1000, Status: 1}).Error)
	require.NoError(t, db.Create(&model.User{Id: 4, Username: "creative-other", AffCode: "creative4", Quota: 1000, Status: 1}).Error)
	require.NoError(t, db.Create(&model.User{Id: 5, Username: "creative-empty", AffCode: "creative5", Quota: 0, Status: 1}).Error)
	for _, token := range []model.Token{{Id: 7, UserId: 3, Key: "creative-a", Status: 1, ExpiredTime: -1}, {Id: 8, UserId: 4, Key: "creative-b", Status: 1, ExpiredTime: -1}} {
		token.UnlimitedQuota = true
		require.NoError(t, db.Create(&token).Error)
	}
	var requests []map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "Bearer internal", r.Header.Get("Authorization"))
		var body map[string]any
		require.NoError(t, common.DecodeJson(r.Body, &body))
		requests = append(requests, body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"disabled","prompt":"original","supplement":"","references":[]}`))
	}))
	defer server.Close()
	t.Setenv("ACU_ROUTER_INTERNAL_URL", server.URL)
	t.Setenv("ACU_ADMIN_TRACE_TOKEN", "internal")
	result, err := AssistCreativeRequest(context.Background(), 3, 7, "request", CreativeAssistRequest{Prompt: "original", Mode: "generate"})
	require.NoError(t, err)
	assert.Equal(t, "disabled", result.Status)
	assert.Equal(t, "original", result.Prompt)
	assert.Equal(t, "3", requests[0]["userId"])
	assert.Equal(t, "7", requests[0]["tokenId"])
	assert.Equal(t, true, requests[0]["filmAllowed"])
	assert.Equal(t, "film", requests[0]["filmSpaceId"])
	_, err = AssistCreativeRequest(context.Background(), 4, 8, "other", CreativeAssistRequest{Prompt: "original", Mode: "review"})
	require.NoError(t, err)
	assert.Equal(t, false, requests[1]["filmAllowed"])
	_, err = AssistCreativeRequest(context.Background(), 5, 9, "empty", CreativeAssistRequest{Prompt: "original", Mode: "generate"})
	require.Error(t, err)
	assert.Len(t, requests, 2)
}
