package router

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/require"
)

type localEmbeddingTraceEvent struct {
	traceID string
	event   string
	reason  string
}

func TestACUMemLocalEmbeddingTraceChain(t *testing.T) {
	const (
		queueTrace     = "qt503_11111111111111111111111111111111"
		executionTrace = "qt503_22222222222222222222222222222222"
		cancelTrace    = "qt503_33333333333333333333333333333333"
		successTrace   = "qt503_44444444444444444444444444444444"
	)
	events := make(chan localEmbeddingTraceEvent, 32)
	cancelStarted := make(chan struct{}, 1)
	socket := filepath.Join(t.TempDir(), "e5.sock")
	listener, err := net.Listen("unix", socket)
	require.NoError(t, err)
	server := &http.Server{Handler: http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		traceID := request.Header.Get(model.ACUMemTraceHeader)
		if !model.ValidACUMemTraceID(traceID) {
			t.Errorf("missing or invalid trace ID %q", traceID)
			return
		}
		events <- localEmbeddingTraceEvent{traceID: traceID, event: "e5_enqueued"}
		body, readErr := io.ReadAll(request.Body)
		if readErr != nil {
			t.Errorf("read E5 request: %v", readErr)
			return
		}
		mode := string(body)
		switch {
		case strings.Contains(mode, "queue"):
			events <- localEmbeddingTraceEvent{traceID: traceID, event: "e5_terminated", reason: "queue_deadline"}
			http.Error(writer, "queue deadline", http.StatusGatewayTimeout)
		case strings.Contains(mode, "execution"):
			events <- localEmbeddingTraceEvent{traceID: traceID, event: "e5_started"}
			events <- localEmbeddingTraceEvent{traceID: traceID, event: "e5_terminated", reason: "execution_deadline"}
			http.Error(writer, "execution deadline", http.StatusGatewayTimeout)
		case strings.Contains(mode, "cancel"):
			events <- localEmbeddingTraceEvent{traceID: traceID, event: "e5_started"}
			cancelStarted <- struct{}{}
			<-request.Context().Done()
			events <- localEmbeddingTraceEvent{traceID: traceID, event: "e5_terminated", reason: "parent_cancelled"}
		default:
			events <- localEmbeddingTraceEvent{traceID: traceID, event: "e5_started"}
			events <- localEmbeddingTraceEvent{traceID: traceID, event: "e5_terminated", reason: "completed"}
			body, marshalErr := common.Marshal(map[string]any{
				"model": model.ACUMemLocalEmbeddingModel,
				"usage": map[string]int{"prompt_tokens": 3, "total_tokens": 3},
				"data":  []map[string]any{{"index": 0, "embedding": make([]float32, model.ACUMemLocalEmbeddingDimensions)}},
			})
			if marshalErr != nil {
				t.Errorf("marshal E5 response: %v", marshalErr)
				return
			}
			_, _ = writer.Write(body)
		}
	})}
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() { _ = server.Close() })

	engine, _ := setupACUMemRelay(t, "http://127.0.0.1:1")
	setupACUMemE5Policy(t)
	t.Setenv("ACU_MEM_LOCAL_EMBEDDING_SOCKET", socket)
	t.Setenv("ACU_MEM_LOCAL_EMBEDDING_CHANNEL_ID", "303")
	t.Setenv("ACU_MEM_LOCAL_EMBEDDING_CALLERS", "101:201")
	channel := model.Channel{
		Id: 303, Type: constant.ChannelTypeOpenAI, Name: "local", Key: "fixture",
		Models: model.ACUMemLocalEmbeddingModel, Group: "default", Status: common.ChannelStatusEnabled,
	}
	require.NoError(t, model.DB.Create(&channel).Error)
	require.NoError(t, channel.AddAbilities(nil))
	timingLines := captureEmbeddingTimingLines(t)
	route := "/internal/services/acu-mem/v1/embeddings"

	send := func(traceID, mode string) *httptest.ResponseRecorder {
		body := `{"model":"` + model.ACUMemLocalEmbeddingModel + `","input":"query: ` + mode + `"}`
		request := memRequest(http.MethodPost, route, memCallerA, memKey(len(mode)+900), body)
		request.Header.Set(model.ACUMemTraceHeader, traceID)
		return memServe(engine, request)
	}

	queueResponse := send(queueTrace, "queue")
	require.Equal(t, http.StatusGatewayTimeout, queueResponse.Code)
	executionResponse := send(executionTrace, "execution")
	require.Equal(t, http.StatusGatewayTimeout, executionResponse.Code)
	successResponse := send(successTrace, "success")
	require.Equal(t, http.StatusOK, successResponse.Code)

	cancelContext, cancel := context.WithCancel(context.Background())
	cancelDone := make(chan struct{})
	go func() {
		defer close(cancelDone)
		body := `{"model":"` + model.ACUMemLocalEmbeddingModel + `","input":"query: cancel"}`
		request := memRequest(http.MethodPost, route, memCallerA, memKey(999), body).WithContext(cancelContext)
		request.Header.Set(model.ACUMemTraceHeader, cancelTrace)
		engine.ServeHTTP(httptest.NewRecorder(), request)
	}()
	select {
	case <-cancelStarted:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for cancel request to reach E5")
	}
	cancel()
	<-cancelDone

	expected := map[string][]localEmbeddingTraceEvent{
		queueTrace: {
			{traceID: queueTrace, event: "e5_enqueued"},
			{traceID: queueTrace, event: "e5_terminated", reason: "queue_deadline"},
		},
		executionTrace: {
			{traceID: executionTrace, event: "e5_enqueued"},
			{traceID: executionTrace, event: "e5_started"},
			{traceID: executionTrace, event: "e5_terminated", reason: "execution_deadline"},
		},
		cancelTrace: {
			{traceID: cancelTrace, event: "e5_enqueued"},
			{traceID: cancelTrace, event: "e5_started"},
			{traceID: cancelTrace, event: "e5_terminated", reason: "parent_cancelled"},
		},
		successTrace: {
			{traceID: successTrace, event: "e5_enqueued"},
			{traceID: successTrace, event: "e5_started"},
			{traceID: successTrace, event: "e5_terminated", reason: "completed"},
		},
	}
	allEvents := collectLocalEmbeddingTraceEvents(events, totalLocalEmbeddingTraceEvents(expected))
	byTrace := make(map[string][]localEmbeddingTraceEvent)
	for _, event := range allEvents {
		byTrace[event.traceID] = append(byTrace[event.traceID], event)
	}
	for traceID, want := range expected {
		got := byTrace[traceID]
		require.Equal(t, want, got, traceID)
	}

	require.Contains(t, findLocalEmbeddingTimingLine(timingLines(), queueTrace), "outcome=error reason=response_status status_code=504")
	require.Contains(t, findLocalEmbeddingTimingLine(timingLines(), executionTrace), "outcome=error reason=response_status status_code=504")
	require.Contains(t, findLocalEmbeddingTimingLine(timingLines(), cancelTrace), "outcome=error reason=parent_cancelled status_code=0")
	require.Contains(t, findLocalEmbeddingTimingLine(timingLines(), successTrace), "outcome=success reason=completed status_code=200")
}

func totalLocalEmbeddingTraceEvents(expected map[string][]localEmbeddingTraceEvent) int {
	total := 0
	for _, events := range expected {
		total += len(events)
	}
	return total
}

func collectLocalEmbeddingTraceEvents(events <-chan localEmbeddingTraceEvent, count int) []localEmbeddingTraceEvent {
	collected := make([]localEmbeddingTraceEvent, 0, count)
	for len(collected) < count {
		collected = append(collected, <-events)
	}
	return collected
}

func findLocalEmbeddingTimingLine(lines []string, traceID string) string {
	for _, line := range lines {
		if strings.Contains(line, "trace_id="+traceID) {
			return line
		}
	}
	return ""
}
