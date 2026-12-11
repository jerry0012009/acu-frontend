package openai

import (
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relay/channel/openrouter"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/service/relayconvert"
	"github.com/QuantumNous/new-api/types"

	"github.com/gin-gonic/gin"
)

func validateACUMemEmbedding(body []byte, request *dto.EmbeddingRequest, dimensions int) (string, *dto.Usage, error) {
	var result struct {
		Model string    `json:"model"`
		Usage dto.Usage `json:"usage"`
		Data  []struct {
			Index     *int `json:"index"`
			Embedding any  `json:"embedding"`
		} `json:"data"`
	}
	if err := common.Unmarshal(body, &result); err != nil || strings.TrimSpace(result.Model) == "" ||
		result.Usage.PromptTokens <= 0 || result.Usage.PromptTokens > common.MaxQuota ||
		result.Usage.TotalTokens != result.Usage.PromptTokens || result.Usage.CompletionTokens != 0 {
		return "", nil, errors.New("embedding provider returned incomplete model or usage")
	}
	if dimensions < 1 || len(result.Data) == 0 || len(result.Data) != len(request.ParseInput()) {
		return "", nil, errors.New("embedding provider returned an unexpected vector count")
	}
	seen := make([]bool, len(result.Data))
	for _, row := range result.Data {
		if row.Index == nil || *row.Index < 0 || *row.Index >= len(seen) || seen[*row.Index] {
			return "", nil, errors.New("embedding provider returned invalid vector indices")
		}
		seen[*row.Index] = true
		if !validACUMemVector(row.Embedding, request.EncodingFormat, dimensions) {
			return "", nil, errors.New("embedding provider returned an invalid vector shape or encoding")
		}
	}
	return result.Model, &dto.Usage{PromptTokens: result.Usage.PromptTokens, TotalTokens: result.Usage.TotalTokens}, nil
}

func validACUMemVector(value any, encoding string, dimensions int) bool {
	if encoding == "base64" {
		encoded, ok := value.(string)
		if !ok || len(encoded) != base64.StdEncoding.EncodedLen(dimensions*4) {
			return false
		}
		decoded, err := base64.StdEncoding.Strict().DecodeString(encoded)
		if err != nil || len(decoded) != dimensions*4 {
			return false
		}
		for offset := 0; offset < len(decoded); offset += 4 {
			value := math.Float32frombits(binary.LittleEndian.Uint32(decoded[offset:]))
			if math.IsNaN(float64(value)) || math.IsInf(float64(value), 0) {
				return false
			}
		}
		return true
	}
	vector, ok := value.([]any)
	if !ok || len(vector) != dimensions {
		return false
	}
	for _, item := range vector {
		number, ok := item.(float64)
		if !ok || math.IsNaN(number) || math.Abs(number) > math.MaxFloat32 {
			return false
		}
	}
	return true
}

