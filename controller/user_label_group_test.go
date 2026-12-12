package controller

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAdminUserLabelGroups(t *testing.T) {
	db := setupManageUserTestDB(t)
	require.NoError(t, db.AutoMigrate(&model.Option{}))
	user := model.User{Username: "member", AffCode: "member", Group: "default", Quota: 123}
	admin := model.User{Username: "admin", AffCode: "admin", Role: common.RoleAdminUser}
	require.NoError(t, db.Create(&user).Error)
	require.NoError(t, db.Create(&admin).Error)

	router := gin.New()
	router.Use(func(c *gin.Context) { c.Set("role", common.RoleAdminUser) })
	router.GET("/users", GetAllUsers)
	router.GET("/users/search", SearchUsers)
	router.GET("/users/label-groups", GetUserLabelGroups)
	router.PUT("/users/label-groups", ChangeUserLabelGroup)
	router.PUT("/users/:id/label-group", AssignUserLabelGroup)
	call := func(method, path, body string, success bool) string {
		t.Helper()
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, httptest.NewRequest(method, path, strings.NewReader(body)))
		output := recorder.Body.String()
		require.Contains(t, output, fmt.Sprintf(`"success":%t`, success))
		return output
	}

	assert.Contains(t, call(http.MethodGet, "/users/label-groups", "", true), `"data":[]`)
	call(http.MethodPut, "/users/label-groups", `{"name":"  Pilot  "}`, true)
	call(http.MethodPut, "/users/label-groups", `{"name":"Pilot"}`, false)
	memberPath := fmt.Sprintf("/users/%d/label-group", user.Id)
	call(http.MethodPut, memberPath, `{"name":"unknown"}`, false)
	call(http.MethodPut, fmt.Sprintf("/users/%d/label-group", admin.Id), `{"name":"Pilot"}`, false)
	call(http.MethodPut, memberPath, `{"name":"Pilot"}`, true)
	assert.Contains(t, call(http.MethodGet, "/users", "", true), `"label_group":"Pilot"`)
	call(http.MethodPut, "/users/label-groups", `{"previous":"Pilot","name":"Beta"}`, true)
	list := call(http.MethodGet, "/users/search?keyword=member", "", true)
	assert.Contains(t, list, `"label_group":"Beta"`)
	assert.Contains(t, list, `"group":"default"`)
	assert.Contains(t, list, `"quota":123`)
	call(http.MethodPut, memberPath, `{"name":""}`, true)
	assert.NotContains(t, call(http.MethodGet, "/users", "", true), `"label_group"`)
	call(http.MethodPut, memberPath, `{"name":"Beta"}`, true)
	call(http.MethodPut, "/users/label-groups", `{"previous":"Beta","name":""}`, true)
	assert.NotContains(t, call(http.MethodGet, "/users", "", true), `"label_group"`)
	options, err := model.AllOption()
	require.NoError(t, err)
	assert.Empty(t, options)
}
