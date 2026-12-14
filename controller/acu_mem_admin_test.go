package controller

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestACUMemAdminAuditsRootReadsForTheResolvedAccount(t *testing.T) {
	database, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	connection, err := database.DB()
	require.NoError(t, err)
	connection.SetMaxOpenConns(1)
	previousDB, previousLogDB := model.DB, model.LOG_DB
	previousRedis, previousReader := common.RedisEnabled, acuPreferencesReader
	t.Cleanup(func() {
		model.DB, model.LOG_DB = previousDB, previousLogDB
		common.RedisEnabled, acuPreferencesReader = previousRedis, previousReader
		require.NoError(t, connection.Close())
	})
	model.DB, model.LOG_DB = database, database
	common.RedisEnabled = false
	require.NoError(t, database.AutoMigrate(&model.User{}, &model.Log{}))
	for _, account := range []struct {
		id       int
		username string
		role     int
	}{
		{1, "root", common.RoleRootUser},
		{2, "admin", common.RoleAdminUser},
		{3, "Fixture-Lab", common.RoleCommonUser},
		{4, "SecondUser", common.RoleCommonUser},
	} {
		pat := account.username + "-test-pat"
		require.NoError(t, database.Create(&model.User{
			Id: account.id, Username: account.username, Role: account.role,
			Status: common.UserStatusEnabled, AccessToken: &pat, AffCode: account.username,
		}).Error)
	}
	var readerTargets []string
	readerStatus := http.StatusOK
	acuPreferencesReader = &http.Client{Transport: preferenceWikiTransport(func(req *http.Request) (*http.Response, error) {
		require.Equal(t, http.MethodGet, req.Method)
		require.Equal(t, "kind=semantic", req.URL.RawQuery)
		target := req.Header.Get("X-ACU-User-ID")
		readerTargets = append(readerTargets, target)
		body := fmt.Sprintf(`{"version":1,"available":true,"items":[{"title":"tenant-%s"}]}`, target)
		return &http.Response{StatusCode: readerStatus, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	const route = "/api/acu/private/admin/memory"
	engine := gin.New()
	engine.GET(route, middleware.DisableCache(), middleware.RootAuth(), GetACUMemAdminMemory)
	request := func(query, pat string) *httptest.ResponseRecorder {
		result := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, route+"?"+query+"&kind=semantic", nil)
		req.Header.Set("Authorization", "Bearer "+pat)
		req.Header.Set("X-ACU-User-ID", "99")
		engine.ServeHTTP(result, req)
		return result
	}
	forbidden := request("user_id=3", "admin-test-pat")
	assert.Equal(t, http.StatusForbidden, forbidden.Code)
	assert.NotContains(t, forbidden.Body.String(), "ACU_MEM_ACCOUNT_NOT_FOUND")
	for _, query := range []string{"username=Fixture_Lab", "username=fixture-lab", "user_id=99"} {
		missing := request(query, "root-test-pat")
		assert.Equal(t, http.StatusNotFound, missing.Code, query)
		assert.JSONEq(t, `{"success":false,"code":"ACU_MEM_ACCOUNT_NOT_FOUND"}`, missing.Body.String(), query)
	}
	require.Empty(t, readerTargets)

	byID := request("user_id=3", "root-test-pat")
	require.Equal(t, http.StatusOK, byID.Code)
	require.Contains(t, byID.Header().Get("Cache-Control"), "no-store")
	require.Contains(t, byID.Body.String(), `"username":"Fixture-Lab"`)
	require.Contains(t, byID.Body.String(), `"title":"tenant-3"`)

	byExactName := request("username=Fixture-Lab", "root-test-pat")
	require.Equal(t, http.StatusOK, byExactName.Code)
	assert.JSONEq(t, byID.Body.String(), byExactName.Body.String())

	byName := request("username=SecondUser", "root-test-pat")
	require.Equal(t, http.StatusOK, byName.Code)
	require.Contains(t, byName.Body.String(), `"id":4`)
	require.Contains(t, byName.Body.String(), `"title":"tenant-4"`)
	require.NotContains(t, byName.Body.String(), `tenant-3`)

	readerStatus = http.StatusNotFound
	readerNotFound := request("username=Fixture-Lab", "root-test-pat")
	assert.Equal(t, http.StatusNotFound, readerNotFound.Code)
	assert.Empty(t, readerNotFound.Body.String())

	readerStatus = http.StatusServiceUnavailable
	readerUnavailable := request("username=Fixture-Lab", "root-test-pat")
	assert.Equal(t, http.StatusServiceUnavailable, readerUnavailable.Code)
	assert.Empty(t, readerUnavailable.Body.String())
	assert.Equal(t, []string{"3", "3", "4", "3", "3"}, readerTargets)

	var logs []model.Log
	require.NoError(t, database.Order("id").Find(&logs).Error)
	targets := []int{3, 3, 4, 3, 3}
	require.Len(t, logs, len(targets))
	for index, log := range logs {
		require.Equal(t, 1, log.UserId)
		require.Contains(t, log.Other, `"acu_mem.memory_read"`)
		require.Contains(t, log.Other, fmt.Sprintf(`"target_user_id":%d`, targets[index]))
		require.NotContains(t, log.Other, "tenant-")
	}
}

func TestParseACUMemAdminQueryBindsOneTargetAndReaderFilters(t *testing.T) {
	userID, username, filters, err := parseACUMemAdminQuery("user_id=123&kind=episodic&offset=20&project=runtime&q=meeting&entry=42")
	require.NoError(t, err)
	require.Equal(t, 123, userID)
	require.Empty(t, username)
	require.Equal(t, url.Values{
		"kind": {"episodic"}, "offset": {"20"}, "project": {"runtime"}, "q": {"meeting"}, "entry": {"42"},
	}, filters)

	userID, username, filters, err = parseACUMemAdminQuery("username=ExactUser&kind=semantic")
	require.NoError(t, err)
	require.Zero(t, userID)
	require.Equal(t, "ExactUser", username)
	require.Equal(t, url.Values{"kind": {"semantic"}}, filters)
}

func TestParseACUMemAdminQueryRejectsAmbiguousAndUnsafeRequests(t *testing.T) {
	for _, query := range []string{
		"kind=semantic",
		"user_id=1&username=user",
		"user_id=1&user_id=2",
		"user_id=1&kind=tag",
		"user_id=1&offset=100001",
		"user_id=1&offset=-1",
		"username=user&entry=../../other",
		"user_id=1&unknown=value",
		"username=%00",
		"username=somebody&q=" + string(make([]byte, 121)),
	} {
		t.Run(query, func(t *testing.T) {
			_, _, _, err := parseACUMemAdminQuery(query)
			require.Error(t, err)
		})
	}
}
