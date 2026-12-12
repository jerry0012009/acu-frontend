package service

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGetACUChannelMonitorValidatesAndForwardsViewParameters(t *testing.T) {
	previous := common.OptionMap
	t.Cleanup(func() { common.OptionMap = previous })
	common.OptionMap = map[string]string{
		"ACURoutingUtilityConfig": `{"schemaVersion":"acu-routing-utility-config-v1","qualityPresets":{"economy":-10,"balanced":20,"quality":70},"acuHighBiasOffset":40,"modelCostLogScale":0.75,"supplyPresets":{"lowest_cost":{"cost":100,"speed":0,"reliability":0},"balanced":{"cost":40,"speed":25,"reliability":35},"low_latency":{"cost":10,"speed":80,"reliability":10},"high_reliability":{"cost":10,"speed":10,"reliability":80}},"profileCostLogScale":7,"profileSpeedLogScale":2.5,"latency":{"windowHours":24,"longContextThresholdTokens":100000,"minimumSamples":17,"unknownLatencyMultiplier":1.2},"reliability":{"windowHours":24,"minimumSamples":5,"unknownDefault":0.75,"degradedMultiplier":0.85},"workPhaseBiasOffsets":{"inspection":-10,"general":0,"implementation":0,"verification":0,"planning":10,"recovery":20}}`,
	}
	requests := make(chan *http.Request, 3)
	router := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		requests <- request.Clone(request.Context())
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"range":"24h","supplyStrategy":"balanced","scenario":"standard","profiles":[],"history":[],"cooldownIntervals":[],"probeHistory":[],"supplyInventory":[],"modelPool":[]}`))
	}))
	defer router.Close()
	t.Setenv("ACU_ROUTER_INTERNAL_URL", router.URL)
	t.Setenv("ACU_ADMIN_TRACE_TOKEN", "test-token")

	result, err := GetACUChannelMonitor(context.Background(), "24h", "low_latency", "long", "48h", "messages")
	require.NoError(t, err)
	require.Equal(t, float64(118), result.DefaultCandidatePreferenceScores["claude-opus-4-8"])
	forwarded := <-requests
	require.Equal(t, "24h", forwarded.URL.Query().Get("range"))
	require.Equal(t, "low_latency", forwarded.URL.Query().Get("supplyStrategy"))
	require.Equal(t, "long", forwarded.URL.Query().Get("scenario"))
	require.Equal(t, "48h", forwarded.URL.Query().Get("probeRange"))
	require.Equal(t, "messages", forwarded.URL.Query().Get("protocol"))
	var forwardedPolicy map[string]interface{}
	require.NoError(t, common.UnmarshalJsonStr(forwarded.Header.Get("X-ACU-Monitor-Routing-Utility-Policy"), &forwardedPolicy))
	require.Equal(t, float64(7), forwardedPolicy["profileCostLogScale"])
	require.Equal(t, float64(17), forwardedPolicy["latency"].(map[string]interface{})["minimumSamples"])
	require.Equal(t, float64(80), forwardedPolicy["supplyWeights"].(map[string]interface{})["speed"])

	_, err = GetACUChannelMonitor(context.Background(), "7d", "balanced", "standard", "7d", "all")
	require.NoError(t, err)
	sevenDays := <-requests
	require.Equal(t, "7d", sevenDays.URL.Query().Get("range"))
	require.Equal(t, "7d", sevenDays.URL.Query().Get("probeRange"))
	require.Equal(t, "all", sevenDays.URL.Query().Get("protocol"))

	_, err = GetACUChannelMonitor(context.Background(), "invalid", "invalid", "invalid", "invalid", "invalid")
	require.NoError(t, err)
	defaults := <-requests
	require.Equal(t, "24h", defaults.URL.Query().Get("range"))
	require.Equal(t, "balanced", defaults.URL.Query().Get("supplyStrategy"))
	require.Equal(t, "standard", defaults.URL.Query().Get("scenario"))
	require.Equal(t, "48h", defaults.URL.Query().Get("probeRange"))
	require.Equal(t, "responses", defaults.URL.Query().Get("protocol"))
}

func TestGetACURetailPricingReportUsesAdminPricingViewAcrossProtocols(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		assert.Equal(t, http.MethodGet, request.Method)
		assert.Equal(t, "/internal/admin/channel-monitor", request.URL.Path)
		assert.Equal(t, "pricing", request.URL.Query().Get("view"))
		assert.Equal(t, "all", request.URL.Query().Get("protocol"))
		assert.Equal(t, "Bearer test-token", request.Header.Get("Authorization"))
		_, _ = w.Write([]byte(`{"profiles":[{"canonicalModel":"sample-model"}]}`))
	}))
	defer server.Close()
	t.Setenv("ACU_ROUTER_INTERNAL_URL", server.URL)
	t.Setenv("ACU_ADMIN_TRACE_TOKEN", "test-token")

	result, err := GetACURetailPricingReport(context.Background())
	require.NoError(t, err)
	profiles, ok := result["profiles"].([]interface{})
	require.True(t, ok)
	require.Len(t, profiles, 1)
}

func TestGetACUChannelMonitorCachesEachProtocolViewSeparately(t *testing.T) {
	clearACUChannelMonitorCache()

	previous := common.OptionMap
	t.Cleanup(func() {
		common.OptionMap = previous
		clearACUChannelMonitorCache()
	})
	common.OptionMap = map[string]string{}

	var requests atomic.Int32
	router := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		requests.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"range":"24h","supplyStrategy":"balanced","scenario":"standard","protocol":"` + request.URL.Query().Get("protocol") + `","profiles":[],"history":[],"cooldownIntervals":[],"probeHistory":[],"supplyInventory":[],"modelPool":[]}`))
	}))
	defer router.Close()
	t.Setenv("ACU_ROUTER_INTERNAL_URL", router.URL)
	t.Setenv("ACU_ADMIN_TRACE_TOKEN", "test-token")

	messages, err := GetACUChannelMonitor(context.Background(), "24h", "balanced", "standard", "48h", "messages")
	require.NoError(t, err)
	require.Equal(t, "messages", messages.Protocol)

	cachedMessages, err := GetACUChannelMonitor(context.Background(), "24h", "balanced", "standard", "48h", "messages")
	require.NoError(t, err)
	require.Equal(t, "messages", cachedMessages.Protocol)
	require.Equal(t, int32(1), requests.Load())

	responses, err := GetACUChannelMonitor(context.Background(), "24h", "balanced", "standard", "48h", "responses")
	require.NoError(t, err)
	require.Equal(t, "responses", responses.Protocol)
	require.Equal(t, int32(2), requests.Load())
}

