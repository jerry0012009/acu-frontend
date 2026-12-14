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
	"github.com/stretchr/testify/require"
)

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
			if err := common.DecodeJson(request.Body, &payload); err != nil || len(payload.Input) != 1 || payload.Input[0] != "合成查询" || payload.Role != "query" {
				t.Error("unexpected local inference input")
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
	t.Setenv("ACU_MEM_LOCAL_EMBEDDING_CALLERS", "101:201")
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
	for _, publicRoute := range []string{"/v1/embeddings", "/v1/chat/completions"} {
		public := memRequest("POST", publicRoute, memCallerA, "", body)
		public.Header.Del("X-ACU-Mem-Service-Key")
		require.Equal(t, http.StatusNotFound, memServe(engine, public).Code)
	}
	wrongIntent := memServe(engine, memRequest("POST", "/internal/services/acu-mem/v1/chat/completions", memCallerA, memKey(860), body))
	require.Equal(t, http.StatusBadRequest, wrongIntent.Code)
	for index, caller := range []string{memCallerSecondToken, memCallerB} {
		response := memServe(engine, memRequest("POST", route, caller, memKey(862+index), body))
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
	idleFixtureOrigin(t, db)
	scope := idleFixtureScope("101", "router", idleOperation)
	grant := idleFixtureAt(t, idleFixtureMint(t, engine, scope, memCallerA, "201"), time.Now().Unix())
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
	t.Setenv("ACU_MEM_LOCAL_EMBEDDING_CALLERS", "102:202")
	denied := memServe(engine, idleFixtureRequest("POST", route, grant, idleOperation, 2, idleSecondStep, body))
	require.Equal(t, http.StatusForbidden, denied.Code)
	require.Equal(t, localCalls+1, calls.Load())
}
