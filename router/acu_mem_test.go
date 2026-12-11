package router

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/controller"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

const (
	memServiceKey            = "synthetic-mem-service-fixture-secret"
	memCallerA               = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	memCallerB               = "BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB"
	memCallerSecondToken     = "CCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCC"
	memCallerLimited         = "DDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDD"
	memCallerIPRestricted    = "EEEEEEEEEEEEEEEEEEEEEEEEEEEEEEEEEEEEEEEEEEEEEEEE"
	memCallerGroupRestricted = "FFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFF"
	memDashboardA            = "a1111111111111111111111111111111"
	memDashboardB            = "b2222222222222222222222222222222"
	memBank                  = 1000000
	memEmbedding             = `{"model":"text-embedding-3-small","input":"synthetic"}`
	memChat                  = `{"model":"fixture-chat","messages":[{"role":"user","content":"hello"}],"stream":false}`
)

func memKey(number int) string {
	return fmt.Sprintf("00000000-0000-4000-8000-%012d", number)
}

func setupACUMemRelay(t *testing.T, baseURL string) (*gin.Engine, *gorm.DB) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	previousDB, previousLog := model.DB, model.LOG_DB
	previousMainType, previousLogType := common.MainDatabaseType(), common.LogDatabaseType()
	previousMaster, previousPath := common.IsMasterNode, common.SQLitePath
	previousLogEnabled, previousRedis, previousBatch := common.LogConsumeEnabled, common.RedisEnabled, common.BatchUpdateEnabled
	previousCache, previousDebug, previousRetry := common.MemoryCacheEnabled, common.DebugEnabled, common.RetryTimes
	previousPreConsume := common.PreConsumedQuota
	previousRate := setting.ModelRequestRateLimitEnabled
	previousRatios := ratio_setting.ModelRatio2JSONString()
	t.Cleanup(func() {
		model.DB, model.LOG_DB = previousDB, previousLog
		common.SetDatabaseTypes(previousMainType, previousLogType)
		common.IsMasterNode, common.SQLitePath = previousMaster, previousPath
		common.LogConsumeEnabled, common.RedisEnabled, common.BatchUpdateEnabled = previousLogEnabled, previousRedis, previousBatch
		common.MemoryCacheEnabled, common.DebugEnabled, common.RetryTimes = previousCache, previousDebug, previousRetry
		common.PreConsumedQuota = previousPreConsume
		setting.ModelRequestRateLimitEnabled = previousRate
		_ = ratio_setting.UpdateModelRatioByJSONString(previousRatios)
	})
	common.LogConsumeEnabled, common.RedisEnabled, common.BatchUpdateEnabled = true, false, false
	common.MemoryCacheEnabled, common.DebugEnabled, common.RetryTimes = false, false, 3
	common.PreConsumedQuota = 10
	setting.ModelRequestRateLimitEnabled = false
	dsn := os.Getenv("ACU_MEM_CONSOLE_TEST_DATABASE_URL")
	if dsn == "" {
		dsn = "local"
	} else {
		fixture, err := url.Parse(dsn)
		require.NoError(t, err)
		require.Equal(t, "postgres", fixture.Scheme)
		require.Contains(t, []string{"127.0.0.1", "::1"}, fixture.Hostname())
	}
	t.Setenv("SQL_DSN", dsn)
	t.Setenv("LOG_SQL_DSN", "")
	t.Setenv("ACU_MEM_SERVICE_KEY", memServiceKey)
	t.Setenv("ACU_MEM_SERVICE_PEER_IP", "")
	t.Setenv("ACU_MEM_CHAT_MODEL", "fixture-chat")
	t.Setenv("ACU_MEM_EMBEDDING_MODEL", "text-embedding-3-small")
	t.Setenv("ACU_MEM_EMBEDDING_DIMENSIONS", "2")
	t.Setenv("ACU_TRUSTED_IDENTITY_SECRET", "synthetic-router-fixture-secret")
	t.Setenv("ACU_ROUTER_RELAY_URL", baseURL)
	common.IsMasterNode = false
	common.SQLitePath = filepath.Join(t.TempDir(), "acu-mem.sqlite")
	require.NoError(t, model.InitDB())
	db := model.DB.Session(&gorm.Session{Logger: logger.Discard})
	model.DB, model.LOG_DB = db, db
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })
	if dsn == "local" {
		sqlDB.SetMaxOpenConns(1)
	} else {
		sqlDB.SetMaxOpenConns(8)
		schema := fmt.Sprintf("acu_mem_test_%d", time.Now().UnixNano())
		require.NoError(t, db.Exec("CREATE SCHEMA "+schema).Error)
		adminDB := db
		t.Cleanup(func() { require.NoError(t, adminDB.Exec("DROP SCHEMA "+schema+" CASCADE").Error) })
		parsed, err := url.Parse(dsn)
		require.NoError(t, err)
		query := parsed.Query()
		query.Set("search_path", schema)
		parsed.RawQuery = query.Encode()
		t.Setenv("SQL_DSN", parsed.String())
		require.NoError(t, model.InitDB())
		db = model.DB.Session(&gorm.Session{Logger: logger.Discard})
		model.DB, model.LOG_DB = db, db
		fixtureDB, err := db.DB()
		require.NoError(t, err)
		fixtureDB.SetMaxOpenConns(8)
		t.Cleanup(func() { _ = fixtureDB.Close() })
	}
	require.NoError(t, db.AutoMigrate(&model.User{}, &model.Token{}, &model.Channel{}, &model.Ability{}, &model.Log{}, &model.UserSubscription{}, &model.ACUMemCall{}, &model.ACUUsageFinalize{}))
	require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(`{"text-embedding-3-small":1}`))
	for _, user := range []model.User{
		{Id: 101, Username: "caller-a", AffCode: "acma", Group: "default", Quota: memBank, Status: common.UserStatusEnabled},
		{Id: 102, Username: "caller-b", AffCode: "acmb", Group: "default", Quota: memBank, Status: common.UserStatusEnabled},
	} {
		user.Role = common.RoleCommonUser
		if user.Id == 101 {
			user.SetAccessToken(memDashboardA)
		} else {
			user.SetAccessToken(memDashboardB)
		}
		require.NoError(t, db.Create(&user).Error)
	}
	ipLimit := "192.0.2.77"
	for _, token := range []model.Token{
		{Id: 201, UserId: 101, Key: memCallerA, Name: "token-a"},
		{Id: 202, UserId: 102, Key: memCallerB, Name: "token-b"},
		{Id: 203, UserId: 101, Key: memCallerSecondToken, Name: "token-a-2"},
		{Id: 204, UserId: 101, Key: memCallerLimited, ModelLimitsEnabled: true, ModelLimits: "another-model"},
		{Id: 205, UserId: 101, Key: memCallerIPRestricted, AllowIps: &ipLimit},
		{Id: 206, UserId: 101, Key: memCallerGroupRestricted, Group: "unavailable"},
	} {
		token.Status, token.ExpiredTime, token.RemainQuota = common.TokenStatusEnabled, -1, memBank
		require.NoError(t, db.Create(&token).Error)
	}
	routerTag := constant.ChannelTagACURouter
	for _, channel := range []model.Channel{
		{Id: 301, Type: constant.ChannelTypeOpenAI, Name: "embedding-fixture", Key: "synthetic-upstream-embedding", BaseURL: &baseURL, Models: "text-embedding-3-small", Group: "default"},
		{Id: 302, Type: constant.ChannelTypeOpenAI, Name: "router-fixture", Key: "synthetic-upstream-router", BaseURL: &baseURL, Models: "fixture-chat", Group: "default", Tag: &routerTag},
	} {
		channel.Status = common.ChannelStatusEnabled
		require.NoError(t, db.Create(&channel).Error)
		require.NoError(t, channel.AddAbilities(nil))
	}
	service.InitHttpClient()
	engine := gin.New()
	require.NoError(t, engine.SetTrustedProxies(nil))
	engine.Use(middleware.RequestId())
	SetRelayRouter(engine)
	SetACUInternalRouter(engine)
	engine.GET("/api/log/self", middleware.UserAuth(), controller.GetUserLogs)
	return engine, db
}

