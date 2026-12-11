package router

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

const (
	idleFixtureKey = "synthetic-idle-signing-key-exclusive-v1"
	idleMintRoute  = middleware.ACUMemIngressPrefix + "/idle-grants"
	idleCheckRoute = idleMintRoute + "/validate"
	idleEmbedRoute = middleware.ACUMemIngressPrefix + "/embeddings"
	idleChatRoute  = middleware.ACUMemIngressPrefix + "/chat/completions"
	idleOperation  = "00000000-0000-4000-8000-000000000001"
	idleFirstStep  = "8a71d52b-12f6-4673-9809-8cadb6def60d"
	idleSecondStep = "9ef544ea-5aad-44a2-b58d-33c251e425b7"
	idleThirdStep  = "d0451b75-88d4-4159-a1f4-e3a6cc5c36b1"
	idleReceipt    = middleware.ACUMemIngressPrefix + "/model-calls/" + idleFirstStep
	idleChatBody   = `{"model":"fixture-chat","messages":[{"role":"user","content":"synthetic"}],"max_tokens":16}`
	idleEmbedReply = `{"object":"list","data":[{"index":0,"embedding":[0.1,0.2]}],"model":"provider-embedding-actual","usage":{"prompt_tokens":7,"total_tokens":7}}`
)

func idleFixturePilot(t *testing.T, db *gorm.DB, stepQuota int) (string, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "idle-pilot.json")
	config := fmt.Sprintf(`{"generation":%q,"chat_model":"fixture-chat","embedding_model":"text-embedding-3-small","chat_channel_id":302,"embedding_channel_id":301,"step_quota":%d,"bindings":{"Frank_1998":{"user_id":101,"token_id":201,"graph_id":"pilot-frank","token_quota_cap":%d},"wzr0012026":{"user_id":102,"token_id":202,"graph_id":"pilot-wzr","token_quota_cap":%d}}}`, memKey(881), stepQuota, memBank, memBank)
	require.NoError(t, os.WriteFile(path, []byte(config), 0o600))
	t.Setenv("ACU_MEM_IDLE_PILOT_FILE", path)
	t.Setenv("ACU_MEM_IDLE_GRANT_KEY", idleFixtureKey)
	require.NoError(t, db.Model(&model.User{}).Where("id = ?", 101).Update("username", "Frank_1998").Error)
	require.NoError(t, db.Model(&model.User{}).Where("id = ?", 102).Update("username", "wzr0012026").Error)
	require.NoError(t, db.Model(&model.Token{}).Where("id IN ?", []int{201, 202}).Update("expired_time", time.Now().Add(8*time.Hour).Unix()).Error)
	require.NoError(t, db.Create(&[]model.Log{
		{UserId: 101, TokenId: 201, Type: model.LogTypeConsume, RequestId: "synthetic-final-request"},
		{UserId: 102, TokenId: 202, Type: model.LogTypeConsume, RequestId: "synthetic-final-request"},
	}).Error)
	return path, config
}

func idleFixtureScope(user, graph, operation string) string {
	return fmt.Sprintf(`{"user_id":%q,"graph_id":%q,"operation_id":%q,"payload_sha256":"%064x"}`, user, graph, operation, 1)
}

func idleFixtureMint(t *testing.T, engine *gin.Engine, scope, bearer, tokenID string) string {
	t.Helper()
	body := idleFixtureMintBody(scope, tokenID, time.Now().Add(6*time.Hour).Unix())
	response := memServe(engine, memRequest("POST", idleMintRoute, bearer, "", body))
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	assert.Equal(t, "no-store", response.Header().Get("Cache-Control"))
	var envelope struct {
		Grant string `json:"grant"`
	}
	require.NoError(t, common.Unmarshal(response.Body.Bytes(), &envelope))
	require.True(t, strings.HasPrefix(envelope.Grant, "ig1."))
	assert.NotContains(t, response.Body.String(), bearer)
	assert.NotContains(t, response.Body.String(), idleFixtureKey)
	return envelope.Grant
}

func idleFixtureMintBody(scope, tokenID string, due int64) string {
	return fmt.Sprintf(`%s,"token_id":%q,"request_id":"synthetic-final-request","not_before":%d}`, strings.TrimSuffix(scope, "}"), tokenID, due)
}

