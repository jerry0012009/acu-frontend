package router

import (
	"context"
	"net"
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
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func setupACUMemE5Policy(t *testing.T) (*atomic.Int64, *atomic.Bool) {
	t.Helper()
	var enabledUser atomic.Int64
	enabledUser.Store(101)
	var learning atomic.Bool
	learning.Store(true)
	admin := common.NewRequestId()
	router := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		assert.Equal(t, http.MethodGet, request.Method)
		assert.Equal(t, "/internal/admin/private-acu/user-config", request.URL.Path)
		assert.True(t, request.Header.Get("Authorization") == "Bearer "+admin)
		assert.Empty(t, request.Header.Get("X-ACU-Mem-Enrollment"))
		if request.URL.Query().Get("newapiUserId") != strconv.FormatInt(enabledUser.Load(), 10) {
			_, _ = writer.Write([]byte(`{"config":{"globalEnabled":true,"missingUserConfig":true,"observerEnabled":false,"advisorEnabled":false,"injectionEnabled":false,"learningEnabled":false}}`))
			return
		}
		_, _ = writer.Write([]byte(`{"config":{"globalEnabled":true,"missingUserConfig":false,"observerEnabled":true,"advisorEnabled":true,"injectionEnabled":true,"learningEnabled":` + strconv.FormatBool(learning.Load()) + `}}`))
	}))
	t.Cleanup(router.Close)
	t.Setenv("ACU_ROUTER_INTERNAL_URL", router.URL)
	t.Setenv("ACU_ADMIN_TRACE_TOKEN", admin)
	return &enabledUser, &learning
}

