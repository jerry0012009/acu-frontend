package middleware

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"mime"
	"net"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
	"gorm.io/gorm"
)

const acuMemServicePath = "/internal/services/acu-mem"
const ACUMemIngressPrefix = acuMemServicePath + "/v1"
const acuMemServiceAuthenticatedKey = "acu_mem_service_authenticated"

var acuMemBearerPattern = regexp.MustCompile(`(?i:^bearer) (sk-)?[A-Za-z0-9]{48}$`)
var acuMemCallKeyPattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

const maxACUMemEmbeddingDimensions = 32768

const (
	maxACUMemInlineImageBytes      = 4 * 1024 * 1024
	maxACUMemInlineImageTotalBytes = 8 * 1024 * 1024
	maxACUMemIdleChatBodyBytes     = 256 * 1024
)

func ACUMemRejectUnsupportedRoute() gin.HandlerFunc {
	return func(c *gin.Context) {
		if c.FullPath() == "" && (c.Request.URL.Path == acuMemServicePath || strings.HasPrefix(c.Request.URL.Path, acuMemServicePath+"/")) {
			c.Header("Cache-Control", "no-store")
			c.AbortWithStatus(http.StatusNotFound)
			return
		}
		c.Next()
	}
}

func ACUMemServiceAuth() gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Header("Cache-Control", "no-store")
		secret := os.Getenv("ACU_MEM_SERVICE_KEY")
		peerHost, _, _ := net.SplitHostPort(c.Request.RemoteAddr)
		peer := net.ParseIP(peerHost)
		allowed := peer.IsLoopback()
		if configuredPeer := os.Getenv("ACU_MEM_SERVICE_PEER_IP"); configuredPeer != "" {
			allowed = (peer.IsLoopback() || peer.IsPrivate()) && peer.Equal(net.ParseIP(configuredPeer))
		}
		serviceKeys := c.Request.Header.Values("X-ACU-Mem-Service-Key")
		c.Request.Header.Del("X-ACU-Mem-Service-Key")
		if !allowed || len(secret) < 32 || subtle.ConstantTimeCompare([]byte(secret), []byte(os.Getenv("ACU_TRUSTED_IDENTITY_SECRET"))) == 1 ||
			len(serviceKeys) != 1 || subtle.ConstantTimeCompare([]byte(secret), []byte(serviceKeys[0])) != 1 {
			abortWithOpenAiMessage(c, http.StatusNotFound, "service route unavailable")
			return
		}
		if c.Request.URL.RawQuery != "" || c.Request.URL.ForceQuery {
			abortWithOpenAiMessage(c, http.StatusBadRequest, "query parameters are unsupported")
			return
		}
		path := c.FullPath()
		mint, validate := path == acuMemIdleMintPath, path == acuMemIdleValidatePath
		bearers := c.Request.Header.Values("Authorization")
		grants := c.Request.Header.Values(acuMemIdleGrantHeader)
		operations := c.Request.Header.Values(acuMemIdleOperationHeader)
		steps := c.Request.Header.Values(acuMemIdleStepHeader)
		keys := c.Request.Header.Values("Idempotency-Key")
		traceIDs := c.Request.Header.Values(model.ACUMemTraceHeader)
		contentType := c.GetHeader("Content-Type")
		c.Request.Header = make(http.Header)
		c.Request.Header.Set("Content-Type", contentType)
		if len(traceIDs) == 1 && model.ValidACUMemTraceID(traceIDs[0]) {
			c.Request.Header.Set(model.ACUMemTraceHeader, traceIDs[0])
		}
		c.Set(acuMemServiceAuthenticatedKey, true)
		if validate || len(grants)+len(operations)+len(steps) > 0 {
			if mint || len(bearers) != 0 || len(grants) != 1 {
				abortWithOpenAiMessage(c, http.StatusUnauthorized, "idle grant required")
				return
			}
			if !authenticateACUMemIdle(c, grants[0], operations, steps, keys, validate) {
				return
			}
		} else {
			if len(bearers) != 1 || !acuMemBearerPattern.MatchString(bearers[0]) {
				abortWithOpenAiMessage(c, http.StatusUnauthorized, "caller bearer required")
				return
			}
			c.Request.Header.Set("Authorization", "Bearer "+bearers[0][7:])
		}
		if c.Request.Method == http.MethodPost && !mint && !validate {
			if len(keys) != 1 || !acuMemCallKeyPattern.MatchString(keys[0]) {
				abortWithOpenAiMessage(c, http.StatusBadRequest, "one lowercase UUIDv4 Idempotency-Key is required")
				return
			}
			c.Set("acu_mem_call_key", keys[0])
			c.Request.URL.Path = "/v1" + strings.TrimPrefix(path, ACUMemIngressPrefix)
			c.Request.URL.RawPath = ""
		}
		c.Next()
	}
}

