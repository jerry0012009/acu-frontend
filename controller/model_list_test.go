package controller

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

type listModelsResponse struct {
	Success bool               `json:"success"`
	Data    []dto.OpenAIModels `json:"data"`
	Object  string             `json:"object"`
}

type userModelsResponse struct {
	Success bool     `json:"success"`
	Data    []string `json:"data"`
}

func setupModelListControllerTestDB(t *testing.T) *gorm.DB {
	t.Helper()

	initModelListColumnNames(t)

	gin.SetMode(gin.TestMode)
	common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
	common.RedisEnabled = false

	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", strings.ReplaceAll(t.Name(), "/", "_"))
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	model.DB = db
	model.LOG_DB = db

	require.NoError(t, db.AutoMigrate(&model.User{}, &model.Channel{}, &model.Ability{}, &model.Model{}, &model.Vendor{}))

	t.Cleanup(func() {
		sqlDB, err := db.DB()
		if err == nil {
			_ = sqlDB.Close()
		}
	})

	return db
}

func initModelListColumnNames(t *testing.T) {
	t.Helper()

	originalIsMasterNode := common.IsMasterNode
	originalSQLitePath := common.SQLitePath
	originalMainDatabaseType := common.MainDatabaseType()
	originalLogDatabaseType := common.LogDatabaseType()
	originalSQLDSN, hadSQLDSN := os.LookupEnv("SQL_DSN")
	defer func() {
		common.IsMasterNode = originalIsMasterNode
		common.SQLitePath = originalSQLitePath
		common.SetDatabaseTypes(originalMainDatabaseType, originalLogDatabaseType)
		if hadSQLDSN {
			require.NoError(t, os.Setenv("SQL_DSN", originalSQLDSN))
		} else {
			require.NoError(t, os.Unsetenv("SQL_DSN"))
		}
	}()

	common.IsMasterNode = false
	common.SQLitePath = fmt.Sprintf("file:%s_init?mode=memory&cache=shared", strings.ReplaceAll(t.Name(), "/", "_"))
	common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
	require.NoError(t, os.Setenv("SQL_DSN", "local"))

	require.NoError(t, model.InitDB())
	if model.DB != nil {
		sqlDB, err := model.DB.DB()
		if err == nil {
			_ = sqlDB.Close()
		}
	}
}

func withTieredBillingConfig(t *testing.T, modes map[string]string, exprs map[string]string) {
	t.Helper()

	saved := map[string]string{}
	require.NoError(t, config.GlobalConfig.SaveToDB(func(key, value string) error {
		if strings.HasPrefix(key, "billing_setting.") {
			saved[key] = value
		}
		return nil
	}))
	t.Cleanup(func() {
		require.NoError(t, config.GlobalConfig.LoadFromDB(saved))
		model.InvalidatePricingCache()
	})

	modeBytes, err := common.Marshal(modes)
	require.NoError(t, err)
	exprBytes, err := common.Marshal(exprs)
	require.NoError(t, err)

	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
		"billing_setting.billing_mode": string(modeBytes),
		"billing_setting.billing_expr": string(exprBytes),
	}))
	model.InvalidatePricingCache()
}

func withSelfUseModeDisabled(t *testing.T) {
	t.Helper()

	original := operation_setting.SelfUseModeEnabled
	operation_setting.SelfUseModeEnabled = false
	t.Cleanup(func() {
		operation_setting.SelfUseModeEnabled = original
	})
}

func withSelfUseModeEnabled(t *testing.T) {
	t.Helper()

	original := operation_setting.SelfUseModeEnabled
	operation_setting.SelfUseModeEnabled = true
	t.Cleanup(func() {
		operation_setting.SelfUseModeEnabled = original
	})
}

func decodeListModelsPayload(t *testing.T, recorder *httptest.ResponseRecorder) listModelsResponse {
	t.Helper()

	require.Equal(t, http.StatusOK, recorder.Code)
	var payload listModelsResponse
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &payload))
	require.True(t, payload.Success)
	require.Equal(t, "list", payload.Object)
	return payload
}

