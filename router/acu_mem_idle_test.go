package router

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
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
	idleReceipt    = middleware.ACUMemIngressPrefix + "/model-calls/" + idleFirstStep
	idleChatBody   = `{"model":"fixture-chat","messages":[{"role":"user","content":"synthetic"}],"max_tokens":16}`
	idleEmbedReply = `{"object":"list","data":[{"index":0,"embedding":[0.1,0.2]}],"model":"provider-embedding-actual","usage":{"prompt_tokens":7,"total_tokens":7}}`
)

func idleFixtureOrigin(t *testing.T, db *gorm.DB) {
	t.Helper()
	previousSecret := common.CryptoSecret
	common.CryptoSecret = idleFixtureKey
	t.Cleanup(func() { common.CryptoSecret = previousSecret })
	require.NoError(t, db.Create(&[]model.Log{
		{UserId: 101, TokenId: 201, Type: model.LogTypeConsume, RequestId: "synthetic-final-request"},
		{UserId: 102, TokenId: 202, Type: model.LogTypeConsume, RequestId: "synthetic-final-request"},
	}).Error)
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
	key := hmac.New(sha256.New, []byte(idleFixtureKey))
	_, err = key.Write([]byte("acu-mem-idle-key-v1\x00" + memServiceKey))
	require.NoError(t, err)
	mac := hmac.New(sha256.New, key.Sum(nil))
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

func idleLargePNG(t *testing.T) []byte {
	t.Helper()
	const width, height = 1180, 1180
	imageData := image.NewRGBA(image.Rect(0, 0, width, height))
	seed := uint32(0xE1132)
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			seed = seed*1664525 + 1013904223
			imageData.SetRGBA(x, y, color.RGBA{
				R: uint8(seed >> 24),
				G: uint8(seed >> 16),
				B: uint8(seed >> 8),
				A: 255,
			})
		}
	}
	var encoded bytes.Buffer
	encoder := png.Encoder{CompressionLevel: png.NoCompression}
	require.NoError(t, encoder.Encode(&encoded, imageData))
	require.Greater(t, encoded.Len(), 3*1024*1024)
	require.Less(t, encoded.Len(), 4*1024*1024)
	return encoded.Bytes()
}

func idleChatBodyWithContent(content string) string {
	return fmt.Sprintf(`{"model":"fixture-chat","messages":[{"role":"user","content":%s}],"stream":false,"max_tokens":16}`, content)
}

func TestACUMemIdleGrantScopeAndRevocation(t *testing.T) {
	engine, db := setupACUMemRelay(t, "http://127.0.0.1:1")
	idleFixtureOrigin(t, db)
	scope := idleFixtureScope("101", "router", idleOperation)
	scopeB := idleFixtureScope("102", "router", idleOperation)
	mintBody := idleFixtureMintBody(scope, "201", time.Now().Add(6*time.Hour).Unix())
	for _, denied := range []struct {
		name, body, bearer string
		status             int
	}{
		{"same user alternate token", mintBody, memCallerSecondToken, 401},
		{"different account", mintBody, memCallerB, 401},
		{"other graph", strings.Replace(mintBody, `"router"`, `"other-graph"`, 1), memCallerA, 400},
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
	assert.Equal(t, 403, validate(active, strings.Replace(scope, `"router"`, `"other-graph"`, 1)).Code)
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
		{"expired", "expired_time", due - 1, -1},
		{"out of quota", "remain_quota", 9, memBank},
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
		{"quota", 9, memBank},
		{"auth_version", 2, 1},
	} {
		require.NoError(t, db.Model(&model.User{}).Where("id = ?", 101).Update(change.column, change.value).Error)
		assert.Equal(t, 403, validate(active, scope).Code)
		require.NoError(t, db.Model(&model.User{}).Where("id = ?", 101).Update(change.column, change.before).Error)
	}
	t.Setenv("ACU_MEM_SERVICE_KEY", "")
	assert.Equal(t, 404, validate(active, scope).Code)
	t.Setenv("ACU_MEM_SERVICE_KEY", "synthetic-rotated-private-service-key")
	rotated := idleFixtureRequest("POST", idleCheckRoute, active, "", 0, "", scope)
	rotated.Header.Set("X-ACU-Mem-Service-Key", "synthetic-rotated-private-service-key")
	assert.Equal(t, 401, memServe(engine, rotated).Code)
	var calls int64
	require.NoError(t, db.Model(&model.ACUMemCall{}).Where("endpoint IN ?", []string{model.ACUMemChatEndpoint, model.ACUMemEmbeddingEndpoint}).Count(&calls).Error)
	assert.Zero(t, calls)
	var charges int64
	require.NoError(t, db.Model(&model.Log{}).Where("type = ? AND request_id <> ?", model.LogTypeConsume, "synthetic-final-request").Count(&charges).Error)
	assert.Zero(t, charges)
}

