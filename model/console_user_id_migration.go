package model

import (
	"context"
	"errors"
	"strconv"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	ConsoleIDPlanned       = "planned"
	ConsoleIDReserved      = "reserved"
	ConsoleIDAbortPending  = "abort_pending"
	ConsoleIDAborted       = "aborted"
	ConsoleIDRouterApplied = "router_applied"
	ConsoleIDMoved         = "moved"
	ConsoleIDLogs          = "logs_moved"
	ConsoleIDReleased      = "released"
)

type ConsoleUserIDMigration struct {
	OperationID string `gorm:"type:char(36);primaryKey" json:"operation_id"`
	OldUserID   int    `gorm:"uniqueIndex:idx_console_id_migrations_active_old,where:phase <> 'aborted';not null" json:"old_user_id"`
	NewUserID   int    `gorm:"uniqueIndex:idx_console_id_migrations_active_new,where:phase <> 'aborted';not null" json:"new_user_id"`
	ActorID     int    `gorm:"not null" json:"actor_id"`
	Phase       string `gorm:"type:varchar(16);not null" json:"phase"`
	CreatedAt   int64  `json:"created_at"`
	UpdatedAt   int64  `json:"updated_at"`
}

type consoleUserReference struct {
	model  any
	column string
}

var consoleUserReferences = []consoleUserReference{
	{&Token{}, "user_id"}, {&ExternalIdentityClaim{}, "user_id"}, {&PasskeyCredential{}, "user_id"},
	{&Redemption{}, "user_id"}, {&Redemption{}, "used_user_id"}, {&Midjourney{}, "user_id"}, {&TopUp{}, "user_id"}, {&QuotaData{}, "user_id"},
	{&Task{}, "user_id"}, {&TwoFA{}, "user_id"}, {&TwoFABackupCode{}, "user_id"}, {&Checkin{}, "user_id"},
	{&SubscriptionOrder{}, "user_id"}, {&UserSubscription{}, "user_id"}, {&SubscriptionPreConsumeRecord{}, "user_id"},
	{&UserOAuthBinding{}, "user_id"}, {&ACUUsageFinalize{}, "user_id"}, {&ACUGpttesticuHistory{}, "user_id"},
	{&ACUAdvisorNotification{}, "user_id"}, {&ConsoleMigrationAccount{}, "target_user_id"},
	{&ConsoleMigrationEvent{}, "target_user_id"}, {&User{}, "inviter_id"},
}

func ConsoleUserIDMigrationState(ctx context.Context, oldID, newID int) (ConsoleUserIDMigration, error) {
	var operation ConsoleUserIDMigration
	err := DB.WithContext(ctx).Where("old_user_id = ? AND new_user_id = ? AND phase <> ?", oldID, newID, ConsoleIDAborted).Take(&operation).Error
	return operation, err
}

func ConsoleUserIDMigrationByOperation(ctx context.Context, operationID string, oldID, newID int) (ConsoleUserIDMigration, error) {
	var operation ConsoleUserIDMigration
	err := DB.WithContext(ctx).Where("operation_id = ? AND old_user_id = ? AND new_user_id = ?", operationID, oldID, newID).Take(&operation).Error
	return operation, err
}

func ActiveConsoleUserIDMigration(ctx context.Context) (ConsoleUserIDMigration, error) {
	var operation ConsoleUserIDMigration
	if !common.UsingMainDatabase(common.DatabaseTypePostgreSQL) {
		return operation, gorm.ErrRecordNotFound
	}
	err := DB.WithContext(ctx).Where("phase NOT IN ?", []string{ConsoleIDReleased, ConsoleIDAborted}).Order("CASE WHEN phase = 'planned' THEN 1 ELSE 0 END").Take(&operation).Error
	return operation, err
}

func ConsoleIDMigrationAllowsCallback(ctx context.Context, userID string) (bool, error) {
	if !common.UsingMainDatabase(common.DatabaseTypePostgreSQL) {
		return true, nil
	}
	id, err := strconv.Atoi(userID)
	if err != nil || id <= 0 {
		return false, nil
	}
	var count int64
	err = DB.WithContext(ctx).Model(&ConsoleUserIDMigration{}).
		Where("phase NOT IN ? AND ((old_user_id = ? AND phase NOT IN ?) OR (new_user_id = ? AND phase <> ?))",
			[]string{ConsoleIDAborted, ConsoleIDPlanned}, id, []string{ConsoleIDReserved, ConsoleIDAbortPending}, id, ConsoleIDReleased).
		Limit(1).Count(&count).Error
	return count == 0, err
}

