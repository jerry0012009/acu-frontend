package model

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/go-sql-driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	consoleMigrationLog    = "log"
	consoleMigrationACU    = "acu"
	consoleMigrationTopUp  = "topup"
	consoleMigrationOrder  = "subscription"
	consoleMigrationPrefix = "migration:"
)

var (
	migrationMoneyPattern    = regexp.MustCompile(`^[0-9]{1,10}(\.[0-9]{1,10})?$`)
	migrationLogMoneyPattern = regexp.MustCompile(`^[0-9]{1,10}(\.[0-9]{1,32})?$`)
)

type ConsoleMigrationLogReceipt struct {
	Key          string `gorm:"type:char(64);primaryKey"`
	Digest       string `gorm:"type:char(64);not null"`
	TargetUserID int    `gorm:"not null"`
}

type ConsoleMigrationLogFields struct {
	Type          int    `json:"type"`
	Model         string `json:"model,omitempty"`
	Input         int    `json:"input,omitempty"`
	Output        int    `json:"output,omitempty"`
	Quota         int    `json:"quota,omitempty"`
	Group         string `json:"group,omitempty"`
	Duration      int    `json:"duration,omitempty"`
	Stream        bool   `json:"stream,omitempty"`
	UserChargeCNY string `json:"user_charge_cny,omitempty"`
}

type ConsoleMigrationACUFields struct {
	Model         string `json:"model"`
	Provider      string `json:"provider,omitempty"`
	Channel       string `json:"channel,omitempty"`
	Input         int64  `json:"input"`
	Output        int64  `json:"output"`
	Cached        int64  `json:"cached"`
	Reasoning     int64  `json:"reasoning"`
	Quota         int    `json:"quota"`
	UserChargeCNY string `json:"user_charge_cny"`
	UserCostUSD   string `json:"user_cost_usd"`
	LogID         int    `json:"log_id,omitempty"`
	LogAt         int64  `json:"log_at,omitempty"`
	Duration      int    `json:"duration,omitempty"`
	Stream        bool   `json:"stream,omitempty"`
}

type ConsoleMigrationOrderFields struct {
	Amount      int64   `json:"amount"`
	Money       float64 `json:"money"`
	Method      string  `json:"method"`
	Provider    string  `json:"provider"`
	CompletedAt int64   `json:"completed_at"`
	TopUpID     int     `json:"topup_id,omitempty"`
}

type ConsoleMigrationHistoryEvent struct {
	Kind          string                       `json:"kind"`
	ID            int                          `json:"id"`
	UserID        int                          `json:"user_id"`
	At            int64                        `json:"at"`
	SourceTokenID int                          `json:"source_token_id,omitempty"`
	Log           *ConsoleMigrationLogFields   `json:"log,omitempty"`
	ACU           *ConsoleMigrationACUFields   `json:"acu,omitempty"`
	Order         *ConsoleMigrationOrderFields `json:"order,omitempty"`
}

type ConsoleMigrationHistory struct {
	ConsoleMigrationHeader
	Events []ConsoleMigrationHistoryEvent `json:"events"`
}

func consoleMigrationPaymentLabel(label string) string {
	switch label {
	case "epay", "stripe", "creem", "waffo", "waffo_pancake", "balance", "alipay", "wxpay", "qqpay", "wechat", "unionpay", "paypal":
		return label
	}
	return ""
}

