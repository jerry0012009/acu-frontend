package service

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
)

const acuChannelMonitorCacheTTL = 15 * time.Second
const acuProfilePublicNotesOption = "ACUProfilePublicNotes"
const acuVeridropCooldown = 10 * time.Minute

type acuChannelMonitorCacheEntry struct {
	result    dto.ACUChannelMonitor
	expiresAt time.Time
}

var acuChannelMonitorCache = struct {
	sync.Mutex
	entries map[string]acuChannelMonitorCacheEntry
}{entries: make(map[string]acuChannelMonitorCacheEntry)}

var acuProfilePublicNotesMu sync.Mutex
var acuVeridropMu sync.Mutex
var acuVeridropLastRun = map[string]time.Time{}
var acuGpttesticuMu sync.Mutex
var acuGpttesticuLastRun = map[string]time.Time{}

type acuGpttesticuJob struct {
	userID      int
	cooldownKey string
	profileID   string
	tokenKey    string
	status      string
	result      map[string]interface{}
	errorText   string
	startedAt   time.Time
	completedAt *time.Time
}

var acuGpttesticuJobs = map[string]*acuGpttesticuJob{}
var acuGpttesticuJobsMu sync.Mutex

func clearACUChannelMonitorCache() {
	acuChannelMonitorCache.Lock()
	clear(acuChannelMonitorCache.entries)
	acuChannelMonitorCache.Unlock()
}

func acuProfilePublicNotes() (map[string]string, error) {
	common.OptionMapRWMutex.RLock()
	raw := common.OptionMap[acuProfilePublicNotesOption]
	common.OptionMapRWMutex.RUnlock()
	if strings.TrimSpace(raw) == "" {
		return map[string]string{}, nil
	}
	notes := map[string]string{}
	if err := common.UnmarshalJsonStr(raw, &notes); err != nil {
		return nil, fmt.Errorf("invalid ACU Profile public notes: %w", err)
	}
	return notes, nil
}

func acuRouterAdminRequest(ctx context.Context, method, path string, body []byte, headers ...map[string]string) (*http.Response, error) {
	return acuRouterAdminRequestWithTimeout(ctx, 45*time.Second, method, path, body, headers...)
}