func TestACUMemIdleGrantSettlementReplay(t *testing.T) {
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
	idleFixtureOrigin(t, db)
	due := time.Now().Unix()
	scopeA, scopeB := idleFixtureScope("101", "router", idleOperation), idleFixtureScope("102", "router", idleOperation)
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

func TestACUMemIdleChatForwardsLongTextAndLargePNGToMockLuna(t *testing.T) {
	var calls atomic.Int32
	var received [][]byte
	upstream := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		calls.Add(1)
		assert.Equal(t, model.ACUMemChatEndpoint, request.URL.Path)
		body, err := io.ReadAll(request.Body)
		assert.NoError(t, err)
		received = append(received, body)
		_, _ = io.WriteString(writer, `{"choices":[{"message":{"content":"mock-luna"}}],"usage":{"prompt_tokens":3,"completion_tokens":1,"total_tokens":4}}`)
	}))
	t.Cleanup(upstream.Close)

	engine, db := setupACUMemRelay(t, upstream.URL)
	idleFixtureOrigin(t, db)
	scope := idleFixtureScope("101", "router", idleOperation)
	grant := idleFixtureAt(t, idleFixtureMint(t, engine, scope, memCallerA, "201"), time.Now().Unix())
	require.Equal(t, 204, memServe(engine, idleFixtureRequest("POST", idleCheckRoute, grant, "", 0, "", scope)).Code)

	longText := strings.Repeat("long-context-", 9*1024)
	longTextBody := idleChatBodyWithContent(fmt.Sprintf("%q", longText))
	require.Greater(t, len(longTextBody), 96*1024)
	require.LessOrEqual(t, len(longTextBody), 256*1024)
	t.Logf("mock Luna long-text input body bytes=%d text bytes=%d", len(longTextBody), len(longText))
	longTextResponse := memServe(engine, idleFixtureRequest("POST", idleChatRoute, grant, idleOperation, 1, idleFirstStep, longTextBody))
	require.Equal(t, 200, longTextResponse.Code, longTextResponse.Body.String())

	pngBytes := idleLargePNG(t)
	imageURL := "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngBytes)
	imageContent := fmt.Sprintf(`[{"type":"text","text":"before"},{"type":"image_url","image_url":{"url":%q}},{"type":"text","text":"after"}]`, imageURL)
	imageBody := idleChatBodyWithContent(imageContent)
	require.Greater(t, len(imageBody), 96*1024)
	require.LessOrEqual(t, len(imageBody)-len(fmt.Sprintf("%q", imageURL)), 256*1024)
	t.Logf(
		"mock Luna large-PNG input body bytes=%d non-image JSON bytes=%d decoded image bytes=%d sha256=%x",
		len(imageBody),
		len(imageBody)-len(fmt.Sprintf("%q", imageURL)),
		len(pngBytes),
		sha256.Sum256(pngBytes),
	)
	imageResponse := memServe(engine, idleFixtureRequest("POST", idleChatRoute, grant, idleOperation, 2, idleSecondStep, imageBody))
	require.Equal(t, 200, imageResponse.Code, imageResponse.Body.String())
	require.Equal(t, int32(2), calls.Load())
	require.Len(t, received, 2)

	var longPayload struct {
		Messages []struct {
			Content string `json:"content"`
		} `json:"messages"`
	}
	require.NoError(t, common.Unmarshal(received[0], &longPayload))
	require.Len(t, longPayload.Messages, 1)
	require.Equal(t, longText, longPayload.Messages[0].Content)

	var imagePayload struct {
		Messages []struct {
			Content []struct {
				Type     string `json:"type"`
				Text     string `json:"text"`
				ImageURL struct {
					URL string `json:"url"`
				} `json:"image_url"`
			} `json:"content"`
		} `json:"messages"`
	}
	require.NoError(t, common.Unmarshal(received[1], &imagePayload))
	require.Len(t, imagePayload.Messages, 1)
	require.Equal(t, []string{"text", "image_url", "text"}, []string{
		imagePayload.Messages[0].Content[0].Type,
		imagePayload.Messages[0].Content[1].Type,
		imagePayload.Messages[0].Content[2].Type,
	})
	encoded := strings.TrimPrefix(imagePayload.Messages[0].Content[1].ImageURL.URL, "data:image/png;base64,")
	forwardedPNG, err := base64.StdEncoding.DecodeString(encoded)
	require.NoError(t, err)
	require.Equal(t, sha256.Sum256(pngBytes), sha256.Sum256(forwardedPNG))
	require.Equal(t, len(pngBytes), len(forwardedPNG))
}