func authorizeACUMemLocalEmbedding(c *gin.Context, recall bool) bool {
	userID, tokenID := c.GetInt("id"), c.GetInt("token_id")
	if !c.GetBool(acuMemServiceAuthenticatedKey) || userID <= 0 || tokenID <= 0 || model.ACUMemLocalEmbeddingSocket() == "" {
		return false
	}
	if _, invalid := c.Get("acu_routing_policy_error"); invalid {
		return false
	}
	caller := [2]int{userID, tokenID}
	if approved, ok := c.Get(model.ACUMemLocalEmbeddingCallerKey); ok {
		return approved == caller
	}
	if !service.ACUMemLocalEmbeddingEnabled(c.Request.Context(), userID, recall) {
		return false
	}
	c.Set(model.ACUMemLocalEmbeddingCallerKey, caller)
	return true
}

func ACUMemValidateCall() gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Request.Header.Del("Authorization")
		mediaType, _, _ := mime.ParseMediaType(c.GetHeader("Content-Type"))
		if mediaType != "application/json" {
			abortWithOpenAiMessage(c, http.StatusUnsupportedMediaType, "application/json is required")
			return
		}
		c.Request.Header.Set("Content-Type", mediaType)
		storage, err := common.GetBodyStorage(c)
		if err != nil {
			status := http.StatusBadRequest
			if common.IsRequestBodyTooLargeError(err) {
				status = http.StatusRequestEntityTooLarge
			}
			abortWithOpenAiMessage(c, status, "request body is unavailable")
			return
		}
		body, err := storage.Bytes()
		if err != nil {
			abortWithOpenAiMessage(c, http.StatusBadRequest, "request body is unavailable")
			return
		}
		digest := sha256.Sum256(body)
		c.Set("acu_mem_payload_hash", hex.EncodeToString(digest[:]))
		if repeatACUMemCall(c) {
			return
		}
		if !common.LogConsumeEnabled || common.DebugEnabled {
			abortWithOpenAiMessage(c, http.StatusServiceUnavailable, "service logging configuration is unavailable")
			return
		}
		chat := c.Request.URL.Path == model.ACUMemChatEndpoint
		if !chat && !model.ACUMemEmbeddingAccountingAvailable() {
			abortWithOpenAiMessage(c, http.StatusServiceUnavailable, "embedding billing requires synchronous same-database consumption logging")
			return
		}
		configuredModel := os.Getenv("ACU_MEM_EMBEDDING_MODEL")
		local := !chat && gjson.GetBytes(body, "model").Str == model.ACUMemLocalEmbeddingModel
		if chat {
			configuredModel = os.Getenv("ACU_MEM_CHAT_MODEL")
		} else if local {
			configuredModel = model.ACUMemLocalEmbeddingModel
		} else if model.ACUMemLocalEmbeddingRequired() {
			abortWithOpenAiMessage(c, http.StatusForbidden, "local embedding required")
			return
		}
		if configuredModel == "" || len(configuredModel) > 128 || strings.EqualFold(configuredModel, "acu-auto") || strings.EqualFold(configuredModel, "acu-high") {
			abortWithOpenAiMessage(c, http.StatusServiceUnavailable, "fixed model is unavailable")
			return
		}
		if !validACUMemBody(body, chat, configuredModel) {
			abortWithOpenAiMessage(c, http.StatusBadRequest, "unsupported request fields or model")
			return
		}
		_, idle := acuMemIdleFromContext(c)
		if idle && !validIdleModelBody(chat, body) {
			abortWithOpenAiMessage(c, http.StatusBadRequest, "request exceeds idle grant model scope")
			return
		}
		if !chat {
			dimensions := gjson.GetBytes(body, "dimensions")
			if local {
				if len(body) > 96*1024 || dimensions.Exists() || gjson.GetBytes(body, "encoding_format").Exists() {
					abortWithOpenAiMessage(c, http.StatusBadRequest, "unsupported local embedding dimensions, encoding, or body size")
					return
				}
				c.Set(model.ACUMemEmbeddingDimensionsKey, model.ACUMemLocalEmbeddingDimensions)
			} else {
				configuredDimensions := os.Getenv("ACU_MEM_EMBEDDING_DIMENSIONS")
				if dimensions.Exists() {
					configuredDimensions = dimensions.Raw
				}
				value, err := strconv.Atoi(configuredDimensions)
				if err != nil || value < 1 || value > maxACUMemEmbeddingDimensions {
					status := http.StatusServiceUnavailable
					if dimensions.Exists() {
						status = http.StatusBadRequest
					}
					abortWithOpenAiMessage(c, status, "valid embedding dimensions are required")
					return
				}
				c.Set(model.ACUMemEmbeddingDimensionsKey, value)
			}
		}
		if common.GetContextKeyBool(c, constant.ContextKeyTokenModelLimitEnabled) {
			limits, _ := common.GetContextKeyType[map[string]bool](c, constant.ContextKeyTokenModelLimit)
			if !limits[ratio_setting.FormatMatchingModelName(configuredModel)] {
				abortWithOpenAiMessage(c, http.StatusForbidden, "caller token does not allow this model")
				return
			}
		}
		if local {
			recall := !idle && acuMemRecallQuery(gjson.GetBytes(body, "input"))
			if !authorizeACUMemLocalEmbedding(c, recall) {
				abortWithOpenAiMessage(c, http.StatusForbidden, "caller is not enabled for local embedding")
				return
			}
		}
		c.Next()
	}
}

