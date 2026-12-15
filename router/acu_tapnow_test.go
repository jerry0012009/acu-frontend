package router

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupTapNowRelay(t *testing.T, baseURL, space string) (*gin.Engine, *gorm.DB) {
	t.Helper()
	t.Setenv("ACU_MEM_CONSOLE_TEST_DATABASE_URL", "")
	t.Setenv("ACU_MEM_ROUTER_HANDOFF_KEY", "")
	t.Setenv("ACU_ROUTER_INTERNAL_URL", baseURL)
	t.Setenv("ACU_ADMIN_TRACE_TOKEN", "fixture")
	engine, db := setupACUMemRelay(t, baseURL)
	require.NoError(t, db.AutoMigrate(&model.Option{}))
	common.OptionMapRWMutex.Lock()
	old := common.OptionMap
	common.OptionMap = map[string]string{}
	common.OptionMapRWMutex.Unlock()
	t.Cleanup(func() {
		common.OptionMapRWMutex.Lock()
		common.OptionMap = old
		common.OptionMapRWMutex.Unlock()
	})
	var channel model.Channel
	require.NoError(t, db.First(&channel, 302).Error)
	channel.Models = "gpt-6.3-astra,gpt-6.1-sol"
	require.NoError(t, db.Save(&channel).Error)
	require.NoError(t, channel.UpdateAbilities(nil))
	enabled := true
	require.NoError(t, service.SavePrivateACUPOCAccess(dto.ACUPrivatePOCAccess{Spaces: []dto.ACUPrivatePOCSpaceAccess{{
		Key: "GYZ", SpaceID: space, MemberUserIDs: []int{101, 103}, WriterUserIDs: []int{103}, Enabled: true,
		TapNowEnabled: &enabled, TapNowWriterUserIDs: []int{101},
	}}}))
	return engine, db
}

func tapNowCapabilities(t *testing.T, engine *gin.Engine, key string, code int) string {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/v1/private-acu/tapnow-capabilities?userId=101&canWrite=true", nil)
	if key != "" {
		req.Header.Set("Authorization", "Bearer sk-"+key)
	}
	response := memServe(engine, req)
	require.Equal(t, code, response.Code, response.Body.String())
	assert.Contains(t, response.Header().Get("Cache-Control"), "no-store")
	return response.Body.String()
}

func signedTeamRequest(body string) *http.Request {
	req := httptest.NewRequest(http.MethodPost, "/internal/acu/learning-team", strings.NewReader(body))
	req.RemoteAddr = "127.0.0.1:12345"
	digest := sha256.Sum256([]byte(body))
	hash := hex.EncodeToString(digest[:])
	stamp := time.Now().UTC().Format(time.RFC3339)
	mac := hmac.New(sha256.New, []byte("synthetic-router-fixture-secret"))
	_, _ = io.WriteString(mac, stamp+"\n"+hash)
	req.Header.Set("X-ACU-Timestamp", stamp)
	req.Header.Set("X-ACU-Body-SHA256", hash)
	req.Header.Set("X-ACU-Signature", hex.EncodeToString(mac.Sum(nil)))
	return req
}

const (
	tapNowNone   = `{"version":1,"team":null,"canWrite":false}`
	tapNowWriter = `{"version":1,"team":"GYZ","canWrite":true,"model":"gpt-6.3-astra","effort":"high"}`
	tapNowReader = `{"version":1,"team":"GYZ","canWrite":false,"model":"gpt-6.3-astra","effort":"high"}`
	tapNowLookup = `{"userId":101,"tokenId":201,"purpose":"tapnow_v1"}`
)

