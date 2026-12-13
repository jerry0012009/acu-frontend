package controller

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPublicPriceVisibilityUsesEffectiveBookEvenWithCachedFallbacks(t *testing.T) {
	db := setupModelListControllerTestDB(t)
	previousPrices := ratio_setting.ModelPrice2JSONString()
	previousRatios := ratio_setting.ModelRatio2JSONString()
	t.Cleanup(func() {
		require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(previousPrices))
		require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(previousRatios))
		model.InvalidatePricingCache()
	})
	require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(`{"gpt-image-2":0.01}`))
	require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(`{"text-embedding-3-small":0.005}`))
	require.NoError(t, db.Create(&model.Channel{
		Id: 41, Type: constant.ChannelTypeOpenAI, Name: "price-fallbacks", Status: common.ChannelStatusEnabled,
	}).Error)
	require.NoError(t, db.Create(&[]model.Ability{
		{Group: "default", Model: "gpt-image-2", ChannelId: 41, Enabled: true},
		{Group: "default", Model: "text-embedding-3-small", ChannelId: 41, Enabled: true},
	}).Error)
	require.NoError(t, db.Create(&model.Model{
		ModelName: "text-embedding-3-small", Status: 1, NameRule: model.NameRuleExact,
		Endpoints: `{"embeddings":{"path":"/v1/embeddings","method":"POST"}}`,
	}).Error)
	model.InvalidatePricingCache()
	require.NotEmpty(t, model.GetPricing())

	var hidden atomic.Bool
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/internal/admin/execution-profiles/public-pricing", r.URL.Path)
		assert.Equal(t, "Bearer test-token", r.Header.Get("Authorization"))
		catalog := acuPricingCatalog{
			SchemaVersion: "acu-pricing-static-v1", PricingVersion: "visible-book",
			Auto: acuPricingAuto{ModelID: "acu-auto"},
			Responses: []acuPricingResponse{
				{ModelID: "always-visible"},
				{ModelID: "claude-opus-5.5"},
			},
			CurveModelStatuses: []acuCurveModelStatus{
				{ModelID: "always-visible", Statuses: []string{"published_price"}},
				{ModelID: "claude-opus-5.5", Statuses: []string{"published_price"}},
				{ModelID: "gpt-image-2", Statuses: []string{"published_price"}},
			},
		}
		if hidden.Load() {
			catalog.PricingVersion = "hidden-book"
			// The historical alias can still be returned as a distinct static row.
			// Image and embedding rows are also present in the Console price cache.
			catalog.HiddenModelIDs = []string{"claude-opus-5-5", "gpt-image-2", "text-embedding-3-small"}
		}
		encoded, err := common.Marshal(catalog)
		assert.NoError(t, err)
		_, _ = w.Write(encoded)
	}))
	t.Cleanup(upstream.Close)
	t.Setenv("ACU_ROUTER_INTERNAL_URL", upstream.URL)
	t.Setenv("ACU_ADMIN_TRACE_TOKEN", "test-token")

	engine := gin.New()
	engine.GET("/api/pricing", GetPricing)
	for _, step := range []struct {
		name   string
		hidden bool
	}{
		{name: "legacy book without visibility metadata"},
		{name: "newly effective hidden book", hidden: true},
		{name: "subsequent book shows prices again"},
	} {
		t.Run(step.name, func(t *testing.T) {
			hidden.Store(step.hidden)
			for _, path := range []string{"/api/pricing", "/api/pricing?view=runtime"} {
				response := httptest.NewRecorder()
				engine.ServeHTTP(response, httptest.NewRequest(http.MethodGet, path, nil))
				require.Equal(t, http.StatusOK, response.Code)
				assert.Equal(t, "no-store", response.Header().Get("Cache-Control"))
				body := response.Body.String()
				assert.NotContains(t, body, "hiddenModelIds")
				assert.Contains(t, body, "always-visible")
				assert.Contains(t, body, "acu-auto")
				for _, id := range []string{"claude-opus-5.5", "gpt-image-2", "text-embedding-3-small"} {
					if step.hidden {
						assert.NotContains(t, body, id, path)
					} else {
						assert.Contains(t, body, id, path)
					}
				}
			}
			if step.hidden {
				catalog, err := loadACUPricingCatalog(context.Background())
				require.NoError(t, err)
				assert.Contains(t, acuCurveModelIDSet(catalog), "gpt-image-2", "route allowlist validation still sees the configured model")
			}
		})
	}
}