func acuMemRecallQuery(input gjson.Result) bool {
	items := input.Array()
	if len(items) == 0 || len(items) > 2 {
		return false
	}
	for _, item := range items {
		text, found := strings.CutPrefix(item.Str, "query: ")
		if !found || text == "" || len(text) > 32*1024 {
			return false
		}
	}
	return true
}

func validACUMemBody(body []byte, chat bool, modelName string) bool {
	if !gjson.ValidBytes(body) {
		return false
	}
	root := gjson.ParseBytes(body)
	if !root.IsObject() || root.Get("model").Type != gjson.String || root.Get("model").Str != modelName {
		return false
	}
	seen := make(map[string]bool)
	valid := true
	root.ForEach(func(key, value gjson.Result) bool {
		if seen[key.Str] {
			valid = false
			return false
		}
		seen[key.Str] = true
		switch key.Str {
		case "model":
		case "messages":
			valid = chat && validACUMemMessages(value)
		case "temperature", "top_p", "max_tokens", "max_completion_tokens":
			valid = chat && value.Type == gjson.Number
		case "stream":
			valid = chat && value.Type == gjson.False
		case "input":
			valid = !chat && validACUMemEmbeddingInput(value)
		case "encoding_format":
			valid = !chat && value.Type == gjson.String && (value.Str == "float" || value.Str == "base64")
		case "dimensions":
			valid = !chat && value.Type == gjson.Number
		default:
			valid = false
		}
		return valid
	})
	return valid && (seen["messages"] || seen["input"])
}

func validACUMemEmbeddingInput(input gjson.Result) bool {
	if input.Type == gjson.String {
		return input.Str != ""
	}
	if !input.IsArray() {
		return false
	}
	items := input.Array()
	for _, item := range items {
		if item.Type != gjson.String || item.Str == "" {
			return false
		}
	}
	return len(items) > 0
}

func validACUMemMessages(messages gjson.Result) bool {
	if !messages.IsArray() || len(messages.Array()) == 0 {
		return false
	}
	var imageBytes int64
	for _, message := range messages.Array() {
		fields := 0
		valid := message.IsObject()
		message.ForEach(func(key, value gjson.Result) bool {
			fields++
			valid = valid && (key.Str == "content" || key.Str == "role")
			if key.Str == "role" {
				valid = valid && value.Type == gjson.String
			}
			return valid
		})
		role := message.Get("role").Str
		content := message.Get("content")
		if !valid || fields != 2 || (role != "system" && role != "user" && role != "assistant" && role != "developer") {
			return false
		}
		if content.Type == gjson.String {
			continue
		}
		if role != "user" || !validACUMemUserContent(content, &imageBytes) {
			return false
		}
	}
	return true
}

