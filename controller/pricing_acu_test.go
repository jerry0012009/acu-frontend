package controller

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPricingViewsPublishOnlyAvailableFixedEmbeddingRates(t *testing.T) {
	db := setupModelListControllerTestDB(t)
	previousRatios, previousPrices := ratio_setting.ModelRatio2JSONString(), ratio_setting.ModelPrice2JSONString()
	previousGroupRatios, previousGroups := ratio_setting.GroupRatio2JSONString(), setting.UserUsableGroups2JSONString()
	previousQuota, previousFX := common.QuotaPerUnit, operation_setting.USDExchangeRate
	previousMemoryCache, previousSelfUse := common.MemoryCacheEnabled, operation_setting.SelfUseModeEnabled
	t.Cleanup(func() {
		require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(previousRatios))
		require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(previousPrices))
		require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(previousGroupRatios))
		require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(previousGroups))
		common.QuotaPerUnit, operation_setting.USDExchangeRate = previousQuota, previousFX
		common.MemoryCacheEnabled, operation_setting.SelfUseModeEnabled = previousMemoryCache, previousSelfUse
		model.InvalidatePricingCache()
	})
	common.QuotaPerUnit, operation_setting.USDExchangeRate = 400_000, 6.74
	common.MemoryCacheEnabled, operation_setting.SelfUseModeEnabled = false, true
	require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(`{"default":"Default","inactive":"Inactive"}`))
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":2,"inactive":0.5,"private":0.25}`))
	require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(`{
		"qwen/qwen3-embedding-8b":0.010,"qwen/qwen3-embedding-4b":0.015,"baai/bge-m3":0.010,
		"cohere/embed-v4":0.075,"unlisted/embedding":0.1,"text-embedding-3-small":0.005,
		"perplexity/pplx-embed-v1-0.6b":0.003,"baai/bge-base-en-v1.5":0.004,"nvidia/nemotron-3.5-embed-1b:free":0
	}`))
	require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(`{}`))
	require.NoError(t, db.Create(&[]model.Channel{
		{Id: 31, Type: constant.ChannelTypeOpenRouter, Name: "embeddings", Status: common.ChannelStatusEnabled},
		{Id: 32, Type: constant.ChannelTypeOpenRouter, Name: "disabled", Status: common.ChannelStatusManuallyDisabled},
		{Id: 33, Type: constant.ChannelTypeOpenAI, Name: "OpenCode Go Embeddings", Status: common.ChannelStatusEnabled},
		{Id: 34, Type: constant.ChannelTypeAzure, Name: "Azure embeddings", Status: common.ChannelStatusEnabled},
	}).Error)
	require.NoError(t, db.Create(&[]model.Ability{
		{Group: "default", Model: "qwen/qwen3-embedding-8b", ChannelId: 31, Enabled: true},
		{Group: "inactive", Model: "qwen/qwen3-embedding-8b", ChannelId: 32, Enabled: true},
		{Group: "default", Model: "qwen/qwen3-embedding-4b", ChannelId: 32, Enabled: true},
		{Group: "private", Model: "baai/bge-m3", ChannelId: 31, Enabled: true},
		{Group: "default", Model: "cohere/embed-v4", ChannelId: 31, Enabled: true},
		{Group: "default", Model: "unlisted/embedding", ChannelId: 31, Enabled: true},
		{Group: "default", Model: "text-embedding-3-small", ChannelId: 33, Enabled: true},
		{Group: "default", Model: "text-embedding-3-small", ChannelId: 34, Enabled: true},
		{Group: "default", Model: "perplexity/pplx-embed-v1-0.6b", ChannelId: 31, Enabled: true},
		{Group: "default", Model: "baai/bge-base-en-v1.5", ChannelId: 31, Enabled: true},
		{Group: "default", Model: "nvidia/nemotron-3.5-embed-1b:free", ChannelId: 31, Enabled: true},
	}).Error)
	for _, name := range []string{"text-embedding-3-small", "perplexity/pplx-embed-v1-0.6b", "baai/bge-base-en-v1.5", "nvidia/nemotron-3.5-embed-1b:free"} {
		require.NoError(t, db.Create(&model.Model{
			ModelName: name,
			Endpoints: `{"embeddings":{"path":"/v1/embeddings","method":"POST"}}`,
			Status:    1,
			NameRule:  model.NameRuleExact,
		}).Error)
	}
	model.InvalidatePricingCache()
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"schemaVersion":"acu-pricing-static-v1","pricingVersion":"fixture-v1",
			"auto":{"modelId":"acu-auto"},"responses":[{"modelId":"router-fixture","protocol":"Chat Completions, Messages","payable":{"inputCnyPerMillion":1,"outputCnyPerMillion":0}}]}`)
	}))
	t.Cleanup(upstream.Close)
	t.Setenv("ACU_ROUTER_INTERNAL_URL", upstream.URL)
	t.Setenv("ACU_ADMIN_TRACE_TOKEN", "test-token")
	for _, path := range []string{"/api/pricing", "/api/pricing?view=runtime"} {
		t.Run(path, func(t *testing.T) {
			response := httptest.NewRecorder()
			context, _ := gin.CreateTestContext(response)
			context.Request = httptest.NewRequest(http.MethodGet, path, nil)
			GetPricing(context)
			require.Equal(t, http.StatusOK, response.Code)
			var result struct {
				Data      []model.Pricing                `json:"data"`
				Endpoints map[string]common.EndpointInfo `json:"supported_endpoint"`
			}
			require.NoError(t, common.Unmarshal(response.Body.Bytes(), &result))
			rows := pricingByModelName(result.Data)
			assert.NotContains(t, rows, "qwen/qwen3-embedding-4b")
			assert.NotContains(t, rows, "baai/bge-m3")
			assert.NotContains(t, rows, "unlisted/embedding")
			require.NotNil(t, rows["router-fixture"].Payable)
			require.NotNil(t, rows["router-fixture"].Payable.OutputCNYPerMillion)
			assert.Zero(t, *rows["router-fixture"].Payable.OutputCNYPerMillion)
			if path == "/api/pricing" {
				assert.Equal(t, common.EndpointInfo{Path: "/v1/chat/completions", Method: "POST"}, result.Endpoints["openai"])
				assert.Equal(t, common.EndpointInfo{Path: "/v1/messages", Method: "POST"}, result.Endpoints["anthropic"])
			}
			for name, expected := range map[string]struct{ ratio, credit, cny float64 }{
				"qwen/qwen3-embedding-8b":           {0.010, 0.025, 0.337},
				"cohere/embed-v4":                   {0.075, 0.1875, 2.5275},
				"text-embedding-3-small":            {0.005, 0.0125, 0.1685},
				"perplexity/pplx-embed-v1-0.6b":     {0.003, 0.0075, 0.1011},
				"baai/bge-base-en-v1.5":             {0.004, 0.010, 0.1348},
				"nvidia/nemotron-3.5-embed-1b:free": {0, 0, 0},
			} {
				row, listed := rows[name]
				require.True(t, listed, "%s was missing", name)
				assert.Equal(t, []constant.EndpointType{constant.EndpointTypeEmbeddings}, row.SupportedEndpointTypes)
				require.NotNil(t, row.Payable)
				assert.InDelta(t, expected.cny, row.Payable.InputCNYPerMillion, 1e-10)
				assert.Nil(t, row.Payable.OutputCNYPerMillion)
				assert.Nil(t, row.Payable.CachedInputCNYPerMillion)
				assert.Nil(t, row.Reference)
				if path == "/api/pricing" {
					assert.Equal(t, []string{"default"}, row.EnableGroup)
					assert.Equal(t, expected.ratio, row.ModelRatio)
					assert.Zero(t, row.QuotaType)
					assert.Zero(t, row.ModelPrice)
					assert.Zero(t, row.CompletionRatio)
					assert.Equal(t, "USD", row.PriceCurrency)
					require.NotNil(t, row.InputPricePerMillion)
					assert.InDelta(t, expected.credit, *row.InputPricePerMillion, 1e-10)
					assert.Empty(t, row.PayableByProtocol)
					assert.Empty(t, row.ACUCurve)
					assert.Equal(t, common.EndpointInfo{Path: "/v1/embeddings", Method: "POST"}, result.Endpoints["embeddings"])
				}
			}
		})
	}

	require.NoError(t, db.Model(&model.Channel{}).Where("id = ?", 32).Update("status", common.ChannelStatusEnabled).Error)
	require.NoError(t, db.Create(&model.Ability{Group: "default", Model: "baai/bge-m3", ChannelId: 31, Enabled: true}).Error)
	model.InvalidatePricingCache()
	response := httptest.NewRecorder()
	context, _ := gin.CreateTestContext(response)
	context.Request = httptest.NewRequest(http.MethodGet, "/api/pricing?view=runtime", nil)
	GetPricing(context)
	require.Equal(t, http.StatusOK, response.Code)
	var result struct {
		Data []model.Pricing `json:"data"`
	}
	require.NoError(t, common.Unmarshal(response.Body.Bytes(), &result))
	rows := pricingByModelName(result.Data)
	for name, expected := range map[string]float64{
		"qwen/qwen3-embedding-8b": 0.08425,
		"qwen/qwen3-embedding-4b": 0.5055,
		"baai/bge-m3":             0.337,
		"cohere/embed-v4":         2.5275,
	} {
		require.NotNil(t, rows[name].Payable, name)
		assert.InDelta(t, expected, rows[name].Payable.InputCNYPerMillion, 1e-10, name)
	}

	require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(`{"qwen/qwen3-embedding-8b":0.020,"qwen/qwen3-embedding-4b":0.015,"baai/bge-m3":0.010}`))
	require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(`{"baai/bge-m3":0.01}`))
	response = httptest.NewRecorder()
	context, _ = gin.CreateTestContext(response)
	context.Request = httptest.NewRequest(http.MethodGet, "/api/pricing?view=runtime", nil)
	GetPricing(context)
	require.Equal(t, http.StatusOK, response.Code)
	require.NoError(t, common.Unmarshal(response.Body.Bytes(), &result))
	rows = pricingByModelName(result.Data)
	assert.NotContains(t, rows, "cohere/embed-v4", "self-use fallback is not an explicit ratio")
	assert.NotContains(t, rows, "baai/bge-m3", "per-request pricing must not appear as a token rate")
	require.NotNil(t, rows["qwen/qwen3-embedding-8b"].Payable)
	assert.InDelta(t, 0.1685, rows["qwen/qwen3-embedding-8b"].Payable.InputCNYPerMillion, 1e-10)
}

func TestPricingViewsHideRetiredRowsAndStaleMediaAbilities(t *testing.T) {
	db := setupModelListControllerTestDB(t)
	previousPrices := ratio_setting.ModelPrice2JSONString()
	t.Cleanup(func() { require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(previousPrices)) })
	require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(`{"gpt-image-2":0.01,"grok-imagine-video":0.02}`))
	model.InvalidatePricingCache()
	t.Cleanup(model.InvalidatePricingCache)
	previousOptions := common.OptionMap
	t.Cleanup(func() { common.OptionMap = previousOptions })
	common.OptionMap = map[string]string{
		"ACUGlobalRoutingPolicy": `{"modelPolicy":"all_routing_eligible","modelAccess":{"disabled-fixture":"disabled"}}`,
	}
	require.NoError(t, db.Create(&model.Channel{Id: 41, Type: constant.ChannelTypeOpenAI,
		Name: "media", Status: common.ChannelStatusEnabled, Group: "default", Models: "gpt-image-1,gpt-image-2,grok-imagine-video"}).Error)
	require.NoError(t, db.Create(&[]model.Ability{
		{Group: "default", Model: "gpt-image-1", ChannelId: 41, Enabled: true},
		{Group: "default", Model: "gpt-image-2", ChannelId: 41, Enabled: true},
		{Group: "default", Model: "grok-imagine-video", ChannelId: 41, Enabled: true},
	}).Error)
	require.NotEmpty(t, model.GetPricing())
	// Simulate a worker that still has the old price row in memory.
	require.NoError(t, db.Where("model = ?", "gpt-image-1").Delete(&model.Ability{}).Error)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"schemaVersion":"acu-pricing-static-v1","pricingVersion":"v1",
			"auto":{"modelId":"acu-auto"},"responses":[{"modelId":"active-fixture"},{"modelId":"disabled-fixture"}],
			"curveModelStatuses":[{"modelId":"disabled-fixture","statuses":["published_price"]}]}`)
	}))
	t.Cleanup(upstream.Close)
	t.Setenv("ACU_ROUTER_INTERNAL_URL", upstream.URL)
	t.Setenv("ACU_ADMIN_TRACE_TOKEN", "test-token")
	for _, path := range []string{"/api/pricing", "/api/pricing?view=runtime"} {
		response := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(response)
		c.Request = httptest.NewRequest(http.MethodGet, path, nil)
		GetPricing(c)
		require.Equal(t, http.StatusOK, response.Code)
		require.Contains(t, response.Body.String(), "active-fixture")
		require.Contains(t, response.Body.String(), "gpt-image-2")
		require.NotContains(t, response.Body.String(), "disabled-fixture")
		require.NotContains(t, response.Body.String(), "gpt-image-1")
		if path == "/api/pricing?view=runtime" {
			var result struct {
				Data []struct {
					Name    string                `json:"model_name"`
					Media   *runtimeMediaPricing  `json:"media_pricing"`
					Payable *model.PricingPayable `json:"payable"`
				} `json:"data"`
			}
			require.NoError(t, common.Unmarshal(response.Body.Bytes(), &result))
			mediaRows := map[string]*runtimeMediaPricing{}
			for _, row := range result.Data {
				if row.Media != nil {
					require.Nil(t, row.Payable, "media units must not be emitted as token prices")
					mediaRows[row.Name] = row.Media
				}
			}
			require.Len(t, mediaRows, 2)
			for name, unit := range map[string]string{"gpt-image-2": "image", "grok-imagine-video": "second"} {
				row := mediaRows[name]
				require.NotNil(t, row)
				require.Equal(t, unit, row.Unit)
				base, ok := ratio_setting.GetModelPrice(name, false)
				require.True(t, ok)
				require.InDelta(t, base*ratio_setting.GetGroupRatio("default")*operation_setting.USDExchangeRate, row.OutputCNY, 1e-10)
			}
			video := mediaRows["grok-imagine-video"].Official
			require.NotNil(t, video)
			require.Equal(t, "second", video.Unit)
			require.Equal(t, "video_480p", video.Basis)
			require.Equal(t, 0.05, video.OutputUSD)
			require.Nil(t, mediaRows["gpt-image-2"].Official, "no reference published for an unreviewed catalog row")
		}
	}
}