func acuRouterAdminRequestWithTimeout(
	ctx context.Context,
	timeout time.Duration,
	method, path string,
	body []byte,
	headers ...map[string]string,
) (*http.Response, error) {
	baseURL := strings.TrimRight(strings.TrimSpace(os.Getenv("ACU_ROUTER_INTERNAL_URL")), "/")
	token := strings.TrimSpace(os.Getenv("ACU_ADMIN_TRACE_TOKEN"))
	if baseURL == "" || token == "" {
		return nil, errors.New("ACU Channel Monitor is not configured")
	}
	req, err := http.NewRequestWithContext(ctx, method, baseURL+path, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	if len(headers) > 0 {
		for name, value := range headers[0] {
			req.Header.Set(name, value)
		}
	}
	if len(body) > 0 {
		req.Header.Set("Content-Type", "application/json")
	}
	return (&http.Client{Timeout: timeout}).Do(req)
}

func GetACUChannelMonitor(ctx context.Context, rangeValue, supplyStrategy, scenario, probeRange, protocol string) (dto.ACUChannelMonitor, error) {
	return getACUChannelMonitor(ctx, rangeValue, supplyStrategy, scenario, probeRange, protocol, false)
}

func GetACURetailProfileRanks(ctx context.Context) (dto.ACUChannelMonitor, error) {
	return getACUChannelMonitor(ctx, "24h", "balanced", "standard", "48h", "all", true)
}

func GetACUChannelMonitorView(ctx context.Context, rangeValue, supplyStrategy, scenario, probeRange, protocol, view, profile, cursor string) (dto.ACUChannelMonitor, error) {
	switch view {
	case "probe-summary":
		// A separate compact snapshot, independent of routing policy and range.
		res, err := acuRouterAdminRequestWithTimeout(ctx, 10*time.Second, http.MethodGet, "/internal/admin/channel-monitor/probe-summary", nil)
		if err != nil {
			return dto.ACUChannelMonitor{}, err
		}
		defer res.Body.Close()
		if res.StatusCode != http.StatusOK {
			return dto.ACUChannelMonitor{}, fmt.Errorf("probe summary returned HTTP %d", res.StatusCode)
		}
		var result dto.ACUChannelMonitor
		err = common.DecodeJson(res.Body, &result)
		return result, err
	case "overview":
		if supplierChargeOption("ACUChannelMonitorLegacy") {
			return GetACUChannelMonitor(ctx, rangeValue, supplyStrategy, scenario, probeRange, protocol)
		}
		return getACUChannelMonitor(ctx, rangeValue, supplyStrategy, scenario, probeRange, protocol, false, view, profile, cursor)
	case "history", "catalog", "timeline", "trend":
		return getACUChannelMonitor(ctx, rangeValue, supplyStrategy, scenario, probeRange, protocol, false, view, profile, cursor)
	case "":
		return GetACUChannelMonitor(ctx, rangeValue, supplyStrategy, scenario, probeRange, protocol)
	default:
		return dto.ACUChannelMonitor{}, errors.New("invalid monitor view")
	}
}

func getACUChannelMonitor(ctx context.Context, rangeValue, supplyStrategy, scenario, probeRange, protocol string, pricingOnly bool, detail ...string) (dto.ACUChannelMonitor, error) {
	if rangeValue != "1h" && rangeValue != "6h" && rangeValue != "24h" && rangeValue != "7d" {
		rangeValue = "24h"
	}
	if supplyStrategy != "balanced" && supplyStrategy != "lowest_cost" && supplyStrategy != "low_latency" && supplyStrategy != "high_reliability" {
		supplyStrategy = "balanced"
	}
	if scenario != "small" && scenario != "standard" && scenario != "long" {
		scenario = "standard"
	}
	if probeRange != "24h" && probeRange != "48h" && probeRange != "7d" {
		probeRange = "48h"
	}
	if protocol != "all" && protocol != "responses" && protocol != "messages" && protocol != "chat_completions" && protocol != "gemini" && protocol != "systemone" {
		protocol = "responses"
	}
	query := url.Values{}
	query.Set("range", rangeValue)
	query.Set("supplyStrategy", supplyStrategy)
	query.Set("scenario", scenario)
	query.Set("probeRange", probeRange)
	query.Set("protocol", protocol)
	if pricingOnly {
		query.Set("view", "pricing")
	}
	if len(detail) == 3 {
		query.Set("view", detail[0])
		if detail[0] == "timeline" {
			query.Set("profile", detail[1])
			query.Set("cursor", detail[2])
		}
	}
	cacheable := query.Get("view") != "timeline" && query.Get("view") != "overview" && query.Get("view") != "trend"
	config, err := GetACURoutingUtilityConfig()
	if err != nil {
		return dto.ACUChannelMonitor{}, err
	}
	utilityPolicy, err := common.Marshal(map[string]interface{}{
		"qualityBias":    config.QualityPresets["balanced"],
		"supplyStrategy": supplyStrategy, "supplyWeights": config.SupplyPresets[supplyStrategy],
		"acuHighBiasOffset": config.ACUHighBiasOffset, "modelCostLogScale": config.ModelCostLogScale,
		"profileCostLogScale": config.ProfileCostLogScale, "profileSpeedLogScale": config.ProfileSpeedLogScale,
		"latency": config.Latency, "reliability": config.Reliability,
		"allowedCandidateIds": []string{}, "candidatePreferenceScores": map[string]int{},
		"profilePreferenceScores": map[string]float64{},
		"routingUtilityVersion":   config.SchemaVersion, "workPhaseBiasOffsets": config.WorkPhaseBiasOffsets,
	})
	if err != nil {
		return dto.ACUChannelMonitor{}, err
	}
	cacheKey := query.Encode() + "|" + string(utilityPolicy)
	now := time.Now()
	acuChannelMonitorCache.Lock()
	if entry, ok := acuChannelMonitorCache.entries[cacheKey]; ok && cacheable {
		if now.Before(entry.expiresAt) {
			acuChannelMonitorCache.Unlock()
			return entry.result, nil
		}
		delete(acuChannelMonitorCache.entries, cacheKey)
	}
	acuChannelMonitorCache.Unlock()
	response, err := acuRouterAdminRequest(
		ctx,
		http.MethodGet,
		"/internal/admin/channel-monitor?"+query.Encode(),
		nil,
		map[string]string{"X-ACU-Monitor-Routing-Utility-Policy": string(utilityPolicy)},
	)
	if err != nil {
		return dto.ACUChannelMonitor{}, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return dto.ACUChannelMonitor{}, fmt.Errorf("ACU Channel Monitor returned HTTP %d", response.StatusCode)
	}
	var result dto.ACUChannelMonitor
	if err := common.DecodeJson(response.Body, &result); err != nil {
		return result, err
	}
	if !pricingOnly {
		notes, err := acuProfilePublicNotes()
		if err != nil {
			return result, err
		}
		for index := range result.Profiles {
			result.Profiles[index].PublicNote = notes[result.Profiles[index].ExecutionProfileID]
		}
	}
	result.DefaultCandidatePreferenceScores = config.DefaultCandidatePreferenceScores
	if !cacheable {
		return result, nil
	}
	acuChannelMonitorCache.Lock()
	acuChannelMonitorCache.entries[cacheKey] = acuChannelMonitorCacheEntry{
		result:    result,
		expiresAt: time.Now().Add(acuChannelMonitorCacheTTL),
	}
	acuChannelMonitorCache.Unlock()
	return result, nil
}

func UpdateACUProfilePublicNote(
	ctx context.Context,
	input dto.ACUProfilePublicNoteUpdate,
) (dto.ACUProfilePublicNoteUpdate, error) {
	input.ExecutionProfileID = strings.TrimSpace(input.ExecutionProfileID)
	input.Note = strings.TrimSpace(input.Note)
	if input.ExecutionProfileID == "" {
		return input, errors.New("execution Profile ID is required")
	}
	if len([]rune(input.Note)) > 500 {
		return input, errors.New("Profile public note exceeds 500 characters")
	}
	profiles, err := loadACUProfileConfiguration(ctx)
	if err != nil {
		return input, err
	}
	found := false
	for _, profile := range profiles {
		if profile.ExecutionProfileID == input.ExecutionProfileID {
			found = true
			break
		}
	}
	if !found {
		return input, errors.New("ACU Profile was not found")
	}

	acuProfilePublicNotesMu.Lock()
	defer acuProfilePublicNotesMu.Unlock()
	notes, err := acuProfilePublicNotes()
	if err != nil {
		return input, err
	}
	if input.Note == "" {
		delete(notes, input.ExecutionProfileID)
	} else {
		notes[input.ExecutionProfileID] = input.Note
	}
	raw, err := common.Marshal(notes)
	if err != nil {
		return input, err
	}
	if err := model.UpdateOption(acuProfilePublicNotesOption, string(raw)); err != nil {
		return input, err
	}
	clearACUChannelMonitorCache()
	return input, nil
}

func GetACURoutingCatalog(ctx context.Context) (dto.ACURoutingCatalog, error) {
	monitor, err := GetACUChannelMonitor(ctx, "24h", "balanced", "standard", "48h", "all")
	if err != nil {
		return dto.ACURoutingCatalog{}, err
	}
	configuredModels := make(map[string]struct{})
	for _, profile := range monitor.Profiles {
		if profile.RoutingEnabled && profile.CanonicalModel != "" {
			configuredModels[profile.CanonicalModel] = struct{}{}
		}
	}
	models := make([]dto.ACURoutingCatalogModel, 0, len(monitor.ModelPool))
	for _, value := range monitor.ModelPool {
		autoRouteEnabled, hasRoutingFlag := value["routingEnabled"].(bool)
		if !hasRoutingFlag {
			autoRouteEnabled = boolValue(value, "autoRouteEnabled")
		}
		category := stringValue(value, "modelCategory")
		if category == "decision" {
			autoRouteEnabled = false
		}
		if (category != "text_agent" && category != "decision") ||
			(!autoRouteEnabled &&
				!hasConfiguredModel(configuredModels, stringValue(value, "modelId"))) {
			continue
		}
		models = append(models, dto.ACURoutingCatalogModel{
			ModelID:            stringValue(value, "modelId"),
			DisplayName:        stringValue(value, "displayName"),
			Vendor:             stringValue(value, "vendor"),
			ModelCategory:      stringValue(value, "modelCategory"),
			CapabilityTier:     stringValue(value, "capabilityTier"),
			Protocols:          stringSlice(value["protocols"]),
			VerificationStatus: stringValue(value, "verificationStatus"),
			AutoRouteEnabled:   autoRouteEnabled,
			ToolCallSupport:    boolValue(value, "toolCallSupport"),
			CurveProfile:       stringValue(value, "curveProfile"),
			ProfileConfidence:  stringValue(value, "profileConfidence"),
			Curve:              routingCatalogCurve(value["curve"]),
			ReferencePricing:   routingCatalogReference(value["referencePricing"]),
			RoutingCandidates:  routingCatalogCandidates(value["routingCandidates"]),
		})
	}
	seenModels := make(map[string]bool, len(models))
	for _, item := range models {
		seenModels[item.ModelID] = true
	}
	for _, profile := range monitor.Profiles {
		if !profile.RoutingEnabled || profile.CanonicalModel == "" || seenModels[profile.CanonicalModel] {
			continue
		}
		protocols := make([]string, 0)
		seenProtocols := make(map[string]bool)
		for _, candidate := range monitor.Profiles {
			if !candidate.RoutingEnabled || candidate.CanonicalModel != profile.CanonicalModel {
				continue
			}
			for _, protocol := range candidate.Protocol {
				if protocol != "" && !seenProtocols[protocol] {
					protocols = append(protocols, protocol)
					seenProtocols[protocol] = true
				}
			}
		}
		category := "text_agent"
		for _, protocol := range protocols {
			if protocol == "systemone" {
				category = "decision"
			}
		}
		models = append(models, dto.ACURoutingCatalogModel{ModelID: profile.CanonicalModel, ModelCategory: category, Protocols: protocols, VerificationStatus: "discovered", AutoRouteEnabled: false})
		seenModels[profile.CanonicalModel] = true
	}
	profiles := make([]dto.ACURoutingCatalogProfile, 0, len(monitor.Profiles))
	for _, profile := range monitor.Profiles {
		if !profile.RoutingEnabled {
			continue
		}
		profiles = append(profiles, dto.ACURoutingCatalogProfile{
			ExecutionProfileID:        profile.ExecutionProfileID,
			CanonicalModel:            profile.CanonicalModel,
			Protocol:                  append([]string(nil), profile.Protocol...),
			AutoRouteEnabled:          profile.RoutingEnabled && !slices.Contains(profile.Protocol, "systemone"),
			SupportedReasoningEfforts: append([]string(nil), profile.SupportedReasoningEfforts...),
		})
	}
	return dto.ACURoutingCatalog{
		CatalogVersion:                   monitor.CatalogVersion,
		CatalogGeneratedAt:               monitor.CatalogGeneratedAt,
		PricingPolicyVersion:             monitor.PricingPolicyVersion,
		Models:                           models,
		Profiles:                         profiles,
		DefaultCandidatePreferenceScores: monitor.DefaultCandidatePreferenceScores,
	}, nil
}

func routingCatalogCurve(value interface{}) []dto.ACURoutingCatalogCurvePoint {
	values, ok := value.([]interface{})
	if !ok {
		return []dto.ACURoutingCatalogCurvePoint{}
	}
	result := make([]dto.ACURoutingCatalogCurvePoint, 0, len(values))
	for _, item := range values {
		point, ok := item.(map[string]interface{})
		if !ok {
			continue
		}
		result = append(result, dto.ACURoutingCatalogCurvePoint{
			DifficultyScore:  acuCatalogFloatValue(point, "difficultyScore"),
			EstimatedQuality: acuCatalogFloatValue(point, "estimatedQuality"),
			QualityLower:     acuCatalogFloatValue(point, "qualityLower"),
			QualityUpper:     acuCatalogFloatValue(point, "qualityUpper"),
		})
	}
	return result
}

func routingCatalogReference(value interface{}) *dto.ACURoutingCatalogReference {
	reference, ok := value.(map[string]interface{})
	if !ok {
		return nil
	}
	return &dto.ACURoutingCatalogReference{
		ContextTiers:             dto.ParseACUContextTierPrices(reference["contextTiers"]),
		InputUSDPerMillion:       acuCatalogOptionalFloatValue(reference, "inputUsdPerMillion"),
		OutputUSDPerMillion:      acuCatalogOptionalFloatValue(reference, "outputUsdPerMillion"),
		CachedInputUSDPerMillion: acuCatalogOptionalFloatValue(reference, "cachedInputUsdPerMillion"),
		CacheWriteUSDPerMillion:  acuCatalogOptionalFloatValue(reference, "cacheWriteUsdPerMillion"),
		SourceNames:              stringSlice(reference["sourceNames"]),
		ObservedAt:               acuCatalogOptionalStringValue(reference, "observedAt"),
	}
}

func acuCatalogFloatValue(value map[string]interface{}, key string) float64 {
	number, _ := value[key].(float64)
	return number
}

func acuCatalogOptionalFloatValue(value map[string]interface{}, key string) *float64 {
	number, ok := value[key].(float64)
	if !ok {
		return nil
	}
	return &number
}

func acuCatalogOptionalStringValue(value map[string]interface{}, key string) *string {
	text, ok := value[key].(string)
	if !ok || text == "" {
		return nil
	}
	return &text
}

func hasConfiguredModel(models map[string]struct{}, modelID string) bool {
	_, ok := models[modelID]
	return ok
}

func stringSlice(value interface{}) []string {
	values, ok := value.([]interface{})
	if !ok {
		if typed, typedOK := value.([]string); typedOK {
			return append([]string(nil), typed...)
		}
		return []string{}
	}
	result := make([]string, 0, len(values))
	for _, item := range values {
		if text, ok := item.(string); ok && text != "" {
			result = append(result, text)
		}
	}
	return result
}

func routingCatalogCandidates(value interface{}) []dto.ACURoutingCatalogCandidate {
	values, ok := value.([]interface{})
	if !ok {
		return []dto.ACURoutingCatalogCandidate{}
	}
	result := make([]dto.ACURoutingCatalogCandidate, 0, len(values))
	for _, item := range values {
		candidate, ok := item.(map[string]interface{})
		if !ok {
			continue
		}
		result = append(result, dto.ACURoutingCatalogCandidate{
			CandidateID:       stringValue(candidate, "candidateId"),
			ModelID:           stringValue(candidate, "modelId"),
			DisplayName:       stringValue(candidate, "displayName"),
			Kind:              stringValue(candidate, "kind"),
			PresetID:          stringValue(candidate, "presetId"),
			ReasoningEffort:   stringValue(candidate, "reasoningEffort"),
			CalibrationStatus: stringValue(candidate, "calibrationStatus"),
			Protocols:         stringSlice(candidate["protocols"]),
		})
	}
	return result
}

func normalizedACUSelectionProtocol(protocol string) string {
	switch protocol {
	case "messages", "chat_completions", "responses", "gemini":
		return protocol
	}
	return "responses"
}

func buildACUSelectionCorridorBody(inputTokens, expectedOutputTokens int, policy *ACUEffectiveRoutingPolicy, includeCandidatePreferenceScores bool, protocols ...string) ([]byte, error) {
	protocol := "responses"
	if len(protocols) > 0 {
		protocol = normalizedACUSelectionProtocol(protocols[0])
	}
	payload := map[string]interface{}{
		"inputTokens": inputTokens, "expectedOutputTokens": expectedOutputTokens,
		"protocol":        protocol,
		"modelAccess":     policy.ModelAccess,
		"allowedModelIds": policy.AllowedModelIDs, "allowedProfileIds": policy.AllowedProfileIDs,
		"allowedCandidateIds": policy.AllowedCandidateIDs,
		"routingPreference":   policy.RoutingPreference, "qualityBias": policy.QualityBias,
		"qualityPresets":    policy.QualityPresets,
		"supplyStrategy":    policy.SupplyStrategy,
		"supplyWeights":     ACUSupplyWeights{Cost: policy.SupplyCostWeight, Speed: policy.SupplySpeedWeight, Reliability: policy.SupplyReliabilityWeight},
		"acuHighBiasOffset": policy.ACUHighBiasOffset, "modelCostLogScale": policy.ModelCostLogScale,
		"profileCostLogScale": policy.ProfileCostLogScale, "profileSpeedLogScale": policy.ProfileSpeedLogScale,
		"latencyPolicy": policy.LatencyPolicy, "reliabilityPolicy": policy.ReliabilityPolicy,
		"workPhaseBiasOffsets": policy.WorkPhaseBiasOffsets,
		"routeMode":            "acu-auto", "routingUtilityVersion": policy.RoutingUtilityVersion,
		"profilePreferenceScores": policy.ProfilePreferenceScores,
	}
	if includeCandidatePreferenceScores {
		payload["candidatePreferenceScores"] = policy.CandidatePreferenceScores
	}
	if len(policy.DifficultyWeightBands) > 0 {
		payload["difficultyWeightBands"] = policy.DifficultyWeightBands
	}
	return common.Marshal(payload)
}

func GetACUSelectionCorridor(ctx context.Context, inputTokens, expectedOutputTokens int, policy *ACUEffectiveRoutingPolicy, protocols ...string) (map[string]interface{}, error) {
	protocol := "responses"
	if len(protocols) > 0 {
		protocol = normalizedACUSelectionProtocol(protocols[0])
	}
	path := fmt.Sprintf(
		"/internal/admin/selection-corridor?inputTokens=%d&expectedOutputTokens=%d&protocol=%s",
		inputTokens,
		expectedOutputTokens,
		protocol,
	)
	method := http.MethodGet
	var body []byte
	if policy != nil {
		method = http.MethodPost
		var err error
		body, err = buildACUSelectionCorridorBody(inputTokens, expectedOutputTokens, policy, true, protocol)
		if err != nil {
			return nil, err
		}
	}
	response, err := acuRouterAdminRequestWithTimeout(
		ctx,
		45*time.Second,
		method,
		path,
		body,
	)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	responseBody, readErr := io.ReadAll(response.Body)
	if readErr != nil {
		return nil, readErr
	}
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("ACU selection corridor returned HTTP %d", response.StatusCode)
	}
	result := map[string]interface{}{}
	if err := common.DecodeJson(bytes.NewReader(responseBody), &result); err != nil {
		return nil, err
	}
	return result, nil
}