func validACUMemUserContent(content gjson.Result, imageBytes *int64) bool {
	if !content.IsArray() || len(content.Array()) == 0 {
		return false
	}
	for _, part := range content.Array() {
		if !part.IsObject() {
			return false
		}
		fields := 0
		valid := true
		part.ForEach(func(key, value gjson.Result) bool {
			fields++
			switch key.Str {
			case "type":
				valid = value.Type == gjson.String && (value.Str == "text" || value.Str == "image_url")
			case "text":
				valid = value.Type == gjson.String && part.Get("type").Str == "text"
			case "image_url":
				valid = part.Get("type").Str == "image_url" && validACUMemInlineImage(value, imageBytes)
			default:
				valid = false
			}
			return valid
		})
		if !valid {
			return false
		}
		switch part.Get("type").Str {
		case "text":
			if fields != 2 || part.Get("text").Type != gjson.String {
				return false
			}
		case "image_url":
			if fields != 2 || !part.Get("image_url").IsObject() {
				return false
			}
		default:
			return false
		}
	}
	return true
}

func validACUMemInlineImage(imageURL gjson.Result, totalBytes *int64) bool {
	if !imageURL.IsObject() {
		return false
	}
	fields := 0
	var url string
	valid := true
	imageURL.ForEach(func(key, value gjson.Result) bool {
		fields++
		if key.Str != "url" || value.Type != gjson.String {
			valid = false
			return false
		}
		url = value.Str
		return true
	})
	if !valid || fields != 1 {
		return false
	}

	mimeType, decoded, ok := decodeACUMemInlineImage(url)
	if !ok || !validACUMemImageSignature(mimeType, decoded) {
		return false
	}
	if len(decoded) > maxACUMemInlineImageBytes {
		return false
	}
	if *totalBytes > maxACUMemInlineImageTotalBytes-int64(len(decoded)) {
		return false
	}
	*totalBytes += int64(len(decoded))
	return true
}

func decodeACUMemInlineImage(url string) (string, []byte, bool) {
	mimeType, encoded, ok := splitACUMemInlineImageURL(url)
	if !ok || encoded == "" || strings.ContainsAny(encoded, " \t\r\n") ||
		len(encoded) > ((maxACUMemInlineImageBytes+2)/3)*4 {
		return "", nil, false
	}
	decoded, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		decoded, err = base64.RawStdEncoding.DecodeString(encoded)
	}
	if err != nil {
		return "", nil, false
	}
	return mimeType, decoded, true
}

func splitACUMemInlineImageURL(url string) (string, string, bool) {
	for _, mimeType := range []string{"png", "jpeg", "webp"} {
		prefix := "data:image/" + mimeType + ";base64,"
		if strings.HasPrefix(url, prefix) {
			return "image/" + mimeType, strings.TrimPrefix(url, prefix), true
		}
	}
	return "", "", false
}

func validACUMemImageSignature(mimeType string, data []byte) bool {
	switch mimeType {
	case "image/png":
		return bytes.HasPrefix(data, []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a})
	case "image/jpeg":
		return bytes.HasPrefix(data, []byte{0xff, 0xd8, 0xff})
	case "image/webp":
		return len(data) >= 12 && bytes.Equal(data[:4], []byte("RIFF")) && bytes.Equal(data[8:12], []byte("WEBP"))
	default:
		return false
	}
}