func sendStreamData(c *gin.Context, info *relaycommon.RelayInfo, data string, forceFormat bool, thinkToContent bool) error {
	if data == "" {
		return nil
	}

	if !forceFormat && !thinkToContent {
		return helper.StringData(c, data)
	}

	var lastStreamResponse dto.ChatCompletionsStreamResponse
	if err := common.UnmarshalJsonStr(data, &lastStreamResponse); err != nil {
		return err
	}

	if !thinkToContent {
		return helper.ObjectData(c, lastStreamResponse)
	}

	hasThinkingContent := false
	hasContent := false
	var thinkingContent strings.Builder
	for _, choice := range lastStreamResponse.Choices {
		if len(choice.Delta.GetReasoningContent()) > 0 {
			hasThinkingContent = true
			thinkingContent.WriteString(choice.Delta.GetReasoningContent())
		}
		if len(choice.Delta.GetContentString()) > 0 {
			hasContent = true
		}
	}

	// Handle think to content conversion
	if info.ThinkingContentInfo.IsFirstThinkingContent {
		if hasThinkingContent {
			response := lastStreamResponse.Copy()
			for i := range response.Choices {
				// send `think` tag with thinking content
				response.Choices[i].Delta.SetContentString("<think>\n" + thinkingContent.String())
				response.Choices[i].Delta.ReasoningContent = nil
				response.Choices[i].Delta.Reasoning = nil
			}
			info.ThinkingContentInfo.IsFirstThinkingContent = false
			info.ThinkingContentInfo.HasSentThinkingContent = true
			return helper.ObjectData(c, response)
		}
	}

	if lastStreamResponse.Choices == nil || len(lastStreamResponse.Choices) == 0 {
		return helper.ObjectData(c, lastStreamResponse)
	}

	// Process each choice
	for i, choice := range lastStreamResponse.Choices {
		// Handle transition from thinking to content
		// only send `</think>` tag when previous thinking content has been sent
		if hasContent && !info.ThinkingContentInfo.SendLastThinkingContent && info.ThinkingContentInfo.HasSentThinkingContent {
			response := lastStreamResponse.Copy()
			for j := range response.Choices {
				response.Choices[j].Delta.SetContentString("\n</think>\n")
				response.Choices[j].Delta.ReasoningContent = nil
				response.Choices[j].Delta.Reasoning = nil
			}
			info.ThinkingContentInfo.SendLastThinkingContent = true
			helper.ObjectData(c, response)
		}

		// Convert reasoning content to regular content if any
		if len(choice.Delta.GetReasoningContent()) > 0 {
			lastStreamResponse.Choices[i].Delta.SetContentString(choice.Delta.GetReasoningContent())
			lastStreamResponse.Choices[i].Delta.ReasoningContent = nil
			lastStreamResponse.Choices[i].Delta.Reasoning = nil
		} else if !hasThinkingContent && !hasContent {
			// flush thinking content
			lastStreamResponse.Choices[i].Delta.ReasoningContent = nil
			lastStreamResponse.Choices[i].Delta.Reasoning = nil
		}
	}

	return helper.ObjectData(c, lastStreamResponse)
}

func OaiStreamHandler(c *gin.Context, info *relaycommon.RelayInfo, resp *http.Response) (*dto.Usage, *types.NewAPIError) {
	if resp == nil || resp.Body == nil {
		logger.LogError(c, "invalid response or response body")
		return nil, types.NewOpenAIError(fmt.Errorf("invalid response"), types.ErrorCodeBadResponse, http.StatusInternalServerError)
	}

	defer service.CloseResponseBodyGracefully(resp)

	model := info.UpstreamModelName
	var responseId string
	var createAt int64 = 0
	var systemFingerprint string
	var containStreamUsage bool
	var responseTextBuilder strings.Builder
	var toolCount int
	var usage = &dto.Usage{}
	var lastStreamData string
	var secondLastStreamData string // 存储倒数第二个stream data，用于音频模型
	seenStreamToolCalls := make(map[string]struct{})
	var streamFunctionCallNames []string
	streamChoiceStates := make(map[int]*chatStreamChoiceState)

	// 检查是否为音频模型
	isAudioModel := strings.Contains(strings.ToLower(model), "audio")

	helper.StreamScannerHandler(c, resp, info, func(data string, sr *helper.StreamResult) {
		if lastStreamData != "" {
			if err := HandleStreamFormat(c, info, lastStreamData, info.ChannelSetting.ForceFormat, info.ChannelSetting.ThinkingToContent); err != nil {
				common.SysLog("error handling stream format: " + err.Error())
				sr.Error(err)
			}
		}
		if len(data) > 0 {
			// 对音频模型，保存倒数第二个stream data
			if isAudioModel && lastStreamData != "" {
				secondLastStreamData = lastStreamData
			}

			lastStreamData = data
			observeChatStreamChunk(data, streamChoiceStates)
			collectStreamFunctionCallNames(data, seenStreamToolCalls, &streamFunctionCallNames)
			if err := processTokenData(info.RelayMode, data, &responseTextBuilder, &toolCount); err != nil {
				logger.LogError(c, "error processing stream token data: "+err.Error())
				sr.Error(err)
			}
		}
	})

	// 对音频模型，从倒数第二个stream data中提取usage信息
	if isAudioModel && secondLastStreamData != "" {
		var streamResp struct {
			Usage *dto.Usage `json:"usage"`
		}
		err := common.Unmarshal([]byte(secondLastStreamData), &streamResp)
		if err == nil && streamResp.Usage != nil && service.ValidUsage(streamResp.Usage) {
			usage = streamResp.Usage
			containStreamUsage = true

			if common.DebugEnabled {
				logger.LogDebug(c, "Audio model usage extracted from second last SSE: PromptTokens=%d, CompletionTokens=%d, TotalTokens=%d, InputTokens=%d, OutputTokens=%d",
					usage.PromptTokens, usage.CompletionTokens, usage.TotalTokens,
					usage.InputTokens, usage.OutputTokens)
			}
		}
	}

	// 处理最后的响应
	shouldSendLastResp := true
	if err := handleLastResponse(lastStreamData, &responseId, &createAt, &systemFingerprint, &model, &usage,
		&containStreamUsage, info, &shouldSendLastResp); err != nil {
		logger.LogError(c, fmt.Sprintf("error handling last response: %s, lastStreamData: [%s]", err.Error(), lastStreamData))
	}

	if info.RelayFormat == types.RelayFormatOpenAI {
		if shouldSendLastResp {
			_ = sendStreamData(c, info, lastStreamData, info.ChannelSetting.ForceFormat, info.ChannelSetting.ThinkingToContent)
		}
	}

	if shouldRepairChatStreamEOF(info, streamChoiceStates, lastStreamData) {
		terminalChunk := dto.ChatCompletionsStreamResponse{
			Id:      responseId,
			Object:  "chat.completion.chunk",
			Created: createAt,
			Model:   model,
			Choices: missingChatStreamFinishChoices(streamChoiceStates),
		}
		if terminalChunk.Id == "" {
			terminalChunk.Id = helper.GetResponseID(c)
		}
		if terminalChunk.Model == "" {
			terminalChunk.Model = info.UpstreamModelName
		}
		if err := helper.ObjectData(c, terminalChunk); err != nil {
			logger.LogError(c, "failed to repair chat stream EOF: "+err.Error())
		} else {
			logger.LogWarn(c, fmt.Sprintf("repaired chat stream EOF without finish_reason: choices=%d", len(terminalChunk.Choices)))
		}
	}

	if !containStreamUsage {
		usage = service.ResponseText2Usage(c, responseTextBuilder.String(), info.UpstreamModelName, info.GetEstimatePromptTokens())
		usage.CompletionTokens += toolCount * 7
	}

	applyUsagePostProcessing(info, usage, common.StringToByteSlice(lastStreamData))

	for _, name := range streamFunctionCallNames {
		info.CountBillableToolCall(dto.BuildInCallFunctionCall, name)
	}

	HandleFinalResponse(c, info, lastStreamData, responseId, createAt, model, systemFingerprint, usage, containStreamUsage)

	return usage, nil
}

