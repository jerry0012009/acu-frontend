package controller

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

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

func TestPublicPricingOmitsCarbonWithoutRemovingInternalCatalog(t *testing.T) {
	setupModelListControllerTestDB(t)
	model.InvalidatePricingCache()
	t.Cleanup(model.InvalidatePricingCache)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{
			"schemaVersion":"acu-pricing-static-v1","pricingVersion":"test-price-v1",
			"auto":{"modelId":"acu-auto"},
			"responses":[{"modelId":"gemini-4-carbon"},{"modelId":"gemini-4-hydrogen"}],
			"curveModelStatuses":[
				{"modelId":"gemini-4-carbon","statuses":["published_price"]},
				{"modelId":"gemini-4-hydrogen","statuses":["published_price"]}
			]}`)
	}))
	t.Cleanup(upstream.Close)
	t.Setenv("ACU_ROUTER_INTERNAL_URL", upstream.URL)
	t.Setenv("ACU_ADMIN_TRACE_TOKEN", "test-token")

	response := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(response)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/pricing", nil)
	GetPricing(c)
	require.Equal(t, http.StatusOK, response.Code)
	require.NotContains(t, response.Body.String(), "gemini-4-carbon")
	require.Contains(t, response.Body.String(), "gemini-4-hydrogen")
	require.Contains(t, response.Body.String(), `"published_price":1`)

	catalog, err := loadACUPricingCatalog(c.Request.Context())
	require.NoError(t, err)
	require.Contains(t, acuCurveModelIDSet(catalog), "gemini-4-carbon")
}

func TestRuntimePricingKeepsPublishedPricesWithoutCurves(t *testing.T) {
	setupModelListControllerTestDB(t)
	model.InvalidatePricingCache()
	t.Cleanup(model.InvalidatePricingCache)
	t.Setenv("ACU_PRICING_DISPLAY_MODE", "comparison")
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"schemaVersion":"acu-pricing-static-v1","pricingVersion":"fixture-v1",
		  "auto":{"modelId":"acu-auto"},"responses":[
		    {"modelId":"gemini-4-carbon"},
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
	require.Equal(t, float64(2), row.Payable.OutputCNYPerMillion)
	require.NotNil(t, row.Payable.CacheWriteCNYPerMillion)
	require.Zero(t, *row.Payable.CacheWriteCNYPerMillion)
	require.NotNil(t, row.Reference)
	require.Equal(t, "official", row.Reference.SourceType)
	require.Empty(t, row.ACUCurve)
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
	require.NotContains(t, response.Body.String(), "gemini-4-carbon")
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