func TestTapNowCapabilities(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodGet, r.Method)
		assert.Equal(t, "/internal/admin/private-acu/film?scope=identity", r.URL.RequestURI())
		assert.Equal(t, "Bearer fixture", r.Header.Get("Authorization"))
		_, _ = w.Write([]byte(`{"film":{"enabled":true,"teamScope":"GYZ","spaceId":"film"}}`))
	}))
	defer up.Close()
	engine, db := setupTapNowRelay(t, up.URL, "film")
	tapNowCapabilities(t, engine, "", 401)
	tapNowCapabilities(t, engine, memCallerIPRestricted, 403)
	assert.JSONEq(t, tapNowWriter, tapNowCapabilities(t, engine, memCallerA, 200))
	assert.JSONEq(t, tapNowNone, tapNowCapabilities(t, engine, memCallerB, 200))
	assert.JSONEq(t, tapNowNone, tapNowCapabilities(t, engine, memCallerLimited, 200))
	assert.JSONEq(t, `{"purpose":"tapnow_v1","team":null}`, memServe(engine, signedTeamRequest(`{"userId":101,"tokenId":204,"purpose":"tapnow_v1"}`)).Body.String())
	require.NoError(t, db.Model(&model.Token{}).Where("id = ?", 204).Update("model_limits", "acu-auto,gpt-6.3-astra").Error)
	assert.JSONEq(t, tapNowWriter, tapNowCapabilities(t, engine, memCallerLimited, 200))
	assert.JSONEq(t, `{"purpose":"tapnow_v1","team":{"team":"GYZ","spaceId":"film","canWrite":true}}`, memServe(engine, signedTeamRequest(tapNowLookup)).Body.String())
	const generic = `{"userId":101,"tokenId":201}`
	ordinary := signedTeamRequest(generic)
	ordinary.Header.Set("X-ACU-Purpose", "tapnow_v1")
	assert.JSONEq(t, `{"team":{"team":"GYZ","spaceId":"film","canWrite":false}}`, memServe(engine, ordinary).Body.String())
	forged := signedTeamRequest(generic)
	forged.Body = io.NopCloser(strings.NewReader(tapNowLookup))
	assert.Equal(t, 401, memServe(engine, forged).Code)
	assert.Equal(t, 400, memServe(engine, signedTeamRequest(`{"userId":101,"tokenId":201,"purpose":"unknown"}`)).Code)
	assert.Equal(t, 403, memServe(engine, signedTeamRequest(`{"userId":102,"tokenId":201,"purpose":"tapnow_v1"}`)).Code)
	common.OptionMapRWMutex.Lock()
	common.OptionMap["ACUGlobalRoutingPolicy"] = `{"modelAccess":{"gpt-6.3-astra":"disabled"}}`
	common.OptionMapRWMutex.Unlock()
	assert.JSONEq(t, tapNowNone, tapNowCapabilities(t, engine, memCallerA, 200))
	common.OptionMapRWMutex.Lock()
	delete(common.OptionMap, "ACUGlobalRoutingPolicy")
	common.OptionMapRWMutex.Unlock()
	// Simulate a revocation on a second instance without updating this process's option map.
	require.NoError(t, db.Model(&model.Option{}).Where(&model.Option{Key: "ACUPrivatePOCAccess"}).Update("value", `{"spaces":[]}`).Error)
	assert.JSONEq(t, tapNowNone, tapNowCapabilities(t, engine, memCallerA, 200))
	assert.JSONEq(t, `{"purpose":"tapnow_v1","team":null}`, memServe(engine, signedTeamRequest(tapNowLookup)).Body.String())
	var logs int64
	require.NoError(t, db.Model(&model.Log{}).Where("type = ?", model.LogTypeConsume).Count(&logs).Error)
	assert.Zero(t, logs)
	var token model.Token
	require.NoError(t, db.First(&token, 201).Error)
	assert.Equal(t, memBank, token.RemainQuota)
}

func TestTapNowFilmIdentityCompatibility(t *testing.T) {
	responses := make(chan string, 5)
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/internal/admin/private-acu/film?scope=identity", r.URL.RequestURI())
		assert.Equal(t, "Bearer fixture", r.Header.Get("Authorization"))
		select {
		case body := <-responses:
			_, _ = io.WriteString(w, body)
		default:
			t.Error("unexpected Film lookup")
			w.WriteHeader(http.StatusBadGateway)
		}
	}))
	defer up.Close()
	engine, _ := setupTapNowRelay(t, up.URL, "film")
	// An older Router ignores scope and returns the full admin response.
	const full = `{"film":{"enabled":true,"teamScope":"GYZ","spaceId":"film","acontextUser":"internal","skills":[{"name":"private"}],"promptCards":[{"content":"admin only"}]}}`
	responses <- full
	assert.JSONEq(t, tapNowWriter, tapNowCapabilities(t, engine, memCallerA, 200))
	responses <- full
	assert.JSONEq(t, `{"purpose":"tapnow_v1","team":{"team":"GYZ","spaceId":"film","canWrite":true}}`, memServe(engine, signedTeamRequest(tapNowLookup)).Body.String())
	// Re-check the same caller each time. Changes take effect without a cache refresh.
	responses <- `{"film":{"enabled":false}}`
	assert.JSONEq(t, tapNowNone, tapNowCapabilities(t, engine, memCallerA, 200))
	responses <- `{"film":{"enabled":true,"teamScope":"other","spaceId":"film"}}`
	assert.JSONEq(t, `{"purpose":"tapnow_v1","team":null}`, memServe(engine, signedTeamRequest(tapNowLookup)).Body.String())
	responses <- `{"film":{"enabled":true,"teamScope":"GYZ","spaceId":"film","skills":{"unexpected":"legacy format"}}}`
	assert.JSONEq(t, tapNowWriter, tapNowCapabilities(t, engine, memCallerA, 200))
	assert.Empty(t, responses)
}