func idleFixtureAt(t *testing.T, grant string, due int64) string {
	t.Helper()
	parts := strings.Split(grant, ".")
	require.Len(t, parts, 3)
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	require.NoError(t, err)
	var claims map[string]any
	require.NoError(t, common.Unmarshal(payload, &claims))
	claims["not_before"], claims["expires"] = due, due+900
	payload, err = common.Marshal(claims)
	require.NoError(t, err)
	mac := hmac.New(sha256.New, []byte(idleFixtureKey))
	_, err = mac.Write(append([]byte("acu-mem-idle-grant-v1\x00"), payload...))
	require.NoError(t, err)
	return "ig1." + base64.RawURLEncoding.EncodeToString(payload) + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func idleFixtureRequest(method, path, grant, operation string, step int, key, body string) *http.Request {
	request := memRequest(method, path, "", key, body)
	request.Header.Set("X-ACU-Mem-Idle-Grant", grant)
	if step != 0 {
		request.Header.Set("X-ACU-Mem-Operation-ID", operation)
		request.Header.Set("X-ACU-Mem-Step", strconv.Itoa(step))
	}
	return request
}

func TestACUMemIdleGrantScopeAndRevocation(t *testing.T) {
	engine, db := setupACUMemRelay(t, "http://127.0.0.1:1")
	path, config := idleFixturePilot(t, db, 200)
	scope := idleFixtureScope("101", "pilot-frank", idleOperation)
	scopeB := idleFixtureScope("102", "pilot-wzr", idleOperation)
	mintBody := idleFixtureMintBody(scope, "201", time.Now().Add(6*time.Hour).Unix())
	for _, denied := range []struct {
		name, body, bearer string
		status             int
	}{
		{"same user alternate token", mintBody, memCallerSecondToken, 401},
		{"different account", mintBody, memCallerB, 401},
		{"other graph", idleFixtureMintBody(scopeB, "201", time.Now().Add(6*time.Hour).Unix()), memCallerA, 403},
		{"shorter deadline", idleFixtureMintBody(scope, "201", time.Now().Add(5*time.Hour).Unix()), memCallerA, 400},
		{"bare IDs", mintBody, "", 401},
		{"unknown origin", strings.Replace(mintBody, "synthetic-final-request", "another-request", 1), memCallerA, 403},
	} {
		t.Run(denied.name, func(t *testing.T) {
			assert.Equal(t, denied.status, memServe(engine, memRequest("POST", idleMintRoute, denied.bearer, "", denied.body)).Code)
		})
	}
	noService := memRequest("POST", idleMintRoute, memCallerA, "", mintBody)
	noService.Header.Del("X-ACU-Mem-Service-Key")
	assert.Equal(t, 404, memServe(engine, noService).Code)
	grant := idleFixtureMint(t, engine, scope, memCallerA, "201")
	grantB := idleFixtureMint(t, engine, scopeB, memCallerB, "202")
	validate := func(grant, scope string) *httptest.ResponseRecorder {
		return memServe(engine, idleFixtureRequest("POST", idleCheckRoute, grant, "", 0, "", scope))
	}
	assert.Equal(t, 403, validate(grant, scope).Code)
	due := time.Now().Unix()
	active := idleFixtureAt(t, grant, due)
	activeB := idleFixtureAt(t, grantB, due)
	assert.Equal(t, 403, validate(idleFixtureAt(t, grant, due-901), scope).Code)
	assert.Equal(t, 401, validate(active+"A", scope).Code)
	assert.Equal(t, 403, validate(active, scopeB).Code)
	assert.Equal(t, 403, validate(active, strings.Replace(scope, "pilot-frank", "pilot-other", 1)).Code)
	assert.Equal(t, 403, validate(active, strings.Replace(scope, fmt.Sprintf("%064x", 1), fmt.Sprintf("%064x", 2), 1)).Code)
	assert.Equal(t, 403, validate(active, strings.Replace(scope, idleOperation, memKey(2), 1)).Code)
	assert.Equal(t, 403, memServe(engine, idleFixtureRequest("POST", idleEmbedRoute, active, idleOperation, 1, idleFirstStep, memEmbedding)).Code)
	require.Equal(t, 204, validate(active, scope).Code)
	require.Equal(t, 204, validate(active, scope).Code)
	require.Equal(t, 204, validate(activeB, scopeB).Code)
	public := idleFixtureRequest("POST", "/v1/embeddings", active, idleOperation, 1, idleFirstStep, memEmbedding)
	assert.Equal(t, 401, memServe(engine, public).Code)
	mixed := idleFixtureRequest("POST", idleEmbedRoute, active, idleOperation, 1, idleFirstStep, memEmbedding)
	mixed.Header.Set("Authorization", "Bearer sk-"+memCallerA)
	assert.Equal(t, 401, memServe(engine, mixed).Code)
	assert.Equal(t, 403, memServe(engine, idleFixtureRequest("POST", idleEmbedRoute, active, memKey(2), 1, idleFirstStep, memEmbedding)).Code)
	assert.Equal(t, 403, memServe(engine, idleFixtureRequest("POST", idleEmbedRoute, active, idleOperation, 2, idleFirstStep, memEmbedding)).Code)
	assert.Equal(t, 409, memServe(engine, idleFixtureRequest("POST", idleEmbedRoute, active, idleOperation, 2, idleSecondStep, memEmbedding)).Code)
	assert.Equal(t, 404, memServe(engine, idleFixtureRequest("POST", middleware.ACUMemIngressPrefix+"/responses", active, idleOperation, 1, idleFirstStep, "{}")).Code)
	for _, change := range []struct {
		name, column  string
		value, before any
	}{
		{"revoked", "status", common.TokenStatusDisabled, common.TokenStatusEnabled},
		{"rotated", "key", strings.Repeat("Z", 48), memCallerA},
		{"out of quota", "remain_quota", 199, memBank},
		{"permission edit", "model_limits_enabled", true, false},
		{"IP restriction", "allow_ips", "127.0.0.1", ""},
		{"group edit", "group", "unavailable", ""},
		{"unlimited", "unlimited_quota", true, false},
	} {
		t.Run(change.name, func(t *testing.T) {
			row := db.Model(&model.Token{}).Where("id = ?", 201)
			require.NoError(t, row.Update(change.column, change.value).Error)
			assert.Equal(t, 403, validate(active, scope).Code)
			assert.Equal(t, 403, memServe(engine, idleFixtureRequest("POST", idleEmbedRoute, active, idleOperation, 1, idleFirstStep, memEmbedding)).Code)
			require.NoError(t, db.Model(&model.Token{}).Where("id = ?", 201).Update(change.column, change.before).Error)
		})
	}
	for _, change := range []struct {
		column        string
		value, before int
	}{
		{"status", common.UserStatusDisabled, common.UserStatusEnabled},
		{"quota", 199, memBank},
		{"auth_version", 2, 1},
	} {
		require.NoError(t, db.Model(&model.User{}).Where("id = ?", 101).Update(change.column, change.value).Error)
		assert.Equal(t, 403, validate(active, scope).Code)
		require.NoError(t, db.Model(&model.User{}).Where("id = ?", 101).Update(change.column, change.before).Error)
	}
	require.NoError(t, os.Remove(path))
	assert.Equal(t, 404, validate(active, scope).Code)
	require.NoError(t, os.WriteFile(path, []byte(strings.Replace(config, memKey(881), memKey(882), 1)), 0o600))
	assert.Equal(t, 403, validate(active, scope).Code)
	var calls int64
	require.NoError(t, db.Model(&model.ACUMemCall{}).Where("endpoint IN ?", []string{model.ACUMemChatEndpoint, model.ACUMemEmbeddingEndpoint}).Count(&calls).Error)
	assert.Zero(t, calls)
	var charges int64
	require.NoError(t, db.Model(&model.Log{}).Where("type = ? AND request_id <> ?", model.LogTypeConsume, "synthetic-final-request").Count(&charges).Error)
	assert.Zero(t, charges)
}

func TestACUMemIdleGrantSettlementReplayAndBudget(t *testing.T) {
	var calls atomic.Int32
	var engine *gin.Engine
	upstream := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		calls.Add(1)
		for _, header := range []string{"X-ACU-Mem-Idle-Grant", "X-ACU-Mem-Service-Key", "X-ACU-Mem-Operation-ID", "X-ACU-Mem-Step", "Idempotency-Key", "X-ACU-Mem-Caller"} {
			assert.Empty(t, request.Header.Get(header), header)
		}
		if request.URL.Path == model.ACUMemEmbeddingEndpoint {
			assert.Equal(t, "Bearer synthetic-upstream-embedding", request.Header.Get("Authorization"))
			_, _ = io.WriteString(writer, idleEmbedReply)
			return
		}
		assert.Equal(t, model.ACUMemChatEndpoint, request.URL.Path)
		assert.Equal(t, "Bearer synthetic-upstream-router", request.Header.Get("Authorization"))
		assert.Equal(t, "101", request.Header.Get("X-ACU-NewAPI-User-ID"))
		assert.Equal(t, "201", request.Header.Get("X-ACU-NewAPI-Token-ID"))
		assert.Equal(t, "acu-mem-v1", request.Header.Get("X-ACU-Service-Policy-Version"))
		requestID := request.Header.Get("X-ACU-Request-ID")
		report := dto.ACUUsageFinalizeRequest{
			ReportIdempotencyKey: "idle-fixture-report", LogicalRequestID: requestID, NewAPILogID: requestID, NewAPIUserID: "101", NewAPITokenID: "201",
			ActualModel: "provider-chat-actual", Provider: "fixture", Channel: "fixture", Usage: dto.ACUUsage{InputTokens: 5, OutputTokens: 3},
			ProviderCostUSD: "0.0002", FinalUserCostUSD: "0.0002",
		}
		assert.Equal(t, 200, signedMemFixtureFinalize(t, engine, report).Code)
		assert.Contains(t, signedMemFixtureFinalize(t, engine, report).Body.String(), `"already_processed":true`)
		_, _ = io.WriteString(writer, `{"choices":[{"message":{"content":"synthetic"}}]}`)
	}))
	t.Cleanup(upstream.Close)
	fixture, db := setupACUMemRelay(t, upstream.URL)
	engine = fixture
	idleFixturePilot(t, db, 400000)
	due := time.Now().Unix()
	scopeA, scopeB := idleFixtureScope("101", "pilot-frank", idleOperation), idleFixtureScope("102", "pilot-wzr", idleOperation)
	grantA := idleFixtureAt(t, idleFixtureMint(t, engine, scopeA, memCallerA, "201"), due)
	grantB := idleFixtureAt(t, idleFixtureMint(t, engine, scopeB, memCallerB, "202"), due)
	for grant, scope := range map[string]string{grantA: scopeA, grantB: scopeB} {
		checked := memServe(engine, idleFixtureRequest("POST", idleCheckRoute, grant, "", 0, "", scope))
		require.Equal(t, 204, checked.Code, checked.Body.String())
	}
	for _, caller := range []struct {
		grant, name   string
		user, tokenID int
	}{{grantA, "token-a", 101, 201}, {grantB, "token-b", 102, 202}} {
		response := memServe(engine, idleFixtureRequest("POST", idleEmbedRoute, caller.grant, idleOperation, 1, idleFirstStep, memEmbedding))
		require.Equal(t, 200, response.Code, response.Body.String())
		requestID := response.Header().Get(common.RequestIdKey)
		verifyACUMemCharge(t, db, caller.user, caller.tokenID, caller.name, requestID, "text-embedding-3-small", "provider-embedding-actual", 7, 0, 7)
		replay := memServe(engine, idleFixtureRequest("POST", idleEmbedRoute, caller.grant, idleOperation, 1, idleFirstStep, memEmbedding))
		assert.Equal(t, 409, replay.Code)
		assert.Contains(t, replay.Body.String(), `"state":"completed"`)
		assert.Equal(t, requestID, replay.Header().Get(common.RequestIdKey))
		assert.NotContains(t, replay.Body.String(), `"embedding"`)
		wrongBody := strings.Replace(memEmbedding, "synthetic", "synthetic changed", 1)
		mismatch := memServe(engine, idleFixtureRequest("POST", idleEmbedRoute, caller.grant, idleOperation, 1, idleFirstStep, wrongBody))
		assert.Equal(t, 409, mismatch.Code)
		assert.NotContains(t, mismatch.Body.String(), requestID)
		wrongEndpoint := memServe(engine, idleFixtureRequest("POST", idleChatRoute, caller.grant, idleOperation, 1, idleFirstStep, idleChatBody))
		assert.Equal(t, 409, wrongEndpoint.Code)
		receipt := memServe(engine, idleFixtureRequest("GET", idleReceipt, caller.grant, idleOperation, 1, "", ""))
		assert.Equal(t, 200, receipt.Code)
		assert.Equal(t, requestID, receipt.Header().Get(common.RequestIdKey))
		assert.Contains(t, receipt.Body.String(), `"result_available":false`)
	}
	assert.Equal(t, 404, memServe(engine, memRequest("GET", idleReceipt, memCallerA, "", "")).Code)
	badBudget := strings.Replace(idleChatBody, `"max_tokens":16`, `"max_tokens":4097`, 1)
	assert.Equal(t, 400, memServe(engine, idleFixtureRequest("POST", idleChatRoute, grantA, idleOperation, 2, idleSecondStep, badBudget)).Code)
	chat := memServe(engine, idleFixtureRequest("POST", idleChatRoute, grantA, idleOperation, 2, idleSecondStep, idleChatBody))
	require.Equal(t, 200, chat.Code, chat.Body.String())
	assert.Equal(t, 403, memServe(engine, idleFixtureRequest("POST", idleEmbedRoute, grantA, idleOperation, 3, idleThirdStep, memEmbedding)).Code)
	assert.Equal(t, int32(3), calls.Load())
	var chatLog model.Log
	require.NoError(t, db.Where("request_id = ?", chat.Header().Get(common.RequestIdKey)).Take(&chatLog).Error)
	assert.Equal(t, 101, chatLog.UserId)
	assert.Equal(t, 201, chatLog.TokenId)
	assert.Equal(t, int(common.QuotaPerUnit*0.0002), chatLog.Quota)
	var token model.Token
	require.NoError(t, db.First(&token, 201).Error)
	assert.Equal(t, memBank-chatLog.Quota-7, token.RemainQuota)
	var settlements int64
	require.NoError(t, db.Model(&model.ACUUsageFinalize{}).Where("log_id = ?", chatLog.RequestId).Count(&settlements).Error)
	assert.EqualValues(t, 1, settlements)
	require.NoError(t, db.Model(&model.Token{}).Where("id = ?", 201).Update("status", common.TokenStatusDisabled).Error)
	assert.Equal(t, 403, memServe(engine, idleFixtureRequest("GET", idleReceipt, grantA, idleOperation, 1, "", "")).Code)
}