func TestRuntimeImagePricingUsesConfiguredTokenDimensions(t *testing.T) {
	item := model.Pricing{ModelName: "gemini-3-pro-image", BillingMode: "tiered_expr",
		BillingExpr: `v1:tier("image", p * 0.5 + c * 0 + img_o * 3)`, EnableGroup: []string{"default", "private"},
		SupportedEndpointTypes: []constant.EndpointType{constant.EndpointTypeImageGeneration}}
	usable := map[string]string{"default": "Default"}
	ratios := map[string]float64{"default": 2, "private": 0.5}
	price := runtimeMediaPrice(item, usable, ratios)
	require.NotNil(t, price)
	require.Equal(t, "million_image_tokens", price.Unit)
	require.NotNil(t, price.InputCNY)
	require.NotNil(t, price.TextOutputCNY)
	require.InDelta(t, 6*operation_setting.USDExchangeRate, price.OutputCNY, 1e-10)
	require.InDelta(t, operation_setting.USDExchangeRate, *price.InputCNY, 1e-10)
	require.Zero(t, *price.TextOutputCNY)
	require.NotNil(t, price.Official)
	require.Equal(t, "million_image_tokens", price.Official.Unit)
	require.Equal(t, float64(120), price.Official.OutputUSD)
	item.BillingExpr = `len > 1000 ? tier("long", img_o * 5) : tier("short", img_o * 3)`
	require.Nil(t, runtimeMediaPrice(item, usable, ratios))
}

