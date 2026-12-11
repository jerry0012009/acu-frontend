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

type idlePilotBinding struct {
	UserID        int    `json:"user_id"`
	TokenID       int    `json:"token_id"`
	GraphID       string `json:"graph_id"`
	TokenQuotaCap int    `json:"token_quota_cap"`
}

type idlePilotConfig struct {
	Generation         string                      `json:"generation"`
	ChatModel          string                      `json:"chat_model"`
	EmbeddingModel     string                      `json:"embedding_model"`
	ChatChannelID      int                         `json:"chat_channel_id"`
	EmbeddingChannelID int                         `json:"embedding_channel_id"`
	StepQuota          int                         `json:"step_quota"`
	Bindings           map[string]idlePilotBinding `json:"bindings"`
	digest             string
}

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
	Expires     int64  `json:"expires"`
	PilotDigest string `json:"pilot_digest"`
	CallerMAC   string `json:"caller_mac"`
}

type acuMemIdleScope struct {
	claims      idleGrantClaims
	pilot       idlePilotConfig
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

func loadIdlePilot() (idlePilotConfig, string, bool) {
	var pilot idlePilotConfig
	path, secret := os.Getenv("ACU_MEM_IDLE_PILOT_FILE"), os.Getenv("ACU_MEM_IDLE_GRANT_KEY")
	if path == "" || len(secret) < 32 || secret == os.Getenv("ACU_MEM_SERVICE_KEY") || secret == os.Getenv("ACU_TRUSTED_IDENTITY_SECRET") {
		return pilot, "", false
	}
	file, err := os.Open(path)
	if err != nil {
		return pilot, "", false
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, idleMaxEnvelopeBytes+1))
	if err != nil || len(data) > idleMaxEnvelopeBytes || common.Unmarshal(data, &pilot) != nil ||
		!acuMemCallKeyPattern.MatchString(pilot.Generation) || len(pilot.Bindings) != 2 ||
		pilot.ChatModel == "" || pilot.ChatModel != os.Getenv("ACU_MEM_CHAT_MODEL") || pilot.EmbeddingModel == "" ||
		pilot.ChatChannelID <= 0 || pilot.EmbeddingChannelID <= 0 || pilot.ChatChannelID == pilot.EmbeddingChannelID ||
		pilot.StepQuota <= 0 || pilot.StepQuota > common.MaxQuota {
		return idlePilotConfig{}, "", false
	}
	if pilot.EmbeddingModel == model.ACUMemLocalEmbeddingModel {
		if !model.ACUMemLocalEmbeddingChannel(pilot.EmbeddingChannelID) {
			return idlePilotConfig{}, "", false
		}
	} else if pilot.EmbeddingModel != os.Getenv("ACU_MEM_EMBEDDING_MODEL") {
		return idlePilotConfig{}, "", false
	}
	frank, wzr := pilot.Bindings["Frank_1998"], pilot.Bindings["wzr0012026"]
	if frank.UserID == wzr.UserID || frank.TokenID == wzr.TokenID || frank.GraphID == wzr.GraphID {
		return idlePilotConfig{}, "", false
	}
	for _, binding := range []idlePilotBinding{frank, wzr} {
		if binding.UserID <= 0 || binding.TokenID <= 0 || !idleOpaqueID.MatchString(binding.GraphID) || strings.EqualFold(binding.GraphID, "router") ||
			binding.TokenQuotaCap < pilot.StepQuota || binding.TokenQuotaCap > common.MaxQuota {
			return idlePilotConfig{}, "", false
		}
	}
	pilot.digest = idleHash(string(data))
	return pilot, secret, true
}

