package relay

import (
	"bytes"
	"context"
	"errors"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relay/channel/openai"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
)

func localEmbedding(c *gin.Context, info *relaycommon.RelayInfo, request *dto.EmbeddingRequest) *types.NewAPIError {
	failure := func(status int, message string) *types.NewAPIError {
		return types.NewErrorWithStatusCode(errors.New(message), types.ErrorCodeInvalidRequest, status, types.ErrOptionWithSkipRetry())
	}
	socket, ok := model.VerifiedACUMemLocalEmbedding(c)
	if !ok || !model.ACUMemEmbeddingAccountingAvailable() {
		return failure(http.StatusServiceUnavailable, "local embedding is unavailable")
	}
	texts := request.ParseInput()
	if len(texts) == 0 || len(texts) > 8 {
		return failure(http.StatusBadRequest, "invalid local embedding batch")
	}
	role := "passage"
	budget := 12 * time.Second
	if strings.HasPrefix(texts[0], "query: ") {
		role, budget = "query", 1600*time.Millisecond
		if len(texts) > 2 {
			return failure(http.StatusBadRequest, "invalid local embedding query batch")
		}
	}
	for index, text := range texts {
		input, found := strings.CutPrefix(text, role+": ")
		if !found || input == "" || len(input) > 32*1024 {
			return failure(http.StatusBadRequest, "invalid local embedding input")
		}
		texts[index] = input
	}
	body, err := common.Marshal(map[string]any{"model": model.ACUMemLocalEmbeddingModel, "input_type": role, "input": texts})
	if err != nil {
		return failure(http.StatusBadRequest, "invalid local embedding input")
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), budget)
	defer cancel()
	outbound, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://acu-mem-local/v1/embeddings", bytes.NewReader(body))
	if err != nil {
		return failure(http.StatusServiceUnavailable, "local embedding is unavailable")
	}
	outbound.Header.Set("Content-Type", "application/json")
	transport := &http.Transport{
		DisableKeepAlives: true,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", socket)
		},
	}
	client := &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	timing := info.ACUMemEmbeddingTiming
	if timing != nil {
		traceID := c.GetHeader(model.ACUMemTraceHeader)
		if model.ValidACUMemTraceID(traceID) {
			timing.SetTraceID(traceID)
			outbound.Header.Set(model.ACUMemTraceHeader, traceID)
		}
	}
	started := time.Now()
	if timing != nil {
		outbound = outbound.WithContext(timing.Trace(outbound.Context()))
	}
	response, err := client.Do(outbound)
	if timing != nil {
		timing.ObserveHTTP(time.Since(started))
	}
	if err != nil {
		if timing != nil {
			timing.ObserveOutcome("error", localEmbeddingFailureReason(c.Request.Context(), ctx, err), 0)
		}
		return failure(http.StatusServiceUnavailable, "local embedding did not complete")
	}
	if response.StatusCode != http.StatusOK {
		if timing != nil {
			timing.ObserveOutcome("error", "response_status", response.StatusCode)
		}
		response.Body.Close()
		if response.StatusCode == http.StatusTooManyRequests || response.StatusCode == http.StatusGatewayTimeout {
			return failure(response.StatusCode, "local embedding capacity or deadline exceeded")
		}
		return failure(http.StatusServiceUnavailable, "local embedding did not complete")
	}
	_, apiErr := openai.OpenaiHandler(c, info, response)
	if timing != nil {
		if apiErr == nil {
			timing.ObserveOutcome("success", "completed", http.StatusOK)
		} else if apiErr.GetErrorCode() == types.ErrorCodeReadResponseBodyFailed {
			timing.ObserveOutcome("error", localEmbeddingFailureReason(c.Request.Context(), ctx, apiErr), http.StatusOK)
		} else {
			timing.ObserveOutcome("error", "unknown", http.StatusOK)
		}
	}
	return apiErr
}

func localEmbeddingFailureReason(parent, local context.Context, err error) string {
	if parent.Err() != nil {
		return "parent_cancelled"
	}
	if errors.Is(local.Err(), context.DeadlineExceeded) {
		return "local_deadline"
	}
	if err != nil {
		return "transport_error"
	}
	return "unknown"
}