func TestPublishedGemini4PricesAreVisibleUnlessDisabled(t *testing.T) {
	setupModelListControllerTestDB(t)
	model.InvalidatePricingCache()
	t.Cleanup(model.InvalidatePricingCache)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{
			"schemaVersion":"acu-pricing-static-v1","pricingVersion":"test-price-v1",
			"auto":{"modelId":"acu-auto"},
			"responses":[
				{"modelId":"gemini-4-argon","payable":{"retailModelMultiplier":"0.55","priceVersion":"test-price-v1","inputCnyPerMillion":1.1,"outputCnyPerMillion":5.5}},
				{"modelId":"gemini-4-carbon","payable":{"retailModelMultiplier":"0.55","priceVersion":"test-price-v1","inputCnyPerMillion":7.414,"outputCnyPerMillion":37.07}},
				{"modelId":"gemini-4-hydrogen","payable":{"retailModelMultiplier":"0.55","priceVersion":"test-price-v1","inputCnyPerMillion":5.5605,"outputCnyPerMillion":27.8025}},
				{"modelId":"gemini-4-neon","payable":{"retailModelMultiplier":"0.55","priceVersion":"test-price-v1","inputCnyPerMillion":1.65,"outputCnyPerMillion":8.25}},
				{"modelId":"gemini-4-disabled","payable":{"retailModelMultiplier":"0.55","priceVersion":"test-price-v1","inputCnyPerMillion":2,"outputCnyPerMillion":10}}
			]}`)
	}))
	t.Cleanup(upstream.Close)
	t.Setenv("ACU_ROUTER_INTERNAL_URL", upstream.URL)
	t.Setenv("ACU_ADMIN_TRACE_TOKEN", "test-token")

	previousOptions := common.OptionMap
	t.Cleanup(func() { common.OptionMap = previousOptions })
	common.OptionMap = map[string]string{
		"ACUGlobalRoutingPolicy": `{"modelPolicy":"all_routing_eligible","modelAccess":{"gemini-4-disabled":"disabled"}}`,
	}
	for _, path := range []string{"/api/pricing", "/api/pricing?view=runtime"} {
		t.Run(path, func(t *testing.T) {
			response := httptest.NewRecorder()
			ctx, _ := gin.CreateTestContext(response)
			ctx.Request = httptest.NewRequest(http.MethodGet, path, nil)
			GetPricing(ctx)
			require.Equal(t, http.StatusOK, response.Code)
			var result struct {
				Data []model.Pricing `json:"data"`
			}
			require.NoError(t, common.Unmarshal(response.Body.Bytes(), &result))
			multiplierByModel := map[string]string{}
			for _, row := range result.Data {
				if row.Payable != nil && strings.HasPrefix(row.ModelName, "gemini-4-") {
					multiplierByModel[row.ModelName] = row.Payable.RetailModelMultiplier
				}
			}
			require.Equal(t, map[string]string{
				"gemini-4-argon": "0.55", "gemini-4-carbon": "0.55", "gemini-4-hydrogen": "0.55", "gemini-4-neon": "0.55",
			}, multiplierByModel)
		})
	}
}

func TestRuntimePricingKeepsPublishedPricesWithoutCurves(t *testing.T) {
	setupModelListControllerTestDB(t)
	model.InvalidatePricingCache()
	t.Cleanup(model.InvalidatePricingCache)
	t.Setenv("ACU_PRICING_DISPLAY_MODE", "comparison")
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"schemaVersion":"acu-pricing-static-v1","pricingVersion":"fixture-v1",
		  "auto":{"modelId":"acu-auto"},"responses":[
		    {"modelId":"sample","displayName":"Sample","payable":{"inputCnyPerMillion":1,"outputCnyPerMillion":2,"cacheWriteCnyPerMillion":0},
		     "reference":{"inputCnyPerMillion":10,"outputCnyPerMillion":20,"sourceType":"official"},
		     "curve":[{"difficultyScore":10,"estimatedQuality":90}]}]}`)
	}))
	t.Cleanup(upstream.Close)
	t.Setenv("ACU_ROUTER_INTERNAL_URL", upstream.URL)
	t.Setenv("ACU_ADMIN_TRACE_TOKEN", "test-token")

	response := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(response)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/pricing?view=runtime", nil)
	GetPricing(c)
	require.Equal(t, http.StatusOK, response.Code)
	var result struct {
		Success bool            `json:"success"`
		Data    []model.Pricing `json:"data"`
	}
	require.NoError(t, common.Unmarshal(response.Body.Bytes(), &result))
	require.True(t, result.Success)
	require.Len(t, result.Data, 2)
	require.Equal(t, "acu-auto", result.Data[0].ModelName)
	row := result.Data[1]
	require.Equal(t, "sample", row.ModelName)
	require.Equal(t, "fixture-v1", row.PricingVersion)
	require.NotNil(t, row.Payable)
	require.NotNil(t, row.Payable.OutputCNYPerMillion)
	require.Equal(t, float64(2), *row.Payable.OutputCNYPerMillion)
	require.NotNil(t, row.Payable.CacheWriteCNYPerMillion)
	require.Zero(t, *row.Payable.CacheWriteCNYPerMillion)
	require.NotNil(t, row.Reference)
	require.Equal(t, "official", row.Reference.SourceType)
	require.Empty(t, row.ACUCurve)
}