func consoleMigrationSourceUserIDs(ctx context.Context, ids []int) (map[int]int, error) {
	result := make(map[int]int, len(ids))
	for _, id := range ids {
		result[id] = id
	}
	if !common.UsingMainDatabase(common.DatabaseTypePostgreSQL) {
		return result, nil
	}
	for {
		var operations []ConsoleUserIDMigration
		if err := DB.WithContext(ctx).Select("old_user_id", "new_user_id").Where("phase = ? AND new_user_id IN ?", ConsoleIDReleased, ids).Find(&operations).Error; err != nil {
			return nil, err
		}
		if len(operations) == 0 {
			return result, nil
		}
		ids = make([]int, 0, len(operations))
		for _, operation := range operations {
			if operation.OldUserID >= operation.NewUserID {
				return nil, ErrConsoleMigrationConflict
			}
			for currentID, sourceID := range result {
				if sourceID == operation.NewUserID {
					result[currentID] = operation.OldUserID
					break
				}
			}
			ids = append(ids, operation.OldUserID)
		}
	}
}

func PreflightConsoleUserIDMigration(ctx context.Context, oldID, newID int) (string, error) {
	return preflightConsoleUserIDMigration(DB.WithContext(ctx), oldID, newID, "")
}

func preflightConsoleUserIDMigration(tx *gorm.DB, oldID, newID int, plannedID string) (string, error) {
	if !common.UsingMainDatabase(common.DatabaseTypePostgreSQL) || !common.UsingLogDatabase(common.DatabaseTypePostgreSQL) {
		return "unsupported_storage", nil
	}
	var transactionalSequence bool
	if err := tx.Raw("SELECT current_setting('server_version_num')::integer >= 100000").Scan(&transactionalSequence).Error; err != nil {
		return "", err
	}
	if !transactionalSequence {
		return "unsupported_storage", nil
	}
	return inspectConsoleUserIDMigration(tx, oldID, newID, plannedID)
}

func inspectConsoleUserIDMigration(tx *gorm.DB, oldID, newID int, plannedID string) (string, error) {
	var user User
	err := tx.Select("id", "role").First(&user, oldID).Error
	if errors.Is(err, gorm.ErrRecordNotFound) || (err == nil && user.Role != common.RoleCommonUser) {
		return "source_unavailable", nil
	}
	if err != nil {
		return "", err
	}
	var highWater int64
	if tx.Dialector.Name() == "postgres" {
		var sequence string
		if err := tx.Raw("SELECT pg_get_serial_sequence('users', 'id')").Scan(&sequence).Error; err != nil {
			return "", err
		}
		if sequence == "" {
			return "unsupported_storage", nil
		}
		if err := tx.Raw("SELECT last_value FROM " + sequence).Scan(&highWater).Error; err != nil {
			return "", err
		}
		var hasUserFK bool
		if err := tx.Raw("SELECT EXISTS (SELECT 1 FROM pg_constraint WHERE contype = 'f' AND confrelid = 'users'::regclass)").Scan(&hasUserFK).Error; err != nil {
			return "", err
		}
		if hasUserFK {
			return "unsupported_storage", nil
		}
	}
	var count int64
	if err := tx.Unscoped().Model(&User{}).Where("id = ?", newID).Count(&count).Error; err != nil {
		return "", err
	}
	if newID <= oldID || int64(newID) <= highWater || count > 0 {
		return "target_in_use", nil
	}
	if blocker, err := consoleUserIDSettlementBlocker(tx, oldID); err != nil || blocker != "" {
		return blocker, err
	}
	if err := tx.Model(&PasskeyCredential{}).Where("user_id = ?", oldID).Count(&count).Error; err != nil || count != 0 {
		return "active_passkey", err
	}
	checks := []struct {
		model any
		query string
		args  []any
		code  string
	}{
		{&ConsoleUserIDMigration{}, "(phase <> ? OR operation_id <> ?) AND phase <> ? AND (old_user_id = ? OR new_user_id = ? OR phase <> ?)", []any{ConsoleIDPlanned, plannedID, ConsoleIDAborted, oldID, newID, ConsoleIDReleased}, "identity_reserved"},
		{&ACUMemCall{}, "user_id = ?", []any{oldID}, "external_plugmem"},
	}
	for _, check := range checks {
		if err := tx.Unscoped().Model(check.model).Where(check.query, check.args...).Limit(1).Count(&count).Error; err != nil {
			return "", err
		}
		if count != 0 {
			return check.code, nil
		}
	}
	for _, reference := range consoleUserReferences {
		if err := tx.Unscoped().Model(reference.model).Where(reference.column+" = ?", newID).Limit(1).Count(&count).Error; err != nil {
			return "", err
		}
		if count != 0 {
			return "target_in_use", nil
		}
	}
	for _, reference := range []consoleUserReference{{&UserSession{}, "user_id"}, {&AuthFlow{}, "user_id"}, {&ACUMemCall{}, "user_id"}} {
		if err := tx.Unscoped().Model(reference.model).Where(reference.column+" = ?", newID).Limit(1).Count(&count).Error; err != nil {
			return "", err
		}
		if count != 0 {
			return "target_in_use", nil
		}
	}
	if err := tx.Model(&CasbinRule{}).Where("v0 = ?", "user:"+strconv.Itoa(newID)).Limit(1).Count(&count).Error; err != nil || count != 0 {
		return "target_in_use", err
	}
	logTx := tx
	if LOG_DB != DB {
		logTx = LOG_DB.WithContext(tx.Statement.Context)
	}
	for _, reference := range []consoleUserReference{{&Log{}, "user_id"}, {&ConsoleMigrationLogReceipt{}, "target_user_id"}} {
		if err := logTx.Model(reference.model).Where(reference.column+" = ?", newID).Limit(1).Count(&count).Error; err != nil {
			return "", err
		}
		if count != 0 {
			return "target_in_use", nil
		}
	}
	return "", nil
}