func ExportConsoleMigrationHistory(ctx context.Context, ids []int, start, end int64) (ConsoleMigrationHistory, error) {
	var result ConsoleMigrationHistory
	if common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
		return result, ErrConsoleMigrationUnsupported
	}
	if start <= 0 || end <= start || end > common.GetTimestamp()+int64(time.Hour.Seconds()) {
		return result, ErrConsoleMigrationInvalid
	}
	users, err := ExportConsoleMigrationUsers(ctx, ids)
	if err != nil {
		return result, err
	}
	result.ConsoleMigrationHeader = users.ConsoleMigrationHeader
	result.Events = make([]ConsoleMigrationHistoryEvent, 0)
	db := DB.WithContext(ctx)
	var settlements []ACUUsageFinalize
	if err := db.Select("id", "user_id", "token_id", "log_id", "created_at", "actual_model", "provider", "channel", "input_tokens", "output_tokens", "cached_input_tokens", "reasoning_tokens", "final_quota", "user_charge_cny", "final_user_cost_usd").
		Where("user_id IN ? AND created_at >= ? AND created_at < ? AND status = ? AND report_idempotency_key NOT LIKE ?", ids, start, end, ACUFinalizeStatusFinalized, consoleMigrationPrefix+"%").
		Order("id").Limit(ConsoleMigrationMaxEvents + 1).Find(&settlements).Error; err != nil {
		return result, err
	}
	if len(settlements) > ConsoleMigrationMaxEvents {
		return result, ErrConsoleMigrationInvalid
	}
	type logIdentity struct {
		userID, tokenID int
		requestID       string
	}
	settlementsByLog := make(map[logIdentity]*ConsoleMigrationACUFields, len(settlements))
	requestIDs := make([]string, 0, len(settlements))
	for _, row := range settlements {
		if !migrationIdentifier(row.ActualModel, 128) {
			return result, ErrConsoleMigrationInvalid
		}
		if !migrationIdentifier(row.Provider, 128) {
			row.Provider = ""
		}
		if !migrationIdentifier(row.Channel, 128) {
			row.Channel = ""
		}
		fields := &ConsoleMigrationACUFields{Model: row.ActualModel, Provider: row.Provider, Channel: row.Channel, Input: row.InputTokens, Output: row.OutputTokens,
			Cached: row.CachedInputTokens, Reasoning: row.ReasoningTokens, Quota: row.FinalQuota, UserChargeCNY: row.UserChargeCny, UserCostUSD: row.FinalUserCostUsd}
		if row.LogId != "" {
			settlementsByLog[logIdentity{row.UserId, row.TokenId, row.LogId}] = fields
			requestIDs = append(requestIDs, row.LogId)
		}
		result.Events = append(result.Events, ConsoleMigrationHistoryEvent{Kind: consoleMigrationACU, ID: row.Id, UserID: row.UserId, At: row.CreatedAt,
			SourceTokenID: row.TokenId, ACU: fields})
	}
	for offset := 0; offset < len(requestIDs); offset += 200 {
		var matched []Log
		if err := LOG_DB.WithContext(ctx).Select("id", "user_id", "token_id", "request_id", "created_at", "use_time", "is_stream").
			Where("request_id IN ? AND type = ? AND user_id IN ?", requestIDs[offset:min(offset+200, len(requestIDs))], LogTypeConsume, ids).
			Order("id DESC").Limit(ConsoleMigrationMaxEvents + 1).Find(&matched).Error; err != nil {
			return result, err
		}
		if len(matched) > ConsoleMigrationMaxEvents {
			return result, ErrConsoleMigrationInvalid
		}
		for _, log := range matched {
			if fields := settlementsByLog[logIdentity{log.UserId, log.TokenId, log.RequestId}]; fields != nil && fields.LogID == 0 {
				fields.LogID, fields.LogAt, fields.Duration, fields.Stream = log.Id, log.CreatedAt, log.UseTime, log.IsStream
			}
		}
	}
	types := []int{LogTypeTopup, LogTypeConsume, LogTypeError, LogTypeRefund, LogTypeLogin}
	var logs []Log
	if err := LOG_DB.WithContext(ctx).Model(&Log{}).Select("id", "user_id", "created_at", "type", "model_name", "quota", "prompt_tokens", "completion_tokens", "use_time", "is_stream", "group", "token_id", "request_id", "other").
		Where("user_id IN ? AND created_at >= ? AND created_at < ? AND type IN ? AND COALESCE(request_id, '') NOT LIKE ?", ids, start, end, types, consoleMigrationPrefix+"%").
		Order("id").Limit(ConsoleMigrationMaxEvents + 1).Find(&logs).Error; err != nil {
		return result, err
	}
	if len(logs) > ConsoleMigrationMaxEvents {
		return result, ErrConsoleMigrationInvalid
	}
	for _, row := range logs {
		var other struct {
			Pending bool   `json:"acu_pending_finalize"`
			Status  string `json:"acu_billing_status"`
		}
		_ = common.UnmarshalJsonStr(row.Other, &other)
		if row.Type == LogTypeConsume && (other.Pending || other.Status != "" || settlementsByLog[logIdentity{row.UserId, row.TokenId, row.RequestId}] != nil) {
			continue
		}
		if row.ModelName != "" && !migrationIdentifier(row.ModelName, 128) {
			return result, ErrConsoleMigrationInvalid
		}
		if !migrationIdentifier(row.Group, 64) {
			row.Group = ""
		}
		charge := ""
		if amount, exact := logExactUserChargeCNY(row.Other); exact {
			if amount.Exponent() < -32 || amount.Exponent() > 10 {
				return result, ErrConsoleMigrationInvalid
			}
			charge = amount.String()
			if !migrationLogMoneyPattern.MatchString(charge) {
				return result, ErrConsoleMigrationInvalid
			}
		}
		result.Events = append(result.Events, ConsoleMigrationHistoryEvent{Kind: consoleMigrationLog, ID: row.Id, UserID: row.UserId, At: row.CreatedAt,
			SourceTokenID: row.TokenId,
			Log: &ConsoleMigrationLogFields{Type: row.Type, Model: row.ModelName, Input: row.PromptTokens, Output: row.CompletionTokens,
				Quota: row.Quota, Group: row.Group, Duration: row.UseTime, Stream: row.IsStream, UserChargeCNY: charge}})
	}
	var topups []TopUp
	if err := db.Select("id", "user_id", "amount", "money", "create_time", "complete_time", "payment_method", "payment_provider").
		Where("user_id IN ? AND create_time >= ? AND create_time < ? AND status = ? AND trade_no NOT LIKE ?", ids, start, end, common.TopUpStatusSuccess, consoleMigrationPrefix+"%").
		Order("id").Limit(ConsoleMigrationMaxEvents + 1).Find(&topups).Error; err != nil {
		return result, err
	}
	for _, row := range topups {
		result.Events = append(result.Events, ConsoleMigrationHistoryEvent{Kind: consoleMigrationTopUp, ID: row.Id, UserID: row.UserId, At: row.CreateTime,
			Order: &ConsoleMigrationOrderFields{Amount: row.Amount, Money: row.Money, Method: consoleMigrationPaymentLabel(row.PaymentMethod),
				Provider: consoleMigrationPaymentLabel(row.PaymentProvider), CompletedAt: row.CompleteTime}})
	}
	includedTopUps := make(map[int]TopUp, len(topups))
	for _, row := range topups {
		includedTopUps[row.Id] = row
	}
	var orders []struct {
		SubscriptionOrder
		TopUpID int
	}
	if err := db.Table("subscription_orders AS orders").
		Select("orders.id, orders.user_id, orders.money, orders.create_time, orders.complete_time, orders.payment_method, orders.payment_provider, COALESCE(top_ups.id, 0) AS top_up_id").
		Joins("LEFT JOIN top_ups ON top_ups.trade_no = orders.trade_no AND top_ups.user_id = orders.user_id").
		Where("orders.user_id IN ? AND orders.create_time >= ? AND orders.create_time < ? AND orders.status = ? AND orders.trade_no NOT LIKE ?", ids, start, end, common.TopUpStatusSuccess, consoleMigrationPrefix+"%").
		Order("orders.id").Limit(ConsoleMigrationMaxEvents + 1).Find(&orders).Error; err != nil {
		return result, err
	}
	for _, row := range orders {
		if topup, exists := includedTopUps[row.TopUpID]; !exists || topup.UserId != row.UserId || topup.Money != row.Money {
			row.TopUpID = 0
		}
		result.Events = append(result.Events, ConsoleMigrationHistoryEvent{Kind: consoleMigrationOrder, ID: row.Id, UserID: row.UserId, At: row.CreateTime,
			Order: &ConsoleMigrationOrderFields{Money: row.Money, Method: consoleMigrationPaymentLabel(row.PaymentMethod),
				Provider: consoleMigrationPaymentLabel(row.PaymentProvider), CompletedAt: row.CompleteTime, TopUpID: row.TopUpID}})
	}
	if len(result.Events) > ConsoleMigrationMaxEvents {
		return result, ErrConsoleMigrationInvalid
	}
	for _, event := range result.Events {
		if !event.valid() {
			return result, ErrConsoleMigrationInvalid
		}
	}
	return result, nil
}