func TestRetailEditorForwardsVisibilityThroughPreviewAndPublishedSnapshot(t *testing.T) {
	db := setupModelListControllerTestDB(t)
	require.NoError(t, db.AutoMigrate(&model.Log{}))
	require.NoError(t, db.Create(&model.User{Id: 17, Username: "price-editor"}).Error)
	const editedBook = `{"version":"fixture-v2","models":[
		{"modelId":"legacy","multiplier":"0.2"},
		{"modelId":"internal","multiplier":"0.3","visibleToUsers":false},
		{"modelId":"public","multiplier":"0.4","visibleToUsers":true}
	]}`
	var published atomic.Value
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "Bearer test-token", r.Header.Get("Authorization"))
		assert.Equal(t, "/internal/admin/execution-profiles/retail-pricing", r.URL.Path)
		if r.Method == http.MethodGet {
			book, _ := published.Load().(string)
			if book == "" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			_, _ = io.WriteString(w, `{"active":`+book+`,"versions":[{"version":"fixture-v2","book":`+book+`}]}`)
			return
		}
		assert.Equal(t, "editor", r.URL.Query().Get("view"))
		var input struct {
			Book                  interface{} `json:"book"`
			Publish               bool        `json:"publish"`
			Actor                 string      `json:"actor"`
			ExpectedActiveVersion string      `json:"expectedActiveVersion"`
		}
		if !assert.NoError(t, common.DecodeJson(r.Body, &input)) {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		assert.Equal(t, "console-user:17", input.Actor)
		assert.Equal(t, "fixture-v1", input.ExpectedActiveVersion)
		book, err := common.Marshal(input.Book)
		assert.NoError(t, err)
		assert.JSONEq(t, editedBook, string(book))
		if input.Publish {
			published.Store(string(book))
			_, _ = io.WriteString(w, `{"status":"effective","version":"fixture-v2"}`)
		} else {
			_, _ = io.WriteString(w, `{"status":"preview","book":`+string(book)+`}`)
		}
	}))
	t.Cleanup(upstream.Close)
	t.Setenv("ACU_ROUTER_INTERNAL_URL", upstream.URL)
	t.Setenv("ACU_ADMIN_TRACE_TOKEN", "test-token")

	engine := gin.New()
	engine.GET("/api/option/acu-retail-pricing", GetACURetailPricing)
	engine.POST("/api/option/acu-retail-pricing", func(c *gin.Context) {
		c.Set("id", 17)
		PreviewACURetailPricing(c)
	})
	const path = "/api/option/acu-retail-pricing?view=editor"
	request := `{"book":` + editedBook + `,"reason":"visibility review","expectedActiveVersion":"fixture-v1"`
	preview := httptest.NewRecorder()
	engine.ServeHTTP(preview, httptest.NewRequest(http.MethodPost, path, strings.NewReader(request+`,"publish":false}`)))
	require.Equal(t, http.StatusOK, preview.Code)
	assert.JSONEq(t, `{"success":true,"data":{"status":"preview","book":`+editedBook+`}}`, preview.Body.String())
	assert.Nil(t, published.Load(), "preview must not publish")

	publication := httptest.NewRecorder()
	engine.ServeHTTP(publication, httptest.NewRequest(http.MethodPost, path, strings.NewReader(request+`,"publish":true}`)))
	require.Equal(t, http.StatusOK, publication.Code)
	assert.JSONEq(t, `{"success":true,"data":{"status":"effective","version":"fixture-v2"}}`, publication.Body.String())

	history := httptest.NewRecorder()
	engine.ServeHTTP(history, httptest.NewRequest(http.MethodGet, "/api/option/acu-retail-pricing", nil))
	require.Equal(t, http.StatusOK, history.Code)
	assert.JSONEq(t, `{"success":true,"data":{"active":`+editedBook+`,"versions":[{"version":"fixture-v2","book":`+editedBook+`}]}}`, history.Body.String())
}