func decodeListModelsResponse(t *testing.T, recorder *httptest.ResponseRecorder) map[string]struct{} {
	t.Helper()

	payload := decodeListModelsPayload(t, recorder)
	ids := make(map[string]struct{}, len(payload.Data))
	for _, item := range payload.Data {
		ids[item.Id] = struct{}{}
	}
	return ids
}

func pricingByModelName(pricings []model.Pricing) map[string]model.Pricing {
	byName := make(map[string]model.Pricing, len(pricings))
	for _, pricing := range pricings {
		byName[pricing.ModelName] = pricing
	}
	return byName
}

func decodeUserModelsResponse(t *testing.T, recorder *httptest.ResponseRecorder) []string {
	t.Helper()

	require.Equal(t, http.StatusOK, recorder.Code)
	var payload userModelsResponse
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &payload))
	require.True(t, payload.Success)
	return payload.Data
}

func TestGetUserModelsFiltersByRequestedGroup(t *testing.T) {
	db := setupModelListControllerTestDB(t)
	require.NoError(t, db.Create(&model.User{
		Id:       1002,
		Username: "playground-model-user",
		Password: "password",
		Group:    "default",
		Status:   common.UserStatusEnabled,
	}).Error)
	require.NoError(t, db.Create(&[]model.Ability{
		{Group: "default", Model: "zz-default-only-model", ChannelId: 1, Enabled: true},
		{Group: "default", Model: "zz-disabled-model", ChannelId: 1, Enabled: false},
	}).Error)

	defaultRecorder := httptest.NewRecorder()
	defaultContext, _ := gin.CreateTestContext(defaultRecorder)
	defaultContext.Request = httptest.NewRequest(http.MethodGet, "/api/user/models?group=default", nil)
	defaultContext.Set("id", 1002)

	GetUserModels(defaultContext)

	defaultModels := decodeUserModelsResponse(t, defaultRecorder)
	require.ElementsMatch(t, []string{"zz-default-only-model"}, defaultModels)

	vipRecorder := httptest.NewRecorder()
	vipContext, _ := gin.CreateTestContext(vipRecorder)
	vipContext.Request = httptest.NewRequest(http.MethodGet, "/api/user/models?group=vip", nil)
	vipContext.Set("id", 1002)

	GetUserModels(vipContext)

	require.Empty(t, decodeUserModelsResponse(t, vipRecorder))
}

func TestGetUserModelsExpandsAutoGroupsInConfiguredOrder(t *testing.T) {
	originalAutoGroups := setting.AutoGroups2JsonString()
	originalUsableGroups := setting.UserUsableGroups2JSONString()
	originalSpecialGroups := ratio_setting.GetGroupRatioSetting().GroupSpecialUsableGroup.ReadAll()
	t.Cleanup(func() {
		require.NoError(t, setting.UpdateAutoGroupsByJsonString(originalAutoGroups))
		require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(originalUsableGroups))
		specialGroups := ratio_setting.GetGroupRatioSetting().GroupSpecialUsableGroup
		specialGroups.Clear()
		specialGroups.AddAll(originalSpecialGroups)
	})

	require.NoError(t, setting.UpdateAutoGroupsByJsonString(`["vip","default","unavailable"]`))
	require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(`{"auto":"自动分组","default":"默认分组","unavailable":"不可用分组"}`))
	specialGroups := ratio_setting.GetGroupRatioSetting().GroupSpecialUsableGroup
	specialGroups.Clear()
	specialGroups.Set("default", map[string]string{
		"+:vip":         "VIP 分组",
		"-:unavailable": "",
	})

	db := setupModelListControllerTestDB(t)
	require.NoError(t, db.Create(&model.User{
		Id:       1003,
		Username: "playground-auto-model-user",
		Password: "password",
		Group:    "default",
		Status:   common.UserStatusEnabled,
	}).Error)
	require.NoError(t, db.Create(&[]model.Ability{
		{Group: "vip", Model: "zz-vip-model", ChannelId: 1, Enabled: true},
		{Group: "vip", Model: "zz-shared-model", ChannelId: 1, Enabled: true},
		{Group: "default", Model: "zz-default-model", ChannelId: 1, Enabled: true},
		{Group: "default", Model: "zz-shared-model", ChannelId: 2, Enabled: true},
		{Group: "unavailable", Model: "zz-unavailable-model", ChannelId: 1, Enabled: true},
	}).Error)

	recorder := httptest.NewRecorder()
	context, _ := gin.CreateTestContext(recorder)
	context.Request = httptest.NewRequest(http.MethodGet, "/api/user/models?group=auto", nil)
	context.Set("id", 1003)

	GetUserModels(context)

	models := decodeUserModelsResponse(t, recorder)
	require.Len(t, models, 3)
	assert.ElementsMatch(t, []string{"zz-vip-model", "zz-shared-model"}, models[:2])
	assert.Equal(t, "zz-default-model", models[2])
}