func ConsoleUserIDSettlementBlocker(ctx context.Context, oldID int) (string, error) {
	return consoleUserIDSettlementBlocker(DB.WithContext(ctx), oldID)
}

func consoleUserIDSettlementBlocker(tx *gorm.DB, oldID int) (string, error) {
	checks := []struct {
		model any
		query string
		args  []any
		code  string
	}{
		{&Task{}, "user_id = ? AND (status IS NULL OR status NOT IN ? OR billing_pending = ? OR (billing_pending IS NULL AND (quota IS NULL OR quota <> 0)))", []any{oldID, []string{TaskStatusSuccess, TaskStatusFailure}, true}, "pending_console_work"},
		{&Midjourney{}, "user_id = ? AND (status IS NULL OR status NOT IN ? OR billing_pending = ? OR (billing_pending IS NULL AND (quota IS NULL OR quota <> 0)))", []any{oldID, []string{"SUCCESS", "FAILURE"}, true}, "pending_console_work"},
		{&ACUUsageFinalize{}, "user_id = ? AND (status IS NULL OR status <> ?)", []any{oldID, ACUFinalizeStatusFinalized}, "pending_console_work"},
		{&TopUp{}, "user_id = ? AND status = ?", []any{oldID, common.TopUpStatusPending}, "pending_console_payments"},
		{&SubscriptionOrder{}, "user_id = ? AND status = ?", []any{oldID, common.TopUpStatusPending}, "pending_console_payments"},
	}
	for _, check := range checks {
		var count int64
		if err := tx.Unscoped().Model(check.model).Where(check.query, check.args...).Limit(1).Count(&count).Error; err != nil {
			return "", err
		}
		if count != 0 {
			return check.code, nil
		}
	}
	return "", nil
}

func PlanConsoleUserIDMigration(ctx context.Context, operation *ConsoleUserIDMigration) (bool, error) {
	operation.Phase = ConsoleIDPlanned
	result := DB.WithContext(ctx).Clauses(clause.OnConflict{DoNothing: true}).Create(operation)
	return result.RowsAffected == 1, result.Error
}

func (operation ConsoleUserIDMigration) CancelPlan(ctx context.Context) error {
	return operation.advance(DB.WithContext(ctx), ConsoleIDPlanned, ConsoleIDAborted)
}

func ReserveConsoleUserIDMigration(ctx context.Context, operation *ConsoleUserIDMigration) (string, error) {
	if err := verifyConsoleIDWriterFences(ctx, DB, LOG_DB); err != nil {
		return "writer_cutover_required", nil
	}
	var blocker string
	err := DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var err error
		blocker, err = preflightConsoleUserIDMigration(tx, operation.OldUserID, operation.NewUserID, operation.OperationID)
		if err != nil || blocker != "" {
			return err
		}
		return operation.advance(tx, ConsoleIDPlanned, ConsoleIDReserved)
	})
	if err == nil && blocker == "" {
		operation.Phase = ConsoleIDReserved
	}
	return blocker, err
}

