package model

import (
	"context"
	"errors"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	ACUMemIdleStepPolicy      = "acu-mem-idle-step-v1"
	ACUMemIdleOperationPolicy = "acu-mem-idle-op-v1"
)

var ErrACUMemIdleBudget = errors.New("acu-mem idle budget is unavailable")
var ErrACUMemIdleStepOrder = errors.New("acu-mem idle preceding step did not return a result")

type ACUMemIdleLimits struct {
	StepQuota     int
	TokenQuotaCap int
}

func ACUMemIdleOriginMatches(ctx context.Context, userID, tokenID int, requestID string) bool {
	var log Log
	err := LOG_DB.WithContext(ctx).Select("request_id").Where("user_id = ? AND token_id = ? AND type = ? AND request_id = ?",
		userID, tokenID, LogTypeConsume, requestID).Take(&log).Error
	return err == nil && log.RequestId == requestID
}

func ClaimACUMemIdleCall(ctx context.Context, call *ACUMemCall, limits ACUMemIdleLimits, previousKey string) (bool, error) {
	if (call.PolicyVersion != ACUMemIdleOperationPolicy && call.PolicyVersion != ACUMemIdleStepPolicy) ||
		limits.StepQuota <= 0 || limits.TokenQuotaCap < limits.StepQuota || limits.TokenQuotaCap > common.MaxQuota {
		return false, ErrACUMemIdleBudget
	}
	created := false
	err := DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var user User
		if err := lockForUpdate(tx).Select("id", "status", "quota").First(&user, call.UserID).Error; err != nil {
			return err
		}
		var token Token
		if err := lockForUpdate(tx).Select("id", "status", "unlimited_quota", "remain_quota", "used_quota").
			Where("user_id = ?", call.UserID).First(&token, call.TokenID).Error; err != nil {
			return err
		}
		var existing ACUMemCall
		err := tx.Where(&ACUMemCall{UserID: call.UserID, Key: call.Key}).Take(&existing).Error
		exists := err == nil
		if exists && call.PolicyVersion == ACUMemIdleStepPolicy {
			return nil
		}
		if !exists && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		if user.Status != common.UserStatusEnabled || user.Quota < limits.StepQuota || token.Status != common.TokenStatusEnabled ||
			token.UnlimitedQuota || token.RemainQuota < limits.StepQuota || token.UsedQuota < 0 ||
			int64(token.RemainQuota)+int64(token.UsedQuota) > int64(limits.TokenQuotaCap) {
			return ErrACUMemIdleBudget
		}
		var count int64
		if err := tx.Model(&ACUMemCall{}).Where(&ACUMemCall{UserID: call.UserID, TokenID: call.TokenID, PolicyVersion: ACUMemIdleStepPolicy}).Count(&count).Error; err != nil {
			return err
		}
		if count >= int64(min(user.Quota, token.RemainQuota)/limits.StepQuota) {
			return ErrACUMemIdleBudget
		}
		if exists {
			return nil
		}
		if previousKey != "" {
			var previous ACUMemCall
			err := tx.Where(&ACUMemCall{UserID: call.UserID, Key: previousKey, TokenID: call.TokenID, PolicyVersion: ACUMemIdleStepPolicy}).Take(&previous).Error
			if errors.Is(err, gorm.ErrRecordNotFound) || (err == nil && previous.State != ACUMemPending && previous.State != ACUMemCompleted) {
				return ErrACUMemIdleStepOrder
			}
			if err != nil {
				return err
			}
		}
		result := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(call)
		created = result.RowsAffected == 1
		return result.Error
	})
	return created && err == nil, err
}