func (event ConsoleMigrationHistoryEvent) valid() bool {
	if event.ID <= 0 || event.UserID <= 0 || event.At <= 0 || event.At > common.GetTimestamp()+3600 ||
		event.SourceTokenID < 0 || event.SourceTokenID > math.MaxInt32 {
		return false
	}
	switch event.Kind {
	case consoleMigrationLog:
		row := event.Log
		if row == nil || event.ACU != nil || event.Order != nil || row.Quota < 0 || row.Quota > math.MaxInt32 || row.Input < 0 || row.Output < 0 ||
			row.Input > math.MaxInt32 || row.Output > math.MaxInt32-row.Input || row.Duration < 0 || row.Duration > math.MaxInt32 ||
			(row.Model != "" && !migrationIdentifier(row.Model, 128)) || (row.Group != "" && !migrationIdentifier(row.Group, 64)) ||
			(row.UserChargeCNY != "" && !migrationLogMoneyPattern.MatchString(row.UserChargeCNY)) {
			return false
		}
		switch row.Type {
		case LogTypeConsume:
			return row.Model != "" && len(row.Model) <= 64
		case LogTypeTopup, LogTypeError, LogTypeRefund, LogTypeLogin:
			return true
		}
	case consoleMigrationACU:
		row := event.ACU
		return row != nil && event.Log == nil && event.Order == nil && migrationIdentifier(row.Model, 128) &&
			(row.Provider == "" || migrationIdentifier(row.Provider, 128)) && (row.Channel == "" || migrationIdentifier(row.Channel, 128)) &&
			row.Input >= 0 && row.Input <= math.MaxInt32 && row.Output >= 0 && row.Output <= math.MaxInt32-row.Input && row.Cached >= 0 &&
			row.Cached <= math.MaxInt32 && row.Reasoning >= 0 && row.Reasoning <= math.MaxInt32 && row.Quota >= 0 && row.Quota <= math.MaxInt32 &&
			row.LogID >= 0 && row.LogAt >= 0 && row.LogAt <= common.GetTimestamp()+3600 && (row.LogID == 0) == (row.LogAt == 0) &&
			row.Duration >= 0 && row.Duration <= math.MaxInt32 && migrationMoneyPattern.MatchString(row.UserChargeCNY) && migrationMoneyPattern.MatchString(row.UserCostUSD)
	case consoleMigrationTopUp, consoleMigrationOrder:
		row := event.Order
		return row != nil && event.Log == nil && event.ACU == nil && event.SourceTokenID == 0 && row.Amount >= 0 && row.Money >= 0 && row.Money <= 1e10 &&
			row.CompletedAt >= 0 && row.CompletedAt <= common.GetTimestamp()+3600 && row.TopUpID >= 0 &&
			row.Provider == consoleMigrationPaymentLabel(row.Provider) && row.Method == consoleMigrationPaymentLabel(row.Method)
	}
	return false
}