func TestExecutionProfileManagementForwardsOnlyTargetedRouterOperations(t *testing.T) {
	type observedRequest struct {
		method string
		path   string
		body   []byte
	}
	requests := make(chan observedRequest, 6)
	router := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		body, _ := io.ReadAll(request.Body)
		requests <- observedRequest{method: request.Method, path: request.URL.Path, body: body}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"ok","profiles":[]}`))
	}))
	defer router.Close()
	t.Setenv("ACU_ROUTER_INTERNAL_URL", router.URL)
	t.Setenv("ACU_ADMIN_TRACE_TOKEN", "test-token")

	_, err := GetACUExecutionProfiles(context.Background())
	require.NoError(t, err)
	_, err = CreateACUExecutionProfile(context.Background(), map[string]interface{}{
		"profile": map[string]interface{}{"executionProfileId": "test:model:responses"},
	})
	require.NoError(t, err)
	_, err = UpdateACUExecutionProfile(context.Background(), "test:model:responses", map[string]interface{}{
		"profile": map[string]interface{}{"enabled": false},
	})
	require.NoError(t, err)
	_, err = ProbeACUExecutionProfile(context.Background(), map[string]interface{}{
		"executionProfileId": "test:model:responses", "protocol": "responses",
	})
	require.NoError(t, err)
	_, err = ReconcileACUExecutionProfileCalibration(
		context.Background(),
		"test:model:responses",
		map[string]interface{}{"observedBillingMultiplier": 0.06},
	)
	require.NoError(t, err)
	_, err = UpdateACUExecutionProfileRouting(context.Background(), "test:model:responses", false)
	require.NoError(t, err)

	expected := []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/internal/admin/execution-profiles"},
		{http.MethodPost, "/internal/admin/execution-profiles"},
		{http.MethodPut, "/internal/admin/execution-profiles/test:model:responses"},
		{http.MethodPost, "/internal/admin/execution-profiles/probe"},
		{http.MethodPatch, "/internal/admin/execution-profiles/test:model:responses/calibration"},
		{http.MethodPatch, "/internal/admin/execution-profiles/test:model:responses/routing"},
	}
	for _, item := range expected {
		actual := <-requests
		require.Equal(t, item.method, actual.method)
		require.Equal(t, item.path, actual.path)
	}
}

func TestGetACURoutingCatalogOmitsSupplyTelemetry(t *testing.T) {
	previous := common.OptionMap
	t.Cleanup(func() { common.OptionMap = previous })
	common.OptionMap = map[string]string{}
	router := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"range":"24h","supplyStrategy":"balanced","scenario":"standard",
			"profiles":[{
				"executionProfileId":"lucen:luna:responses","canonicalModel":"gpt-5.6-luna",
				"protocol":["responses"],"provider":"lucen","channel":"cx014",
				"routingEnabled":true,
				"supportedReasoningEfforts":["default","max"],"probeCostCny":12.5,
				"state":"healthy"
			},{
				"executionProfileId":"disabled:profile","canonicalModel":"gpt-5.6-sol",
				"protocol":["responses"],"provider":"secret-provider","channel":"secret-channel",
				"routingEnabled":false
			},{
				"executionProfileId":"go:mimo-v2.5:chat_completions","canonicalModel":"mimo-v2.5",
				"protocol":["chat_completions"],"provider":"opencode","channel":"go",
				"routingEnabled":true
			}],
			"modelPool":[{
				"modelId":"gpt-5.6-luna","vendor":"OpenAI","modelCategory":"text_agent",
				"capabilityTier":"LUNA","protocols":["responses"],
				"verificationStatus":"verified","routingEnabled":true,
				"currentBestChannel":"secret-channel",
				"routingCandidates":[{
					"candidateId":"gpt-5.6-luna","modelId":"gpt-5.6-luna",
					"displayName":"Luna","kind":"base","protocols":["responses"]
				}]
			},{
				"modelId":"rejected","vendor":"Unknown","modelCategory":"text_agent",
				"capabilityTier":"LUNA","protocols":["responses"],
				"verificationStatus":"rejected","autoRouteEnabled":false
			},{
				"modelId":"discovered-auto","vendor":"OpenAI","modelCategory":"text_agent",
				"capabilityTier":"LUNA","protocols":["responses"],
				"verificationStatus":"discovered","autoRouteEnabled":true
			},{
				"modelId":"mimo-v2.5","vendor":"Xiaomi","modelCategory":"text_agent",
				"capabilityTier":"LUNA","protocols":["chat_completions"],
				"verificationStatus":"discovered","autoRouteEnabled":false
			}],
			"defaultCandidatePreferenceScores":{"gpt-5.6-luna":99.7},
			"history":[{"provider":"secret-provider"}],
			"supplyInventory":[{"channel":"secret-channel"}]
		}`))
	}))
	defer router.Close()
	t.Setenv("ACU_ROUTER_INTERNAL_URL", router.URL)
	t.Setenv("ACU_ADMIN_TRACE_TOKEN", "test-token")

	result, err := GetACURoutingCatalog(context.Background())
	require.NoError(t, err)
	require.Len(t, result.Models, 3)
	modelIDs := make([]string, 0, len(result.Models))
	for _, model := range result.Models {
		modelIDs = append(modelIDs, model.ModelID)
	}
	require.ElementsMatch(t, []string{"gpt-5.6-luna", "discovered-auto", "mimo-v2.5"}, modelIDs)
	require.Len(t, result.Profiles, 2)
	routingByModel := make(map[string]bool)
	for _, model := range result.Models {
		routingByModel[model.ModelID] = model.AutoRouteEnabled
	}
	assert.Equal(t, map[string]bool{
		"gpt-5.6-luna": true, "discovered-auto": true, "mimo-v2.5": false,
	}, routingByModel)
	assert.True(t, result.Profiles[0].AutoRouteEnabled)
	require.Equal(t, "lucen:luna:responses", result.Profiles[0].ExecutionProfileID)
	require.Equal(t, []string{"default", "max"}, result.Profiles[0].SupportedReasoningEfforts)
	require.Equal(t, "go:mimo-v2.5:chat_completions", result.Profiles[1].ExecutionProfileID)
	require.NotContains(t, string(mustMarshalTestJSON(t, result)), "secret-channel")
	require.NotContains(t, string(mustMarshalTestJSON(t, result)), "probeCostCny")
}