func TestACUMemIdleChatRejectsBodyOver256KiBAtConsole(t *testing.T) {
	var calls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		_, _ = io.WriteString(writer, `{"choices":[{"message":{"content":"unexpected"}}]}`)
	}))
	t.Cleanup(upstream.Close)

	engine, db := setupACUMemRelay(t, upstream.URL)
	idleFixtureOrigin(t, db)
	scope := idleFixtureScope("101", "router", idleOperation)
	grant := idleFixtureAt(t, idleFixtureMint(t, engine, scope, memCallerA, "201"), time.Now().Unix())
	require.Equal(t, 204, memServe(engine, idleFixtureRequest("POST", idleCheckRoute, grant, "", 0, "", scope)).Code)

	body := idleChatBodyWithContent(fmt.Sprintf("%q", strings.Repeat("plain-text-", 30*1024)))
	require.Greater(t, len(body), 256*1024)
	response := memServe(engine, idleFixtureRequest("POST", idleChatRoute, grant, idleOperation, 1, idleFirstStep, body))
	require.Equal(t, http.StatusBadRequest, response.Code, response.Body.String())
	t.Logf("first refusal layer=Console ACUMemValidateCall status=%d input body bytes=%d", response.Code, len(body))
	require.Equal(t, int32(0), calls.Load())
}

func TestACUMemIdleConcurrentClaimsRetainUnknownReceipt(t *testing.T) {
	var calls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		calls.Add(1)
		_, _ = io.WriteString(writer, `{"unexpected":true}`)
	}))
	t.Cleanup(upstream.Close)
	engine, db := setupACUMemRelay(t, upstream.URL)
	idleFixtureOrigin(t, db)
	due := time.Now().Unix()
	scope := idleFixtureScope("101", "router", idleOperation)
	grant := idleFixtureAt(t, idleFixtureMint(t, engine, scope, memCallerA, "201"), due)
	checked := memServe(engine, idleFixtureRequest("POST", idleCheckRoute, grant, "", 0, "", scope))
	require.Equal(t, 204, checked.Code, checked.Body.String())
	start := make(chan struct{})
	finished := make(chan int, 2)
	for range 2 {
		go func() {
			<-start
			response := memServe(engine, idleFixtureRequest("POST", idleEmbedRoute, grant, idleOperation, 1, idleFirstStep, memEmbedding))
			finished <- response.Code
		}()
	}
	close(start)
	assert.ElementsMatch(t, []int{409, 502}, []int{<-finished, <-finished})
	assert.Equal(t, int32(1), calls.Load())
	var winner model.ACUMemCall
	require.NoError(t, db.Where("endpoint = ?", model.ACUMemEmbeddingEndpoint).Take(&winner).Error)
	assert.Equal(t, model.ACUMemUnknown, winner.State)
	replay := memServe(engine, idleFixtureRequest("POST", idleEmbedRoute, grant, idleOperation, 1, idleFirstStep, memEmbedding))
	assert.Equal(t, 409, replay.Code)
	assert.Contains(t, replay.Body.String(), `"state":"unknown"`)
	assert.Equal(t, winner.RequestID, replay.Header().Get(common.RequestIdKey))
	assert.Equal(t, 409, memServe(engine, idleFixtureRequest("POST", idleEmbedRoute, grant, idleOperation, 2, idleSecondStep, memEmbedding)).Code)
	assert.Equal(t, int32(1), calls.Load())
	var token model.Token
	require.NoError(t, db.First(&token, 201).Error)
	assert.Zero(t, token.UsedQuota)
	assert.Equal(t, memBank, token.RemainQuota)
}