func TestListModelsSortsModelIDsAcrossAutoGroups(t *testing.T) {
	withSelfUseModeEnabled(t)
	originalAutoGroups := setting.AutoGroups2JsonString()
	originalUsableGroups := setting.UserUsableGroups2JSONString()
	t.Cleanup(func() {
		require.NoError(t, setting.UpdateAutoGroupsByJsonString(originalAutoGroups))
		require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(originalUsableGroups))
	})
	require.NoError(t, setting.UpdateAutoGroupsByJsonString(`["models-first","models-second"]`))
	require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(`{"models-first":"First","models-second":"Second"}`))

	db := setupModelListControllerTestDB(t)
	require.NoError(t, db.Create(&[]model.Ability{
		{Group: "models-first", Model: "z-model", ChannelId: 1, Enabled: true},
		{Group: "models-second", Model: "a-model", ChannelId: 2, Enabled: true},
	}).Error)

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodGet, "/v1/models", nil)
	common.SetContextKey(ctx, constant.ContextKeyTokenGroup, "auto")
	common.SetContextKey(ctx, constant.ContextKeyUserGroup, "models-first")
	ListModels(ctx, constant.ChannelTypeOpenAI)

	payload := decodeListModelsPayload(t, recorder)
	ids := make([]string, 0, len(payload.Data))
	for _, entry := range payload.Data {
		ids = append(ids, entry.Id)
	}
	assert.Equal(t, []string{"a-model", "z-model"}, ids)
}

func TestListModelsIncludesTieredBillingModel(t *testing.T) {
	withSelfUseModeDisabled(t)
	withTieredBillingConfig(t, map[string]string{
		"zz-tiered-visible-model":      "tiered_expr",
		"zz-tiered-empty-expr-model":   "tiered_expr",
		"zz-tiered-missing-expr-model": "tiered_expr",
	}, map[string]string{
		"zz-tiered-visible-model":    `tier("base", p * 1 + c * 2)`,
		"zz-tiered-empty-expr-model": "   ",
	})

	db := setupModelListControllerTestDB(t)
	require.NoError(t, db.Create(&model.User{
		Id:       1001,
		Username: "model-list-user",
		Password: "password",
		Group:    "default",
		Status:   common.UserStatusEnabled,
	}).Error)
	require.NoError(t, db.Create(&[]model.Ability{
		{Group: "default", Model: "zz-tiered-visible-model", ChannelId: 1, Enabled: true},
		{Group: "default", Model: "zz-tiered-empty-expr-model", ChannelId: 1, Enabled: true},
		{Group: "default", Model: "zz-tiered-missing-expr-model", ChannelId: 1, Enabled: true},
		{Group: "default", Model: "zz-unpriced-model", ChannelId: 1, Enabled: true},
	}).Error)

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodGet, "/v1/models", nil)
	ctx.Set("id", 1001)

	ListModels(ctx, constant.ChannelTypeOpenAI)

	ids := decodeListModelsResponse(t, recorder)
	require.Contains(t, ids, "zz-tiered-visible-model")
	require.NotContains(t, ids, "zz-tiered-empty-expr-model")
	require.NotContains(t, ids, "zz-tiered-missing-expr-model")
	require.NotContains(t, ids, "zz-unpriced-model")

	pricingByName := pricingByModelName(model.GetPricing())
	visiblePricing, ok := pricingByName["zz-tiered-visible-model"]
	require.True(t, ok)
	require.Equal(t, "tiered_expr", visiblePricing.BillingMode)
	require.NotEmpty(t, visiblePricing.BillingExpr)

	emptyExprPricing, ok := pricingByName["zz-tiered-empty-expr-model"]
	require.True(t, ok)
	require.Empty(t, emptyExprPricing.BillingMode)
	require.Empty(t, emptyExprPricing.BillingExpr)

	missingExprPricing, ok := pricingByName["zz-tiered-missing-expr-model"]
	require.True(t, ok)
	require.Empty(t, missingExprPricing.BillingMode)
	require.Empty(t, missingExprPricing.BillingExpr)
}