func ACUMemClaim() gin.HandlerFunc {
	return func(c *gin.Context) {
		endpoint := c.Request.URL.Path
		if !model.ACUMemChannelMatches(c, endpoint) {
			abortWithOpenAiMessage(c, http.StatusServiceUnavailable, "service channel is unavailable")
			return
		}
		call := model.ACUMemCall{
			UserID: c.GetInt("id"), TokenID: c.GetInt("token_id"), Key: c.GetString("acu_mem_call_key"),
			RequestID: model.ACUMemRequestPrefix + common.NewRequestId(), Endpoint: endpoint,
			Model: common.GetContextKeyString(c, constant.ContextKeyOriginalModel), ChannelID: common.GetContextKeyInt(c, constant.ContextKeyChannelId),
			PayloadHash: c.GetString("acu_mem_payload_hash"), PolicyVersion: model.ACUMemPolicyVersion, State: model.ACUMemUnknown,
		}
		if call.Model == model.ACUMemLocalEmbeddingModel && !model.ACUMemLocalEmbeddingChannel(call.ChannelID) {
			abortWithOpenAiMessage(c, http.StatusServiceUnavailable, "service channel is unavailable")
			return
		}
		var created bool
		var err error
		if idle, ok := acuMemIdleFromContext(c); ok {
			created, err = idle.claimStep(c, call)
		} else {
			created, err = model.ClaimACUMemCall(c.Request.Context(), &call)
		}
		if errors.Is(err, errIdleStepOrder) {
			abortWithOpenAiMessage(c, http.StatusConflict, "preceding idle model step is unavailable")
			return
		}
		if err != nil {
			abortWithOpenAiMessage(c, http.StatusServiceUnavailable, "could not establish call identity")
			return
		}
		if !created {
			if !repeatACUMemCall(c) {
				abortWithOpenAiMessage(c, http.StatusServiceUnavailable, "could not establish call identity")
			}
			return
		}
		c.Set(model.ACUMemContextKey, call)
		c.Set(common.RequestIdKey, call.RequestID)
		c.Request = c.Request.WithContext(context.WithValue(c.Request.Context(), common.RequestIdKey, call.RequestID))
		c.Header(common.RequestIdKey, call.RequestID)
		c.Next()
	}
}

func repeatACUMemCall(c *gin.Context) bool {
	existing, err := model.FindACUMemCall(c.Request.Context(), c.GetInt("id"), c.GetString("acu_mem_call_key"))
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return false
	}
	policy, digest := model.ACUMemPolicyVersion, c.GetString("acu_mem_payload_hash")
	if idle, ok := acuMemIdleFromContext(c); ok {
		policy, digest = model.ACUMemIdleStepPolicy, idle.stepDigest(digest)
	}
	if err != nil {
		abortWithOpenAiMessage(c, http.StatusServiceUnavailable, "could not establish call identity")
	} else if existing.TokenID != c.GetInt("token_id") || existing.PayloadHash != digest ||
		existing.Endpoint != c.Request.URL.Path || existing.PolicyVersion != policy {
		abortWithOpenAiMessage(c, http.StatusConflict, "call key is bound to a different request")
	} else {
		acuMemReceipt(c, existing, http.StatusConflict)
	}
	return true
}

func ACUMemStatus(c *gin.Context) {
	c.Request.Header.Del("Authorization")
	key := c.Param("key")
	if !acuMemCallKeyPattern.MatchString(key) {
		abortWithOpenAiMessage(c, http.StatusNotFound, "call not found")
		return
	}
	call, err := model.FindACUMemCall(c.Request.Context(), c.GetInt("id"), key)
	policy := model.ACUMemPolicyVersion
	if _, ok := acuMemIdleFromContext(c); ok {
		policy = model.ACUMemIdleStepPolicy
	}
	if errors.Is(err, gorm.ErrRecordNotFound) || (err == nil && (call.TokenID != c.GetInt("token_id") || call.PolicyVersion != policy)) {
		abortWithOpenAiMessage(c, http.StatusNotFound, "call not found")
		return
	}
	if err != nil {
		abortWithOpenAiMessage(c, http.StatusServiceUnavailable, "could not look up call")
		return
	}
	acuMemReceipt(c, call, http.StatusOK)
}

func acuMemReceipt(c *gin.Context, call model.ACUMemCall, status int) {
	state, err := model.ACUMemCallState(c.Request.Context(), call)
	if err != nil {
		abortWithOpenAiMessage(c, http.StatusServiceUnavailable, "could not look up call state")
		return
	}
	c.Header(common.RequestIdKey, call.RequestID)
	c.AbortWithStatusJSON(status, gin.H{"request_id": call.RequestID, "state": state, "result_available": false})
}