func (operation ConsoleUserIDMigration) MovePrimary(ctx context.Context) error {
	return DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		oldID, newID := operation.OldUserID, operation.NewUserID
		var user User
		if err := lockForUpdate(tx).Select("id", "role", "aff_code", "created_at").First(&user, oldID).Error; err != nil {
			return err
		}
		if user.Role != common.RoleCommonUser {
			return ErrConsoleMigrationConflict
		}
		blocker, err := consoleUserIDSettlementBlocker(tx, oldID)
		if err != nil {
			return err
		}
		if blocker != "" {
			return ErrConsoleMigrationConflict
		}
		if tx.Dialector.Name() == "postgres" {
			if err := reserveConsoleMigrationUserIDs(tx, newID, newID); err != nil {
				return err
			}
		}
		if err := tx.Model(&User{}).Where("id = ?", oldID).UpdateColumns(map[string]any{
			"id": newID, "access_token": nil, "auth_version": gorm.Expr("auth_version + 1"),
		}).Error; err != nil {
			return err
		}
		for _, reference := range consoleUserReferences {
			if err := tx.Unscoped().Model(reference.model).Where(reference.column+" = ?", oldID).UpdateColumn(reference.column, newID).Error; err != nil {
				return err
			}
		}
		movedUser := user
		movedUser.Id = newID
		if err := tx.Model(&ConsoleMigrationAccount{}).Where("target_user_id = ? AND target_account = ?", newID, migrationAccountFingerprint(user)).
			UpdateColumn("target_account", migrationAccountFingerprint(movedUser)).Error; err != nil {
			return err
		}
		for _, credential := range []any{&UserSession{}, &AuthFlow{}} {
			if err := tx.Unscoped().Where("user_id = ?", oldID).Delete(credential).Error; err != nil {
				return err
			}
		}
		if err := tx.Model(&CasbinRule{}).Where("v0 = ?", "user:"+strconv.Itoa(oldID)).UpdateColumn("v0", "user:"+strconv.Itoa(newID)).Error; err != nil {
			return err
		}
		return operation.advance(tx, ConsoleIDRouterApplied, ConsoleIDMoved)
	})
}

func (operation ConsoleUserIDMigration) MoveLogs(ctx context.Context) error {
	if err := LOG_DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&Log{}).Where("user_id = ?", operation.OldUserID).UpdateColumn("user_id", operation.NewUserID).Error; err != nil {
			return err
		}
		return tx.Model(&ConsoleMigrationLogReceipt{}).Where("target_user_id = ?", operation.OldUserID).
			UpdateColumn("target_user_id", operation.NewUserID).Error
	}); err != nil {
		return err
	}
	for _, userID := range []int{operation.OldUserID, operation.NewUserID} {
		if err := InvalidateUserCache(userID); err != nil {
			return err
		}
		if err := InvalidateUserTokensCache(userID); err != nil {
			return err
		}
	}
	return operation.advance(DB.WithContext(ctx), ConsoleIDMoved, ConsoleIDLogs)
}

func (operation ConsoleUserIDMigration) Release(ctx context.Context) error {
	return operation.advance(DB.WithContext(ctx), ConsoleIDLogs, ConsoleIDReleased)
}

func (operation *ConsoleUserIDMigration) RecordRouterPhase(ctx context.Context, next string) error {
	switch next {
	case ConsoleIDAbortPending:
		if operation.Phase != ConsoleIDPlanned && operation.Phase != ConsoleIDReserved {
			return ErrConsoleMigrationConflict
		}
		if operation.Phase == ConsoleIDPlanned {
			if !ConsoleIDMaintenanceMode() {
				return ErrConsoleMigrationConflict
			}
			if err := verifyConsoleIDWriterFences(ctx, DB, LOG_DB); err != nil {
				return err
			}
		}
	case ConsoleIDAborted:
		if operation.Phase != ConsoleIDAbortPending {
			return ErrConsoleMigrationConflict
		}
	case ConsoleIDRouterApplied:
		if operation.Phase != ConsoleIDReserved && operation.Phase != ConsoleIDAbortPending {
			return ErrConsoleMigrationConflict
		}
	default:
		return ErrConsoleMigrationConflict
	}
	if err := operation.advance(DB.WithContext(ctx), operation.Phase, next); err != nil {
		return err
	}
	operation.Phase = next
	return nil
}

func (operation ConsoleUserIDMigration) advance(tx *gorm.DB, expected, next string) error {
	result := tx.Model(&ConsoleUserIDMigration{}).Where("operation_id = ? AND phase = ?", operation.OperationID, expected).Update("phase", next)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return ErrConsoleMigrationConflict
	}
	return nil
}