func (pilot idlePilotConfig) callerMAC(secret string, token model.Token, user *model.User, scope idleOperationScope, expires int64, receiptOnly bool) (string, bool) {
	binding, allowed := pilot.Bindings[user.Username]
	if !allowed || binding.UserID != user.Id || binding.TokenID != token.Id || binding.GraphID != scope.GraphID ||
		strconv.Itoa(user.Id) != scope.UserID || user.Id != token.UserId || user.Status != common.UserStatusEnabled ||
		user.Role != common.RoleCommonUser || token.Status != common.TokenStatusEnabled || token.UnlimitedQuota ||
		token.ExpiredTime < expires || token.UsedQuota < 0 || token.RemainQuota < 0 ||
		int64(token.UsedQuota)+int64(token.RemainQuota) > int64(binding.TokenQuotaCap) || len(token.GetIpLimits()) != 0 {
		return "", false
	}
	if !receiptOnly {
		if token.RemainQuota < pilot.StepQuota || user.Quota < pilot.StepQuota {
			return "", false
		}
		switch common.NormalizeBillingPreference(user.GetSetting().BillingPreference) {
		case "subscription_only":
			return "", false
		case "subscription_first":
			if subscribed, err := model.HasActiveUserSubscription(user.Id); err != nil || subscribed {
				return "", false
			}
		}
		if pilot.EmbeddingModel == model.ACUMemLocalEmbeddingModel && model.ACUMemLocalEmbeddingSocket(user.Id, token.Id) == "" {
			return "", false
		}
	}
	token.UsedQuota, token.RemainQuota, token.AccessedTime = 0, 0, 0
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
	pilot, secret, enabled := loadIdlePilot()
	if !enabled || !idleAccountingReady() || !c.GetBool(acuMemServiceAuthenticatedKey) {
		abortWithOpenAiMessage(c, http.StatusNotFound, "idle grants unavailable")
		return
	}
	var input idleMintRequest
	now := time.Now().Unix()
	if !readIdleBody(c, &input, "user_id", "token_id", "request_id", "operation_id", "graph_id", "payload_sha256", "not_before") ||
		!acuMemCallKeyPattern.MatchString(input.OperationID) || !idleSHA256.MatchString(input.PayloadSHA) || !idleOpaqueID.MatchString(input.RequestID) ||
		strings.HasPrefix(strings.ToLower(input.RequestID), model.ACUMemRequestPrefix) ||
		input.NotBefore < now+idleGrantDelay-idleMintTolerance || input.NotBefore > now+idleGrantDelay+idleMintTolerance ||
		strings.Contains(input.RequestID, strings.TrimPrefix(bearer, "sk-")) || strings.Contains(input.GraphID, strings.TrimPrefix(bearer, "sk-")) {
		abortWithOpenAiMessage(c, http.StatusBadRequest, "invalid idle grant request")
		return
	}
	token, err := model.ValidateACUMemCallerToken(strings.TrimPrefix(bearer, "sk-"), false)
	if err != nil || strconv.Itoa(token.Id) != input.TokenID {
		abortWithOpenAiMessage(c, http.StatusUnauthorized, "idle caller denied")
		return
	}
	user, err := model.GetUserById(token.UserId, false)
	if err != nil {
		abortWithOpenAiMessage(c, http.StatusForbidden, "idle caller denied")
		return
	}
	expires := input.NotBefore + idleGrantWindow
	callerMAC, allowed := pilot.callerMAC(secret, *token, user, input.idleOperationScope, expires, false)
	token.Key = ""
	if !allowed || !authorizeRelayToken(c, token, user.ToBaseUser(), nil) || !idleAllowsModels(c, token, pilot) {
		if !c.IsAborted() {
			abortWithOpenAiMessage(c, http.StatusForbidden, "idle caller denied")
		}
		return
	}
	if !model.ACUMemIdleOriginMatches(c.Request.Context(), user.Id, token.Id, input.RequestID) {
		abortWithOpenAiMessage(c, http.StatusForbidden, "idle origin is unavailable")
		return
	}
	data, err := common.Marshal(idleGrantClaims{idleMintRequest: input, Expires: expires, PilotDigest: pilot.digest, CallerMAC: callerMAC})
	if err != nil {
		abortWithOpenAiMessage(c, http.StatusServiceUnavailable, "idle grant unavailable")
		return
	}
	grant := idleGrantPrefix + base64.RawURLEncoding.EncodeToString(data) + "." + base64.RawURLEncoding.EncodeToString(idleMAC(secret, "acu-mem-idle-grant-v1", data))
	c.JSON(http.StatusOK, gin.H{"grant": grant})
}