func TestPublishedPricingViewsExposeFixedRetailMultiplierAlongsidePublicReference(t *testing.T) {
	setupModelListControllerTestDB(t)
	model.InvalidatePricingCache()
	t.Cleanup(model.InvalidatePricingCache)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/internal/admin/execution-profiles/public-pricing":
			_, _ = io.WriteString(w, `{
			  "schemaVersion":"acu-pricing-static-v1","pricingVersion":"retail-fixture","auto":{"modelId":"acu-auto"},"responses":[
			    {"modelId":"deepseek-v4-pro","payable":{"modelMultiplier":"0.020029673590504452","retailModelMultiplier":"0.45","priceVersion":"retail-fixture","inputCnyPerMillion":0.1782,"outputCnyPerMillion":0.5346},"reference":{"inputCnyPerMillion":8.8968,"outputCnyPerMillion":26.6904,"sourceType":"official"}},
			    {"modelId":"deepseek-v4.1-flash","payable":{"modelMultiplier":"0.1483679525222552","retailModelMultiplier":"0.50","priceVersion":"retail-fixture","inputCnyPerMillion":0.3,"outputCnyPerMillion":1.2},"reference":{"inputCnyPerMillion":2.022,"outputCnyPerMillion":8.088,"sourceType":"official"}},
			    {"modelId":"deepseek-v4.1-flash-1017","payable":{"modelMultiplier":"1","retailModelMultiplier":"1.0","priceVersion":"retail-fixture","inputCnyPerMillion":2.022,"outputCnyPerMillion":8.088},"reference":{"inputCnyPerMillion":2.022,"outputCnyPerMillion":8.088,"sourceType":"official"}},
			    {"modelId":"legacy-fixture","payable":{"modelMultiplier":"0.25","priceVersion":"retail-fixture","inputCnyPerMillion":1,"outputCnyPerMillion":2}}
			  ]}`)
		case "/internal/admin/execution-profiles/retail-pricing":
			assert.Equal(t, "editor", r.URL.Query().Get("view"))
			_, _ = io.WriteString(w, `{"active":{"version":"retail-fixture","models":[
			  {"modelId":"deepseek-v4-pro","multiplier":"0.45"},
			  {"modelId":"deepseek-v4.1-flash","multiplier":"0.50"},
			  {"modelId":"deepseek-v4.1-flash-1017","multiplier":"1.0"}
			]}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(upstream.Close)
	t.Setenv("ACU_ROUTER_INTERNAL_URL", upstream.URL)
	t.Setenv("ACU_ADMIN_TRACE_TOKEN", "test-token")

	engine := gin.New()
	engine.GET("/api/pricing", GetPricing)
	engine.GET("/api/option/acu-retail-pricing", GetACURetailPricing)
	adminResponse := httptest.NewRecorder()
	engine.ServeHTTP(adminResponse, httptest.NewRequest(http.MethodGet, "/api/option/acu-retail-pricing?view=editor", nil))
	require.Equal(t, http.StatusOK, adminResponse.Code)
	var editor struct {
		Success bool `json:"success"`
		Data    struct {
			Active struct {
				Version string `json:"version"`
				Models  []struct {
					ModelID    string `json:"modelId"`
					Multiplier string `json:"multiplier"`
				} `json:"models"`
			} `json:"active"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(adminResponse.Body.Bytes(), &editor))
	require.True(t, editor.Success)
	require.Equal(t, "retail-fixture", editor.Data.Active.Version)
	require.Len(t, editor.Data.Active.Models, 3)

	for _, path := range []string{"/api/pricing", "/api/pricing?view=runtime"} {
		t.Run(path, func(t *testing.T) {
			response := httptest.NewRecorder()
			engine.ServeHTTP(response, httptest.NewRequest(http.MethodGet, path, nil))
			require.Equal(t, http.StatusOK, response.Code)
			assert.Contains(t, response.Body.String(), `"retail_model_multiplier":"0.45"`)
			var result struct {
				Data []model.Pricing `json:"data"`
			}
			require.NoError(t, common.Unmarshal(response.Body.Bytes(), &result))
			rows := pricingByModelName(result.Data)
			for _, active := range editor.Data.Active.Models {
				row := rows[active.ModelID]
				require.NotNil(t, row.Payable, active.ModelID)
				assert.Equal(t, active.Multiplier, row.Payable.RetailModelMultiplier, active.ModelID)
				assert.Equal(t, editor.Data.Active.Version, row.Payable.PriceVersion, active.ModelID)
				assert.Equal(t, editor.Data.Active.Version, row.PricingVersion, active.ModelID)
			}
			pro := rows["deepseek-v4-pro"]
			assert.Equal(t, "0.020029673590504452", pro.Payable.ModelMultiplier)
			assert.Equal(t, 0.1782, pro.Payable.InputCNYPerMillion)
			require.NotNil(t, pro.Payable.OutputCNYPerMillion)
			assert.Equal(t, 0.5346, *pro.Payable.OutputCNYPerMillion)
			require.NotNil(t, pro.Reference)
			assert.Equal(t, 8.8968, pro.Reference.InputCNYPerMillion)
			assert.Equal(t, 26.6904, pro.Reference.OutputCNYPerMillion)
			assert.Equal(t, "official", pro.Reference.SourceType)
			legacy := rows["legacy-fixture"].Payable
			require.NotNil(t, legacy)
			assert.Empty(t, legacy.RetailModelMultiplier)
			assert.Equal(t, "0.25", legacy.ModelMultiplier)
		})
	}
}