func memRequest(method, path, caller, key, body string) *http.Request {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.RemoteAddr = "127.0.0.1:12345"
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-ACU-Mem-Service-Key", memServiceKey)
	if caller != "" {
		req.Header.Set("Authorization", "Bearer sk-"+caller)
	}
	if key != "" {
		req.Header.Set("Idempotency-Key", key)
	}
	return req
}

func memServe(engine *gin.Engine, req *http.Request) *httptest.ResponseRecorder {
	response := httptest.NewRecorder()
	engine.ServeHTTP(response, req)
	return response
}

type lostEmbeddingResponse struct {
	*httptest.ResponseRecorder
}

func (writer lostEmbeddingResponse) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }

func captureEmbeddingTimingLines(t *testing.T) func() []string {
	t.Helper()
	output := new(bytes.Buffer)
	common.LogWriterMu.Lock()
	previousWriter := gin.DefaultWriter
	gin.DefaultWriter = output
	common.LogWriterMu.Unlock()
	t.Cleanup(func() {
		common.LogWriterMu.Lock()
		gin.DefaultWriter = previousWriter
		common.LogWriterMu.Unlock()
	})
	return func() []string {
		common.LogWriterMu.Lock()
		defer common.LogWriterMu.Unlock()
		var timingLines []string
		for _, line := range strings.Split(output.String(), "\n") {
			if strings.Contains(line, "acu_mem_embedding_timing") {
				timingLines = append(timingLines, line)
			}
		}
		return timingLines
	}
}

func TestACUMemEmbeddingTimingKeepsReceiptAndSecretsPrivate(t *testing.T) {
	var upstreamCalls atomic.Int32
	const reply = `{"object":"list","data":[{"index":0,"embedding":[0.12345,0.23456]}],"model":"provider-embedding-actual","usage":{"prompt_tokens":7,"total_tokens":7}}`
	upstream := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		upstreamCalls.Add(1)
		writer.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(writer, reply)
	}))
	t.Cleanup(upstream.Close)
	engine, db := setupACUMemRelay(t, upstream.URL)
	timingLines := captureEmbeddingTimingLines(t)
	const input = `{"model":"text-embedding-3-small","input":"private-synthetic-input"}`
	postPath := middleware.ACUMemIngressPrefix + "/embeddings"
	response := memServe(engine, memRequest(http.MethodPost, postPath, memCallerA, memKey(1), input))
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	assert.JSONEq(t, reply, response.Body.String())
	replayed := memServe(engine, memRequest(http.MethodPost, postPath, memCallerA, memKey(1), input))
	require.Equal(t, http.StatusConflict, replayed.Code)
	assert.Contains(t, replayed.Body.String(), `"state":"completed"`)
	assert.Equal(t, int32(1), upstreamCalls.Load())
	ordinary := memServe(engine, memRequest(http.MethodPost, "/v1/embeddings", memCallerB, "", input))
	require.Equal(t, http.StatusOK, ordinary.Code, ordinary.Body.String())
	assert.Equal(t, int32(2), upstreamCalls.Load())
	var settled int64
	require.NoError(t, db.Model(&model.Log{}).Where("request_id = ? AND type = ?", response.Header().Get(common.RequestIdKey), model.LogTypeConsume).Count(&settled).Error)
	assert.EqualValues(t, 1, settled)
	lines := timingLines()
	require.Len(t, lines, 1)
	assert.Contains(t, lines[0], response.Header().Get(common.RequestIdKey))
	assert.Regexp(t, `acu_mem_embedding_timing channel_id=\d+ connection=(new|reused) connection_acquire_ms=\d+ request_written=true first_byte_seen=true wait_first_byte_ms=\d+ http_headers_ms=\d+ read_body_ms=\d+ settlement_ms=\d+`, lines[0])
	for _, secret := range []string{upstream.URL, memCallerA, memServiceKey, memKey(1), "private-synthetic-input", "0.12345"} {
		assert.NotContains(t, lines[0], secret)
	}
}

func TestACUMemEmbeddingTimingOnUndispatchedAndLostUpstream(t *testing.T) {
	var upstreamCalls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		upstreamCalls.Add(1)
		_, _ = io.Copy(io.Discard, request.Body)
		conn, _, err := writer.(http.Hijacker).Hijack()
		if assert.NoError(t, err) {
			_ = conn.Close()
		}
	}))
	t.Cleanup(upstream.Close)
	engine, db := setupACUMemRelay(t, upstream.URL)
	timingLines := captureEmbeddingTimingLines(t)
	postPath := middleware.ACUMemIngressPrefix + "/embeddings"
	require.NoError(t, db.Model(&model.User{}).Where("id = ?", 101).Update("quota", 0).Error)
	denied := memServe(engine, memRequest(http.MethodPost, postPath, memCallerA, memKey(1), memEmbedding))
	require.Equal(t, http.StatusForbidden, denied.Code, denied.Body.String())
	assert.Zero(t, upstreamCalls.Load())
	require.NoError(t, db.Model(&model.User{}).Where("id = ?", 101).Update("quota", memBank).Error)
	failed := memServe(engine, memRequest(http.MethodPost, postPath, memCallerA, memKey(2), memEmbedding))
	require.Equal(t, http.StatusInternalServerError, failed.Code, failed.Body.String())
	assert.NotContains(t, failed.Body.String(), upstream.URL)
	replay := memServe(engine, memRequest(http.MethodPost, postPath, memCallerA, memKey(2), memEmbedding))
	require.Equal(t, http.StatusConflict, replay.Code)
	assert.Contains(t, replay.Body.String(), `"state":"unknown"`)
	assert.Equal(t, int32(1), upstreamCalls.Load())
	var settled int64
	require.NoError(t, db.Model(&model.Log{}).Where("type = ?", model.LogTypeConsume).Count(&settled).Error)
	assert.Zero(t, settled)
	lines := timingLines()
	require.Len(t, lines, 2)
	assert.Contains(t, lines[0], "connection=unavailable connection_acquire_ms=-1 request_written=false first_byte_seen=false wait_first_byte_ms=-1 http_headers_ms=-1 read_body_ms=-1 settlement_ms=-1")
	assert.Regexp(t, `connection=(new|reused) connection_acquire_ms=\d+ request_written=true first_byte_seen=false wait_first_byte_ms=-1 http_headers_ms=\d+ read_body_ms=-1 settlement_ms=-1`, lines[1])
	assert.NotContains(t, lines[1], upstream.URL)
}