func authenticateACUMemIdle(c *gin.Context, grant string, operations, steps, keys []string, validate bool) bool {
	pilot, secret, enabled := loadIdlePilot()
	if !enabled {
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
	idle := acuMemIdleScope{claims: claims, pilot: pilot, digest: idleHash(grant)}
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
	pilot, secret, enabled := loadIdlePilot()
	claims := idle.claims
	now := time.Now().Unix()
	if !enabled || !idleAccountingReady() ||
		claims.PilotDigest != pilot.digest || claims.NotBefore > now || claims.Expires <= now ||
		claims.Expires-claims.NotBefore != idleGrantWindow || c.Request.Context().Err() != nil {
		return nil, nil, false
	}
	var binding idlePilotBinding
	for _, candidate := range pilot.Bindings {
		if strconv.Itoa(candidate.UserID) == claims.UserID && strconv.Itoa(candidate.TokenID) == claims.TokenID {
			binding = candidate
			break
		}
	}
	if binding.TokenID == 0 || binding.GraphID != claims.GraphID {
		return nil, nil, false
	}
	token, err := model.GetTokenByIds(binding.TokenID, binding.UserID)
	if err != nil {
		return nil, nil, false
	}
	user, err := model.GetUserById(binding.UserID, false)
	if err != nil {
		return nil, nil, false
	}
	mac, allowed := pilot.callerMAC(secret, *token, user, claims.idleOperationScope, claims.Expires, receiptOnly)
	token.Key = ""
	return token, user, allowed && hmac.Equal([]byte(mac), []byte(claims.CallerMAC))
}

func idleAccountingReady() bool {
	return model.ACUMemEmbeddingAccountingAvailable() && !common.DebugEnabled
}

func idleAllowsModels(c *gin.Context, token *model.Token, pilot idlePilotConfig) bool {
	if _, invalid := c.Get("acu_routing_policy_error"); invalid {
		return false
	}
	if !token.ModelLimitsEnabled {
		return true
	}
	limits := token.GetModelLimitsMap()
	return limits[ratio_setting.FormatMatchingModelName(pilot.ChatModel)] && limits[ratio_setting.FormatMatchingModelName(pilot.EmbeddingModel)]
}

func (idle acuMemIdleScope) authorize(c *gin.Context) bool {
	receiptOnly := c.Request.Method == http.MethodGet
	token, user, allowed := idle.currentCaller(c, receiptOnly)
	if !allowed || !authorizeRelayToken(c, token, user.ToBaseUser(), nil) || !idleAllowsModels(c, token, idle.pilot) {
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
	created, err := model.ClaimACUMemIdleCall(c.Request.Context(), &call, idle.limits(c.GetString("username")), "")
	if err == nil && !created {
		err = idle.operationClaim(c)
		if err != nil {
			abortWithOpenAiMessage(c, http.StatusConflict, "idle operation is already bound")
			return
		}
	}
	if errors.Is(err, model.ErrACUMemIdleBudget) {
		abortWithOpenAiMessage(c, http.StatusForbidden, "idle grant budget is unavailable")
		return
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

func (idle acuMemIdleScope) validModelBody(chat bool, modelName string, body []byte) bool {
	if len(body) > 96*1024 {
		return false
	}
	if !chat {
		return modelName == idle.pilot.EmbeddingModel
	}
	maxTokens := gjson.GetBytes(body, "max_tokens")
	limit, err := strconv.Atoi(maxTokens.Raw)
	return modelName == idle.pilot.ChatModel && err == nil && limit >= 1 && limit <= 4096 && !gjson.GetBytes(body, "max_completion_tokens").Exists()
}

func (idle acuMemIdleScope) stepDigest(payloadDigest string) string {
	return idleHash(idle.digest + ":" + payloadDigest)
}

func (idle acuMemIdleScope) limits(username string) model.ACUMemIdleLimits {
	binding := idle.pilot.Bindings[username]
	return model.ACUMemIdleLimits{StepQuota: idle.pilot.StepQuota, TokenQuotaCap: binding.TokenQuotaCap}
}

func (idle acuMemIdleScope) claimStep(c *gin.Context, call model.ACUMemCall) (bool, error) {
	channelID := idle.pilot.EmbeddingChannelID
	if call.Endpoint == model.ACUMemChatEndpoint {
		channelID = idle.pilot.ChatChannelID
	}
	if channelID != call.ChannelID {
		return false, model.ErrACUMemIdleBudget
	}
	_, user, allowed := idle.currentCaller(c, false)
	if !allowed {
		return false, model.ErrACUMemIdleBudget
	}
	call.PayloadHash = idle.stepDigest(call.PayloadHash)
	call.PolicyVersion = model.ACUMemIdleStepPolicy
	return model.ClaimACUMemIdleCall(c.Request.Context(), &call, idle.limits(user.Username), idle.previousKey)
}

func ACUMemIdleDispatchAllowed(c *gin.Context, estimatedQuota int) bool {
	idle, ok := acuMemIdleFromContext(c)
	if !ok {
		return true
	}
	if estimatedQuota > idle.pilot.StepQuota {
		return false
	}
	_, _, allowed := idle.currentCaller(c, false)
	return allowed
}