func TestRoutingCatalogPrefersExplicitRoutingFlag(t *testing.T) {
	previous := common.OptionMap
	common.OptionMap = map[string]string{}
	t.Cleanup(func() { common.OptionMap = previous; clearACUChannelMonitorCache() })
	for _, tc := range []struct {
		name    string
		flags   string
		visible bool
	}{
		{"explicit false overrides legacy true", `"routingEnabled":false,"autoRouteEnabled":true`, false},
		{"explicit true overrides legacy false", `"routingEnabled":true,"autoRouteEnabled":false`, true},
		{"legacy flag remains supported", `"autoRouteEnabled":true`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			clearACUChannelMonitorCache()
			router := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"profiles":[],"modelPool":[{"modelId":"test-model","modelCategory":"text_agent",` + tc.flags + `}]}`))
			}))
			defer router.Close()
			t.Setenv("ACU_ROUTER_INTERNAL_URL", router.URL)
			t.Setenv("ACU_ADMIN_TRACE_TOKEN", "test-token")
			catalog, err := GetACURoutingCatalog(context.Background())
			require.NoError(t, err)
			if !tc.visible {
				assert.Empty(t, catalog.Models)
				return
			}
			require.Len(t, catalog.Models, 1)
			assert.Equal(t, "test-model", catalog.Models[0].ModelID)
			assert.True(t, catalog.Models[0].AutoRouteEnabled)
		})
	}
}

func mustMarshalTestJSON(t *testing.T, value interface{}) []byte {
	t.Helper()
	data, err := common.Marshal(value)
	require.NoError(t, err)
	return data
}

func TestGetACUSelectionCorridorSendsCandidatePolicy(t *testing.T) {
	var requestBody []byte
	router := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		requestBody, _ = io.ReadAll(request.Body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"series":{}}`))
	}))
	defer router.Close()
	t.Setenv("ACU_ROUTER_INTERNAL_URL", router.URL)
	t.Setenv("ACU_ADMIN_TRACE_TOKEN", "test-token")

	_, err := GetACUSelectionCorridor(context.Background(), 10_000, 1_000, &ACUEffectiveRoutingPolicy{
		AllowedCandidateIDs: []string{"gpt-5.6-luna@max"},
		CandidatePreferenceScores: map[string]float64{
			"gpt-5.6-luna@max": 140.5,
		},
	}, "messages")
	require.NoError(t, err)
	var body map[string]interface{}
	require.NoError(t, common.Unmarshal(requestBody, &body))
	require.Equal(t, []interface{}{"gpt-5.6-luna@max"}, body["allowedCandidateIds"])
	require.Equal(t, 140.5, body["candidatePreferenceScores"].(map[string]interface{})["gpt-5.6-luna@max"])
	require.Equal(t, "messages", body["protocol"])
}