func TestListModelsUsesAdvancedCustomEndpointTypesFromPricingCache(t *testing.T) {
	withSelfUseModeEnabled(t)
	db := setupModelListControllerTestDB(t)

	originalMemoryCacheEnabled := common.MemoryCacheEnabled
	common.MemoryCacheEnabled = true
	t.Cleanup(func() {
		common.MemoryCacheEnabled = originalMemoryCacheEnabled
		model.InvalidatePricingCache()
	})

	require.NoError(t, db.Create(&model.User{
		Id:       1003,
		Username: "advanced-custom-model-list-user",
		Password: "password",
		Group:    "default",
		Status:   common.UserStatusEnabled,
	}).Error)

	channel := &model.Channel{
		Id:     701,
		Type:   constant.ChannelTypeAdvancedCustom,
		Key:    "advanced-custom-key",
		Status: common.ChannelStatusEnabled,
		Name:   "advanced-custom-channel",
		Group:  "default",
		Models: "gemini-3.5-flash",
	}
	channel.SetOtherSettings(dto.ChannelOtherSettings{
		AdvancedCustom: &dto.AdvancedCustomConfig{
			Routes: []dto.AdvancedCustomRoute{
				{
					IncomingPath: "/v1/chat/completions",
					UpstreamPath: "/v1/chat/completions",
				},
				{
					IncomingPath: "/v1/responses",
					UpstreamPath: "/v1beta/models/{model}:generateContent",
					Converter:    "openai_responses_to_gemini_generate_content",
					Models:       []string{"re:^gemini-"},
				},
			},
		},
	})
	require.NoError(t, db.Create(channel).Error)
	require.NoError(t, db.Create(&model.Ability{
		Group:     "default",
		Model:     "gemini-3.5-flash",
		ChannelId: 701,
		Enabled:   true,
	}).Error)

	model.InitChannelCache()
	model.GetPricing()

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodGet, "/v1/models", nil)
	ctx.Set("id", 1003)

	ListModels(ctx, constant.ChannelTypeOpenAI)

	payload := decodeListModelsPayload(t, recorder)
	require.Len(t, payload.Data, 1)
	require.Equal(t, "gemini-3.5-flash", payload.Data[0].Id)
	require.Equal(t, []constant.EndpointType{
		constant.EndpointTypeOpenAI,
		constant.EndpointTypeOpenAIResponse,
	}, payload.Data[0].SupportedEndpointTypes)
}