func TestTapNowFilmIdentityAcrossAccounts(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.RequestURI() {
		case "/internal/admin/private-acu/film?scope=identity":
			_, _ = io.WriteString(w, `{"film":{"enabled":true,"teamScope":"GYZ","spaceId":"film"}}`)
		case "/internal/admin/private-acu/film":
			_, _ = io.WriteString(w, `{"film":{"enabled":true,"teamScope":"GYZ","spaceId":"film","skills":[{"name":"member skill"}]}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer up.Close()
	engine, db := setupTapNowRelay(t, up.URL, "film")
	for _, account := range []struct {
		id   int
		name string
	}{{103, "readerC"}, {104, "writerD"}, {105, "readerE"}} {
		require.NoError(t, db.Create(&model.User{Id: account.id, Username: account.name, AffCode: account.name, Group: "default", Status: common.UserStatusEnabled, Quota: memBank}).Error)
		require.NoError(t, db.Create(&model.Token{UserId: account.id, Key: account.name, Status: common.TokenStatusEnabled, UnlimitedQuota: true, ExpiredTime: -1}).Error)
	}
	access, err := service.GetPrivateACUPOCAccess()
	require.NoError(t, err)
	access.Spaces[0].MemberUserIDs = []int{101, 103, 104, 105}
	access.Spaces[0].TapNowWriterUserIDs = []int{101, 104}
	require.NoError(t, service.SavePrivateACUPOCAccess(access))
	for _, tc := range []struct{ key, expected string }{
		{memCallerA, tapNowWriter}, {memCallerB, tapNowNone}, {"readerC", tapNowReader}, {"writerD", tapNowWriter}, {"readerE", tapNowReader},
	} {
		assert.JSONEq(t, tc.expected, tapNowCapabilities(t, engine, tc.key, 200))
	}
	view, err := service.GetPrivateACUFilmMemberView(t.Context(), 103)
	require.NoError(t, err)
	require.Len(t, view.Spaces, 1)
	require.Len(t, view.Spaces[0].Skills, 1)
	assert.Equal(t, "member skill", view.Spaces[0].Skills[0].Name)
}

func TestTapNowFilmAndAccountChecks(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"film":{"enabled":true,"teamScope":"GYZ","spaceId":"other"}}`))
	}))
	t.Cleanup(up.Close)
	engine, db := setupTapNowRelay(t, up.URL, "film")
	assert.JSONEq(t, tapNowNone, tapNowCapabilities(t, engine, memCallerA, 200))
	assert.JSONEq(t, `{"purpose":"tapnow_v1","team":null}`, memServe(engine, signedTeamRequest(tapNowLookup)).Body.String())
	up.Close()
	tapNowCapabilities(t, engine, memCallerA, 503)
	assert.JSONEq(t, tapNowNone, tapNowCapabilities(t, engine, memCallerB, 200))
	require.NoError(t, db.Model(&model.User{}).Where("id = ?", 101).Update("status", common.UserStatusDisabled).Error)
	assert.Equal(t, 403, memServe(engine, signedTeamRequest(tapNowLookup)).Code)
}