func TestGetACUSelectionCorridorForwardsModelAccessAndRetailRouteQuotes(t *testing.T) {
	requests := make(chan map[string]interface{}, 1)
	router := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		var payload map[string]interface{}
		if err := common.DecodeJson(request.Body, &payload); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		requests <- payload
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"pricing":{"test":{"executionProfileId":"route-a","routes":[{"executionProfileId":"route-a","displayName":"Route A","selected":true,"payable":{"inputCnyPerMillion":1.25,"outputCnyPerMillion":5}}]}}}`))
	}))
	defer router.Close()
	t.Setenv("ACU_ROUTER_INTERNAL_URL", router.URL)
	t.Setenv("ACU_ADMIN_TRACE_TOKEN", "test-token")
	result, err := GetACUSelectionCorridor(context.Background(), 10000, 1000, &ACUEffectiveRoutingPolicy{
		ModelAccess: map[string]string{"blocked": "disabled", "test": "auto"},
	}, "chat_completions")
	require.NoError(t, err)
	require.Equal(t, map[string]interface{}{"blocked": "disabled", "test": "auto"}, (<-requests)["modelAccess"])
	pricing := result["pricing"].(map[string]interface{})["test"].(map[string]interface{})
	routes := pricing["routes"].([]interface{})
	require.Len(t, routes, 1)
	assert.Equal(t, "route-a", routes[0].(map[string]interface{})["executionProfileId"])
	assert.Equal(t, 1.25, routes[0].(map[string]interface{})["payable"].(map[string]interface{})["inputCnyPerMillion"])
}

func TestGetACUSelectionCorridorPreservesChatCompletionsProtocol(t *testing.T) {
	var requestBody []byte
	var requestProtocol string
	router := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		requestBody, _ = io.ReadAll(request.Body)
		requestProtocol = request.URL.Query().Get("protocol")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"series":{}}`))
	}))
	defer router.Close()
	t.Setenv("ACU_ROUTER_INTERNAL_URL", router.URL)
	t.Setenv("ACU_ADMIN_TRACE_TOKEN", "test-token")

	_, err := GetACUSelectionCorridor(context.Background(), 10_000, 1_000, &ACUEffectiveRoutingPolicy{}, "chat_completions")
	require.NoError(t, err)
	var body map[string]interface{}
	require.NoError(t, common.Unmarshal(requestBody, &body))
	require.Equal(t, "chat_completions", body["protocol"])
	require.Equal(t, "chat_completions", requestProtocol)
}