func PauseACUChannel(ctx context.Context, input dto.ACUChannelPauseRequest, actor string) (dto.ACUChannelPauseResult, error) {
	if input.DurationMinutes != 30 && input.DurationMinutes != 120 {
		return dto.ACUChannelPauseResult{}, errors.New("pause duration must be 30 or 120 minutes")
	}
	payload, err := common.Marshal(map[string]interface{}{"channelId": input.ChannelID, "durationMinutes": input.DurationMinutes, "actor": actor})
	if err != nil {
		return dto.ACUChannelPauseResult{}, err
	}
	response, err := acuRouterAdminRequest(ctx, http.MethodPost, "/internal/admin/channel-monitor", payload)
	if err != nil {
		return dto.ACUChannelPauseResult{}, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return dto.ACUChannelPauseResult{}, fmt.Errorf("ACU Channel pause returned HTTP %d", response.StatusCode)
	}
	var result dto.ACUChannelPauseResult
	if err := common.DecodeJson(response.Body, &result); err != nil {
		return result, err
	}
	clearACUChannelMonitorCache()
	return result, nil
}

func acuExecutionProfileRequest(
	ctx context.Context,
	method string,
	path string,
	payload map[string]interface{},
) (map[string]interface{}, error) {
	return acuExecutionProfileRequestWithTimeout(ctx, 20*time.Second, method, path, payload)
}