func TestListModelsExposesOnlyPublicACUCanonicalModels(t *testing.T) {
	withSelfUseModeDisabled(t)
	db := setupModelListControllerTestDB(t)
	require.NoError(t, db.Create(&model.User{
		Id:       1004,
		Username: "acu-model-discovery-user",
		Password: "password",
		Group:    "default",
		Status:   common.UserStatusEnabled,
	}).Error)
	publicModels := []string{
		"acu-auto",
		"gpt-5.4-mini",
		"gpt-5.5",
		"gpt-5.6-sol",
		"gpt-5.6-terra",
		"gpt-5.6-luna",
	}
	acuTag := constant.ChannelTagACURouter
	for index, modelName := range publicModels {
		channel := &model.Channel{
			Id:     801 + index,
			Type:   constant.ChannelTypeOpenAI,
			Key:    "acu-router-key",
			Status: common.ChannelStatusEnabled,
			Name:   "acu-router-channel",
			Group:  "default",
			Models: modelName,
			Tag:    &acuTag,
		}
		require.NoError(t, db.Create(channel).Error)
		require.NoError(t, db.Create(&model.Ability{
			Group: "default", Model: modelName, ChannelId: 801 + index, Enabled: true,
		}).Error)
	}
	responseOnlyChannel := &model.Channel{
		Id:     810,
		Type:   constant.ChannelTypeAdvancedCustom,
		Key:    "acu-router-response-only-key",
		Status: common.ChannelStatusEnabled,
		Name:   "acu-router-response-only-channel",
		Group:  "default",
		Models: "zz-response-only-acu-model",
		Tag:    &acuTag,
	}
	responseOnlyChannel.SetOtherSettings(dto.ChannelOtherSettings{
		AdvancedCustom: &dto.AdvancedCustomConfig{
			Routes: []dto.AdvancedCustomRoute{
				{
					IncomingPath: "/v1/responses",
					UpstreamPath: "/v1/responses",
				},
			},
		},
	})
	require.NoError(t, db.Create(responseOnlyChannel).Error)
	require.NoError(t, db.Create(&model.Ability{
		Group: "default", Model: "zz-response-only-acu-model", ChannelId: 810, Enabled: true,
	}).Error)

	profileServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"profiles":[
			{"modelId":"acu-auto","protocols":["responses","chat_completions"],"enabled":true},
			{"modelId":"gpt-5.4-mini","protocols":["responses","chat_completions"],"enabled":true},
			{"modelId":"gpt-5.5","protocols":["responses","chat_completions"],"enabled":true},
			{"modelId":"gpt-5.6-sol","protocols":["responses","chat_completions"],"enabled":true},
			{"modelId":"gpt-5.6-terra","protocols":["responses","chat_completions"],"enabled":true},
			{"modelId":"gpt-5.6-luna","protocols":["responses","chat_completions"],"enabled":true}
		]}`))
	}))
	t.Cleanup(profileServer.Close)
	t.Setenv("ACU_ROUTER_INTERNAL_URL", profileServer.URL)
	t.Setenv("ACU_ADMIN_TRACE_TOKEN", "test-acu-admin-token")

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodGet, "/v1/models", nil)
	ctx.Set("id", 1004)
	ListModels(ctx, constant.ChannelTypeOpenAI)

	ids := decodeListModelsResponse(t, recorder)
	for _, modelName := range publicModels {
		require.Contains(t, ids, modelName)
	}
	require.NotContains(t, ids, "zz-response-only-acu-model")
	for _, internalModel := range []string{
		"lucen-cx006-gpt-5.6-terra",
		"blackai-gpt-5.6-sol",
		"closeai-gpt-5.6-luna",
		"execution-profile:terra-primary",
	} {
		require.NotContains(t, ids, internalModel)
	}
}

func TestListModelsUsesProfileVisibilityAcrossProtocolsAndHonorsDisabledProfiles(t *testing.T) {
	withSelfUseModeDisabled(t)
	withTieredBillingConfig(t, map[string]string{
		"zz-response-only-acu-model": "tiered_expr",
		"zz-messages-only-acu-model": "tiered_expr",
		"zz-chat-acu-model":          "tiered_expr",
		"claude-opus-4-8":            "tiered_expr",
		"claude-sonnet-5":            "tiered_expr",
		"claude-fable-5":             "tiered_expr",
		"gpt-5.4-mini":               "tiered_expr",
		"gpt-5.5":                    "tiered_expr",
		"gpt-5.6-luna":               "tiered_expr",
		"gpt-5.6-sol":                "tiered_expr",
		"gpt-5.6-terra":              "tiered_expr",
	}, map[string]string{
		"zz-response-only-acu-model": `p * 1 + c * 1`,
		"zz-messages-only-acu-model": `p * 1 + c * 1`,
		"zz-chat-acu-model":          `p * 1 + c * 1`,
		"claude-opus-4-8":            `p * 1 + c * 1`,
		"claude-sonnet-5":            `p * 1 + c * 1`,
		"claude-fable-5":             `p * 1 + c * 1`,
		"gpt-5.4-mini":               `p * 1 + c * 1`,
		"gpt-5.5":                    `p * 1 + c * 1`,
		"gpt-5.6-luna":               `p * 1 + c * 1`,
		"gpt-5.6-sol":                `p * 1 + c * 1`,
		"gpt-5.6-terra":              `p * 1 + c * 1`,
	})
	db := setupModelListControllerTestDB(t)
	require.NoError(t, db.Create(&model.User{
		Id:       1005,
		Username: "acu-chat-capability-user",
		Password: "password",
		Group:    "default",
		Status:   common.UserStatusEnabled,
	}).Error)

	modelNames := []string{
		"claude-opus-5-5", "gpt-6-astra", "disabled-routing-acu", "disabled-admin-acu",
		"zz-response-only-acu-model",
		"zz-messages-only-acu-model",
		"zz-chat-acu-model",
		"claude-opus-4-8",
		"claude-sonnet-5",
		"claude-fable-5",
		"gpt-5.4-mini",
		"gpt-5.5",
		"gpt-5.6-luna",
		"gpt-5.6-sol",
		"gpt-5.6-terra",
	}
	acuTag := constant.ChannelTagACURouter
	for index, modelName := range modelNames {
		channelID := 901 + index
		channelType := constant.ChannelTypeOpenAI
		if strings.HasPrefix(modelName, "claude-") || modelName == "zz-messages-only-acu-model" {
			channelType = constant.ChannelTypeAnthropic
		}
		require.NoError(t, db.Create(&model.Channel{
			Id:     channelID,
			Type:   channelType,
			Key:    "acu-router-key",
			Status: common.ChannelStatusEnabled,
			Name:   "acu-router-channel",
			Group:  "default",
			Models: modelName,
			Tag:    &acuTag,
		}).Error)
		require.NoError(t, db.Create(&model.Ability{
			Group: "default", Model: modelName, ChannelId: channelID, Enabled: true,
		}).Error)
	}

	profileServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"profiles":[
{"modelId":"claude-opus-5-5","protocols":["messages"],"routingEnabled":true},
{"modelId":"gpt-6-astra","protocols":["responses"],"executableProtocols":["responses"],"routingEnabled":true},
{"modelId":"disabled-routing-acu","protocols":["chat_completions"],"routingEnabled":false,"enabled":true},
{"modelId":"disabled-admin-acu","protocols":["chat_completions"],"enabled":true,"administratorAllowed":false},
			{"modelId":"zz-response-only-acu-model","protocols":["responses"],"enabled":true},
			{"modelId":"zz-messages-only-acu-model","protocols":["messages"],"enabled":true},
			{"modelId":"zz-chat-acu-model","protocols":["responses","chat_completions"],"enabled":true},
			{"modelId":"claude-opus-4-8","protocols":["messages"],"enabled":true},
			{"modelId":"claude-sonnet-5","protocols":["messages"],"enabled":true},
			{"modelId":"claude-fable-5","protocols":["messages"],"enabled":true},
			{"modelId":"gpt-5.4-mini","protocols":["responses","chat_completions"],"enabled":true},
			{"modelId":"gpt-5.5","protocols":["responses","chat_completions"],"enabled":true},
			{"modelId":"gpt-5.6-luna","protocols":["responses","chat_completions"],"enabled":true},
			{"modelId":"gpt-5.6-sol","protocols":["responses","chat_completions"],"enabled":true},
			{"modelId":"gpt-5.6-terra","protocols":["responses","chat_completions"],"enabled":true}
		]}`))
	}))
	t.Cleanup(profileServer.Close)
	t.Setenv("ACU_ROUTER_INTERNAL_URL", profileServer.URL)
	t.Setenv("ACU_ADMIN_TRACE_TOKEN", "test-acu-admin-token")

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodGet, "/v1/models", nil)
	ctx.Set("id", 1005)
	ListModels(ctx, constant.ChannelTypeOpenAI)

	ids := decodeListModelsResponse(t, recorder)
	require.Contains(t, ids, "claude-opus-5-5")
	require.Contains(t, ids, "gpt-6-astra")
	var entries listModelsResponse
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &entries))
	for _, entry := range entries.Data {
		if entry.Id == "gpt-6-astra" {
			assert.Equal(t, []string{"/v1/responses"}, entry.SupportedEndpoints)
			assert.Equal(t, []constant.EndpointType{constant.EndpointTypeOpenAIResponse}, entry.SupportedEndpointTypes)
		}
	}
	require.NotContains(t, ids, "disabled-routing-acu")
	require.NotContains(t, ids, "disabled-admin-acu")
	require.Contains(t, ids, "zz-response-only-acu-model")
	require.Contains(t, ids, "zz-messages-only-acu-model")
	require.Contains(t, ids, "zz-chat-acu-model")
	for _, modelName := range []string{
		"claude-opus-4-8",
		"claude-sonnet-5",
		"claude-fable-5",
	} {
		require.Contains(t, ids, modelName)
	}
	for _, modelName := range []string{
		"gpt-5.4-mini",
		"gpt-5.5",
		"gpt-5.6-luna",
		"gpt-5.6-sol",
		"gpt-5.6-terra",
	} {
		require.Contains(t, ids, modelName)
	}
}

