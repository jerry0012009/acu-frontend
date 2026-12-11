package model

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	ACUMemSource                 = "acu-mem"
	ACUMemPolicyVersion          = "acu-mem-v1"
	ACUMemIdleStepPolicy         = "acu-mem-idle-step-v1"
	ACUMemIdleOperationPolicy    = "acu-mem-idle-op-v1"
	ACUMemContextKey             = "verified_acu_mem_call"
	ACUMemRequestPrefix          = "acu-mem-"
	ACUMemChatEndpoint           = "/v1/chat/completions"
	ACUMemEmbeddingEndpoint      = "/v1/embeddings"
	ACUMemUnknown                = "unknown"
	ACUMemPending                = "pending"
	ACUMemCompleted              = "completed"
	ACUMemEmbeddingDimensionsKey = "acu_mem_embedding_dimensions"
)

type ACUMemCall struct {
	UserID        int    `gorm:"primaryKey;autoIncrement:false"`
	Key           string `gorm:"primaryKey;type:varchar(64)"`
	TokenID       int    `gorm:"not null"`
	RequestID     string `gorm:"type:varchar(64);not null;uniqueIndex"`
	PayloadHash   string `gorm:"type:char(64);not null"`
	Endpoint      string `gorm:"type:varchar(32);not null"`
	Model         string `gorm:"type:varchar(128);not null"`
	ChannelID     int    `gorm:"not null"`
	PolicyVersion string `gorm:"type:varchar(32);not null"`
	State         string `gorm:"type:varchar(16);not null"`
	CreatedAt     int64
}

func verifyACUMemLedger(db *gorm.DB) error {
	if !common.UsingMainDatabase(common.DatabaseTypePostgreSQL) {
		return errors.New("migration-disabled acu-mem ingress requires the reviewed PostgreSQL ledger")
	}
	var ready bool
	err := db.Raw(`SELECT coalesce(has_table_privilege(current_user, to_regclass('acu_mem_calls'), 'SELECT'), false)
		AND coalesce(has_table_privilege(current_user, to_regclass('acu_mem_calls'), 'INSERT'), false)
		AND coalesce(has_table_privilege(current_user, to_regclass('acu_mem_calls'), 'UPDATE'), false)
		AND to_regclass('acu_mem_calls') = to_regclass('public.acu_mem_calls')
		AND EXISTS (SELECT 1 FROM pg_index WHERE indrelid = to_regclass('public.acu_mem_calls')
			AND indisprimary AND indisvalid AND indisready AND indimmediate
			AND indnkeyatts = 2 AND pg_get_indexdef(indexrelid, 1, true) = 'user_id'
			AND pg_get_indexdef(indexrelid, 2, true) = 'key')
		AND EXISTS (SELECT 1 FROM pg_index WHERE indrelid = to_regclass('public.acu_mem_calls')
			AND indisunique AND indisvalid AND indisready AND indimmediate
			AND indpred IS NULL AND indexprs IS NULL AND indnkeyatts = 1
			AND pg_get_indexdef(indexrelid, 1, true) = 'request_id')`).Scan(&ready).Error
	if err != nil || !ready {
		return errors.New("acu-mem PostgreSQL ledger or application privileges are unavailable")
	}
	return nil
}

func VerifiedACUMemCall(c *gin.Context) (ACUMemCall, bool) {
	value, _ := c.Get(ACUMemContextKey)
	call, ok := value.(ACUMemCall)
	return call, ok
}

func ClaimACUMemCall(ctx context.Context, call *ACUMemCall) (bool, error) {
	result := DB.WithContext(ctx).Clauses(clause.OnConflict{DoNothing: true}).Create(call)
	if result.Error != nil || result.RowsAffected == 0 {
		return false, result.Error
	}
	stored, err := FindACUMemCall(ctx, call.UserID, call.Key)
	return err == nil && stored.RequestID == call.RequestID, err
}

func FindACUMemCall(ctx context.Context, userID int, key string) (ACUMemCall, error) {
	var call ACUMemCall
	err := DB.WithContext(ctx).Where(&ACUMemCall{UserID: userID, Key: key}).Take(&call).Error
	return call, err
}

func ACUMemIdleOriginMatches(ctx context.Context, userID, tokenID int, requestID string) bool {
	var log Log
	err := LOG_DB.WithContext(ctx).Select("request_id").Where("user_id = ? AND token_id = ? AND type = ? AND request_id = ?",
		userID, tokenID, LogTypeConsume, requestID).Take(&log).Error
	return err == nil && log.RequestId == requestID
}