func acuExecutionProfileRequestWithTimeout(
	ctx context.Context,
	timeout time.Duration,
	method string,
	path string,
	payload map[string]interface{},
) (map[string]interface{}, error) {
	var body []byte
	var err error
	if payload != nil {
		body, err = common.Marshal(payload)
		if err != nil {
			return nil, err
		}
	}
	response, err := acuRouterAdminRequestWithTimeout(ctx, timeout, method, path, body)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	responseBody, err := io.ReadAll(response.Body)
	if err != nil {
		return nil, err
	}
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		var failure struct {
			Error struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if common.DecodeJson(bytes.NewReader(responseBody), &failure) == nil &&
			strings.TrimSpace(failure.Error.Message) != "" {
			return nil, errors.New(failure.Error.Message)
		}
		return nil, fmt.Errorf("ACU execution profile request returned HTTP %d", response.StatusCode)
	}
	result := map[string]interface{}{}
	if err := common.DecodeJson(bytes.NewReader(responseBody), &result); err != nil {
		return nil, err
	}
	return result, nil
}

func GetACUExecutionProfiles(ctx context.Context) (map[string]interface{}, error) {
	return acuExecutionProfileRequest(ctx, http.MethodGet, "/internal/admin/execution-profiles", nil)
}

type acuProfileConfiguration struct {
	ExecutionProfileID string   `json:"executionProfileId"`
	ModelID            string   `json:"modelId"`
	RoutingEnabled     bool     `json:"routingEnabled"`
	RoutingWeight      float64  `json:"routingWeight"`
	Protocols          []string `json:"protocols"`
}