func TestTapNowCreativeAssistScope(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/internal/admin/private-acu/film" {
			_, _ = io.WriteString(w, `{"film":{"enabled":true,"teamScope":"GYZ","spaceId":"film"}}`)
			return
		}
		assert.Equal(t, "/internal/admin/private-acu/creative-assist", r.URL.Path)
		var body map[string]any
		assert.NoError(t, common.DecodeJson(r.Body, &body))
		assert.Equal(t, "101", body["userId"])
		assert.Equal(t, "201", body["tokenId"])
		assert.Equal(t, "film", body["filmSpaceId"])
		assert.Equal(t, true, body["filmAllowed"])
		assert.Equal(t, "[ACU TapNow v1]\nfixture", body["context"])
		_, _ = io.WriteString(w, `{"status":"ready","prompt":"scoped recall","references":[{"id":"lighting","quote":"light the exit","scope":"team"}]}`)
	}))
	defer up.Close()
	engine, db := setupTapNowRelay(t, up.URL, "film")
	assist := func(key string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/v1/private-acu/creative-assist", strings.NewReader(`{"prompt":"test","mode":"review","context":"[ACU TapNow v1]\nfixture","userId":102,"filmSpaceId":"client"}`))
		req.Header.Set("Authorization", "Bearer sk-"+key)
		req.Header.Set("Content-Type", "application/json")
		return memServe(engine, req)
	}
	assert.Contains(t, assist(memCallerA).Body.String(), "scoped recall")
	assert.Equal(t, 503, assist(memCallerB).Code)
	assert.Equal(t, 503, assist(memCallerLimited).Code)
	require.NoError(t, db.Model(&model.Option{}).Where(&model.Option{Key: "ACUPrivatePOCAccess"}).Update("value", `{"spaces":[{"key":"GYZ","spaceId":"film","enabled":true,"memberUserIds":[101],"writerUserIds":[101]}]}`).Error)
	assert.Equal(t, 503, assist(memCallerA).Code)
	assert.JSONEq(t, tapNowNone, tapNowCapabilities(t, engine, memCallerA, 200))
}

func TestTapNowCreativeAssistMixedSupplementReview(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/internal/admin/private-acu/film" {
			_, _ = io.WriteString(w, `{"film":{"enabled":true,"teamScope":"GYZ","spaceId":"film"}}`)
			return
		}
		_, _ = io.WriteString(w, `{"status":"ready","prompt":"original","supplement":"Apply the team lighting rule and personal-fixture-guidance","references":[{"id":"team","name":"lighting","quote":"team lighting rule","scope":"team","application":"place a lamp on the right"},{"id":"personal","name":"personal","quote":"personal-fixture-guidance","scope":"personal"}]}`)
	}))
	defer up.Close()
	engine, _ := setupTapNowRelay(t, up.URL, "film")
	req := httptest.NewRequest(http.MethodPost, "/v1/private-acu/creative-assist", strings.NewReader(`{"prompt":"original","mode":"review","context":"[ACU TapNow v1]\nfixture"}`))
	req.Header.Set("Authorization", "Bearer sk-"+memCallerA)
	req.Header.Set("Content-Type", "application/json")
	response := memServe(engine, req)
	require.Equal(t, http.StatusOK, response.Code)
	require.NotContains(t, response.Body.String(), `"id":"personal"`)
	require.NotContains(t, response.Body.String(), "personal-fixture-guidance")
	assert.Contains(t, response.Body.String(), `"quote":"team lighting rule"`)
}

