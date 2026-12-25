package router

import (
	"context"
	"fmt"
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

func TestACUMemLocalEmbeddingReadFailureReasons(t *testing.T) {
	const (
		cancelTrace    = "qt503_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa1"
		deadlineTrace  = "qt503_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa2"
		transportTrace = "qt503_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa3"
	)
	bodyStarted := make(chan string, 1)
	socket := filepath.Join(t.TempDir(), "e5.sock")
	listener, err := net.Listen("unix", socket)
	require.NoError(t, err)
	server := &http.Server{Handler: http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		body, readErr := io.ReadAll(request.Body)
		if readErr != nil {
			t.Errorf("read E5 request: %v", readErr)
			return
		}
		mode := string(body)
		if !strings.Contains(mode, "cancel-body") && !strings.Contains(mode, "deadline-body") &&
			!strings.Contains(mode, "transport-body") {
			t.Errorf("unexpected read failure mode %q", mode)
			return
		}
		if strings.Contains(mode, "transport-body") {
			connection, _, hijackErr := writer.(http.Hijacker).Hijack()
			if hijackErr != nil {
				t.Errorf("hijack E5 response: %v", hijackErr)
				return
			}
			_, _ = fmt.Fprint(connection, "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: 100\r\n\r\n{\"model\":\"")
			_ = connection.Close()
			return
		}
		writer.Header().Set("Content-Type", "application/json")
		writer.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(writer, `{"model":"`)
		if flusher, ok := writer.(http.Flusher); ok {
			flusher.Flush()
		}
		bodyStarted <- mode
		<-request.Context().Done()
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

	send := func(traceID, mode string, requestContext context.Context, key int) {
		body := `{"model":"` + model.ACUMemLocalEmbeddingModel + `","input":"query: ` + mode + `"}`
		request := memRequest(http.MethodPost, route, memCallerA, memKey(key), body).WithContext(requestContext)
		request.Header.Set(model.ACUMemTraceHeader, traceID)
		engine.ServeHTTP(httptest.NewRecorder(), request)
	}

	cancelContext, cancel := context.WithCancel(context.Background())
	cancelDone := make(chan struct{})
	go func() {
		defer close(cancelDone)
		send(cancelTrace, "cancel-body", cancelContext, 1001)
	}()
	select {
	case <-bodyStarted:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for cancel body")
	}
	time.Sleep(100 * time.Millisecond)
	cancel()
	<-cancelDone

	send(deadlineTrace, "deadline-body", context.Background(), 1002)
	send(transportTrace, "transport-body", context.Background(), 1003)

	require.Contains(t, findLocalEmbeddingTimingLine(timingLines(), cancelTrace),
		"outcome=error reason=parent_cancelled status_code=200")
	require.Contains(t, findLocalEmbeddingTimingLine(timingLines(), deadlineTrace),
		"outcome=error reason=local_deadline status_code=200")
	require.Contains(t, findLocalEmbeddingTimingLine(timingLines(), transportTrace),
		"outcome=error reason=transport_error status_code=200")
}
