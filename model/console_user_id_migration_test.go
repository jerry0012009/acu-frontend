package model

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestConsoleUserIDPreflightSharesSingleConnectionWithLogs(t *testing.T) {
	instance := newMigrationTestInstance(t, false)
	instance.activate(t)
	require.Same(t, DB, LOG_DB)
	require.NoError(t, DB.AutoMigrate(&ConsoleUserIDMigration{}, &UserSession{}, &AuthFlow{}, &CasbinRule{}, &ACUMemCall{}))
	for _, reference := range consoleUserReferences {
		require.NoError(t, DB.AutoMigrate(reference.model))
	}
	pool, err := DB.DB()
	require.NoError(t, err)
	pool.SetMaxOpenConns(1)
	require.NoError(t, DB.Create(&User{Id: 9, Role: common.RoleCommonUser, Username: "fixture", AffCode: "fixture"}).Error)
	require.NoError(t, DB.Create(&Log{UserId: 50, Type: LogTypeConsume}).Error)
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	var blocker string
	require.NoError(t, DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var err error
		blocker, err = inspectConsoleUserIDMigration(tx, 9, 50, "")
		return err
	}))
	assert.Equal(t, "target_in_use", blocker)

	require.NoError(t, DB.Create(&PasskeyCredential{UserID: 9, CredentialID: "fixture-credential", PublicKey: "fixture-public-key"}).Error)
	blocker, err = inspectConsoleUserIDMigration(DB.WithContext(ctx), 9, 51, "")
	require.NoError(t, err)
	assert.Equal(t, "active_passkey", blocker)
	require.NoError(t, DB.Delete(&PasskeyCredential{}, "user_id = ?", 9).Error)
	pending := true
	task := Task{UserId: 9, Status: TaskStatusSuccess, Quota: 17, BillingPending: &pending}
	require.NoError(t, DB.Create(&task).Error)
	blocker, err = inspectConsoleUserIDMigration(DB.WithContext(ctx), 9, 51, "")
	require.NoError(t, err)
	assert.Equal(t, "pending_console_work", blocker)
	require.NoError(t, task.ConfirmBilling())
	blocker, err = inspectConsoleUserIDMigration(DB.WithContext(ctx), 9, 51, "")
	require.NoError(t, err)
	assert.Empty(t, blocker)
}

func TestConsoleUserIDMovePreservesKeyAndBillingAfterLogRetry(t *testing.T) {
	ctx := context.Background()
	instance := newMigrationTestInstance(t, true)
	instance.activate(t)
	require.NoError(t, DB.AutoMigrate(&ConsoleUserIDMigration{}, &UserSession{}, &AuthFlow{}, &CasbinRule{}, &ACUMemCall{}))
	for _, reference := range consoleUserReferences {
		require.NoError(t, DB.AutoMigrate(reference.model))
	}
	user := User{Id: 9, Role: common.RoleCommonUser, Username: "fixture", AffCode: "fixture", Status: common.UserStatusEnabled, Quota: 1234, UsedQuota: 17, AuthVersion: 1}
	require.NoError(t, DB.Create(&user).Error)
	require.NoError(t, DB.AutoMigrate(&Option{}))
	require.NoError(t, ChangeUserLabelGroup("", "Pilot"))
	require.NoError(t, AssignUserLabelGroup(user.Id, common.RoleRootUser, "Pilot"))
	key := Token{Id: 12, UserId: 9, Name: "fixture-key", Key: "synthetic-original-key", Status: common.TokenStatusEnabled, RemainQuota: 350}
	require.NoError(t, DB.Create(&key).Error)
	require.NoError(t, DB.Create(&QuotaData{UserID: 9, Username: user.Username, TokenID: 12, Quota: 17}).Error)
	require.NoError(t, DB.Create(&ConsoleMigrationAccount{Source: "synthetic", SourceUserID: 3, TargetUserID: 9, TargetAccount: migrationAccountFingerprint(user)}).Error)
	require.NoError(t, LOG_DB.Create(&Log{UserId: 9, TokenId: 12, ModelName: "fixture", Type: LogTypeConsume, Quota: 17}).Error)
	operation := ConsoleUserIDMigration{OperationID: "00596bfd-15ef-4b50-aa0f-e9503a052529", OldUserID: 9, NewUserID: 50, ActorID: 1, Phase: ConsoleIDRouterApplied}
	require.NoError(t, DB.Create(&operation).Error)
	require.NoError(t, operation.MovePrimary(ctx))
	assert.ErrorIs(t, DB.First(&User{}, 9).Error, gorm.ErrRecordNotFound)
	var moved User
	require.NoError(t, DB.First(&moved, 50).Error)
	labels, err := GetUserLabelGroups()
	require.NoError(t, err)
	assert.Equal(t, "Pilot", labels.LabelFor(&moved))
	assert.Empty(t, labels.LabelFor(&user))
	assert.Equal(t, 1234, moved.Quota)
	assert.Equal(t, 17, moved.UsedQuota)
	assert.EqualValues(t, 2, moved.AuthVersion)
	var movedKey Token
	require.NoError(t, DB.First(&movedKey, 12).Error)
	assert.Equal(t, 50, movedKey.UserId)
	assert.Equal(t, key.Key, movedKey.Key)
	assert.Equal(t, 350, movedKey.RemainQuota)
	var mapping ConsoleMigrationAccount
	require.NoError(t, DB.First(&mapping).Error)
	assert.Equal(t, 50, mapping.TargetUserID)
	assert.True(t, mapping.matches(moved))
	var aggregate QuotaData
	require.NoError(t, DB.First(&aggregate).Error)
	assert.Equal(t, 50, aggregate.UserID)
	assert.Equal(t, 12, aggregate.TokenID)
	assert.Equal(t, 17, aggregate.Quota)

	const callback = "fixture:interrupt-log-move"
	require.NoError(t, LOG_DB.Callback().Update().Before("gorm:update").Register(callback, func(tx *gorm.DB) {
		_ = tx.AddError(errors.New("independent log DB unavailable"))
	}))
	assert.ErrorContains(t, operation.MoveLogs(ctx), "independent log DB unavailable")
	var logRow Log
	require.NoError(t, LOG_DB.First(&logRow).Error)
	assert.Equal(t, 9, logRow.UserId)
	state, err := ConsoleUserIDMigrationState(ctx, 9, 50)
	require.NoError(t, err)
	assert.Equal(t, ConsoleIDMoved, state.Phase)
	require.NoError(t, LOG_DB.Callback().Update().Remove(callback))
	require.NoError(t, state.MoveLogs(ctx))
	require.NoError(t, state.Release(ctx))
	require.NoError(t, LOG_DB.First(&logRow).Error)
	assert.Equal(t, 50, logRow.UserId)
	assert.Equal(t, 12, logRow.TokenId)
	assert.Equal(t, 17, logRow.Quota)
	state, err = ConsoleUserIDMigrationState(ctx, 9, 50)
	require.NoError(t, err)
	assert.Equal(t, ConsoleIDReleased, state.Phase)
}