func TestRuntimePricingPublishesTheDeepSeekSettlementBasis(t *testing.T) {
	setupModelListControllerTestDB(t)
	model.InvalidatePricingCache()
	t.Cleanup(model.InvalidatePricingCache)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/internal/admin/execution-profiles/public-pricing", r.URL.Path)
		_, _ = io.WriteString(w, `{
		  "schemaVersion":"acu-pricing-static-v1","pricingVersion":"retail-settlement-fixture","displayMode":"payable_only","auto":{"modelId":"acu-auto"},"responses":[{
		    "modelId":"deepseek-v4-pro",
		    "payable":{"modelMultiplier":"0.45","retailModelMultiplier":"0.45","priceVersion":"retail-settlement-fixture","inputCnyPerMillion":0.1782,"outputCnyPerMillion":0.5346,"cachedInputCnyPerMillion":0.00594,"cacheWriteCnyPerMillion":1.2665808},
		    "reference":{"sourceType":"settlement","originalCurrency":"CNY","inputCnyPerMillion":0.396,"outputCnyPerMillion":1.188,"cachedInputCnyPerMillion":0.0132,"cacheWriteCnyPerMillion":2.814624}
		  }]}`)
	}))
	t.Cleanup(upstream.Close)
	t.Setenv("ACU_ROUTER_INTERNAL_URL", upstream.URL)
	t.Setenv("ACU_ADMIN_TRACE_TOKEN", "test-token")

	engine := gin.New()
	engine.GET("/api/pricing", GetPricing)
	t.Setenv("ACU_PRICING_DISPLAY_MODE", "comparison")
	public := httptest.NewRecorder()
	engine.ServeHTTP(public, httptest.NewRequest(http.MethodGet, "/api/pricing", nil))
	require.Equal(t, http.StatusOK, public.Code)
	assert.Contains(t, public.Body.String(), `"acu_pricing_display_mode":"payable_only"`)
	response := httptest.NewRecorder()
	engine.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/pricing?view=runtime", nil))
	require.Equal(t, http.StatusOK, response.Code)
	var result struct {
		Data []model.Pricing `json:"data"`
	}
	require.NoError(t, common.Unmarshal(response.Body.Bytes(), &result))
	pro := pricingByModelName(result.Data)["deepseek-v4-pro"]
	require.NotNil(t, pro.Payable)
	require.NotNil(t, pro.Reference)
	assert.Equal(t, "retail-settlement-fixture", pro.Payable.PriceVersion)
	assert.Equal(t, "0.45", pro.Payable.RetailModelMultiplier)
	assert.Equal(t, "0.45", pro.Payable.ModelMultiplier)
	assert.Equal(t, "CNY", pro.Reference.OriginalCurrency)
	assert.Equal(t, "settlement", pro.Reference.SourceType)
	assert.Equal(t, 0.396, pro.Reference.InputCNYPerMillion)
	assert.Equal(t, 1.188, pro.Reference.OutputCNYPerMillion)
	assert.Equal(t, 0.1782, pro.Payable.InputCNYPerMillion)
	assert.Equal(t, common.GetPointer(0.5346), pro.Payable.OutputCNYPerMillion)
	assert.Equal(t, common.GetPointer(0.00594), pro.Payable.CachedInputCNYPerMillion)
	assert.Equal(t, common.GetPointer(1.2665808), pro.Payable.CacheWriteCNYPerMillion)
	assert.Equal(t, common.GetPointer(2.814624), pro.Reference.CacheWriteCNYPerMillion)
}