type consoleMigrationLogWrite struct {
	event ConsoleMigrationEvent
	log   Log
}

func claimConsoleMigrationReceipt(tx *gorm.DB, receipt any) (bool, error) {
	if tx.Dialector.Name() == "mysql" {
		err := tx.Create(receipt).Error
		var duplicate *mysql.MySQLError
		if errors.Is(err, gorm.ErrDuplicatedKey) || (errors.As(err, &duplicate) && duplicate.Number == 1062) {
			return false, nil
		}
		return err == nil, err
	}
	insert := tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "key"}}, DoNothing: true}).Create(receipt)
	return insert.RowsAffected == 1, insert.Error
}

func writeConsoleMigrationLogs(tx *gorm.DB, writes []consoleMigrationLogWrite) error {
	for _, write := range writes {
		receipt := ConsoleMigrationLogReceipt{Key: write.event.Key, Digest: write.event.Digest, TargetUserID: write.event.TargetUserID}
		inserted, err := claimConsoleMigrationReceipt(tx, &receipt)
		if err != nil {
			return err
		}
		if inserted {
			if err := tx.Create(&write.log).Error; err != nil {
				return err
			}
			continue
		}
		var existing ConsoleMigrationLogReceipt
		if err := lockForUpdate(tx).Take(&existing, &ConsoleMigrationLogReceipt{Key: receipt.Key}).Error; err != nil {
			return err
		}
		if existing.Digest != receipt.Digest || existing.TargetUserID != receipt.TargetUserID {
			return ErrConsoleMigrationConflict
		}
	}
	return nil
}