type chatStreamChoiceState struct {
	sawToolCall     bool
	sawFinishReason bool
}

func observeChatStreamChunk(data string, states map[int]*chatStreamChoiceState) {
	var streamResponse dto.ChatCompletionsStreamResponse
	if err := common.UnmarshalJsonStr(data, &streamResponse); err != nil {
		return
	}
	for _, choice := range streamResponse.Choices {
		state := states[choice.Index]
		if state == nil {
			state = &chatStreamChoiceState{}
			states[choice.Index] = state
		}
		if len(choice.Delta.ToolCalls) > 0 {
			state.sawToolCall = true
		}
		if choice.FinishReason != nil && strings.TrimSpace(*choice.FinishReason) != "" {
			state.sawFinishReason = true
		}
	}
}

func shouldRepairChatStreamEOF(info *relaycommon.RelayInfo, states map[int]*chatStreamChoiceState, lastStreamData string) bool {
	if info == nil ||
		info.RelayMode != relayconstant.RelayModeChatCompletions ||
		info.RelayFormat != types.RelayFormatOpenAI ||
		info.StreamStatus == nil ||
		info.StreamStatus.EndReason != relaycommon.StreamEndReasonEOF ||
		info.StreamStatus.HasErrors() ||
		lastStreamData == "" ||
		len(states) == 0 {
		return false
	}
	for _, state := range states {
		if !state.sawFinishReason {
			return true
		}
	}
	return false
}

func missingChatStreamFinishChoices(states map[int]*chatStreamChoiceState) []dto.ChatCompletionsStreamResponseChoice {
	indices := make([]int, 0, len(states))
	for index, state := range states {
		if !state.sawFinishReason {
			indices = append(indices, index)
		}
	}
	sort.Ints(indices)

	choices := make([]dto.ChatCompletionsStreamResponseChoice, 0, len(indices))
	for _, index := range indices {
		finishReason := constant.FinishReasonStop
		if states[index].sawToolCall {
			finishReason = constant.FinishReasonToolCalls
		}
		choices = append(choices, dto.ChatCompletionsStreamResponseChoice{
			Delta:        dto.ChatCompletionsStreamResponseChoiceDelta{},
			FinishReason: &finishReason,
			Index:        index,
		})
	}
	return choices
}