func ACUMemEmbeddingAccountingAvailable() bool {
	return DB != nil && LOG_DB == DB && common.LogConsumeEnabled && !common.BatchUpdateEnabled
}

func SettleACUMemEmbedding(c *gin.Context, params RecordConsumeLogParams) error {
	call, verified := VerifiedACUMemCall(c)
	_, local := VerifiedACUMemLocalEmbedding(c)
	if !verified || !ACUMemEmbeddingAccountingAvailable() || call.Endpoint != ACUMemEmbeddingEndpoint ||
		call.TokenID != params.TokenId || call.ChannelID != params.ChannelId ||
		(local && params.Quota != 0) || (!local && (params.Quota <= 0 || call.Model == ACUMemLocalEmbeddingModel)) {
		return errors.New("service embedding accounting is unavailable")
	}
	applyACUMemConsumeSource(c, &params)
	if local {
		params.Other["billing_source"] = "acu_mem_local"
	}
	log := newConsumeLog(c, call.UserID, params)
	log.RequestId = call.RequestID
	err := acuSettlementTransaction(context.Background(), func(tx *gorm.DB) error {
		claim := tx.Model(&ACUMemCall{}).
			Where("request_id = ? AND user_id = ? AND token_id = ? AND endpoint = ? AND state = ?",
				call.RequestID, call.UserID, call.TokenID, ACUMemEmbeddingEndpoint, ACUMemUnknown).
			Update("state", ACUMemCompleted)
		if claim.Error != nil {
			return claim.Error
		}
		if claim.RowsAffected != 1 {
			return errors.New("embedding call has no available completion record")
		}
		if local {
			return tx.Create(log).Error
		}
		if err := debitACUWalletAndToken(tx, call.UserID, call.TokenID, log.Quota, log.CreatedAt); err != nil {
			return err
		}
		channel := tx.Model(&Channel{}).Where("id = ?", call.ChannelID).
			Update("used_quota", gorm.Expr("used_quota + ?", log.Quota))
		if channel.Error != nil {
			return channel.Error
		}
		if channel.RowsAffected != 1 {
			return errors.New("embedding channel no longer exists")
		}
		return tx.Create(log).Error
	})
	if err != nil {
		return err
	}
	if !local {
		refreshACUChargeCaches(call.UserID, call.TokenID)
	}
	exportConsumeLog(log)
	return nil
}

func RecordACUMemChatResult(ctx context.Context, requestID string) error {
	result := DB.WithContext(ctx).Model(&ACUMemCall{}).
		Where("request_id = ? AND endpoint = ? AND state = ?", requestID, ACUMemChatEndpoint, ACUMemUnknown).
		Update("state", ACUMemPending)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return errors.New("chat call has no available claim")
	}
	return nil
}

func ACUMemCallState(ctx context.Context, call ACUMemCall) (string, error) {
	if call.Endpoint != ACUMemChatEndpoint {
		return call.State, nil
	}
	var settled ACUUsageFinalize
	err := DB.WithContext(ctx).Where("user_id = ? AND token_id = ? AND log_id = ?", call.UserID, call.TokenID, call.RequestID).Take(&settled).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return call.State, nil
	}
	if err != nil {
		return "", err
	}
	if settled.Status == ACUFinalizeStatusFinalized {
		return ACUMemCompleted, nil
	}
	return ACUMemPending, nil
}

func ACUMemFinalizeSource(userID, tokenID int, logID string) (string, error) {
	if !strings.HasPrefix(logID, ACUMemRequestPrefix) {
		return "", nil
	}
	var call ACUMemCall
	err := DB.Where("request_id = ?", logID).Take(&call).Error
	if err != nil {
		return "", err
	}
	if call.UserID != userID || call.TokenID != tokenID || call.Endpoint != ACUMemChatEndpoint {
		return "", fmt.Errorf("%w: acu-mem finalize identity does not match the call", ErrACUFinalizeRejected)
	}
	return ACUMemSource, nil
}

func ACUMemChannelMatches(c *gin.Context, endpoint string) bool {
	isRouter := strings.EqualFold(strings.TrimSpace(common.GetContextKeyString(c, constant.ContextKeyChannelTag)), constant.ChannelTagACURouter)
	switch endpoint {
	case ACUMemChatEndpoint:
		return isRouter
	case ACUMemEmbeddingEndpoint:
		return !isRouter && common.GetContextKeyInt(c, constant.ContextKeyChannelType) == constant.ChannelTypeOpenAI
	default:
		return false
	}
}