func TestACUMemLocalEmbedding(t *testing.T) {
	const traceID = "qt503_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	const cancelTraceID = "qt503_bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	var calls atomic.Int32
	var invalid atomic.Bool
	var blocking atomic.Bool
	var disconnected = make(chan struct{}, 1)
	var started = make(chan struct{}, 1)
	socket := os.Getenv("ACU_MEM_TEST_LOCAL_EMBEDDING_SOCKET")
	realModel := socket != ""
	if !realModel {
		socket = filepath.Join(t.TempDir(), "e5.sock")
		listener, err := net.Listen("unix", socket)
		require.NoError(t, err)
		server := &http.Server{Handler: http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
			calls.Add(1)
			if request.Header.Get("Authorization") != "" || request.Header.Get("X-ACU-Mem-Service-Key") != "" || request.Header.Get("Idempotency-Key") != "" {
				t.Error("credentials reached local inference")
			}
			if got := request.Header.Get(model.ACUMemTraceHeader); got != "" && got != traceID && got != cancelTraceID {
				t.Errorf("unexpected local trace ID %q", got)
			}
			var payload struct {
				Input []string `json:"input"`
				Role  string   `json:"input_type"`
			}
			if err := common.DecodeJson(request.Body, &payload); err != nil {
				t.Error(err)
				return
			}
			switch payload.Role {
			case "query":
				assert.Equal(t, []string{"合成查询"}, payload.Input)
			case "passage":
				assert.Equal(t, []string{"合成写入"}, payload.Input)
			default:
				t.Errorf("unexpected local inference role %q", payload.Role)
			}
			if blocking.Load() {
				started <- struct{}{}
				<-request.Context().Done()
				disconnected <- struct{}{}
				return
			}
			name := model.ACUMemLocalEmbeddingModel
			if invalid.Load() {
				name = "unexpected"
			}
			body, err := common.Marshal(map[string]any{
				"model": name, "usage": map[string]int{"prompt_tokens": 5, "total_tokens": 5},
				"data": []map[string]any{{"index": 0, "embedding": make([]float32, model.ACUMemLocalEmbeddingDimensions)}},
			})
			if err != nil {
				t.Error(err)
				return
			}
			_, _ = writer.Write(body)
		})}
		go func() { _ = server.Serve(listener) }()
		t.Cleanup(func() { _ = server.Close() })
	}
	engine, db := setupACUMemRelay(t, "http://127.0.0.1:1")
	timingLines := captureEmbeddingTimingLines(t)
	t.Setenv("ACU_MEM_LOCAL_EMBEDDING_SOCKET", socket)
	t.Setenv("ACU_MEM_LOCAL_EMBEDDING_CHANNEL_ID", "303")
	t.Setenv("ACU_MEM_LOCAL_EMBEDDING_CALLERS", "101:201,103:206,104:207")
	channel := model.Channel{Id: 303, Type: constant.ChannelTypeOpenAI, Name: "local", Key: "fixture", Models: model.ACUMemLocalEmbeddingModel, Group: "default", Status: common.ChannelStatusEnabled}
	require.NoError(t, db.Create(&channel).Error)
	require.NoError(t, channel.AddAbilities(nil))
	const route = "/internal/services/acu-mem/v1/embeddings"
	const receipts = "/internal/services/acu-mem/v1/model-calls/"
	body := `{"model":"` + model.ACUMemLocalEmbeddingModel + `","input":"query: 合成查询"}`
	key := memKey(861)
	catalog := memServe(engine, memRequest("GET", "/v1/models", memCallerA, "", ""))
	require.Equal(t, http.StatusOK, catalog.Code)
	require.NotContains(t, catalog.Body.String(), model.ACUMemLocalEmbeddingModel)
	enabledUser, learning := setupACUMemE5Policy(t)
	for _, publicRoute := range []string{"/v1/embeddings", "/v1/chat/completions"} {
		public := memRequest("POST", publicRoute, memCallerA, "", body)
		public.Header.Del("X-ACU-Mem-Service-Key")
		public.Header.Set("X-ACU-Mem-Enrollment", "local-e5-v1")
		require.Equal(t, http.StatusNotFound, memServe(engine, public).Code)
	}
	wrongIntent := memServe(engine, memRequest("POST", "/internal/services/acu-mem/v1/chat/completions", memCallerA, memKey(860), body))
	require.Equal(t, http.StatusBadRequest, wrongIntent.Code)
	for index, caller := range []string{memCallerLimited, memCallerB} {
		request := memRequest("POST", route, caller, memKey(862+index), body)
		request.Header.Set("X-ACU-Mem-Enrollment", "local-e5-v1")
		request.Header.Set("X-ACU-User-ID", "101")
		request.Header.Set("X-ACU-Token-ID", "201")
		response := memServe(engine, request)
		require.Equal(t, http.StatusForbidden, response.Code)
	}
	t.Setenv("ACU_MEM_LOCAL_EMBEDDING_CHANNEL_ID", strconv.Itoa(channel.Id+1))
	wrongChannel := memServe(engine, memRequest("POST", route, memCallerA, memKey(864), body))
	require.NotEqual(t, http.StatusOK, wrongChannel.Code)
	t.Setenv("ACU_MEM_LOCAL_EMBEDDING_CHANNEL_ID", strconv.Itoa(channel.Id))
	require.NoError(t, db.Model(&model.User{}).Where("id = ?", 101).Update("quota", 0).Error)
	require.NoError(t, db.Model(&model.Token{}).Where("id = ?", 201).Updates(map[string]any{"remain_quota": 0, "unlimited_quota": false}).Error)
	exhausted := memServe(engine, memRequest("POST", route, memCallerA, memKey(867), body))
	require.Equal(t, http.StatusUnauthorized, exhausted.Code)
	require.NoError(t, db.Model(&model.Token{}).Where("id = ?", 201).Updates(map[string]any{"remain_quota": 1, "status": common.TokenStatusEnabled}).Error)
	responseRequest := memRequest("POST", route, memCallerA, key, body)
	responseRequest.Header.Set(model.ACUMemTraceHeader, traceID)
	response := memServe(engine, responseRequest)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	traceLines := make([]string, 0, 1)
	for _, line := range timingLines() {
		if strings.Contains(line, "trace_id="+traceID) {
			traceLines = append(traceLines, line)
		}
	}
	require.Len(t, traceLines, 1)
	require.Contains(t, traceLines[0], "outcome=success reason=completed status_code=200")
	requestID := response.Header().Get(common.RequestIdKey)
	var consumption model.Log
	require.NoError(t, db.Where("request_id = ? AND type = ?", requestID, model.LogTypeConsume).Take(&consumption).Error)
	require.Zero(t, consumption.Quota)
	require.Positive(t, consumption.PromptTokens)
	require.Contains(t, consumption.Other, `"billing_source":"acu_mem_local"`)
	var token model.Token
	require.NoError(t, db.First(&token, 201).Error)
	require.Equal(t, 1, token.RemainQuota)
	var user model.User
	require.NoError(t, db.First(&user, 101).Error)
	require.Zero(t, user.Quota)
	replayed := memServe(engine, memRequest("POST", route, memCallerA, key, body))
	require.Equal(t, http.StatusConflict, replayed.Code)
	require.Contains(t, replayed.Body.String(), `"state":"completed"`)
	for _, caller := range []string{memCallerSecondToken, memCallerB} {
		require.Equal(t, http.StatusNotFound, memServe(engine, memRequest("GET", receipts+key, caller, "", "")).Code)
	}
	if realModel {
		return
	}
	require.EqualValues(t, 1, calls.Load())
	invalid.Store(true)
	badModel := memServe(engine, memRequest("POST", route, memCallerA, memKey(865), body))
	require.Equal(t, http.StatusBadGateway, badModel.Code)
	invalid.Store(false)
	blocking.Store(true)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		request := memRequest("POST", route, memCallerA, memKey(866), body).WithContext(ctx)
		request.Header.Set(model.ACUMemTraceHeader, cancelTraceID)
		engine.ServeHTTP(httptest.NewRecorder(), request)
	}()
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("local inference did not start")
	}
	cancel()
	select {
	case <-disconnected:
	case <-time.After(time.Second):
		t.Fatal("local inference did not receive cancellation")
	}
	<-finished
	cancelTraceLines := make([]string, 0, 1)
	for _, line := range timingLines() {
		if strings.Contains(line, "trace_id="+cancelTraceID) {
			cancelTraceLines = append(cancelTraceLines, line)
		}
	}
	require.Len(t, cancelTraceLines, 1)
	require.Contains(t, cancelTraceLines[0], "outcome=error reason=parent_cancelled status_code=0")
	var count int64
	require.NoError(t, db.Model(&model.Log{}).Where("model_name = ? AND type = ?", model.ACUMemLocalEmbeddingModel, model.LogTypeConsume).Count(&count).Error)
	require.EqualValues(t, 1, count)
	for _, key := range []string{memKey(865), memKey(866)} {
		receipt := memServe(engine, memRequest("GET", receipts+key, memCallerA, "", ""))
		require.Equal(t, http.StatusOK, receipt.Code)
		require.True(t, strings.Contains(receipt.Body.String(), `"state":"unknown"`))
	}
	blocking.Store(false)
	require.NoError(t, db.Model(&model.User{}).Where("id = ?", 101).Update("quota", memBank).Error)
	require.NoError(t, db.Model(&model.Token{}).Where("id = ?", 201).Update("remain_quota", memBank).Error)
	enabledUser.Store(102)
	learning.Store(false)
	newCaller := memServe(engine, memRequest("POST", route, memCallerB, memKey(868), body))
	require.Equal(t, http.StatusOK, newCaller.Code, newCaller.Body.String())
	var newLog model.Log
	require.NoError(t, db.Where("request_id = ?", newCaller.Header().Get(common.RequestIdKey)).Take(&newLog).Error)
	assert.Equal(t, 102, newLog.UserId)
	assert.Equal(t, 202, newLog.TokenId)
	assert.Zero(t, newLog.Quota)
	assert.Equal(t, http.StatusForbidden, memServe(engine, memRequest("POST", route, memCallerA, memKey(869), body)).Code)
	t.Setenv("ACU_MEM_LOCAL_EMBEDDING_CALLERS", "")
	enabledUser.Store(101)
	queryBatch := `{"model":"` + model.ACUMemLocalEmbeddingModel + `","input":["query: 合成查询"]}`
	secondToken := memServe(engine, memRequest("POST", route, memCallerSecondToken, memKey(870), queryBatch))
	require.Equal(t, http.StatusOK, secondToken.Code, secondToken.Body.String())
	idleFixtureOrigin(t, db)
	scope := idleFixtureScope("101", "router", idleOperation)
	mint := idleFixtureMintBody(scope, "201", time.Now().Add(6*time.Hour).Unix())
	passage := `{"model":"` + model.ACUMemLocalEmbeddingModel + `","input":"passage: 合成写入"}`
	mixed := `{"model":"` + model.ACUMemLocalEmbeddingModel + `","input":["query: 合成查询","passage: 合成写入"]}`
	beforeDenied := calls.Load()
	for index, deniedBody := range []string{passage, mixed, memEmbedding} {
		request := memRequest("POST", route, memCallerA, memKey(875+index), deniedBody)
		request.Header.Set("X-ACU-Mem-Enrollment", "local-e5-v1")
		assert.Equal(t, http.StatusForbidden, memServe(engine, request).Code)
	}
	assert.Equal(t, http.StatusForbidden, memServe(engine, memRequest("POST", idleMintRoute, memCallerA, "", mint)).Code)
	assert.Equal(t, beforeDenied, calls.Load())
	learning.Store(true)
	written := memServe(engine, memRequest("POST", route, memCallerA, memKey(878), passage))
	require.Equal(t, http.StatusOK, written.Code, written.Body.String())
	require.NoError(t, db.Model(&model.Token{}).Where("id = ?", 201).Updates(map[string]any{
		"model_limits_enabled": true, "model_limits": "fixture-chat,text-embedding-3-small",
	}).Error)
	assert.Equal(t, http.StatusForbidden, memServe(engine, memRequest("POST", idleMintRoute, memCallerA, "", mint)).Code)
	require.NoError(t, db.Model(&model.Token{}).Where("id = ?", 201).Update("model_limits", "fixture-chat,"+model.ACUMemLocalEmbeddingModel).Error)
	grant := idleFixtureAt(t, idleFixtureMint(t, engine, scope, memCallerA, "201"), time.Now().Unix())
	learning.Store(false)
	assert.Equal(t, http.StatusForbidden, memServe(engine, idleFixtureRequest("POST", idleCheckRoute, grant, "", 0, "", scope)).Code)
	learning.Store(true)
	checked := memServe(engine, idleFixtureRequest("POST", idleCheckRoute, grant, "", 0, "", scope))
	require.Equal(t, http.StatusNoContent, checked.Code, checked.Body.String())
	localCalls := calls.Load()
	idleResponse := memServe(engine, idleFixtureRequest("POST", route, grant, idleOperation, 1, idleFirstStep, body))
	require.Equal(t, http.StatusOK, idleResponse.Code, idleResponse.Body.String())
	require.Equal(t, localCalls+1, calls.Load())
	var idleLog model.Log
	require.NoError(t, db.Where("request_id = ?", idleResponse.Header().Get(common.RequestIdKey)).Take(&idleLog).Error)
	require.Equal(t, 201, idleLog.TokenId)
	require.Zero(t, idleLog.Quota)
	learning.Store(false)
	denied := memServe(engine, idleFixtureRequest("POST", route, grant, idleOperation, 2, idleSecondStep, body))
	require.Equal(t, http.StatusForbidden, denied.Code)
	assert.Equal(t, http.StatusOK, memServe(engine, idleFixtureRequest("GET", idleReceipt, grant, idleOperation, 1, "", "")).Code)
	require.Equal(t, localCalls+1, calls.Load())
}