// Configuration edits must not depend on historical monitoring aggregation.
func loadACUProfileConfiguration(ctx context.Context) ([]acuProfileConfiguration, error) {
	response, err := acuRouterAdminRequestWithTimeout(ctx, 20*time.Second, http.MethodGet, "/internal/admin/execution-profiles", nil)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("ACU Profile configuration returned HTTP %d", response.StatusCode)
	}
	var configuration struct {
		Profiles []acuProfileConfiguration `json:"profiles"`
	}
	if err := common.DecodeJson(response.Body, &configuration); err != nil {
		return nil, err
	}
	if configuration.Profiles == nil {
		return nil, errors.New("ACU Profile configuration is missing")
	}
	return configuration.Profiles, nil
}

func CreateACUExecutionProfile(
	ctx context.Context,
	input map[string]interface{},
) (map[string]interface{}, error) {
	result, err := acuExecutionProfileRequest(ctx, http.MethodPost, "/internal/admin/execution-profiles", input)
	if err == nil {
		clearACUChannelMonitorCache()
	}
	return result, err
}

func UpdateACUExecutionProfile(
	ctx context.Context,
	id string,
	input map[string]interface{},
) (map[string]interface{}, error) {
	result, err := acuExecutionProfileRequest(
		ctx,
		http.MethodPut,
		"/internal/admin/execution-profiles/"+url.PathEscape(id),
		input,
	)
	if err == nil {
		clearACUChannelMonitorCache()
	}
	return result, err
}