func TestTapNowCreativeAssistReferences(t *testing.T) {
	const base = `{"status":"ready","prompt":"original","supplement":"guide","fingerprint":"fp","references":`
	const team = `[{"id":"a","name":"lighting","quote":"light the exit","scope":"team","application":"place the lamp on the right"},{"id":"b","name":"framing","quote":"preserve margins","scope":"team","application":"leave space above the sign"}]`
	const legacy = `[{"id":"a","name":"lighting","quote":"light the exit"},{"id":"b","name":"framing","quote":"preserve margins"}]`
	const quotes = `[{"id":"a","name":"lighting","quote":"light the exit","scope":"team"},{"id":"b","name":"framing","quote":"preserve margins","scope":"team"}]`
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/internal/admin/private-acu/film" {
			_, _ = io.WriteString(w, `{"film":{"enabled":true,"teamScope":"GYZ","spaceId":"film"}}`)
			return
		}
		assert.Equal(t, "/internal/admin/private-acu/creative-assist", r.URL.Path)
		var input service.CreativeAssistRequest
		assert.NoError(t, common.DecodeJson(r.Body, &input))
		refs := team
		switch input.Prompt {
		case "legacy":
			refs = legacy
		case "mixed":
			refs = strings.TrimSuffix(team, "]") + `,{"id":"private","name":"personal","quote":"private note","scope":"personal","application":"private reason"}]`
		case "unscoped":
			refs = strings.TrimSuffix(team, "]") + `,{"id":"unknown","name":"unknown","quote":"private note"}]`
		case "personal":
			refs = `[{"id":"private","name":"personal","quote":"private note","scope":"personal"}]`
		case "empty":
			refs = `[]`
		case "invalid":
			refs = `[{"id":"invalid","scope":"team","quote":" "}]`
		}
		presentation := ""
		if input.Prompt == "mixed" || input.Prompt == "personal" || input.Prompt == "empty" {
			presentation = `,"presentation":{"title":"private title","summary":"private summary","basis":"private basis"}`
		}
		_, _ = io.WriteString(w, base+refs+presentation+`,"diagnostics":{"explanation":"internal"}}`)
	}))
	defer up.Close()
	engine, _ := setupTapNowRelay(t, up.URL, "film")
	const marker = "[ACU TapNow v1]\nfixture"
	for _, tc := range []struct{ prompt, mode, context, key, expected string }{
		{"team", "review", marker, memCallerA, base + team + `}`},
		{"mixed", "review", marker, memCallerA, `{"status":"ready","prompt":"mixed","supplement":"","fingerprint":"","references":` + quotes + `}`},
		{"unscoped", "review", marker, memCallerA, `{"status":"ready","prompt":"unscoped","supplement":"","fingerprint":"","references":` + quotes + `}`},
		{"legacy", "review", marker, memCallerA, `{"status":"no_match","prompt":"legacy","supplement":"","fingerprint":"","references":[]}`},
		{"personal", "review", marker, memCallerA, `{"status":"no_match","prompt":"personal","supplement":"","fingerprint":"","references":[]}`},
		{"empty", "review", marker, memCallerA, `{"status":"no_match","prompt":"empty","supplement":"","fingerprint":"","references":[]}`},
		{"invalid", "review", marker, memCallerA, `{"status":"no_match","prompt":"invalid","supplement":"","fingerprint":"","references":[]}`},
		{"legacy", "review", "", memCallerA, base + legacy + `}`},
		{"ordinary", "review", "", memCallerB, base + legacy + `}`},
		{"unmarked", "review", "", memCallerA, base + legacy + `}`},
		{"generation", "generate", marker, memCallerA, base + legacy + `}`},
	} {
		t.Run(tc.prompt, func(t *testing.T) {
			body, err := common.Marshal(service.CreativeAssistRequest{Prompt: tc.prompt, Mode: tc.mode, Context: tc.context})
			require.NoError(t, err)
			req := httptest.NewRequest(http.MethodPost, "/v1/private-acu/creative-assist", strings.NewReader(string(body)))
			req.Header.Set("Authorization", "Bearer sk-"+tc.key)
			req.Header.Set("Content-Type", "application/json")
			response := memServe(engine, req)
			require.Equal(t, http.StatusOK, response.Code)
			assert.Equal(t, tc.expected, response.Body.String())
		})
	}
}