func collectStreamFunctionCallNames(data string, seen map[string]struct{}, names *[]string) {
	var streamResponse dto.ChatCompletionsStreamResponse
	if err := common.UnmarshalJsonStr(data, &streamResponse); err != nil {
		return
	}
	for _, choice := range streamResponse.Choices {
		for i, tc := range choice.Delta.ToolCalls {
			name := tc.Function.Name
			if name == "" {
				continue
			}
			toolIdx := i
			if tc.Index != nil {
				toolIdx = *tc.Index
			}
			key := fmt.Sprintf("%d-%d", choice.Index, toolIdx)
			if _, ok := seen[key]; ok {
				continue
			}
			seen[key] = struct{}{}
			*names = append(*names, name)
		}
	}
}

func OpenaiHandler(c *gin.Context, info *relaycommon.RelayInfo, resp *http.Response) (*dto.Usage, *types.NewAPIError) {
	defer service.CloseResponseBodyGracefully(resp)

	var simpleResponse dto.OpenAITextResponse
	var readStarted time.Time
	if info.ACUMemEmbeddingTiming != nil {
		readStarted = time.Now()
	}
	const maxLocalEmbeddingResponse = 256 * 1024
	_, local := model.VerifiedACUMemLocalEmbedding(c)
	var reader io.Reader = resp.Body
	if local {
		reader = io.LimitReader(reader, maxLocalEmbeddingResponse+1)
	}
	responseBody, err := io.ReadAll(reader)
	if !readStarted.IsZero() {
		info.ACUMemEmbeddingTiming.ObserveBodyRead(time.Since(readStarted))
	}
	if err != nil {
		return nil, types.NewOpenAIError(err, types.ErrorCodeReadResponseBodyFailed, http.StatusInternalServerError)
	}
	if local && len(responseBody) > maxLocalEmbeddingResponse {
		return nil, types.NewOpenAIError(errors.New("local embedding response exceeds size limit"), types.ErrorCodeBadResponseBody, http.StatusBadGateway)
	}
	if info.ACUMemEmbeddingTiming == nil {
		logger.LogDebug(c, "upstream response body: %s", responseBody)
	}
	// Unmarshal to simpleResponse
	if info.ChannelType == constant.ChannelTypeOpenRouter && info.ChannelOtherSettings.IsOpenRouterEnterprise() {
		// 尝试解析为 openrouter enterprise
		var enterpriseResponse openrouter.OpenRouterEnterpriseResponse
		err = common.Unmarshal(responseBody, &enterpriseResponse)
		if err != nil {
			return nil, types.NewOpenAIError(err, types.ErrorCodeBadResponseBody, http.StatusInternalServerError)
		}
		if enterpriseResponse.Success {
			responseBody = enterpriseResponse.Data
		} else {
			logger.LogError(c, fmt.Sprintf("openrouter enterprise response success=false, data: %s", enterpriseResponse.Data))
			return nil, types.NewOpenAIError(fmt.Errorf("openrouter response success=false"), types.ErrorCodeBadResponseBody, http.StatusInternalServerError)
		}
	}

	err = common.Unmarshal(responseBody, &simpleResponse)
	if err != nil {
		return nil, types.NewOpenAIError(err, types.ErrorCodeBadResponseBody, http.StatusInternalServerError)
	}

	if oaiError := simpleResponse.GetOpenAIError(); oaiError != nil && oaiError.Type != "" {
		return nil, types.WithOpenAIError(*oaiError, resp.StatusCode)
	}
	if call, acuMem := model.VerifiedACUMemCall(c); acuMem && call.Endpoint == model.ACUMemEmbeddingEndpoint {
		embeddingRequest, ok := info.Request.(*dto.EmbeddingRequest)
		if !ok {
			return nil, types.NewOpenAIError(errors.New("service embedding request was unavailable"), types.ErrorCodeBadResponseBody, http.StatusBadGateway)
		}
		actualModel, usage, err := validateACUMemEmbedding(responseBody, embeddingRequest, c.GetInt(model.ACUMemEmbeddingDimensionsKey))
		if err != nil {
			return nil, types.NewOpenAIError(err, types.ErrorCodeBadResponseBody, http.StatusBadGateway)
		}
		c.Set("acu_mem_embedding_actual_model", actualModel)
		settlementStarted := time.Now()
		var settlementErr error
		if local {
			if actualModel != model.ACUMemLocalEmbeddingModel {
				return nil, types.NewOpenAIError(errors.New("unexpected local embedding model"), types.ErrorCodeBadResponseBody, http.StatusBadGateway)
			}
			settlementErr = model.SettleACUMemEmbedding(c, model.RecordConsumeLogParams{
				ChannelId: info.ChannelId, TokenId: info.TokenId, TokenName: c.GetString("token_name"), Group: info.UsingGroup,
				ModelName: actualModel, PromptTokens: usage.PromptTokens, Other: map[string]any{"actual_model": actualModel},
			})
		} else {
			settlementErr = service.PostTextConsumeQuota(c, info, usage, nil)
		}
		if timing := info.ACUMemEmbeddingTiming; timing != nil {
			timing.ObserveSettlement(time.Since(settlementStarted))
		}
		if settlementErr != nil {
			return nil, types.NewOpenAIError(errors.New("embedding settlement could not be confirmed"), types.ErrorCodeBadResponse, http.StatusBadGateway)
		}
		c.Data(http.StatusOK, "application/json", responseBody)
		return usage, nil
	}

	for _, choice := range simpleResponse.Choices {
		if choice.FinishReason == constant.FinishReasonContentFilter {
			common.SetContextKey(c, constant.ContextKeyAdminRejectReason, "openai_finish_reason=content_filter")
			break
		}
	}

	for _, choice := range simpleResponse.Choices {
		for _, tc := range choice.Message.ParseToolCalls() {
			info.CountBillableToolCall(dto.BuildInCallFunctionCall, tc.Function.Name)
		}
	}

	forceFormat := false
	if info.ChannelSetting.ForceFormat {
		forceFormat = true
	}

	usageModified := false
	if simpleResponse.Usage.PromptTokens == 0 {
		completionTokens := simpleResponse.Usage.CompletionTokens
		if completionTokens == 0 {
			for _, choice := range simpleResponse.Choices {
				ctkm := service.CountTextToken(choice.Message.StringContent()+choice.Message.GetReasoningContent(), info.UpstreamModelName)
				completionTokens += ctkm
			}
		}
		simpleResponse.Usage = dto.Usage{
			PromptTokens:     info.GetEstimatePromptTokens(),
			CompletionTokens: completionTokens,
			TotalTokens:      info.GetEstimatePromptTokens() + completionTokens,
		}
		usageModified = true
	}

	applyUsagePostProcessing(info, &simpleResponse.Usage, responseBody)

	switch info.RelayFormat {
	case types.RelayFormatOpenAI:
		if usageModified {
			var bodyMap map[string]interface{}
			err = common.Unmarshal(responseBody, &bodyMap)
			if err != nil {
				return nil, types.NewOpenAIError(err, types.ErrorCodeBadResponseBody, http.StatusInternalServerError)
			}
			bodyMap["usage"] = simpleResponse.Usage
			responseBody, _ = common.Marshal(bodyMap)
		}
		if forceFormat {
			responseBody, err = common.Marshal(simpleResponse)
			if err != nil {
				return nil, types.NewError(err, types.ErrorCodeBadResponseBody)
			}
		} else {
			break
		}
	case types.RelayFormatClaude:
		convertResult, err := relayconvert.ConvertResponse(c, info, types.RelayFormatClaude, &simpleResponse)
		if err != nil {
			return nil, types.NewError(err, types.ErrorCodeBadResponseBody)
		}
		claudeRespStr, err := common.Marshal(convertResult.Value)
		if err != nil {
			return nil, types.NewError(err, types.ErrorCodeBadResponseBody)
		}
		responseBody = claudeRespStr
	case types.RelayFormatGemini:
		convertResult, err := relayconvert.ConvertResponse(c, info, types.RelayFormatGemini, &simpleResponse)
		if err != nil {
			return nil, types.NewError(err, types.ErrorCodeBadResponseBody)
		}
		geminiRespStr, err := common.Marshal(convertResult.Value)
		if err != nil {
			return nil, types.NewError(err, types.ErrorCodeBadResponseBody)
		}
		responseBody = geminiRespStr
	}

	service.IOCopyBytesGracefully(c, resp, responseBody)

	return &simpleResponse.Usage, nil
}