func TestACUMemIdleConcurrentClaimsRetainUnknownSpend(t *testing.T) {
	var calls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		calls.Add(1)
		_, _ = io.WriteString(writer, `{"unexpected":true}`)
	}))
	t.Cleanup(upstream.Close)
	engine, db := setupACUMemRelay(t, upstream.URL)
	idleFixturePilot(t, db, memBank)
	due := time.Now().Unix()
	operations := []struct {
		id, key, grant string
	}{
		{id: idleOperation, key: idleFirstStep},
		{id: memKey(2), key: "32642e48-e021-4500-8a47-2c17b42726aa"},
	}
	for index, operation := range operations {
		scope := idleFixtureScope("101", "pilot-frank", operation.id)
		grant := idleFixtureAt(t, idleFixtureMint(t, engine, scope, memCallerA, "201"), due)
		operations[index].grant = grant
		checked := memServe(engine, idleFixtureRequest("POST", idleCheckRoute, grant, "", 0, "", scope))
		require.Equal(t, 204, checked.Code, checked.Body.String())
	}
	start := make(chan struct{})
	finished := make(chan int, len(operations))
	for _, operation := range operations {
		go func() {
			<-start
			response := memServe(engine, idleFixtureRequest("POST", idleEmbedRoute, operation.grant, operation.id, 1, operation.key, memEmbedding))
			finished <- response.Code
		}()
	}
	close(start)
	assert.ElementsMatch(t, []int{403, 502}, []int{<-finished, <-finished})
	assert.Equal(t, int32(1), calls.Load())
	for _, operation := range operations {
		scope := idleFixtureScope("101", "pilot-frank", operation.id)
		assert.Equal(t, 403, memServe(engine, idleFixtureRequest("POST", idleCheckRoute, operation.grant, "", 0, "", scope)).Code)
	}
	var winner model.ACUMemCall
	require.NoError(t, db.Where("endpoint = ?", model.ACUMemEmbeddingEndpoint).Take(&winner).Error)
	assert.Equal(t, model.ACUMemUnknown, winner.State)
	for _, operation := range operations {
		if operation.key != winner.Key {
			continue
		}
		replay := memServe(engine, idleFixtureRequest("POST", idleEmbedRoute, operation.grant, operation.id, 1, operation.key, memEmbedding))
		assert.Equal(t, 409, replay.Code)
		assert.Contains(t, replay.Body.String(), `"state":"unknown"`)
		assert.Equal(t, winner.RequestID, replay.Header().Get(common.RequestIdKey))
	}
	assert.Equal(t, int32(1), calls.Load())
	var token model.Token
	require.NoError(t, db.First(&token, 201).Error)
	assert.Zero(t, token.UsedQuota)
	assert.Equal(t, memBank, token.RemainQuota)
}