func TestGetACUSelectionCorridorUsesGlobalPolicy(t *testing.T) {
	gin.SetMode(gin.TestMode)
	previousOptions := common.OptionMap
	t.Cleanup(func() { common.OptionMap = previousOptions })
	common.OptionMap = map[string]string{
		"ACUGlobalRoutingPolicy": `{"modelPolicy":"custom_allowlist","allowedModelIds":["gpt-5.6-sol"]}`,
	}
	var method string
	var body []byte
	router := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method = r.Method
		body, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"series":{},"defaultPreference":"balanced","pricing":{"gemini-4-carbon":{},"gemini-4-hydrogen":{}}}`))
	}))
	defer router.Close()
	t.Setenv("ACU_ROUTER_INTERNAL_URL", router.URL)
	t.Setenv("ACU_ADMIN_TRACE_TOKEN", "test-token")

	request := httptest.NewRequest(http.MethodGet, "/api/pricing/acu-selection-corridor?protocol=messages", nil)
	response := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(response)
	c.Request = request
	GetACUSelectionCorridor(c)

	require.Equal(t, http.StatusOK, response.Code)
	require.Contains(t, response.Body.String(), "gemini-4-carbon")
	require.Contains(t, response.Body.String(), "gemini-4-hydrogen")
	require.Equal(t, http.MethodPost, method)
	require.Contains(t, string(body), `"allowedModelIds":["gpt-5.6-sol"]`)
	require.Contains(t, string(body), `"allowedProfileIds":[]`)
	require.Contains(t, string(body), `"qualityPresets":{"balanced":20,"economy":-10,"quality":70}`)
	require.NotContains(t, string(body), `"formulaMode"`)
	require.Contains(t, string(body), `"allowedCandidateIds":[]`)
	require.Contains(t, string(body), `"gpt-5.6-sol@high":99.8`)
	require.Contains(t, string(body), `"gpt-5.6-sol@xhigh":97.5`)
	require.Contains(t, string(body), `"protocol":"messages"`)
}

func TestGetACUSelectionCorridorRejectsUnknownProtocol(t *testing.T) {
	gin.SetMode(gin.TestMode)
	request := httptest.NewRequest(http.MethodGet, "/api/pricing/acu-selection-corridor?protocol=chat", nil)
	response := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(response)
	c.Request = request
	GetACUSelectionCorridor(c)
	require.Equal(t, http.StatusBadRequest, response.Code)
}

func TestGetACUSelectionCorridorAcceptsChatCompletions(t *testing.T) {
	gin.SetMode(gin.TestMode)
	previousOptions := common.OptionMap
	t.Cleanup(func() { common.OptionMap = previousOptions })
	common.OptionMap = map[string]string{}
	var body []byte
	router := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"series":{},"defaultPreference":"balanced"}`))
	}))
	defer router.Close()
	t.Setenv("ACU_ROUTER_INTERNAL_URL", router.URL)
	t.Setenv("ACU_ADMIN_TRACE_TOKEN", "test-token")

	request := httptest.NewRequest(http.MethodGet, "/api/pricing/acu-selection-corridor?protocol=chat_completions", nil)
	response := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(response)
	c.Request = request
	GetACUSelectionCorridor(c)

	require.Equal(t, http.StatusOK, response.Code)
	require.Contains(t, string(body), `"protocol":"chat_completions"`)
}