func TestListModelsKeepsACUAutoWithoutProfileOrBillingConfig(t *testing.T) {
	withSelfUseModeDisabled(t)
	db := setupModelListControllerTestDB(t)
	require.NoError(t, db.Create(&model.User{
		Id:       1006,
		Username: "acu-auto-model-list-user",
		Password: "password",
		Group:    "default",
		Status:   common.UserStatusEnabled,
	}).Error)

	acuTag := constant.ChannelTagACURouter
	require.NoError(t, db.Create(&model.Channel{
		Id:     911,
		Type:   constant.ChannelTypeOpenAI,
		Key:    "acu-router-key",
		Status: common.ChannelStatusEnabled,
		Name:   "acu-router-channel",
		Group:  "default",
		Models: "acu-auto",
		Tag:    &acuTag,
	}).Error)
	require.NoError(t, db.Create(&model.Ability{
		Group: "default", Model: "acu-auto", ChannelId: 911, Enabled: true,
	}).Error)

	profileServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"profiles":[]}`))
	}))
	t.Cleanup(profileServer.Close)
	t.Setenv("ACU_ROUTER_INTERNAL_URL", profileServer.URL)
	t.Setenv("ACU_ADMIN_TRACE_TOKEN", "test-acu-admin-token")

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodGet, "/v1/models", nil)
	ctx.Set("id", 1006)
	ListModels(ctx, constant.ChannelTypeOpenAI)

	require.Contains(t, decodeListModelsResponse(t, recorder), "acu-auto")
}

func TestListModelsTokenLimitRequiresEnabledSupplyEvenWithTieredPricing(t *testing.T) {
	withSelfUseModeDisabled(t)
	withTieredBillingConfig(t, map[string]string{
		"zz-token-tiered-visible-model":      "tiered_expr",
		"zz-token-tiered-empty-expr-model":   "tiered_expr",
		"zz-token-tiered-missing-expr-model": "tiered_expr",
		"zz-token-tiered-retired-model":      "tiered_expr",
		"zz-token-tiered-not-allowed-model":  "tiered_expr",
		"zz-token-tiered-other-group-model":  "tiered_expr",
	}, map[string]string{
		"zz-token-tiered-visible-model":     `tier("base", p * 1 + c * 2)`,
		"zz-token-tiered-empty-expr-model":  "",
		"zz-token-tiered-retired-model":     `tier("base", p * 1 + c * 2)`,
		"zz-token-tiered-not-allowed-model": `tier("base", p * 1 + c * 2)`,
		"zz-token-tiered-other-group-model": `tier("base", p * 1 + c * 2)`,
	})
	db := setupModelListControllerTestDB(t)
	require.NoError(t, db.Create(&[]model.Ability{
		{Group: "default", Model: "zz-token-tiered-visible-model", ChannelId: 1, Enabled: true},
		{Group: "default", Model: "zz-token-tiered-empty-expr-model", ChannelId: 1, Enabled: true},
		{Group: "default", Model: "zz-token-tiered-missing-expr-model", ChannelId: 1, Enabled: true},
		{Group: "default", Model: "zz-token-unpriced-model", ChannelId: 1, Enabled: true},
		{Group: "default", Model: "zz-token-tiered-not-allowed-model", ChannelId: 1, Enabled: true},
		{Group: "private", Model: "zz-token-tiered-other-group-model", ChannelId: 1, Enabled: true},
	}).Error)

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodGet, "/v1/models", nil)
	common.SetContextKey(ctx, constant.ContextKeyUserGroup, "default")
	common.SetContextKey(ctx, constant.ContextKeyTokenModelLimitEnabled, true)
	common.SetContextKey(ctx, constant.ContextKeyTokenModelLimit, map[string]bool{
		"zz-token-tiered-visible-model":      true,
		"zz-token-tiered-empty-expr-model":   true,
		"zz-token-tiered-missing-expr-model": true,
		"zz-token-unpriced-model":            true,
		"zz-token-tiered-retired-model":      true,
		"zz-token-tiered-other-group-model":  true,
	})

	ListModels(ctx, constant.ChannelTypeOpenAI)

	ids := decodeListModelsResponse(t, recorder)
	require.Equal(t, map[string]struct{}{"zz-token-tiered-visible-model": {}}, ids)
	for _, tc := range []struct {
		name string
		want bool
	}{
		{"zz-token-tiered-visible-model", true},
		{"zz-token-tiered-retired-model", false},
		{"zz-token-tiered-not-allowed-model", false},
	} {
		recorder.Body.Reset()
		ctx.Params = gin.Params{{Key: "model", Value: tc.name}}
		RetrieveModel(ctx, constant.ChannelTypeOpenAI)
		var result struct {
			ID    string `json:"id"`
			Error struct {
				Code string `json:"code"`
			} `json:"error"`
		}
		require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &result))
		if tc.want {
			assert.Equal(t, tc.name, result.ID)
		} else {
			assert.Equal(t, "model_not_found", result.Error.Code)
		}
	}
}

func TestCheckUpdatePasswordRequiresCurrentPassword(t *testing.T) {
	db := setupModelListControllerTestDB(t)
	hashedPassword, err := common.Password2Hash("CurrentPassword123")
	require.NoError(t, err)
	user := &model.User{
		Username: "password-user",
		Password: hashedPassword,
		Status:   common.UserStatusEnabled,
	}
	require.NoError(t, db.Create(user).Error)

	updatePassword, err := checkUpdatePassword("", "", user.Id)
	require.NoError(t, err)
	assert.False(t, updatePassword)

	updatePassword, err = checkUpdatePassword("", "NewPassword123", user.Id)
	require.Error(t, err)
	assert.False(t, updatePassword)
	assert.ErrorIs(t, err, errOriginalPasswordFail)

	updatePassword, err = checkUpdatePassword("CurrentPassword123", "NewPassword123", user.Id)
	require.NoError(t, err)
	assert.True(t, updatePassword)
}

func TestCheckUpdatePasswordRejectsHistoricalEmptyPassword(t *testing.T) {
	db := setupModelListControllerTestDB(t)
	user := &model.User{
		Username: "legacy-passwordless-user",
		Password: "",
		Status:   common.UserStatusEnabled,
	}
	require.NoError(t, db.Create(user).Error)

	updatePassword, err := checkUpdatePassword("", "NewPassword123", user.Id)
	require.Error(t, err)
	assert.False(t, updatePassword)
	assert.ErrorIs(t, err, errUserPasswordUnset)
}

func TestSetupLoginDoesNotTouchPasswordWhenPasswordFieldOmitted(t *testing.T) {
	db := setupModelListControllerTestDB(t)
	require.NoError(t, db.AutoMigrate(&model.Log{}, &model.UserSession{}))

	hashedPassword, err := common.Password2Hash("CurrentPassword123")
	require.NoError(t, err)
	user := &model.User{
		Username: "twofa-user",
		Password: hashedPassword,
		Role:     common.RoleCommonUser,
		Status:   common.UserStatusEnabled,
		Group:    "default",
	}
	require.NoError(t, db.Create(user).Error)

	router := gin.New()
	router.GET("/", func(c *gin.Context) {
		setupLogin(&model.User{
			Id:       user.Id,
			Username: user.Username,
			Role:     user.Role,
			Status:   user.Status,
			Group:    user.Group,
		}, c)
	})

	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/", nil)
	router.ServeHTTP(recorder, request)

	require.Equal(t, http.StatusOK, recorder.Code)
	var stored model.User
	require.NoError(t, db.First(&stored, user.Id).Error)
	assert.Equal(t, hashedPassword, stored.Password)
}
