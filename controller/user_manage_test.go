package controller

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service/authz"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupManageUserTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	previousDB, previousLogDB := model.DB, model.LOG_DB
	previousRedisEnabled := common.RedisEnabled
	previousMainDatabaseType, previousLogDatabaseType := common.MainDatabaseType(), common.LogDatabaseType()
	common.RedisEnabled = false
	common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)

	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", strings.ReplaceAll(t.Name(), "/", "_"))
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	model.DB, model.LOG_DB = db, db
	require.NoError(t, db.AutoMigrate(
		&model.User{}, &model.UserSession{}, &model.Log{}, &model.CasbinRule{}, &model.AuthzRole{},
	))

	t.Cleanup(func() {
		model.DB, model.LOG_DB = previousDB, previousLogDB
		common.RedisEnabled = previousRedisEnabled
		common.SetDatabaseTypes(previousMainDatabaseType, previousLogDatabaseType)
		sqlDB, err := db.DB()
		if err == nil {
			_ = sqlDB.Close()
		}
	})
	return db
}

func performManageUserRequest(t *testing.T, body string) *httptest.ResponseRecorder {
	t.Helper()
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/user/manage", strings.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Set("id", 9999)
	c.Set("role", common.RoleRootUser)
	c.Set("username", "root-operator")
	ManageUser(c)
	return recorder
}

func TestManageUserDisableAdvancesAuthVersionOnceAndRevokesSession(t *testing.T) {
	db := setupManageUserTestDB(t)
	now := time.Now().Unix()
	user := model.User{
		Username: "managed-disable-user", Password: "password", Role: common.RoleCommonUser,
		Status: common.UserStatusEnabled, Group: "default", AuthVersion: 1,
	}
	require.NoError(t, db.Create(&user).Error)
	require.NoError(t, db.Create(&model.UserSession{
		SID: "managed-disable-session", UserID: user.Id, Version: 1, UserAuthVersion: 1,
		Status: model.UserSessionStatusActive, RefreshHash: "refresh-hash", LoginMethod: "password",
		LastActiveAt: now, ExpiresAt: now + 3600,
	}).Error)

	recorder := performManageUserRequest(t, fmt.Sprintf(`{"id":%d,"action":"disable"}`, user.Id))
	assert.Equal(t, http.StatusOK, recorder.Code)
	assert.Contains(t, recorder.Body.String(), `"success":true`)

	var updated model.User
	require.NoError(t, db.First(&updated, user.Id).Error)
	assert.Equal(t, common.UserStatusDisabled, updated.Status)
	assert.EqualValues(t, 2, updated.AuthVersion)
	var session model.UserSession
	require.NoError(t, db.First(&session, "sid = ?", "managed-disable-session").Error)
	assert.Equal(t, model.UserSessionStatusRevoked, session.Status)
}

func TestManageUserDemoteAdvancesAuthVersionAndRevokesSessionsOnce(t *testing.T) {
	db := setupManageUserTestDB(t)
	previousMaster := common.IsMasterNode
	common.IsMasterNode = false
	t.Cleanup(func() { common.IsMasterNode = previousMaster })
	require.NoError(t, authz.Init(db))

	now := time.Now().Unix()
	user := model.User{
		Username: "managed-demote-user", Password: "password", Role: common.RoleAdminUser,
		Status: common.UserStatusEnabled, Group: "default", AuthVersion: 1,
	}
	require.NoError(t, db.Create(&user).Error)
	for _, sid := range []string{"managed-demote-session-one", "managed-demote-session-two"} {
		require.NoError(t, db.Create(&model.UserSession{
			SID: sid, UserID: user.Id, Version: 1, UserAuthVersion: 1,
			Status: model.UserSessionStatusActive, RefreshHash: "refresh-" + sid, LoginMethod: "password",
			LastActiveAt: now, ExpiresAt: now + 3600,
		}).Error)
	}

	sessionUpdateCount := 0
	require.NoError(t, db.Callback().Update().Before("gorm:update").Register("test:count_demote_session_updates", func(tx *gorm.DB) {
		if tx.Statement != nil && tx.Statement.Table == "user_sessions" {
			sessionUpdateCount++
		}
	}))

	recorder := performManageUserRequest(t, fmt.Sprintf(`{"id":%d,"action":"demote"}`, user.Id))
	assert.Equal(t, http.StatusOK, recorder.Code)
	assert.Contains(t, recorder.Body.String(), `"success":true`)

	var updated model.User
	require.NoError(t, db.First(&updated, user.Id).Error)
	assert.Equal(t, common.RoleCommonUser, updated.Role)
	assert.EqualValues(t, 2, updated.AuthVersion)
	var sessions []model.UserSession
	require.NoError(t, db.Where("user_id = ?", user.Id).Order("sid asc").Find(&sessions).Error)
	require.Len(t, sessions, 2)
	for _, session := range sessions {
		assert.Equal(t, model.UserSessionStatusRevoked, session.Status)
		assert.Equal(t, "admin_demote", session.RevokedReason)
	}
	assert.Equal(t, 1, sessionUpdateCount)
}