func ImportConsoleMigrationHistory(ctx context.Context, pkg ConsoleMigrationHistory) (int, error) {
	if common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
		return 0, ErrConsoleMigrationUnsupported
	}
	if err := validateConsoleMigrationSource(ctx, pkg.ConsoleMigrationHeader); err != nil {
		return 0, err
	}
	if len(pkg.Events) > ConsoleMigrationMaxEvents || pkg.Events == nil {
		return 0, ErrConsoleMigrationInvalid
	}
	type historyKey struct {
		kind string
		id   int
	}
	byKey := make(map[historyKey]ConsoleMigrationHistoryEvent, len(pkg.Events))
	for _, event := range pkg.Events {
		key := historyKey{event.Kind, event.ID}
		if !event.valid() || byKey[key].ID != 0 {
			return 0, ErrConsoleMigrationInvalid
		}
		byKey[key] = event
	}
	for _, event := range pkg.Events {
		if event.Kind != consoleMigrationOrder || event.Order.TopUpID == 0 {
			continue
		}
		topup := byKey[historyKey{consoleMigrationTopUp, event.Order.TopUpID}]
		if topup.ID == 0 || topup.UserID != event.UserID || topup.Order.Money != event.Order.Money {
			return 0, ErrConsoleMigrationInvalid
		}
	}
	imported := 0
	err := DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		users := make(map[int]User)
		var writes []consoleMigrationLogWrite
		for _, event := range pkg.Events {
			user, exists := users[event.UserID]
			if !exists {
				var mapping ConsoleMigrationAccount
				if err := lockForUpdate(tx).Where("source = ? AND source_user_id = ?", pkg.Source, event.UserID).Take(&mapping).Error; err != nil {
					if errors.Is(err, gorm.ErrRecordNotFound) {
						return ErrConsoleMigrationConflict
					}
					return err
				}
				if err := lockForUpdate(tx).Select("id", "username", "role", "aff_code", "created_at").First(&user, mapping.TargetUserID).Error; err != nil || !mapping.matches(user) {
					return ErrConsoleMigrationConflict
				}
				users[event.UserID] = user
			}
			encoded, err := common.Marshal(event)
			if err != nil {
				return err
			}
			key := consoleMigrationEventKey(pkg.Source, event.Kind, event.ID)
			record := ConsoleMigrationEvent{Key: key, Source: pkg.Source, SourceUserID: event.UserID, SourceEventID: event.ID,
				Kind: event.Kind, Digest: fmt.Sprintf("%x", sha256.Sum256(encoded)), TargetUserID: user.Id}
			inserted, err := claimConsoleMigrationReceipt(tx, &record)
			if err != nil {
				return err
			}
			if !inserted {
				var existing ConsoleMigrationEvent
				if err := lockForUpdate(tx).Take(&existing, &ConsoleMigrationEvent{Key: key}).Error; err != nil {
					return err
				}
				if existing.Digest != record.Digest || existing.TargetUserID != user.Id {
					return ErrConsoleMigrationConflict
				}
				continue
			}
			log, err := event.restore(tx, pkg.Source, user, key)
			if err != nil {
				return err
			}
			if log != nil {
				writes = append(writes, consoleMigrationLogWrite{event: record, log: *log})
			}
			imported++
		}
		if len(writes) == 0 {
			return nil
		}
		if LOG_DB == DB {
			return writeConsoleMigrationLogs(tx, writes)
		}
		return LOG_DB.WithContext(ctx).Transaction(func(logTx *gorm.DB) error {
			return writeConsoleMigrationLogs(logTx, writes)
		})
	})
	if err != nil {
		return 0, err
	}
	return imported, nil
}