func UpdateACUExecutionProfileRouting(
	ctx context.Context,
	id string,
	enabled bool,
) (map[string]interface{}, error) {
	return acuExecutionProfileRequest(
		ctx,
		http.MethodPatch,
		"/internal/admin/execution-profiles/"+url.PathEscape(id)+"/routing",
		map[string]interface{}{"enabled": enabled},
	)
}

func UpdateACUChannelConnection(
	ctx context.Context,
	id string,
	input map[string]interface{},
) (map[string]interface{}, error) {
	result, err := acuExecutionProfileRequest(
		ctx,
		http.MethodPatch,
		"/internal/admin/execution-profiles/channels/"+url.PathEscape(id),
		input,
	)
	if err == nil {
		clearACUChannelMonitorCache()
	}
	return result, err
}

func ProbeACUExecutionProfile(
	ctx context.Context,
	input map[string]interface{},
) (map[string]interface{}, error) {
	return acuExecutionProfileRequestWithTimeout(
		ctx,
		55*time.Second,
		http.MethodPost,
		"/internal/admin/execution-profiles/probe",
		input,
	)
}

func TriggerACUFullPoolProbe(ctx context.Context) error {
	_, err := acuExecutionProfileRequestWithTimeout(
		ctx,
		120*time.Second,
		http.MethodPost,
		"/internal/admin/execution-profiles/probe-all",
		nil,
	)
	return err
}

func ReconcileACUExecutionProfileCalibration(
	ctx context.Context,
	id string,
	input map[string]interface{},
) (map[string]interface{}, error) {
	result, err := acuExecutionProfileRequest(
		ctx,
		http.MethodPatch,
		"/internal/admin/execution-profiles/"+url.PathEscape(id)+"/calibration",
		input,
	)
	if err == nil {
		clearACUChannelMonitorCache()
	}
	return result, err
}

func QuickAddACUProviderDiscover(
	ctx context.Context,
	input map[string]interface{},
) (map[string]interface{}, error) {
	return acuExecutionProfileRequestWithTimeout(
		ctx,
		20*time.Second,
		http.MethodPost,
		"/internal/admin/execution-profiles/quick-add/discover",
		input,
	)
}

func QuickAddACUProviderProbe(
	ctx context.Context,
	input map[string]interface{},
) (map[string]interface{}, error) {
	return acuExecutionProfileRequestWithTimeout(
		ctx,
		60*time.Second,
		http.MethodPost,
		"/internal/admin/execution-profiles/quick-add/probe",
		input,
	)
}

func QuickAddACUProviderSave(
	ctx context.Context,
	input map[string]interface{},
) (map[string]interface{}, error) {
	return acuExecutionProfileRequestWithTimeout(
		ctx,
		20*time.Second,
		http.MethodPost,
		"/internal/admin/execution-profiles/quick-add/save",
		input,
	)
}