func TestACUMemLocalEmbeddingFailsClosed(t *testing.T) {
	engine, db := setupACUMemRelay(t, "http://127.0.0.1:1")
	idleFixtureOrigin(t, db)
	t.Setenv("ACU_MEM_LOCAL_EMBEDDING_SOCKET", filepath.Join(t.TempDir(), "e5.sock"))
	t.Setenv("ACU_MEM_LOCAL_EMBEDDING_CHANNEL_ID", "303")
	t.Setenv("ACU_MEM_LOCAL_EMBEDDING_CALLERS", "101:201")
	t.Setenv("ACU_ADMIN_TRACE_TOKEN", common.NewRequestId())
	body := `{"model":"` + model.ACUMemLocalEmbeddingModel + `","input":"query: denied"}`
	mint := idleFixtureMintBody(idleFixtureScope("101", "router", idleOperation), "201", time.Now().Add(6*time.Hour).Unix())
	for _, test := range []struct {
		name   string
		status int
		config string
	}{
		{"global off", 200, `{"config":{"globalEnabled":false,"observerEnabled":true,"learningEnabled":true}}`},
		{"no account", 200, `{"config":{"globalEnabled":true,"observerEnabled":true,"learningEnabled":true,"missingUserConfig":true}}`},
		{"all off", 200, `{"config":{"globalEnabled":true,"observerEnabled":false,"advisorEnabled":false,"injectionEnabled":false,"learningEnabled":false}}`},
		{"partial", 200, `{"config":{"learningEnabled":true}}`},
		{"wrong type", 200, `{"config":{"globalEnabled":true,"injectionEnabled":"true","learningEnabled":"true"}}`},
		{"malformed", 200, `{"config":{"globalEnabled":true,"learningEnabled":true}} trailing`},
		{"ambiguous", 200, `{"config":{"globalEnabled":true,"learningEnabled":false,"learningEnabled":true}}`},
		{"unavailable", 503, `{"config":{"globalEnabled":true,"learningEnabled":true}}`},
	} {
		t.Run(test.name, func(t *testing.T) {
			router := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
				writer.WriteHeader(test.status)
				_, _ = writer.Write([]byte(test.config))
			}))
			defer router.Close()
			t.Setenv("ACU_ROUTER_INTERNAL_URL", router.URL)
			assert.Equal(t, http.StatusForbidden, memServe(engine, memRequest("POST", idleEmbedRoute, memCallerA, memKey(871), body)).Code)
			assert.Equal(t, http.StatusForbidden, memServe(engine, memRequest("POST", idleMintRoute, memCallerA, "", mint)).Code)
		})
	}
	setupACUMemE5Policy(t)
	assert.Equal(t, http.StatusForbidden, memServe(engine, memRequest("POST", idleEmbedRoute, memCallerA, memKey(872), memEmbedding)).Code)
	forged := memRequest("POST", idleEmbedRoute, memCallerA, memKey(873), body)
	forged.Header.Set("X-ACU-Mem-Enrollment", "local-e5-v1")
	forged.Header.Del("X-ACU-Mem-Service-Key")
	assert.Equal(t, http.StatusNotFound, memServe(engine, forged).Code)
	forged = idleFixtureRequest("POST", idleEmbedRoute, "invalid", idleOperation, 1, idleFirstStep, body)
	forged.Header.Set("X-ACU-Mem-Enrollment", "local-e5-v1")
	assert.Equal(t, http.StatusUnauthorized, memServe(engine, forged).Code)
	t.Setenv("ACU_MEM_LOCAL_EMBEDDING_SOCKET", "relative.sock")
	assert.Equal(t, http.StatusForbidden, memServe(engine, memRequest("POST", idleEmbedRoute, memCallerA, memKey(874), body)).Code)
	var count int64
	require.NoError(t, db.Model(&model.ACUMemCall{}).Count(&count).Error)
	assert.Zero(t, count)
}
