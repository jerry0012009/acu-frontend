package middleware

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
	"gorm.io/gorm"
)

const (
	acuMemIdleMintPath        = ACUMemIngressPrefix + "/idle-grants"
	acuMemIdleValidatePath    = acuMemIdleMintPath + "/validate"
	acuMemIdleGrantHeader     = "X-ACU-Mem-Idle-Grant"
	acuMemIdleOperationHeader = "X-ACU-Mem-Operation-ID"
	acuMemIdleStepHeader      = "X-ACU-Mem-Step"
	acuMemIdleContextKey      = "acu_mem_idle_scope"
	idleGrantPrefix           = "ig1."
	idleGrantDelay            = int64(6 * time.Hour / time.Second)
	idleGrantWindow           = int64(15 * time.Minute / time.Second)
	idleMintTolerance         = int64(2 * time.Minute / time.Second)
	idleStepLimit             = 32
	idleMaxEnvelopeBytes      = 4096
)

var (
	idleOpaqueID = regexp.MustCompile(`^[A-Za-z0-9_.:-]{1,128}$`)
	idleSHA256   = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

type idleOperationScope struct {
	UserID      string `json:"user_id"`
	OperationID string `json:"operation_id"`
	GraphID     string `json:"graph_id"`
	PayloadSHA  string `json:"payload_sha256"`
}

type idleMintRequest struct {
	idleOperationScope
	TokenID   string `json:"token_id"`
	RequestID string `json:"request_id"`
	NotBefore int64  `json:"not_before"`
}

type idleGrantClaims struct {
	idleMintRequest
	Expires   int64  `json:"expires"`
	CallerMAC string `json:"caller_mac"`
}

type acuMemIdleScope struct {
	claims      idleGrantClaims
	digest      string
	previousKey string
}

func idleHash(payload string) string {
	digest := sha256.Sum256([]byte(payload))
	return hex.EncodeToString(digest[:])
}

func idleMAC(secret, domain string, payload []byte) []byte {
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = io.WriteString(mac, domain+"\x00")
	_, _ = mac.Write(payload)
	return mac.Sum(nil)
}

func idleSigningKey() string {
	serviceKey := os.Getenv("ACU_MEM_SERVICE_KEY")
	if len(serviceKey) < 32 || common.CryptoSecret == "" || common.CryptoSecret == serviceKey || common.CryptoSecret == os.Getenv("ACU_TRUSTED_IDENTITY_SECRET") {
		return ""
	}
	return string(idleMAC(common.CryptoSecret, "acu-mem-idle-key-v1", []byte(serviceKey)))
}

func idleCallerMAC(secret string, token model.Token, user *model.User, receiptOnly bool) (string, bool) {
	if user.Id != token.UserId || user.Status != common.UserStatusEnabled ||
		(token.Status != common.TokenStatusEnabled && !(receiptOnly && token.Status == common.TokenStatusExhausted)) ||
		(token.ExpiredTime != -1 && token.ExpiredTime <= time.Now().Unix()) || len(token.GetIpLimits()) != 0 {
		return "", false
	}
	required := max(1, common.PreConsumedQuota)
	if !receiptOnly && (user.Quota < required || (!token.UnlimitedQuota && token.RemainQuota < required)) {
		return "", false
	}
	token.Status, token.UsedQuota, token.RemainQuota, token.AccessedTime = 0, 0, 0, 0
	data, err := common.Marshal([]any{token, user.AuthVersion, user.Group, user.Setting})
	if err != nil {
		return "", false
	}
	return hex.EncodeToString(idleMAC(secret, "acu-mem-idle-caller-v1", data)), true
}

func readIdleBody(c *gin.Context, dest any, fields ...string) bool {
	media, _, _ := mime.ParseMediaType(c.GetHeader("Content-Type"))
	body, err := io.ReadAll(io.LimitReader(c.Request.Body, idleMaxEnvelopeBytes+1))
	if media != "application/json" || err != nil || len(body) > idleMaxEnvelopeBytes || !gjson.ValidBytes(body) {
		return false
	}
	root := gjson.ParseBytes(body)
	if !root.IsObject() {
		return false
	}
	expected := make(map[string]bool, len(fields))
	for _, field := range fields {
		expected[field] = true
	}
	valid := true
	root.ForEach(func(key, _ gjson.Result) bool {
		valid = expected[key.Str]
		delete(expected, key.Str)
		return valid
	})
	return valid && len(expected) == 0 && common.Unmarshal(body, dest) == nil
}

func ACUMemMintIdleGrant(c *gin.Context) {
	bearer := strings.TrimPrefix(c.GetHeader("Authorization"), "Bearer ")
	c.Request.Header.Del("Authorization")
	secret := idleSigningKey()
	if secret == "" || !idleAccountingReady() || !c.GetBool(acuMemServiceAuthenticatedKey) {
		abortWithOpenAiMessage(c, http.StatusNotFound, "idle grants unavailable")
		return
	}
	var input idleMintRequest
	now := time.Now().Unix()
	if !readIdleBody(c, &input, "user_id", "token_id", "request_id", "operation_id", "graph_id", "payload_sha256", "not_before") ||
		!acuMemCallKeyPattern.MatchString(input.OperationID) || !idleSHA256.MatchString(input.PayloadSHA) || !idleOpaqueID.MatchString(input.RequestID) ||
		input.GraphID != "router" || strings.HasPrefix(strings.ToLower(input.RequestID), model.ACUMemRequestPrefix) ||
		input.NotBefore < now+idleGrantDelay-idleMintTolerance || input.NotBefore > now+idleGrantDelay+idleMintTolerance ||
		strings.Contains(input.RequestID, strings.TrimPrefix(bearer, "sk-")) {
		abortWithOpenAiMessage(c, http.StatusBadRequest, "invalid idle grant request")
		return
	}
	token, err := model.ValidateACUMemCallerToken(strings.TrimPrefix(bearer, "sk-"), false)
	if err != nil || strconv.Itoa(token.Id) != input.TokenID || strconv.Itoa(token.UserId) != input.UserID {
		abortWithOpenAiMessage(c, http.StatusUnauthorized, "idle caller denied")
		return
	}
	user, err := model.GetUserById(token.UserId, false)
	if err != nil {
		abortWithOpenAiMessage(c, http.StatusForbidden, "idle caller denied")
		return
	}
	expires := input.NotBefore + idleGrantWindow
	callerMAC, allowed := idleCallerMAC(secret, *token, user, false)
	token.Key = ""
	if !allowed || !authorizeRelayToken(c, token, user.ToBaseUser(), nil) || !idleAllowsModels(c, token) {
		if !c.IsAborted() {
			abortWithOpenAiMessage(c, http.StatusForbidden, "idle caller denied")
		}
		return
	}
	if !model.ACUMemIdleOriginMatches(c.Request.Context(), user.Id, token.Id, input.RequestID) {
		abortWithOpenAiMessage(c, http.StatusForbidden, "idle origin is unavailable")
		return
	}
	data, err := common.Marshal(idleGrantClaims{idleMintRequest: input, Expires: expires, CallerMAC: callerMAC})
	if err != nil {
		abortWithOpenAiMessage(c, http.StatusServiceUnavailable, "idle grant unavailable")
		return
	}
	grant := idleGrantPrefix + base64.RawURLEncoding.EncodeToString(data) + "." + base64.RawURLEncoding.EncodeToString(idleMAC(secret, "acu-mem-idle-grant-v1", data))
	c.JSON(http.StatusOK, gin.H{"grant": grant})
}

func authenticateACUMemIdle(c *gin.Context, grant string, operations, steps, keys []string, validate bool) bool {
	secret := idleSigningKey()
	if secret == "" {
		abortWithOpenAiMessage(c, http.StatusNotFound, "idle grants unavailable")
		return false
	}
	encoded, signature, split := strings.Cut(strings.TrimPrefix(grant, idleGrantPrefix), ".")
	encoding := base64.RawURLEncoding.Strict()
	if len(grant) > idleMaxEnvelopeBytes || !strings.HasPrefix(grant, idleGrantPrefix) || !split || strings.ContainsAny(grant, "\r\n") {
		abortWithOpenAiMessage(c, http.StatusUnauthorized, "invalid idle grant")
		return false
	}
	data, err := encoding.DecodeString(encoded)
	mac, sigErr := encoding.DecodeString(signature)
	var claims idleGrantClaims
	if err != nil || sigErr != nil || !hmac.Equal(mac, idleMAC(secret, "acu-mem-idle-grant-v1", data)) || common.Unmarshal(data, &claims) != nil {
		abortWithOpenAiMessage(c, http.StatusUnauthorized, "invalid idle grant")
		return false
	}
	idle := acuMemIdleScope{claims: claims, digest: idleHash(grant)}
	if validate {
		if len(operations)+len(steps)+len(keys) != 0 {
			abortWithOpenAiMessage(c, http.StatusBadRequest, "unexpected idle validation headers")
			return false
		}
	} else {
		key := c.Param("key")
		if c.Request.Method == http.MethodPost && len(keys) == 1 {
			key = keys[0]
		}
		if len(operations) != 1 || operations[0] != claims.OperationID || len(steps) != 1 || (c.Request.Method == http.MethodGet && len(keys) != 0) {
			abortWithOpenAiMessage(c, http.StatusForbidden, "idle step scope mismatch")
			return false
		}
		step, err := strconv.Atoi(steps[0])
		if err != nil || step < 1 || step > idleStepLimit || strconv.Itoa(step) != steps[0] || key != idleStepKey(claims.OperationID, step) {
			abortWithOpenAiMessage(c, http.StatusForbidden, "idle step scope mismatch")
			return false
		}
		if step > 1 {
			idle.previousKey = idleStepKey(claims.OperationID, step-1)
		}
	}
	c.Set(acuMemIdleContextKey, idle)
	return true
}

func idleStepKey(operationID string, step int) string {
	digest := sha256.Sum256([]byte("acu-mem-idle-step-v1:" + operationID + ":" + strconv.Itoa(step)))
	digest[6] = (digest[6] & 0x0f) | 0x40
	digest[8] = (digest[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", digest[:4], digest[4:6], digest[6:8], digest[8:10], digest[10:16])
}

func acuMemIdleFromContext(c *gin.Context) (acuMemIdleScope, bool) {
	value, _ := c.Get(acuMemIdleContextKey)
	idle, ok := value.(acuMemIdleScope)
	return idle, ok
}

func (idle acuMemIdleScope) currentCaller(c *gin.Context, receiptOnly bool) (*model.Token, *model.User, bool) {
	secret := idleSigningKey()
	claims := idle.claims
	now := time.Now().Unix()
	if secret == "" || !idleAccountingReady() || claims.NotBefore > now || claims.Expires <= now ||
		claims.Expires-claims.NotBefore != idleGrantWindow || c.Request.Context().Err() != nil {
		return nil, nil, false
	}
	userID, userErr := strconv.Atoi(claims.UserID)
	tokenID, tokenErr := strconv.Atoi(claims.TokenID)
	if userErr != nil || userID <= 0 || tokenErr != nil || tokenID <= 0 || claims.GraphID != "router" {
		return nil, nil, false
	}
	token, err := model.GetTokenByIds(tokenID, userID)
	if err != nil {
		return nil, nil, false
	}
	user, err := model.GetUserById(userID, false)
	if err != nil {
		return nil, nil, false
	}
	mac, allowed := idleCallerMAC(secret, *token, user, receiptOnly)
	token.Key = ""
	return token, user, allowed && hmac.Equal([]byte(mac), []byte(claims.CallerMAC))
}

func idleAccountingReady() bool {
	return model.ACUMemEmbeddingAccountingAvailable() && !common.DebugEnabled
}

func idleAllowsModels(c *gin.Context, token *model.Token) bool {
	if _, invalid := c.Get("acu_routing_policy_error"); invalid {
		return false
	}
	chat, embedding := os.Getenv("ACU_MEM_CHAT_MODEL"), os.Getenv("ACU_MEM_EMBEDDING_MODEL")
	local := model.ACUMemLocalEmbeddingRequired()
	if local {
		embedding = model.ACUMemLocalEmbeddingModel
	}
	if chat == "" || embedding == "" {
		return false
	}
	if token.ModelLimitsEnabled {
		limits := token.GetModelLimitsMap()
		if !limits[ratio_setting.FormatMatchingModelName(chat)] || !limits[ratio_setting.FormatMatchingModelName(embedding)] {
			return false
		}
	}
	return !local || authorizeACUMemLocalEmbedding(c, false)
}

func (idle acuMemIdleScope) authorize(c *gin.Context) bool {
	receiptOnly := c.Request.Method == http.MethodGet
	token, user, allowed := idle.currentCaller(c, receiptOnly)
	if !allowed || !authorizeRelayToken(c, token, user.ToBaseUser(), nil) || (!receiptOnly && !idleAllowsModels(c, token)) {
		if !c.IsAborted() {
			abortWithOpenAiMessage(c, http.StatusForbidden, "idle caller denied")
		}
		return false
	}
	if c.FullPath() != acuMemIdleValidatePath {
		if err := idle.operationClaim(c); err != nil {
			abortWithOpenAiMessage(c, http.StatusForbidden, "idle operation is unavailable")
			return false
		}
	}
	return true
}

func ACUMemValidateIdleGrant(c *gin.Context) {
	idle, ok := acuMemIdleFromContext(c)
	var scope idleOperationScope
	if !ok || !readIdleBody(c, &scope, "user_id", "operation_id", "graph_id", "payload_sha256") || scope != idle.claims.idleOperationScope {
		abortWithOpenAiMessage(c, http.StatusForbidden, "idle operation scope mismatch")
		return
	}
	userID, tokenID := c.GetInt("id"), c.GetInt("token_id")
	call := model.ACUMemCall{
		UserID: userID, TokenID: tokenID, Key: scope.OperationID, RequestID: model.ACUMemRequestPrefix + common.NewRequestId(),
		Endpoint: "/idle-grants/validate", PolicyVersion: model.ACUMemIdleOperationPolicy, PayloadHash: idle.digest, State: model.ACUMemCompleted,
	}
	created, err := model.ClaimACUMemCall(c.Request.Context(), &call)
	if err == nil && !created {
		err = idle.operationClaim(c)
		if err != nil {
			abortWithOpenAiMessage(c, http.StatusConflict, "idle operation is already bound")
			return
		}
	}
	if err != nil {
		abortWithOpenAiMessage(c, http.StatusServiceUnavailable, "idle operation is unavailable")
		return
	}
	c.Status(http.StatusNoContent)
}

func (idle acuMemIdleScope) operationClaim(c *gin.Context) error {
	call, err := model.FindACUMemCall(c.Request.Context(), c.GetInt("id"), idle.claims.OperationID)
	if err != nil {
		return err
	}
	if call.TokenID != c.GetInt("token_id") || call.PolicyVersion != model.ACUMemIdleOperationPolicy || call.PayloadHash != idle.digest {
		return gorm.ErrRecordNotFound
	}
	return nil
}

func validIdleModelBody(chat bool, body []byte) bool {
	if !chat {
		return len(body) <= 96*1024
	}
	maxTokens := gjson.GetBytes(body, "max_tokens")
	limit, err := strconv.Atoi(maxTokens.Raw)
	return err == nil && limit >= 1 && limit <= 4096 &&
		!gjson.GetBytes(body, "max_completion_tokens").Exists() &&
		idleModelBodyBytes(body) <= maxACUMemIdleChatBodyBytes
}

func idleModelBodyBytes(body []byte) int {
	if !gjson.ValidBytes(body) {
		return len(body)
	}
	root := gjson.ParseBytes(body)
	messages := root.Get("messages")
	if !messages.IsArray() {
		return len(body)
	}

	excluded := 0
	var imageBytes int64
	for _, message := range messages.Array() {
		if message.Get("role").Str != "user" {
			continue
		}
		content := message.Get("content")
		if !content.IsArray() {
			continue
		}
		for _, part := range content.Array() {
			if part.Get("type").Str != "image_url" {
				continue
			}
			imageURL := part.Get("image_url")
			if !imageURL.IsObject() {
				continue
			}
			url := imageURL.Get("url")
			if url.Type != gjson.String {
				continue
			}
			mimeType, decoded, ok := decodeACUMemInlineImage(url.Str)
			if !ok || len(decoded) > maxACUMemInlineImageBytes ||
				!validACUMemImageSignature(mimeType, decoded) ||
				imageBytes > maxACUMemInlineImageTotalBytes-int64(len(decoded)) {
				continue
			}
			imageBytes += int64(len(decoded))
			if url.Raw != "" {
				excluded += len(url.Raw)
			} else {
				excluded += len(url.Str)
			}
		}
	}
	if excluded > len(body) {
		return 0
	}
	return len(body) - excluded
}

func (idle acuMemIdleScope) stepDigest(payloadDigest string) string {
	return idleHash(idle.digest + ":" + payloadDigest)
}

func (idle acuMemIdleScope) claimStep(c *gin.Context, call model.ACUMemCall) (bool, error) {
	if idle.previousKey != "" {
		previous, err := model.FindACUMemCall(c.Request.Context(), call.UserID, idle.previousKey)
		if errors.Is(err, gorm.ErrRecordNotFound) || (err == nil && (previous.TokenID != call.TokenID ||
			previous.PolicyVersion != model.ACUMemIdleStepPolicy || (previous.State != model.ACUMemPending && previous.State != model.ACUMemCompleted))) {
			return false, errIdleStepOrder
		}
		if err != nil {
			return false, err
		}
	}
	call.PayloadHash = idle.stepDigest(call.PayloadHash)
	call.PolicyVersion = model.ACUMemIdleStepPolicy
	return model.ClaimACUMemCall(c.Request.Context(), &call)
}

var errIdleStepOrder = errors.New("acu-mem idle preceding step did not return a result")

func ACUMemIdleDispatchAllowed(c *gin.Context) bool {
	idle, ok := acuMemIdleFromContext(c)
	if !ok {
		return true
	}
	_, _, allowed := idle.currentCaller(c, false)
	return allowed
}
