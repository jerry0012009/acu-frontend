package relay

import (
	"bytes"
	"context"
	"errors"
	"io"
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
	response, err := client.Do(outbound)
	if err != nil {
		return failure(http.StatusServiceUnavailable, "local embedding did not complete")
	}
	if response.StatusCode != http.StatusOK {
		response.Body.Close()
		return failure(http.StatusServiceUnavailable, "local embedding did not complete")
	}
	defer response.Body.Close()
	result, err := io.ReadAll(io.LimitReader(response.Body, 256*1024+1))
	if err != nil || len(result) > 256*1024 {
		return failure(http.StatusBadGateway, "invalid local embedding response")
	}
	response.Body = io.NopCloser(bytes.NewReader(result))
	_, apiErr := openai.OpenaiHandler(c, info, response)
	return apiErr
}