func TestManageUserDeleteReturnsImmediatelyAndUnknownActionFails(t *testing.T) {
	db := setupManageUserTestDB(t)
	deleted := model.User{
		Username: "managed-delete-user", Password: "password", Role: common.RoleCommonUser,
		Status: common.UserStatusEnabled, Group: "default", AuthVersion: 1, AffCode: "delete-aff",
	}
	require.NoError(t, db.Create(&deleted).Error)

	recorder := performManageUserRequest(t, fmt.Sprintf(`{"id":%d,"action":"delete"}`, deleted.Id))
	assert.Contains(t, recorder.Body.String(), `"success":true`)
	var deletedCount int64
	require.NoError(t, db.Unscoped().Model(&model.User{}).Where("id = ? AND deleted_at IS NOT NULL", deleted.Id).Count(&deletedCount).Error)
	assert.EqualValues(t, 1, deletedCount)

	unchanged := model.User{
		Username: "managed-unknown-user", Password: "password", Role: common.RoleCommonUser,
		Status: common.UserStatusEnabled, Group: "default", AuthVersion: 1, AffCode: "unknown-aff",
	}
	require.NoError(t, db.Create(&unchanged).Error)
	recorder = performManageUserRequest(t, fmt.Sprintf(`{"id":%d,"action":"unknown"}`, unchanged.Id))
	assert.Contains(t, recorder.Body.String(), `"success":false`)
	require.NoError(t, db.First(&unchanged, unchanged.Id).Error)
	assert.EqualValues(t, 1, unchanged.AuthVersion)
	assert.Equal(t, common.UserStatusEnabled, unchanged.Status)
}

func TestUpdateUserCreatedAt(t *testing.T) {
	const originalTimestamp = int64(1700000047)
	const changedTimestamp = int64(1600000023)
	for _, test := range []struct {
		name      string
		role      int
		dateField string
		wantOK    bool
		wantDate  int64
	}{
		{"Root sets Unix seconds", common.RoleRootUser, `,"created_at":1600000023`, true, changedTimestamp},
		{"Root omits date", common.RoleRootUser, "", true, originalTimestamp},
		{"Admin omits date", common.RoleAdminUser, "", true, originalTimestamp},
		{"Admin cannot set date", common.RoleAdminUser, `,"created_at":1600000023`, false, originalTimestamp},
		{"Root cannot submit null", common.RoleRootUser, `,"created_at":null`, false, originalTimestamp},
		{"Root cannot submit a date string", common.RoleRootUser, `,"created_at":"2020-09-13T12:27:03"`, false, originalTimestamp},
		{"Root cannot submit milliseconds", common.RoleRootUser, `,"created_at":1600000023000`, false, originalTimestamp},
	} {
		t.Run(test.name, func(t *testing.T) {
			db := setupManageUserTestDB(t)
			require.NoError(t, db.AutoMigrate(&model.ConsoleMigrationAccount{}))
			t.Setenv("SKIP_AUTO_MIGRATE", "true")
			require.NoError(t, authz.Init(db))
			user := model.User{
				Username: "synthetic-user", Password: "existing-password", DisplayName: "Before",
				Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Group: "default",
				CreatedAt: originalTimestamp, Quota: 900, UsedQuota: 100, RequestCount: 3,
			}
			require.NoError(t, db.Create(&user).Error)

			body := fmt.Sprintf(`{"id":%d,"username":"synthetic-user","display_name":"After","group":"default","quota":1,"used_quota":2,"request_count":9%s}`, user.Id, test.dateField)
			assert.Equal(t, test.wantOK, updateUserTestRequest(t, test.role, body))

			var stored model.User
			require.NoError(t, db.First(&stored, user.Id).Error)
			user.CreatedAt = test.wantDate
			if test.wantOK {
				user.DisplayName = "After"
			}
			assert.Equal(t, user, stored)
		})
	}
}