func TestGetACUSelectionCorridorPropagatesPreferenceValidationError(t *testing.T) {
	requests := 0
	router := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		requests++
		rawBody, _ := io.ReadAll(request.Body)
		var body map[string]interface{}
		require.NoError(t, common.Unmarshal(rawBody, &body))
		require.Equal(t, 99.7, body["candidatePreferenceScores"].(map[string]interface{})["gpt-5.6-luna@max"])
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(`{"error":{"message":"Selection Corridor candidate preference scores are invalid"}}`))
	}))
	defer router.Close()
	t.Setenv("ACU_ROUTER_INTERNAL_URL", router.URL)
	t.Setenv("ACU_ADMIN_TRACE_TOKEN", "test-token")

	_, err := GetACUSelectionCorridor(context.Background(), 10_000, 1_000, &ACUEffectiveRoutingPolicy{
		AllowedModelIDs:     []string{"gpt-5.6-luna"},
		AllowedCandidateIDs: []string{"gpt-5.6-luna@max"},
		CandidatePreferenceScores: map[string]float64{
			"gpt-5.6-luna@max": 99.7,
		},
	})

	require.EqualError(t, err, "ACU selection corridor returned HTTP 503")
	require.Equal(t, 1, requests)
}

func TestGetACUSelectionCorridorDoesNotRetryUnrelatedRouter503(t *testing.T) {
	requests := 0
	router := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		requests++
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(`{"error":{"message":"No execution profile satisfies the routing policy"}}`))
	}))
	defer router.Close()
	t.Setenv("ACU_ROUTER_INTERNAL_URL", router.URL)
	t.Setenv("ACU_ADMIN_TRACE_TOKEN", "test-token")

	_, err := GetACUSelectionCorridor(context.Background(), 10_000, 1_000, &ACUEffectiveRoutingPolicy{
		CandidatePreferenceScores: map[string]float64{"gpt-5.6-luna@max": 99.7},
	})

	require.EqualError(t, err, "ACU selection corridor returned HTTP 503")
	require.Equal(t, 1, requests)
}