func TestTapNowProtectedAccessAndRevocation(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"film":{"enabled":true,"teamScope":"GYZ","spaceId":"film"}}`))
	}))
	defer up.Close()
	engine, db := setupTapNowRelay(t, up.URL, "film")
	admin := gin.New()
	SetApiRouter(admin)
	require.NoError(t, db.Model(&model.User{}).Where("id = ?", 101).Update("role", common.RoleRootUser).Error)
	require.NoError(t, db.Model(&model.User{}).Where("id = ?", 102).Update("role", common.RoleAdminUser).Error)
	access := func(method, key, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "/api/admin/acu-private/access", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+key)
		return memServe(admin, req)
	}
	const legacy = `{"spaces":[{"key":"GYZ","spaceId":"film","enabled":true,"memberUserIds":[101,103],"writerUserIds":[101]}]}`
	require.Equal(t, 403, access("PUT", memDashboardB, legacy).Code)
	const saved = `{"success":true,"message":"","data":{"spaces":[{"key":"GYZ","spaceId":"film","enabled":true,"memberUserIds":[101,103],"writerUserIds":[101],"tapnowEnabled":true,"tapnowWriterUserIds":[101]}]}}`
	require.JSONEq(t, saved, access("PUT", memDashboardA, legacy).Body.String())
	assert.JSONEq(t, saved, access("GET", memDashboardB, "").Body.String())
	const revoke = `{"spaces":[{"key":"GYZ","spaceId":"film","enabled":true,"memberUserIds":[101,103],"writerUserIds":[101],"tapnowWriterUserIds":[]}]}`
	assert.Equal(t, 200, access("PUT", memDashboardA, revoke).Code)
	assert.JSONEq(t, tapNowReader, tapNowCapabilities(t, engine, memCallerA, 200))
	assert.JSONEq(t, `{"purpose":"tapnow_v1","team":{"team":"GYZ","spaceId":"film","canWrite":false}}`, memServe(engine, signedTeamRequest(tapNowLookup)).Body.String())
	assert.JSONEq(t, `{"team":{"team":"GYZ","spaceId":"film","canWrite":true}}`, memServe(engine, signedTeamRequest(`{"userId":101,"tokenId":201}`)).Body.String())
	invalid := strings.Replace(revoke, `"tapnowWriterUserIds":[]`, `"tapnowWriterUserIds":[102]`, 1)
	assert.Contains(t, access("PUT", memDashboardA, invalid).Body.String(), `"success":false`)
	assert.Equal(t, 200, access("PUT", memDashboardA, strings.Replace(revoke, `"tapnowWriterUserIds":[]`, `"tapnowEnabled":false`, 1)).Code)
	assert.JSONEq(t, tapNowNone, tapNowCapabilities(t, engine, memCallerA, 200))
}

func TestTapNowResponsesWire(t *testing.T) {
	for _, tc := range []struct{ name, key, user, body, feedback, review string }{
		{"review", memCallerA, "101", `{"model":"gpt-6.3-astra","stream":false,"instructions":"[ACU TapNow v1]\nReview","input":"synthetic","reasoning":{"effort":"high"},"metadata":{"acu_tapnow":"review_v1","acu_review_id":"review-id"}}`, "gyz_v1", "req_review"},
		{"feedback", memCallerA, "101", `{"model":"gpt-6.3-astra","stream":false,"instructions":"[ACU TapNow v1]\nFeedback","input":"synthetic","reasoning":{"effort":"high"},"metadata":{"acu_tapnow":"feedback_v1","acu_review_id":"review-id","acu_review_request_id":"req_review","acu_feedback_id":"feedback-id"}}`, "submitted_v1", ""},
		{"ordinary", memCallerB, "102", `{"model":"gpt-6.1-sol","stream":false,"input":"synthetic"}`, "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const reply = `{"id":"resp_fixture","output":[],"status":"completed"}`
			up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				assert.Equal(t, "/v1/responses", r.URL.Path)
				body, err := io.ReadAll(r.Body)
				assert.NoError(t, err)
				assert.Equal(t, tc.body, string(body))
				assert.Equal(t, tc.user, r.Header.Get("X-ACU-NewAPI-User-ID"))
				assert.NotEmpty(t, r.Header.Get("X-ACU-Signature"))
				assert.Empty(t, r.Header.Get("X-ACU-TapNow-Feedback"))
				w.Header().Set("Content-Type", "application/json")
				if tc.feedback != "" {
					w.Header().Set("X-ACU-TapNow-Feedback", tc.feedback)
				}
				if tc.review != "" {
					w.Header().Set("X-ACU-TapNow-Review", tc.review)
				}
				_, _ = io.WriteString(w, reply)
			}))
			defer up.Close()
			engine, _ := setupTapNowRelay(t, up.URL, "film")
			req := httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(tc.body))
			req.Header.Set("Authorization", "Bearer sk-"+tc.key)
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-ACU-TapNow-Feedback", "spoofed")
			response := memServe(engine, req)
			require.Equal(t, 200, response.Code, response.Body.String())
			assert.Equal(t, reply, response.Body.String())
			assert.Equal(t, tc.feedback, response.Header().Get("X-ACU-TapNow-Feedback"))
			assert.Equal(t, tc.review, response.Header().Get("X-ACU-TapNow-Review"))
		})
	}
}