func TestUpdateUserCreatedAtPreservesImportedAccount(t *testing.T) {
	db := setupManageUserTestDB(t)
	require.NoError(t, db.AutoMigrate(&model.ConsoleMigrationIdentity{}, &model.ConsoleMigrationAccount{}, &model.ConsoleMigrationEvent{}))
	t.Setenv("SKIP_AUTO_MIGRATE", "true")
	require.NoError(t, authz.Init(db))
	user := model.User{
		Id: 9, Username: "import-target", Password: "existing-password", DisplayName: "Target",
		Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Group: "default",
		CreatedAt: 1700000047, Quota: 900, AffCode: "import-target-aff",
	}
	require.NoError(t, db.Create(&user).Error)
	pack := model.ConsoleMigrationUsers{
		ConsoleMigrationHeader: model.ConsoleMigrationHeader{
			Version: model.ConsoleMigrationVersion, Source: "12400000000000000000000000000000", QuotaPerUnit: common.QuotaPerUnit,
		},
		Users: []model.ConsoleMigrationUser{{ID: 6, Quota: 150, Enabled: true}},
	}
	targets := []model.ConsoleMigrationUserTarget{{SourceUserID: 6, TargetUserID: user.Id, Mode: "merge", Balance: "add"}}
	imported, err := model.ImportConsoleMigrationUsers(t.Context(), pack, targets)
	require.NoError(t, err)
	require.Len(t, imported, 1)

	staleMapping := imported[0]
	staleMapping.SourceUserID = 7
	staleMapping.TargetAccount = strings.Repeat("a", 64)
	require.NoError(t, db.Create(&staleMapping).Error)

	require.True(t, updateUserTestRequest(t, common.RoleRootUser,
		`{"id":9,"username":"import-target","display_name":"Target","group":"default","created_at":1600000023}`))

	retried, err := model.ImportConsoleMigrationUsers(t.Context(), pack, targets)
	require.NoError(t, err)
	require.Len(t, retried, 1)
	assert.NotEqual(t, imported[0].TargetAccount, retried[0].TargetAccount)
	imported[0].TargetAccount = retried[0].TargetAccount
	assert.Equal(t, imported, retried)
	var storedMapping model.ConsoleMigrationAccount
	require.NoError(t, db.Where("source = ? AND source_user_id = ?", staleMapping.Source, staleMapping.SourceUserID).Take(&storedMapping).Error)
	assert.Equal(t, staleMapping, storedMapping)
	require.NoError(t, db.First(&user, user.Id).Error)
	assert.Equal(t, 1050, user.Quota)
}

func updateUserTestRequest(t *testing.T, role int, body string) bool {
	t.Helper()
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPut, "/api/user/", strings.NewReader(body))
	ctx.Set("id", 9999)
	ctx.Set("role", role)
	UpdateUser(ctx)
	require.Equal(t, http.StatusOK, recorder.Code)
	var result struct {
		Success bool   `json:"success"`
		Message string `json:"message"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &result))
	if !result.Success {
		t.Log(result.Message)
	}
	return result.Success
}