func (event ConsoleMigrationHistoryEvent) restore(tx *gorm.DB, source string, user User, key string) (*Log, error) {
	requestID := consoleMigrationPrefix + key[:64-len(consoleMigrationPrefix)]
	tokenLabel := ""
	if event.SourceTokenID != 0 {
		tokenLabel = fmt.Sprintf("Historical Key %s:%d", source, event.SourceTokenID)
	} else if event.Kind == consoleMigrationACU || (event.Log != nil && event.Log.Type == LogTypeConsume) {
		tokenLabel = "Historical call"
	}
	switch event.Kind {
	case consoleMigrationLog:
		row := event.Log
		if row.Type == LogTypeConsume {
			group := row.Group
			if group == "" {
				group = "migration"
			}
			quota := QuotaData{UserID: user.Id, Username: user.Username, ModelName: row.Model, CreatedAt: event.At - event.At%3600,
				UseGroup: group, NodeName: consoleMigrationPrefix + source, Count: 1, Quota: row.Quota, TokenUsed: row.Input + row.Output}
			if err := tx.Create(&quota).Error; err != nil {
				return nil, err
			}
		}
		other := map[string]any{"migration_history": true}
		if row.UserChargeCNY != "" {
			other["user_charge_cny"] = row.UserChargeCNY
		}
		content := ""
		if row.Type == LogTypeLogin {
			content = "Successful login (imported)"
		}
		return &Log{UserId: user.Id, Username: user.Username, TokenName: tokenLabel, Type: row.Type, CreatedAt: event.At, ModelName: row.Model, Quota: row.Quota,
			PromptTokens: row.Input, CompletionTokens: row.Output, Group: row.Group, UseTime: row.Duration, IsStream: row.Stream,
			RequestId: requestID, Content: content, Other: common.MapToJsonStr(other)}, nil
	case consoleMigrationACU:
		row := event.ACU
		finalized := ACUUsageFinalize{ReportIdempotencyKey: consoleMigrationPrefix + key, LogicalRequestId: consoleMigrationPrefix + key, PayloadHash: key,
			UserId: user.Id, LogId: requestID, Status: ACUFinalizeStatusFinalized, ActualModel: row.Model, Provider: row.Provider, Channel: row.Channel,
			InputTokens: row.Input, OutputTokens: row.Output, CachedInputTokens: row.Cached, ReasoningTokens: row.Reasoning, FinalQuota: row.Quota,
			UserChargeCny: row.UserChargeCNY, FinalUserCostUsd: row.UserCostUSD, JudgeCostUsd: "0", ProviderCostUsd: "0", FailedBilledCostUsd: "0",
			CounterfactualQualityCeilingCostCny: "0", CostBreakdownJson: "{}", CreatedAt: event.At, UpdatedAt: event.At}
		if err := tx.Create(&finalized).Error; err != nil {
			return nil, err
		}
		loggedAt := event.At
		if row.LogAt != 0 {
			loggedAt = row.LogAt
		}
		other := common.MapToJsonStr(map[string]any{"migration_history": true, "source_log_id": row.LogID, "acu_billing_status": ACUFinalizeStatusFinalized,
			"user_charge_cny": row.UserChargeCNY, "cached_input_tokens": row.Cached, "reasoning_tokens": row.Reasoning})
		return &Log{UserId: user.Id, Username: user.Username, TokenName: tokenLabel, Type: LogTypeConsume, CreatedAt: loggedAt, ModelName: row.Model,
			Quota: row.Quota, PromptTokens: int(row.Input), CompletionTokens: int(row.Output), Group: "acu-auto", UseTime: row.Duration,
			IsStream: row.Stream, RequestId: requestID, Other: other}, nil
	case consoleMigrationTopUp:
		row := event.Order
		return nil, tx.Create(&TopUp{UserId: user.Id, Amount: row.Amount, Money: row.Money, TradeNo: consoleMigrationPrefix + key,
			Status: common.TopUpStatusSuccess, PaymentMethod: row.Method, PaymentProvider: row.Provider, CreateTime: event.At, CompleteTime: row.CompletedAt}).Error
	case consoleMigrationOrder:
		row := event.Order
		tradeNo := consoleMigrationPrefix + key
		if row.TopUpID > 0 {
			tradeNo = consoleMigrationPrefix + consoleMigrationEventKey(source, consoleMigrationTopUp, row.TopUpID)
		}
		return nil, tx.Create(&SubscriptionOrder{UserId: user.Id, Money: row.Money, TradeNo: tradeNo, Status: common.TopUpStatusSuccess,
			PaymentMethod: row.Method, PaymentProvider: row.Provider, CreateTime: event.At, CompleteTime: row.CompletedAt}).Error
	}
	return nil, ErrConsoleMigrationInvalid
}

func IsConsoleMigrationTrade(tradeNo string) bool {
	return strings.HasPrefix(tradeNo, consoleMigrationPrefix)
}