func RunACUProfileVeridrop(
	ctx context.Context,
	userID int,
	input map[string]interface{},
) (map[string]interface{}, error) {
	profileID, ok := input["executionProfileId"].(string)
	if !ok || strings.TrimSpace(profileID) == "" {
		return nil, errors.New("executionProfileId is required")
	}
	protocol, ok := input["protocol"].(string)
	if !ok || (protocol != "responses" && protocol != "messages" && protocol != "chat_completions" && protocol != "gemini") {
		return nil, errors.New("unsupported Profile protocol")
	}
	if len(input) != 2 {
		return nil, errors.New("only executionProfileId and protocol are accepted")
	}
	key := fmt.Sprintf("%d:%s:%s", userID, strings.TrimSpace(profileID), protocol)
	acuVeridropMu.Lock()
	if last, found := acuVeridropLastRun[key]; found {
		remaining := acuVeridropCooldown - time.Since(last)
		if remaining > 0 {
			acuVeridropMu.Unlock()
			return nil, fmt.Errorf("check is cooling down; retry in %d seconds", int(remaining.Seconds())+1)
		}
	}
	acuVeridropLastRun[key] = time.Now()
	acuVeridropMu.Unlock()
	result, err := acuExecutionProfileRequestWithTimeout(
		ctx,
		180*time.Second,
		http.MethodPost,
		"/internal/admin/execution-profiles/veridrop",
		map[string]interface{}{"executionProfileId": strings.TrimSpace(profileID), "protocol": protocol},
	)
	if err != nil {
		acuVeridropMu.Lock()
		delete(acuVeridropLastRun, key)
		acuVeridropMu.Unlock()
		return nil, err
	}
	return result, nil
}

func validateACUProfileGpttesticuInput(input map[string]interface{}) (string, int, error) {
	profileID, ok := input["executionProfileId"].(string)
	if !ok || strings.TrimSpace(profileID) == "" {
		return "", 0, errors.New("executionProfileId is required")
	}
	tokenID := 0
	if rawTokenID, exists := input["tokenId"]; exists {
		switch value := rawTokenID.(type) {
		case float64:
			tokenID = int(value)
		case int:
			tokenID = value
		default:
			return "", 0, errors.New("tokenId must be a number")
		}
		if tokenID <= 0 {
			return "", 0, errors.New("tokenId must be positive")
		}
	}
	if len(input) != 1 && len(input) != 2 {
		return "", 0, errors.New("only executionProfileId and tokenId are accepted")
	}
	return strings.TrimSpace(profileID), tokenID, nil
}

func reserveACUProfileGpttesticu(userID int, profileID string) error {
	key := fmt.Sprintf("%d:%s", userID, profileID)
	acuGpttesticuMu.Lock()
	defer acuGpttesticuMu.Unlock()
	if last, found := acuGpttesticuLastRun[key]; found {
		remaining := acuVeridropCooldown - time.Since(last)
		if remaining > 0 {
			return fmt.Errorf("check is cooling down; retry in %d seconds", int(remaining.Seconds())+1)
		}
	}
	acuGpttesticuLastRun[key] = time.Now()
	return nil
}

func runACUProfileGpttesticuRequest(
	ctx context.Context,
	profileID string,
	tokenKey string,
) (map[string]interface{}, error) {
	path := "/internal/admin/execution-profiles/gpttesticu"
	payload := map[string]interface{}{"executionProfileId": profileID}
	if strings.TrimSpace(tokenKey) != "" {
		path = "/internal/user/execution-profiles/gpttesticu"
		payload["tokenKey"] = tokenKey
	}
	result, err := acuExecutionProfileRequestWithTimeout(
		ctx,
		330*time.Second,
		http.MethodPost,
		path,
		payload,
	)
	return result, err
}

func newACUGpttesticuJobID() (string, error) {
	raw := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return hex.EncodeToString(raw), nil
}

func StartACUProfileGpttesticu(
	ctx context.Context,
	userID int,
	input map[string]interface{},
) (map[string]interface{}, error) {
	profileID, tokenID, err := validateACUProfileGpttesticuInput(input)
	if err != nil {
		return nil, err
	}
	tokenKey := ""
	if tokenID > 0 {
		token, tokenErr := model.GetTokenByIds(tokenID, userID)
		if tokenErr != nil {
			return nil, errors.New("API key is unavailable")
		}
		if !IsACUConversationTokenEligible(token, time.Now().Unix()) {
			return nil, errors.New("API key is unavailable or has insufficient quota")
		}
		tokenKey = token.GetFullKey()
	}
	if err := reserveACUProfileGpttesticu(userID, profileID); err != nil {
		return nil, err
	}
	jobID, err := newACUGpttesticuJobID()
	if err != nil {
		return nil, err
	}
	job := &acuGpttesticuJob{
		userID:      userID,
		cooldownKey: fmt.Sprintf("%d:%s", userID, profileID),
		profileID:   profileID,
		tokenKey:    tokenKey,
		status:      "running",
		startedAt:   time.Now(),
	}
	acuGpttesticuJobsMu.Lock()
	acuGpttesticuJobs[jobID] = job
	acuGpttesticuJobsMu.Unlock()
	common.ConsoleWriters.Continue(func() {
		result, requestErr := runACUProfileGpttesticuRequest(context.Background(), profileID, job.tokenKey)
		completedAt := time.Now()
		acuGpttesticuJobsMu.Lock()
		defer acuGpttesticuJobsMu.Unlock()
		job.completedAt = &completedAt
		if requestErr != nil {
			job.status = "error"
			job.errorText = requestErr.Error()
			acuGpttesticuMu.Lock()
			delete(acuGpttesticuLastRun, job.cooldownKey)
			acuGpttesticuMu.Unlock()
			return
		}
		job.status = "done"
		job.result = result
		durationMs := completedAt.Sub(job.startedAt).Milliseconds()
		result["durationMs"] = durationMs
		if err := recordACUGpttesticuHistory(job.profileID, int64(job.userID), result, durationMs); err != nil {
			common.SysLog("failed to record gpttesticu history: " + err.Error())
		}
	})
	return map[string]interface{}{
		"jobId":     jobID,
		"status":    "running",
		"startedAt": job.startedAt.Format(time.RFC3339),
	}, nil
}