func TestFullPoolProbeForwardsOnlyTheAdministrativeTrigger(t *testing.T) {
	requests := make(chan *http.Request, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests <- r.Clone(r.Context())
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusAccepted)
		_, _ = w.Write([]byte(`{"status":"accepted"}`))
	}))
	defer server.Close()
	t.Setenv("ACU_ROUTER_INTERNAL_URL", server.URL)
	t.Setenv("ACU_ADMIN_TRACE_TOKEN", "test-token")
	require.NoError(t, TriggerACUFullPoolProbe(context.Background()))
	request := <-requests
	assert.Equal(t, http.MethodPost, request.Method)
	assert.Equal(t, "/internal/admin/execution-profiles/probe-all", request.URL.Path)
}

func TestRoutingCatalogRetainsEnabledProfileWhileModelPoolRefreshes(t *testing.T) {
	clearACUChannelMonitorCache()
	previous := common.OptionMap
	common.OptionMap = map[string]string{}
	t.Cleanup(func() { common.OptionMap = previous; clearACUChannelMonitorCache() })
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"profiles":[{"executionProfileId":"fixture:responses","canonicalModel":"gpt-6-luna","routingEnabled":true,"protocol":["responses"]},{"executionProfileId":"disabled","canonicalModel":"hidden","routingEnabled":false,"protocol":["messages"]}],"modelPool":[]}`))
	}))
	defer server.Close()
	t.Setenv("ACU_ROUTER_INTERNAL_URL", server.URL)
	t.Setenv("ACU_ADMIN_TRACE_TOKEN", "test-token")
	result, err := GetACURoutingCatalog(context.Background())
	require.NoError(t, err)
	require.Len(t, result.Models, 1)
	assert.Equal(t, "gpt-6-luna", result.Models[0].ModelID)
	assert.Equal(t, []string{"responses"}, result.Models[0].Protocols)
	assert.False(t, result.Models[0].AutoRouteEnabled, "missing pool evidence must not manufacture an Auto candidate")
	require.Len(t, result.Profiles, 1)
}

func TestSystemOneCatalogRemainsExplicitOnly(t *testing.T) {
	clearACUChannelMonitorCache()
	previous := common.OptionMap
	common.OptionMap = map[string]string{}
	t.Cleanup(func() { common.OptionMap = previous; clearACUChannelMonitorCache() })
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"profiles":[{"executionProfileId":"openrouter:typesafe/jev-1.14:systemone","canonicalModel":"typesafe/jev-1.14","routingEnabled":true,"protocol":["systemone"]}],"modelPool":[{"modelId":"typesafe/jev-1.14","displayName":"Jev 1.14","modelCategory":"decision","routingEnabled":true,"autoRouteEnabled":false,"protocols":["systemone"]}]}`))
	}))
	defer server.Close()
	t.Setenv("ACU_ROUTER_INTERNAL_URL", server.URL)
	t.Setenv("ACU_ADMIN_TRACE_TOKEN", "test-token")
	result, err := GetACURoutingCatalog(context.Background())
	require.NoError(t, err)
	require.Len(t, result.Models, 1)
	assert.Equal(t, "decision", result.Models[0].ModelCategory)
	assert.Equal(t, []string{"systemone"}, result.Models[0].Protocols)
	assert.False(t, result.Models[0].AutoRouteEnabled)
	require.Len(t, result.Profiles, 1)
	assert.False(t, result.Profiles[0].AutoRouteEnabled)
}