func TestACUMemEmbeddingReceiptAndCallerBinding(t *testing.T) {
	var upstreamCalls atomic.Int32
	entered, release := make(chan struct{}), make(chan struct{})
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/v1/embeddings", r.URL.Path)
		assert.Equal(t, "Bearer synthetic-upstream-embedding", r.Header.Get("Authorization"))
		callCount := upstreamCalls.Add(1)
		if callCount <= 2 {
			for _, header := range []string{"X-ACU-Mem-Service-Key", "X-ACU-Source", "Idempotency-Key", "X-ACU-NewAPI-User-ID"} {
				assert.Empty(t, r.Header.Get(header))
			}
		}
		if callCount == 1 {
			close(entered)
			<-release
		}
		w.Header().Set("Cache-Control", "public")
		w.Header().Set(common.RequestIdKey, "upstream-embedding-id")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"object":"list","data":[{"object":"embedding","index":0,"embedding":[0.1,0.2]}],"model":"provider-embedding-actual","usage":{"prompt_tokens":7,"total_tokens":7}}`))
	}))
	t.Cleanup(upstream.Close)
	engine, db := setupACUMemRelay(t, upstream.URL)
	postPath, statusPath := middleware.ACUMemIngressPrefix+"/embeddings", middleware.ACUMemIngressPrefix+"/model-calls/"+memKey(1)
	first := memRequest(http.MethodPost, postPath, memCallerA, memKey(1), memEmbedding)
	first.Header.Set("X-ACU-Source", "spoofed")
	first.Header.Set("X-ACU-NewAPI-User-ID", "102")
	first.Header.Set("X-ACU-Judge-Enabled", "true")
	first.Header.Set("Sec-WebSocket-Protocol", "openai-insecure-api-key.sk-"+memCallerB)
	discarded := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		writer := lostEmbeddingResponse{httptest.NewRecorder()}
		engine.ServeHTTP(writer, first)
		discarded <- writer.ResponseRecorder
	}()
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}()
	select {
	case <-entered:
	case response := <-discarded:
		t.Fatalf("first request failed before dispatch: %d %s", response.Code, response.Body)
	case <-time.After(5 * time.Second):
		t.Fatal("embedding provider was not reached")
	}
	duplicate := memServe(engine, memRequest(http.MethodPost, postPath, memCallerA, memKey(1), memEmbedding))
	require.Equal(t, http.StatusConflict, duplicate.Code, duplicate.Body.String())
	require.Contains(t, duplicate.Body.String(), `"state":"unknown"`)
	assert.Equal(t, int32(1), upstreamCalls.Load())
	close(release)
	response := <-discarded
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	require.Equal(t, "no-store", response.Header().Get("Cache-Control"))
	require.Empty(t, response.Body.String())
	requestID := duplicate.Header().Get(common.RequestIdKey)
	require.Equal(t, requestID, response.Header().Get(common.RequestIdKey))
	require.NotEqual(t, "upstream-embedding-id", requestID)
	for _, retry := range []*http.Request{
		memRequest(http.MethodGet, statusPath, memCallerA, "", ""),
		memRequest(http.MethodPost, postPath, memCallerA, memKey(1), memEmbedding),
	} {
		receipt := memServe(engine, retry)
		assert.Contains(t, receipt.Body.String(), `"state":"completed"`)
		assert.Contains(t, receipt.Body.String(), `"result_available":false`)
		assert.Equal(t, requestID, receipt.Header().Get(common.RequestIdKey))
	}
	for _, mismatch := range []*http.Request{
		memRequest(http.MethodPost, postPath, memCallerA, memKey(1), memEmbedding+" "),
		memRequest(http.MethodPost, postPath, memCallerSecondToken, memKey(1), memEmbedding),
		memRequest(http.MethodPost, middleware.ACUMemIngressPrefix+"/chat/completions", memCallerA, memKey(1), memChat),
	} {
		conflict := memServe(engine, mismatch)
		assert.Equal(t, http.StatusConflict, conflict.Code, conflict.Body.String())
		assert.NotContains(t, conflict.Body.String(), requestID)
	}
	for _, caller := range []string{memCallerB, memCallerSecondToken} {
		assert.Equal(t, http.StatusNotFound, memServe(engine, memRequest(http.MethodGet, statusPath, caller, "", "")).Code)
	}
	assert.Equal(t, int32(1), upstreamCalls.Load())
	verifyACUMemCharge(t, db, 101, 201, "token-a", requestID, "text-embedding-3-small", "provider-embedding-actual", 7, 0, 7)
	verifyMemDashboardLog(t, engine, requestID, memDashboardA, memDashboardB, "provider-embedding-actual", 7)
	second := memServe(engine, memRequest(http.MethodPost, postPath, memCallerB, memKey(1), memEmbedding))
	require.Equal(t, http.StatusOK, second.Code, second.Body.String())
	require.Contains(t, second.Body.String(), `"embedding":[0.1,0.2]`)
	assert.NotEqual(t, requestID, second.Header().Get(common.RequestIdKey))
	assert.Equal(t, int32(2), upstreamCalls.Load())
	verifyACUMemCharge(t, db, 102, 202, "token-b", second.Header().Get(common.RequestIdKey), "text-embedding-3-small", "provider-embedding-actual", 7, 0, 7)
	assert.NoError(t, db.Model(&model.Token{}).Where("id = ?", 201).Updates(map[string]interface{}{"remain_quota": 0, "status": common.TokenStatusExhausted}).Error)
	assert.Equal(t, http.StatusOK, memServe(engine, memRequest(http.MethodGet, statusPath, memCallerA, "", "")).Code)
	assert.Equal(t, http.StatusUnauthorized, memServe(engine, memRequest(http.MethodPost, postPath, memCallerA, memKey(1), memEmbedding)).Code)
	publicRequest := memRequest(http.MethodPost, "/v1/embeddings", memCallerB, "", memEmbedding)
	publicRequest.Header.Set("X-ACU-Source", "acu-mem")
	publicResponse := memServe(engine, publicRequest)
	require.Equal(t, http.StatusOK, publicResponse.Code, publicResponse.Body.String())
	publicLogs, total, err := model.GetUserLogs(102, model.LogTypeConsume, 0, 0, "", "", 0, 10, "", publicResponse.Header().Get(common.RequestIdKey), "")
	require.NoError(t, err)
	require.Equal(t, int64(1), total)
	require.Len(t, publicLogs, 1)
	assert.NotContains(t, publicLogs[0].Other, `"source":"acu-mem"`)
	assert.Equal(t, 7, publicLogs[0].Quota)
}

func verifyACUMemCharge(t *testing.T, db *gorm.DB, userID, tokenID int, tokenName, requestID, billedModel, actualModel string, input, output, quota int) {
	t.Helper()
	var user model.User
	var token model.Token
	require.NoError(t, db.First(&user, userID).Error)
	require.NoError(t, db.First(&token, tokenID).Error)
	assert.Equal(t, memBank-quota, user.Quota)
	assert.Equal(t, memBank-quota, token.RemainQuota)
	assert.Equal(t, quota, token.UsedQuota)
	logs, total, err := model.GetUserLogs(userID, model.LogTypeConsume, 0, 0, "", "", 0, 10, "", requestID, "")
	require.NoError(t, err)
	require.Equal(t, int64(1), total)
	require.Len(t, logs, 1)
	entry := logs[0]
	assert.Equal(t, tokenID, entry.TokenId)
	assert.Equal(t, tokenName, entry.TokenName)
	assert.Equal(t, billedModel, entry.ModelName)
	assert.Equal(t, input, entry.PromptTokens)
	assert.Equal(t, output, entry.CompletionTokens)
	assert.Equal(t, quota, entry.Quota)
	assert.Contains(t, entry.Content, "acu-mem")
	var other map[string]interface{}
	require.NoError(t, common.UnmarshalJsonStr(entry.Other, &other))
	assert.Equal(t, "acu-mem", other["source"])
	if actualModel != billedModel {
		assert.Equal(t, actualModel, other["actual_model"])
	}
}

func verifyMemDashboardLog(t *testing.T, engine *gin.Engine, requestID, bearer, otherBearer, actualModel string, usage int) {
	t.Helper()
	for _, access := range []struct {
		bearer string
		count  int
	}{{bearer, 1}, {otherBearer, 0}} {
		req := httptest.NewRequest(http.MethodGet, "/api/log/self?type=2&request_id="+requestID, nil)
		req.Header.Set("Authorization", "Bearer "+access.bearer)
		response := memServe(engine, req)
		require.Equal(t, 200, response.Code, response.Body.String())
		var result struct {
			Success bool `json:"success"`
			Data    struct {
				Items []model.Log `json:"items"`
			} `json:"data"`
		}
		require.NoError(t, common.Unmarshal(response.Body.Bytes(), &result))
		require.True(t, result.Success, response.Body.String())
		require.Len(t, result.Data.Items, access.count)
		if access.count == 1 {
			row := result.Data.Items[0]
			require.Positive(t, row.Quota)
			require.Equal(t, usage, row.PromptTokens)
			require.NotEmpty(t, row.TokenName)
			require.Contains(t, row.Other, `"source":"acu-mem"`)
			require.Contains(t, row.ModelName+row.Other, actualModel)
		}
	}
}

func TestACUMemAuthorizationAndAmbiguousEmbeddings(t *testing.T) {
	var requests atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.URL.Path == "/redirected" {
			t.Error("embedding redirect was followed")
			return
		}
		http.Redirect(w, r, "/redirected", http.StatusTemporaryRedirect)
	}))
	t.Cleanup(upstream.Close)
	engine, db := setupACUMemRelay(t, upstream.URL)
	path := middleware.ACUMemIngressPrefix + "/embeddings"
	statusPath := middleware.ACUMemIngressPrefix + "/model-calls/" + memKey(2)
	for _, fixture := range []struct {
		name, caller, body string
		setup              func(*http.Request)
		status             int
	}{
		{"service key required", memCallerA, memEmbedding, func(r *http.Request) { r.Header.Del("X-ACU-Mem-Service-Key") }, 404},
		{"caller required", "", memEmbedding, nil, 401},
		{"unknown caller", strings.Repeat("x", 48), memEmbedding, nil, 401},
		{"exact caller spelling", strings.ToLower(memCallerA), memEmbedding, nil, 401},
		{"ambiguous caller", memCallerA, memEmbedding, func(r *http.Request) { r.Header.Add("Authorization", "Bearer "+memCallerB) }, 401},
		{"admin suffix", memCallerA + "-301", memEmbedding, nil, 401},
		{"untrusted peer", memCallerA, memEmbedding, func(r *http.Request) { r.RemoteAddr = "192.0.2.10:12345"; r.Header.Set("X-Forwarded-For", "127.0.0.1") }, 404},
		{"token IP limit", memCallerIPRestricted, memEmbedding, func(r *http.Request) { r.Header.Set("X-Forwarded-For", "192.0.2.77") }, 403},
		{"token model limit", memCallerLimited, memEmbedding, nil, 403},
		{"token group limit", memCallerGroupRestricted, memEmbedding, nil, 403},
		{"fixed model", memCallerA, `{"model":"another-model","input":"synthetic"}`, nil, 400},
		{"invalid dimensions", memCallerA, `{"model":"text-embedding-3-small","input":"synthetic","dimensions":0}`, nil, 400},
		{"request body policy", memCallerA, `{"model":"text-embedding-3-small","input":"synthetic","source":"acu-mem","user_id":102,"judge":true}`, nil, 400},
		{"ambiguous model", memCallerA, `{"model":"text-embedding-3-small","model":"different","input":"synthetic"}`, nil, 400},
		{"query", memCallerA, memEmbedding, func(r *http.Request) { r.URL.RawQuery = "source=acu-mem" }, 400},
		{"call key required", memCallerA, memEmbedding, func(r *http.Request) { r.Header.Del("Idempotency-Key") }, 400},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			req := memRequest(http.MethodPost, path, fixture.caller, memKey(2), fixture.body)
			if fixture.setup != nil {
				fixture.setup(req)
			}
			response := memServe(engine, req)
			require.Equal(t, fixture.status, response.Code, response.Body.String())
			assert.NotContains(t, response.Body.String(), memCallerA)
			assert.NotContains(t, response.Body.String(), memServiceKey)
		})
	}
	assert.Equal(t, int32(0), requests.Load())
	assert.Equal(t, 404, memServe(engine, memRequest(http.MethodPost, middleware.ACUMemIngressPrefix+"/responses", memCallerA, memKey(2), memEmbedding)).Code)
	assert.Equal(t, 404, memServe(engine, memRequest(http.MethodGet, statusPath, memCallerA, "", "")).Code)
	t.Setenv("ACU_MEM_SERVICE_KEY", "")
	assert.Equal(t, 404, memServe(engine, memRequest(http.MethodPost, path, memCallerA, memKey(2), memEmbedding)).Code)
	t.Setenv("ACU_MEM_SERVICE_KEY", memServiceKey)
	common.BatchUpdateEnabled = true
	assert.Equal(t, 503, memServe(engine, memRequest(http.MethodPost, path, memCallerA, memKey(2), memEmbedding)).Code)
	common.BatchUpdateEnabled = false
	assert.NoError(t, db.Model(&model.User{}).Where("id = ?", 101).Update("quota", 0).Error)
	assert.Equal(t, 403, memServe(engine, memRequest(http.MethodPost, path, memCallerA, memKey(3), memEmbedding)).Code)
	assert.Equal(t, int32(0), requests.Load())
	assert.NoError(t, db.Model(&model.User{}).Where("id = ?", 101).Update("quota", memBank).Error)
	response := memServe(engine, memRequest(http.MethodPost, path, memCallerA, memKey(2), memEmbedding))
	assert.GreaterOrEqual(t, response.Code, 400, response.Body.String())
	assert.Empty(t, response.Header().Get("Location"))
	assert.Equal(t, int32(1), requests.Load())
	receipt := memServe(engine, memRequest(http.MethodGet, statusPath, memCallerA, "", ""))
	require.Equal(t, 200, receipt.Code, receipt.Body.String())
	assert.Contains(t, receipt.Body.String(), `"state":"unknown"`)
	response = memServe(engine, memRequest(http.MethodPost, path, memCallerA, memKey(2), memEmbedding))
	assert.Equal(t, 409, response.Code, response.Body.String())
	assert.Contains(t, response.Body.String(), `"state":"unknown"`)
	assert.Equal(t, int32(1), requests.Load())
}

func TestACUMemEmbeddingPriceGate(t *testing.T) {
	var calls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusBadGateway)
	}))
	t.Cleanup(upstream.Close)
	engine, db := setupACUMemRelay(t, upstream.URL)
	previousGroups := ratio_setting.GroupRatio2JSONString()
	previousPrices := ratio_setting.ModelPrice2JSONString()
	t.Cleanup(func() {
		_ = ratio_setting.UpdateGroupRatioByJSONString(previousGroups)
		_ = ratio_setting.UpdateModelPriceByJSONString(previousPrices)
	})
	for index, fixture := range []struct {
		name, ratios, groups, prices string
	}{
		{"missing ratio", `{}`, `{"default":1}`, `{}`},
		{"zero model ratio", `{"text-embedding-3-small":0}`, `{"default":1}`, `{}`},
		{"negative model ratio", `{"text-embedding-3-small":-1}`, `{"default":1}`, `{}`},
		{"overflowing price", `{"text-embedding-3-small":1e300}`, `{"default":1e20}`, `{}`},
		{"free group", `{"text-embedding-3-small":1}`, `{"default":0}`, `{}`},
		{"missing group", `{"text-embedding-3-small":1}`, `{}`, `{}`},
		{"flat price", `{"text-embedding-3-small":1}`, `{"default":1}`, `{"text-embedding-3-small":0.01}`},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(fixture.ratios))
			require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(fixture.groups))
			require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(fixture.prices))
			path := middleware.ACUMemIngressPrefix + "/embeddings"
			response := memServe(engine, memRequest(http.MethodPost, path, memCallerA, memKey(40+index), memEmbedding))
			require.GreaterOrEqual(t, response.Code, 400, response.Body.String())
			assert.Zero(t, calls.Load())
			var user model.User
			require.NoError(t, db.First(&user, 101).Error)
			assert.Equal(t, memBank, user.Quota)
			var token model.Token
			require.NoError(t, db.First(&token, 201).Error)
			assert.Equal(t, memBank, token.RemainQuota)
		})
	}
}

func TestACUMemEmbeddingShapeBeforeCharge(t *testing.T) {
	var calls atomic.Int32
	data := atomic.Value{}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		_, _ = fmt.Fprintf(w, `{"model":"fixture-vectors","usage":{"prompt_tokens":7,"total_tokens":7},"data":%s}`, data.Load().(string))
	}))
	t.Cleanup(upstream.Close)
	engine, db := setupACUMemRelay(t, upstream.URL)
	const startingQuota = 50
	require.NoError(t, db.Model(&model.User{}).Where("id = ?", 101).Update("quota", startingQuota).Error)
	require.NoError(t, db.Model(&model.Token{}).Where("id = ?", 201).Update("remain_quota", startingQuota).Error)
	path := middleware.ACUMemIngressPrefix + "/embeddings"
	for index, fixture := range []struct{ name, request, response string }{
		{"wrong vector count", `{"model":"text-embedding-3-small","input":["one","two"]}`, `[{"index":0,"embedding":[0.1,0.2]}]`},
		{"wrong default dimension", memEmbedding, `[{"index":0,"embedding":[0.1]}]`},
		{"wrong explicit dimension", `{"model":"text-embedding-3-small","input":"one","dimensions":3}`, `[{"index":0,"embedding":[0.1,0.2]}]`},
		{"missing index", memEmbedding, `[{"embedding":[0.1,0.2]}]`},
		{"duplicate indices", `{"model":"text-embedding-3-small","input":["one","two"]}`, `[{"index":0,"embedding":[0.1,0.2]},{"index":0,"embedding":[0.3,0.4]}]`},
		{"invalid coordinate", memEmbedding, `[{"index":0,"embedding":[0.1,null]}]`},
		{"overflowing float32 coordinate", memEmbedding, `[{"index":0,"embedding":[0.1,1e100]}]`},
		{"invalid base64 dimension", `{"model":"text-embedding-3-small","input":"one","encoding_format":"base64"}`, `[{"index":0,"embedding":"AAAAAA=="}]`},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			data.Store(fixture.response)
			key := memKey(50 + index)
			response := memServe(engine, memRequest(http.MethodPost, path, memCallerA, key, fixture.request))
			require.Equal(t, 502, response.Code, response.Body.String())
			assert.NotContains(t, response.Body.String(), `"data"`)
			require.Eventually(t, func() bool {
				var user model.User
				var token model.Token
				return db.First(&user, 101).Error == nil && db.First(&token, 201).Error == nil &&
					user.Quota == startingQuota && token.RemainQuota == startingQuota
			}, time.Second, 10*time.Millisecond)
			var count int64
			require.NoError(t, db.Model(&model.Log{}).Where("type = ?", model.LogTypeConsume).Count(&count).Error)
			assert.Zero(t, count)
			receipt := memServe(engine, memRequest(http.MethodGet, middleware.ACUMemIngressPrefix+"/model-calls/"+key, memCallerA, "", ""))
			assert.Contains(t, receipt.Body.String(), `"state":"unknown"`)
			assert.Equal(t, 409, memServe(engine, memRequest(http.MethodPost, path, memCallerA, key, fixture.request)).Code)
			assert.Equal(t, int32(index+1), calls.Load())
		})
	}
}

func TestACUMemEmbeddingLogFailureRetainsClaim(t *testing.T) {
	var calls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		_, _ = io.WriteString(w, `{"model":"fixture-vectors","usage":{"prompt_tokens":7,"total_tokens":7},"data":[{"index":0,"embedding":[0.1,0.2]}]}`)
	}))
	t.Cleanup(upstream.Close)
	engine, db := setupACUMemRelay(t, upstream.URL)
	require.NoError(t, db.Callback().Create().Before("gorm:create").Register("acu_mem_fixture:reject_consume_log", func(tx *gorm.DB) {
		if row, ok := tx.Statement.Dest.(*model.Log); ok && row.Type == model.LogTypeConsume {
			_ = tx.AddError(errors.New("fixture log write failure"))
		}
	}))
	key := memKey(70)
	path := middleware.ACUMemIngressPrefix + "/embeddings"
	response := memServe(engine, memRequest(http.MethodPost, path, memCallerA, key, memEmbedding))
	require.Equal(t, 502, response.Code, response.Body.String())
	var user model.User
	var token model.Token
	require.NoError(t, db.First(&user, 101).Error)
	require.NoError(t, db.First(&token, 201).Error)
	assert.Equal(t, memBank, user.Quota)
	assert.Zero(t, user.UsedQuota)
	assert.Zero(t, user.RequestCount)
	assert.Equal(t, memBank, token.RemainQuota)
	assert.Zero(t, token.UsedQuota)
	var channel model.Channel
	require.NoError(t, db.First(&channel, 301).Error)
	assert.Zero(t, channel.UsedQuota)
	var count int64
	require.NoError(t, db.Model(&model.Log{}).Where("type = ?", model.LogTypeConsume).Count(&count).Error)
	assert.Zero(t, count)
	assert.Equal(t, 409, memServe(engine, memRequest(http.MethodPost, path, memCallerA, key, memEmbedding)).Code)
	receipt := memServe(engine, memRequest(http.MethodGet, middleware.ACUMemIngressPrefix+"/model-calls/"+key, memCallerA, "", ""))
	assert.Contains(t, receipt.Body.String(), `"state":"unknown"`)
	assert.Equal(t, int32(1), calls.Load())
}

func TestACUMemConcurrentEmbeddingsUseOneTokenBalance(t *testing.T) {
	entered := make(chan struct{}, 2)
	release := make(chan struct{})
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		entered <- struct{}{}
		<-release
		_, _ = io.WriteString(w, `{"model":"fixture-vectors","usage":{"prompt_tokens":30,"total_tokens":30},"data":[{"index":0,"embedding":[0.1,0.2]}]}`)
	}))
	t.Cleanup(upstream.Close)
	defer close(release)
	engine, db := setupACUMemRelay(t, upstream.URL)
	require.NoError(t, db.Model(&model.Token{}).Where("id = ?", 201).Update("remain_quota", 50).Error)
	path := middleware.ACUMemIngressPrefix + "/embeddings"
	results := make(chan int, 2)
	for _, key := range []string{memKey(73), memKey(74)} {
		go func() {
			results <- memServe(engine, memRequest(http.MethodPost, path, memCallerA, key, memEmbedding)).Code
		}()
	}
	for range 2 {
		select {
		case <-entered:
		case code := <-results:
			t.Fatalf("request returned %d before both concurrent calls reached the provider", code)
		case <-time.After(5 * time.Second):
			t.Fatal("requests did not both reach the provider")
		}
	}
	for range 2 {
		release <- struct{}{}
	}
	assert.ElementsMatch(t, []int{200, 502}, []int{<-results, <-results})
	var token model.Token
	require.NoError(t, db.First(&token, 201).Error)
	assert.Equal(t, 20, token.RemainQuota)
	assert.Equal(t, 30, token.UsedQuota)
	var logs []model.Log
	require.NoError(t, db.Where("token_id = ? AND type = ?", 201, model.LogTypeConsume).Find(&logs).Error)
	require.Len(t, logs, 1)
	assert.Equal(t, 30, logs[0].Quota)
	var claims []model.ACUMemCall
	require.NoError(t, db.Order("key").Find(&claims).Error)
	require.Len(t, claims, 2)
	assert.ElementsMatch(t, []string{model.ACUMemUnknown, model.ACUMemCompleted}, []string{claims[0].State, claims[1].State})
	for _, claim := range claims {
		assert.Equal(t, 409, memServe(engine, memRequest(http.MethodPost, path, memCallerA, claim.Key, memEmbedding)).Code)
	}
	assert.Empty(t, entered)
}

func TestACUMemEmbeddingDoesNotChargeBeyondTokenQuota(t *testing.T) {
	var calls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		_, _ = io.WriteString(w, `{"model":"fixture-vectors","usage":{"prompt_tokens":500,"total_tokens":500},"data":[{"index":0,"embedding":[0.1,0.2]}]}`)
	}))
	t.Cleanup(upstream.Close)
	engine, db := setupACUMemRelay(t, upstream.URL)
	const tokenBudget = 50
	require.NoError(t, db.Model(&model.Token{}).Where("id = ?", 201).Update("remain_quota", tokenBudget).Error)
	path, key := middleware.ACUMemIngressPrefix+"/embeddings", memKey(72)
	response := memServe(engine, memRequest(http.MethodPost, path, memCallerA, key, memEmbedding))
	require.Equal(t, 502, response.Code, response.Body.String())
	require.Eventually(t, func() bool {
		var user model.User
		var token model.Token
		return db.First(&user, 101).Error == nil && db.First(&token, 201).Error == nil &&
			user.Quota == memBank && token.RemainQuota == tokenBudget
	}, time.Second, 10*time.Millisecond)
	var logs int64
	require.NoError(t, db.Model(&model.Log{}).Where("type = ?", model.LogTypeConsume).Count(&logs).Error)
	assert.Zero(t, logs)
	assert.Equal(t, 409, memServe(engine, memRequest(http.MethodPost, path, memCallerA, key, memEmbedding)).Code)
	receipt := memServe(engine, memRequest(http.MethodGet, middleware.ACUMemIngressPrefix+"/model-calls/"+key, memCallerA, "", ""))
	assert.Contains(t, receipt.Body.String(), `"state":"unknown"`)
	assert.Equal(t, int32(1), calls.Load())
}

func TestACUMemRateLimit(t *testing.T) {
	var requests atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.WriteHeader(http.StatusBadGateway)
	}))
	t.Cleanup(upstream.Close)
	engine, db := setupACUMemRelay(t, upstream.URL)
	previousCount, previousSuccess := setting.ModelRequestRateLimitCount, setting.ModelRequestRateLimitSuccessCount
	t.Cleanup(func() {
		setting.ModelRequestRateLimitCount, setting.ModelRequestRateLimitSuccessCount = previousCount, previousSuccess
	})
	setting.ModelRequestRateLimitEnabled = true
	setting.ModelRequestRateLimitCount, setting.ModelRequestRateLimitSuccessCount = 1, 10
	path := middleware.ACUMemIngressPrefix + "/embeddings"
	memServe(engine, memRequest(http.MethodPost, path, memCallerA, memKey(4), memEmbedding))
	response := memServe(engine, memRequest(http.MethodPost, path, memCallerA, memKey(5), memEmbedding))
	assert.Equal(t, 429, response.Code, response.Body.String())
	assert.Equal(t, int32(1), requests.Load())
	var count int64
	require.NoError(t, db.Model(&model.ACUMemCall{}).Count(&count).Error)
	assert.Equal(t, int64(1), count)
}

func signedMemFixtureFinalize(t *testing.T, engine *gin.Engine, report dto.ACUUsageFinalizeRequest) *httptest.ResponseRecorder {
	body, err := common.Marshal(report)
	require.NoError(t, err)
	digest := sha256.Sum256(body)
	hash := hex.EncodeToString(digest[:])
	timestamp := time.Now().UTC().Format(time.RFC3339)
	mac := hmac.New(sha256.New, []byte("synthetic-router-fixture-secret"))
	_, _ = io.WriteString(mac, timestamp+"\n"+hash)
	req := httptest.NewRequest(http.MethodPost, "/internal/acu/usage/finalize", strings.NewReader(string(body)))
	req.RemoteAddr = "127.0.0.1:12345"
	req.Header.Set("X-ACU-Timestamp", timestamp)
	req.Header.Set("X-ACU-Body-SHA256", hash)
	req.Header.Set("X-ACU-Signature", hex.EncodeToString(mac.Sum(nil)))
	return memServe(engine, req)
}

func TestACUMemSignedRootAndPrivateCompeteForSameToken(t *testing.T) {
	engine, db := setupACUMemRelay(t, "http://127.0.0.1:1")
	cost := strconv.FormatFloat(30/common.QuotaPerUnit, 'f', 10, 64)
	require.NoError(t, db.Model(&model.Token{}).Where("id = ?", 201).Update("remain_quota", 50).Error)
	root := dto.ACUUsageFinalizeRequest{
		ReportIdempotencyKey: "fixture-root", LogicalRequestID: "fixture-root", NewAPILogID: "fixture-root-log",
		NewAPIUserID: "101", NewAPITokenID: "201", ActualModel: "fixture-chat", Provider: "fixture", Channel: "fixture",
		Usage: dto.ACUUsage{InputTokens: 1}, ProviderCostUSD: cost, FinalUserCostUSD: cost,
	}
	private := root
	private.ReportIdempotencyKey, private.LogicalRequestID, private.NewAPILogID = "fixture-private", "fixture-private", "fixture-private"
	private.CostBreakdown = map[string]interface{}{"private_acu_stage": "observer"}
	start := make(chan struct{})
	responses := make(chan *httptest.ResponseRecorder, 2)
	for _, report := range []dto.ACUUsageFinalizeRequest{root, private} {
		go func() { <-start; responses <- signedMemFixtureFinalize(t, engine, report) }()
	}
	close(start)
	first, second := <-responses, <-responses
	require.ElementsMatch(t, []int{200, 409}, []int{first.Code, second.Code}, "%s\n%s", first.Body, second.Body)
	var ledger model.ACUUsageFinalize
	require.NoError(t, db.Where("token_id = ?", 201).Take(&ledger).Error)
	assert.Equal(t, 30, ledger.FinalQuota)
	winner := root
	if ledger.ReportIdempotencyKey == private.ReportIdempotencyKey {
		winner = private
	}
	replay := signedMemFixtureFinalize(t, engine, winner)
	assert.Equal(t, 200, replay.Code, replay.Body.String())
	assert.Contains(t, replay.Body.String(), `"already_processed":true`)
	var token model.Token
	require.NoError(t, db.First(&token, 201).Error)
	assert.Equal(t, 20, token.RemainQuota)
	assert.Equal(t, 30, token.UsedQuota)
	var user model.User
	require.NoError(t, db.First(&user, 101).Error)
	assert.Equal(t, memBank-30, user.Quota)
	var logCount int64
	require.NoError(t, db.Model(&model.Log{}).Where("request_id = ? AND quota = 30", winner.NewAPILogID).Count(&logCount).Error)
	assert.EqualValues(t, 1, logCount)
	for _, fixture := range []dto.ACUUsageFinalizeRequest{root, private} {
		fixture.ReportIdempotencyKey += "-tiny"
		fixture.LogicalRequestID += "-tiny"
		fixture.NewAPILogID += "-tiny"
		fixture.ProviderCostUSD, fixture.FinalUserCostUSD = "0.0000002", "0.0000002"
		response := signedMemFixtureFinalize(t, engine, fixture)
		require.Equal(t, 200, response.Code, response.Body.String())
		var tiny model.ACUUsageFinalize
		require.NoError(t, db.Where("report_idempotency_key = ?", fixture.ReportIdempotencyKey).Take(&tiny).Error)
		stored, err := decimal.NewFromString(tiny.FinalUserCostUsd)
		require.NoError(t, err)
		assert.True(t, stored.Equal(decimal.New(2, -7)), "stored price is %s", stored)
		assert.Zero(t, tiny.FinalQuota)
	}
}

func TestACUMemSignedLogRepairAfterDebit(t *testing.T) {
	engine, db := setupACUMemRelay(t, "http://127.0.0.1:1")
	var fail atomic.Bool
	fail.Store(true)
	require.NoError(t, db.Callback().Create().Before("gorm:create").Register("acu_mem_fixture:reject_signed_log", func(tx *gorm.DB) {
		if row, ok := tx.Statement.Dest.(*model.Log); fail.Load() && ok && row.Type == model.LogTypeConsume {
			_ = tx.AddError(errors.New("fixture log write failure"))
		}
	}))
	report := dto.ACUUsageFinalizeRequest{
		ReportIdempotencyKey: "fixture-repair", LogicalRequestID: "fixture-repair", NewAPILogID: "fixture-repair",
		NewAPIUserID: "101", NewAPITokenID: "201", ActualModel: "fixture-chat", Provider: "fixture", Channel: "fixture",
		Usage: dto.ACUUsage{InputTokens: 1}, ProviderCostUSD: "0.0002", FinalUserCostUSD: "0.0002",
	}
	failed := signedMemFixtureFinalize(t, engine, report)
	require.Equal(t, http.StatusServiceUnavailable, failed.Code)
	assert.Equal(t, "1", failed.Header().Get("Retry-After"))
	assert.NotContains(t, failed.Body.String(), "fixture log write failure")
	var ledger model.ACUUsageFinalize
	require.NoError(t, db.Where("report_idempotency_key = ?", report.ReportIdempotencyKey).Take(&ledger).Error)
	assert.Equal(t, model.ACUFinalizeStatusCharged, ledger.Status)
	var token model.Token
	require.NoError(t, db.First(&token, 201).Error)
	assert.Equal(t, memBank-ledger.FinalQuota, token.RemainQuota)
	fail.Store(false)
	require.NoError(t, db.Delete(&token).Error)
	responses := make(chan int, 2)
	for range 2 {
		go func() { responses <- signedMemFixtureFinalize(t, engine, report).Code }()
	}
	assert.Equal(t, 200, <-responses)
	assert.Equal(t, 200, <-responses)
	require.NoError(t, db.First(&ledger, ledger.Id).Error)
	assert.Equal(t, model.ACUFinalizeStatusFinalized, ledger.Status)
	require.NoError(t, db.Unscoped().First(&token, token.Id).Error)
	assert.Equal(t, memBank-ledger.FinalQuota, token.RemainQuota)
	var logs []model.Log
	require.NoError(t, db.Where("request_id = ?", report.NewAPILogID).Find(&logs).Error)
	require.Len(t, logs, 1)
	assert.Equal(t, "token-a", logs[0].TokenName)
	assert.Equal(t, ledger.FinalQuota, logs[0].Quota)
}

func TestACUMemChatSignedFinalizeAfterResponseLoss(t *testing.T) {
	var requests atomic.Int32
	var engine *gin.Engine
	var report dto.ACUUsageFinalizeRequest
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		assert.Equal(t, "/v1/chat/completions", r.URL.Path)
		assert.Equal(t, "Bearer synthetic-upstream-router", r.Header.Get("Authorization"))
		assert.Empty(t, r.Header.Get("X-ACU-Mem-Service-Key"))
		assert.Empty(t, r.Header.Get("Idempotency-Key"))
		assert.Equal(t, "101", r.Header.Get("X-ACU-NewAPI-User-ID"))
		assert.Equal(t, "201", r.Header.Get("X-ACU-NewAPI-Token-ID"))
		assert.Equal(t, "v8", r.Header.Get("X-ACU-Identity-Version"))
		assert.Equal(t, "acu-mem", r.Header.Get("X-ACU-Source"))
		assert.Equal(t, "acu-mem-v1", r.Header.Get("X-ACU-Service-Policy-Version"))
		for _, feature := range []string{"Judge", "Private-Observer", "Advisor", "Learning"} {
			assert.Equal(t, "false", r.Header.Get("X-ACU-"+feature+"-Enabled"))
		}
		requestID := r.Header.Get("X-ACU-Request-ID")
		assert.True(t, strings.HasPrefix(requestID, model.ACUMemRequestPrefix))
		assert.Equal(t, requestID, r.Header.Get("X-ACU-NewAPI-Log-ID"))
		pending := memServe(engine, memRequest(http.MethodGet, middleware.ACUMemIngressPrefix+"/model-calls/"+memKey(6), memCallerA, "", ""))
		assert.Contains(t, pending.Body.String(), `"state":"unknown"`)
		logs, _, err := model.GetUserLogs(101, model.LogTypeConsume, 0, 0, "", "", 0, 10, "", requestID, "")
		if assert.NoError(t, err) && assert.Len(t, logs, 1) {
			assert.Contains(t, logs[0].Other, `"source":"acu-mem"`)
			assert.Zero(t, logs[0].Quota)
		}
		report = dto.ACUUsageFinalizeRequest{
			ReportIdempotencyKey: "fixture-report", LogicalRequestID: requestID, NewAPILogID: requestID,
			NewAPIUserID: "101", NewAPITokenID: "201", ActualModel: "provider-chat-actual", Provider: "fixture", Channel: "fixture",
			Usage: dto.ACUUsage{InputTokens: 5, OutputTokens: 3}, ProviderCostUSD: "0.0002", FinalUserCostUSD: "0.0002",
			CostBreakdown: map[string]interface{}{"source": "untrusted-report-field"},
		}
		wrongToken := report
		wrongToken.NewAPITokenID = "203"
		assert.Equal(t, 409, signedMemFixtureFinalize(t, engine, wrongToken).Code)
		wrongCall := report
		wrongCall.LogicalRequestID = "different-router-logical-id"
		assert.Equal(t, 409, signedMemFixtureFinalize(t, engine, wrongCall).Code)
		judgeCharge := report
		judgeCharge.JudgeInputTokens = 1
		assert.Equal(t, 409, signedMemFixtureFinalize(t, engine, judgeCharge).Code)
		finalized := signedMemFixtureFinalize(t, engine, report)
		assert.Equal(t, 200, finalized.Code, finalized.Body.String())
		w.Header().Set("Content-Length", strconv.Itoa(200))
		w.Header().Set(common.RequestIdKey, "upstream-chat-id")
		w.Header().Set("Cache-Control", "public")
		_, _ = w.Write([]byte(`{"partial":`))
		w.(http.Flusher).Flush()
	}))
	t.Cleanup(upstream.Close)
	engine, db := setupACUMemRelay(t, upstream.URL)
	path := middleware.ACUMemIngressPrefix + "/chat/completions"
	request := memRequest(http.MethodPost, path, memCallerA, memKey(6), memChat)
	request.Header.Set("X-ACU-Source", "acu-private")
	request.Header.Set("X-ACU-Judge-Enabled", "true")
	response := memServe(engine, request)
	assert.Equal(t, http.StatusBadGateway, response.Code)
	assert.NotContains(t, response.Body.String(), `{"partial":`)
	assert.Equal(t, "no-store", response.Header().Get("Cache-Control"))
	requestID := response.Header().Get(common.RequestIdKey)
	require.Equal(t, report.NewAPILogID, requestID)
	receipt := memServe(engine, memRequest(http.MethodPost, path, memCallerA, memKey(6), memChat))
	assert.Equal(t, 409, receipt.Code)
	assert.Contains(t, receipt.Body.String(), `"state":"completed"`)
	assert.Equal(t, int32(1), requests.Load())
	repeatedReport := signedMemFixtureFinalize(t, engine, report)
	assert.Equal(t, 200, repeatedReport.Code, repeatedReport.Body.String())
	assert.Contains(t, repeatedReport.Body.String(), `"already_processed":true`)
	var chatLog model.Log
	require.NoError(t, model.LOG_DB.Where("request_id = ?", requestID).Take(&chatLog).Error)
	assert.Contains(t, chatLog.Other, `"billing_source":"wallet"`)
	otherReport := report
	otherReport.ReportIdempotencyKey = "different-report-for-the-same-call"
	assert.Equal(t, 409, signedMemFixtureFinalize(t, engine, otherReport).Code)
	verifyACUMemCharge(t, db, 101, 201, "token-a", requestID, "provider-chat-actual", "provider-chat-actual", 5, 3, int(common.QuotaPerUnit*0.0002))
	verifyMemDashboardLog(t, engine, requestID, memDashboardA, memDashboardB, "provider-chat-actual", 5)
}

func TestACUMemChatResultWaitsForSignedSettlement(t *testing.T) {
	var supplierCalls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		supplierCalls.Add(1)
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"fixture"}}]}`))
	}))
	t.Cleanup(upstream.Close)
	engine, _ := setupACUMemRelay(t, upstream.URL)
	path := middleware.ACUMemIngressPrefix + "/chat/completions"
	result := memServe(engine, memRequest(http.MethodPost, path, memCallerA, memKey(6), memChat))
	require.Equal(t, http.StatusOK, result.Code)
	receipt := memServe(engine, memRequest(http.MethodGet, middleware.ACUMemIngressPrefix+"/model-calls/"+memKey(6), memCallerA, "", ""))
	assert.Equal(t, http.StatusOK, receipt.Code)
	assert.Contains(t, receipt.Body.String(), `"state":"pending"`)
	replay := memServe(engine, memRequest(http.MethodPost, path, memCallerA, memKey(6), memChat))
	assert.Equal(t, http.StatusConflict, replay.Code)
	assert.Contains(t, replay.Body.String(), `"state":"pending"`)
	assert.Equal(t, int32(1), supplierCalls.Load())
}