func recordACUGpttesticuHistory(
	profileID string,
	userID int64,
	result map[string]interface{},
	durationMs int64,
) error {
	if model.DB == nil || !model.DB.Migrator().HasTable(&model.ACUGpttesticuHistory{}) {
		return nil
	}
	payload, err := common.Marshal(result)
	if err != nil {
		return err
	}
	requestedModel, _ := result["requestedModel"].(string)
	actualModel, _ := result["actualModel"].(string)
	verdict, _ := result["verdict"].(string)
	score := 0
	switch value := result["score"].(type) {
	case int:
		score = value
	case float64:
		score = int(value)
	}
	return model.DB.Create(&model.ACUGpttesticuHistory{
		UserID:             userID,
		ExecutionProfileID: profileID,
		RequestedModel:     requestedModel,
		ActualModel:        actualModel,
		Verdict:            verdict,
		Score:              score,
		DurationMs:         durationMs,
		ResultJSON:         string(payload),
		CreatedAt:          time.Now(),
	}).Error
}

func GetACUProfileGpttesticuHistory(
	profileID string,
	userID int,
) ([]map[string]interface{}, error) {
	var rows []model.ACUGpttesticuHistory
	if err := model.DB.
		Where("execution_profile_id = ?", strings.TrimSpace(profileID)).
		Order("created_at DESC").
		Limit(50).
		Find(&rows).Error; err != nil {
		return nil, err
	}
	result := make([]map[string]interface{}, 0, len(rows))
	for _, row := range rows {
		var payload map[string]interface{}
		if err := common.Unmarshal([]byte(row.ResultJSON), &payload); err != nil {
			continue
		}
		payload["historyId"] = row.ID
		payload["executionProfileId"] = row.ExecutionProfileID
		payload["createdAt"] = row.CreatedAt
		payload["durationMs"] = row.DurationMs
		if userID > 0 && row.UserID == int64(userID) {
			payload["ownerLabel"] = "me"
		} else {
			payload["ownerLabel"] = "other"
		}
		result = append(result, payload)
	}
	return result, nil
}

func GetACUProfileGpttesticu(
	userID int,
	jobID string,
) (map[string]interface{}, error) {
	jobID = strings.TrimSpace(jobID)
	acuGpttesticuJobsMu.Lock()
	job, found := acuGpttesticuJobs[jobID]
	if found && job.status != "running" && job.completedAt != nil &&
		time.Since(*job.completedAt) > 15*time.Minute {
		delete(acuGpttesticuJobs, jobID)
		found = false
	}
	acuGpttesticuJobsMu.Unlock()
	if !found || job.userID != userID {
		return nil, errors.New("gpttesticu job not found")
	}
	acuGpttesticuJobsMu.Lock()
	status := job.status
	startedAt := job.startedAt
	completedAt := job.completedAt
	jobResult := job.result
	errorText := job.errorText
	acuGpttesticuJobsMu.Unlock()
	result := map[string]interface{}{
		"jobId":  jobID,
		"status": status,
	}
	if !startedAt.IsZero() {
		result["startedAt"] = startedAt.Format(time.RFC3339)
	}
	if completedAt != nil {
		result["completedAt"] = completedAt.Format(time.RFC3339)
	}
	if status == "done" {
		result["result"] = jobResult
	}
	if status == "error" {
		result["error"] = errorText
	}
	return result, nil
}

func RunACUProfileGpttesticu(
	ctx context.Context,
	userID int,
	input map[string]interface{},
) (map[string]interface{}, error) {
	profileID, tokenID, err := validateACUProfileGpttesticuInput(input)
	if err != nil {
		return nil, err
	}
	if err := reserveACUProfileGpttesticu(userID, profileID); err != nil {
		return nil, err
	}
	if tokenID > 0 {
		token, tokenErr := model.GetTokenByIds(tokenID, userID)
		if tokenErr != nil || !IsACUConversationTokenEligible(token, time.Now().Unix()) {
			return nil, errors.New("API key is unavailable or has insufficient quota")
		}
		return runACUProfileGpttesticuRequest(ctx, profileID, token.GetFullKey())
	}
	return runACUProfileGpttesticuRequest(ctx, profileID, "")
}
