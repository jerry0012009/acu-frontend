package model

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestConsoleMigrationRejectsAmbiguousAccountSnapshots(t *testing.T) {
	for _, input := range []string{
		`{"id":2,"enabled":false}`,
		`{"id":2,"quota":0}`,
		`{"id":2,"quota":null,"enabled":false}`,
		`{"id":2,"quota":0,"QuOtA":7,"enabled":false}`,
	} {
		var user ConsoleMigrationUser
		assert.Error(t, common.DecodeStrictJson(strings.NewReader(input), &user))
	}
	var user ConsoleMigrationUser
	require.NoError(t, common.DecodeStrictJson(strings.NewReader(`{"id":2,"quota":0,"enabled":false}`), &user))
	assert.Equal(t, ConsoleMigrationUser{ID: 2}, user)
}

func TestConsoleMigrationRejectsFoldedFieldsAtAnyDepth(t *testing.T) {
	for _, input := range []string{
		`{"source":"first","ſource":"second","events":[]}`,
		`{"source":"first","events":[{"id":2,"ID":4}]}`,
		`{"source":"first","events":[{"id":2,"order":{"money":1,"MONEY":2}}]}`,
	} {
		var history ConsoleMigrationHistory
		assert.ErrorContains(t, common.DecodeStrictJson(strings.NewReader(input), &history), "duplicate JSON field")
	}
}

func TestConsoleMigrationHistoryOverTenThousandEvents(t *testing.T) {
	ctx := context.Background()
	source := newMigrationTestInstance(t, true)
	target := newMigrationTestInstance(t, true)
	source.activate(t)
	const historyAt = 1700000100
	const eventCount = 10001
	require.NoError(t, DB.Create(&User{Id: 2, Username: "source-user", Status: common.UserStatusEnabled}).Error)
	logs := make([]Log, eventCount)
	for index := range logs {
		logs[index] = Log{UserId: 2, CreatedAt: historyAt, Type: LogTypeLogin}
	}
	require.NoError(t, LOG_DB.CreateInBatches(logs, 100).Error)
	accounts, err := ExportConsoleMigrationUsers(ctx, []int{2})
	require.NoError(t, err)
	history, err := ExportConsoleMigrationHistory(ctx, []int{2}, historyAt, historyAt+1)
	require.NoError(t, err)
	require.Len(t, history.Events, eventCount)
	encoded, err := common.Marshal(history)
	require.NoError(t, err)
	require.LessOrEqual(t, len(encoded), ConsoleMigrationMaxBytes)
	target.activate(t)
	require.NoError(t, DB.Create(&User{Id: 9, Username: "target-user", Quota: 40, Role: common.RoleCommonUser}).Error)
	_, err = ImportConsoleMigrationUsers(ctx, accounts, []ConsoleMigrationUserTarget{{SourceUserID: 2, TargetUserID: 9, Mode: "merge", Balance: "keep"}})
	require.NoError(t, err)
	imported, err := ImportConsoleMigrationHistory(ctx, history)
	require.NoError(t, err)
	assert.Equal(t, eventCount, imported)
	var count int64
	require.NoError(t, LOG_DB.Model(&Log{}).Where("user_id = ? AND type = ?", 9, LogTypeLogin).Count(&count).Error)
	assert.EqualValues(t, eventCount, count)
}

func TestConsoleMigrationRejectsCrossAccountPaymentReference(t *testing.T) {
	instance := newMigrationTestInstance(t, true)
	instance.activate(t)
	history := ConsoleMigrationHistory{ConsoleMigrationHeader{1, strings.Repeat("a", 32), 500000}, []ConsoleMigrationHistoryEvent{
		{ID: 10, UserID: 2, At: 1700000000, Kind: consoleMigrationTopUp, Order: &ConsoleMigrationOrderFields{Amount: 1, Money: 2.5}},
		{ID: 11, UserID: 3, At: 1700000000, Kind: consoleMigrationOrder, Order: &ConsoleMigrationOrderFields{TopUpID: 10, Money: 2.5}},
	}}
	_, err := ImportConsoleMigrationHistory(context.Background(), history)
	require.ErrorIs(t, err, ErrConsoleMigrationInvalid)
	history.Events[1].UserID = 2
	history.Events[1].Order.Money = 3
	_, err = ImportConsoleMigrationHistory(context.Background(), history)
	require.ErrorIs(t, err, ErrConsoleMigrationInvalid)
	history.Events = history.Events[1:]
	_, err = ImportConsoleMigrationHistory(context.Background(), history)
	require.ErrorIs(t, err, ErrConsoleMigrationInvalid)
}

func TestConsoleMigrationExplicitTargetPreservesWalletAndHistoryOwnership(t *testing.T) {
	instance := newMigrationTestInstance(t, true)
	instance.activate(t)
	ctx := context.Background()
	require.NoError(t, DB.Create(&[]User{
		{Id: 525, Username: "history-target", AffCode: "fixture-target", Role: common.RoleCommonUser, Quota: 250, UsedQuota: 30, RequestCount: 4},
		{Id: 526, Username: "other-target", AffCode: "fixture-other", Role: common.RoleCommonUser, Quota: 900},
	}).Error)
	target, err := GetConsoleMigrationHistoryTarget(ctx, 525)
	require.NoError(t, err)
	assert.Equal(t, "history-target", target.Username)
	other, err := GetConsoleMigrationHistoryTarget(ctx, 526)
	require.NoError(t, err)
	history := ConsoleMigrationHistory{ConsoleMigrationHeader{1, strings.Repeat("a", 32), 500000}, []ConsoleMigrationHistoryEvent{
		{Kind: consoleMigrationACU, ID: 11, UserID: 525, At: 1700000100, SourceTokenID: 8, ACU: &ConsoleMigrationACUFields{Model: "fixture", Quota: 70, UserChargeCNY: "0.01", UserCostUSD: "0.01"}},
		{Kind: consoleMigrationLog, ID: 12, UserID: 525, At: 1700000101, Log: &ConsoleMigrationLogFields{Type: LogTypeConsume, Model: "fixture", Quota: 20}},
		{Kind: consoleMigrationLog, ID: 13, UserID: 525, At: 1700000102, Log: &ConsoleMigrationLogFields{Type: LogTypeError, Model: "fixture"}},
	}}
	_, err = ImportConsoleMigrationHistory(ctx, history)
	require.ErrorIs(t, err, ErrConsoleMigrationConflict)
	for _, expected := range []int{3, 0} {
		imported, err := ImportConsoleMigrationHistoryToTarget(ctx, history, target)
		require.NoError(t, err)
		assert.Equal(t, expected, imported)
	}
	_, err = ImportConsoleMigrationHistoryToTarget(ctx, history, other)
	require.ErrorIs(t, err, ErrConsoleMigrationConflict)
	changed := history
	changed.Events = append([]ConsoleMigrationHistoryEvent(nil), history.Events...)
	changed.Events[0].UserID = 527
	changed.Events = changed.Events[:1]
	_, err = ImportConsoleMigrationHistoryToTarget(ctx, changed, target)
	require.ErrorIs(t, err, ErrConsoleMigrationConflict)
	changed.Events[0].ID = 14
	_, err = ImportConsoleMigrationHistoryToTarget(ctx, changed, other)
	require.NoError(t, err)
	changed.Events[0].UserID = 525
	changed.Events[0].ID = 15
	_, err = ImportConsoleMigrationHistoryToTarget(ctx, changed, other)
	require.ErrorIs(t, err, ErrConsoleMigrationConflict)

	var mappings int64
	require.NoError(t, DB.Model(&ConsoleMigrationAccount{}).Count(&mappings).Error)
	assert.Zero(t, mappings)
	var logs []Log
	require.NoError(t, LOG_DB.Where("user_id = ?", target.ID).Order("id").Find(&logs).Error)
	require.Len(t, logs, 3)
	assert.Zero(t, logs[0].TokenId)
	assert.Equal(t, LogTypeError, logs[2].Type)
	var user User
	require.NoError(t, DB.First(&user, target.ID).Error)
	assert.Equal(t, 250, user.Quota)
	assert.Equal(t, 120, user.UsedQuota)
	assert.Equal(t, 6, user.RequestCount)

	accounts := ConsoleMigrationUsers{history.ConsoleMigrationHeader, []ConsoleMigrationUser{{ID: 525, Enabled: true}}}
	_, err = ImportConsoleMigrationUsers(ctx, accounts, []ConsoleMigrationUserTarget{{SourceUserID: 525, TargetUserID: 526, Mode: "merge", Balance: "keep"}})
	require.ErrorIs(t, err, ErrConsoleMigrationConflict)
	_, err = ImportConsoleMigrationUsers(ctx, accounts, []ConsoleMigrationUserTarget{{SourceUserID: 525, TargetUserID: 525, Mode: "merge", Balance: "keep"}})
	require.NoError(t, err)
	imported, err := ImportConsoleMigrationHistory(ctx, history)
	require.NoError(t, err)
	assert.Zero(t, imported)
}

func TestConsoleMigrationExplicitTargetRejectsStaleConfirmationAndNonCallHistory(t *testing.T) {
	instance := newMigrationTestInstance(t, true)
	instance.activate(t)
	ctx := context.Background()
	require.NoError(t, DB.Create(&User{Id: 525, Username: "before-rename", Role: common.RoleCommonUser}).Error)
	target, err := GetConsoleMigrationHistoryTarget(ctx, 525)
	require.NoError(t, err)
	history := ConsoleMigrationHistory{ConsoleMigrationHeader{1, strings.Repeat("a", 32), 500000}, []ConsoleMigrationHistoryEvent{
		{Kind: consoleMigrationLog, ID: 1, UserID: 14, At: 1700000100, Log: &ConsoleMigrationLogFields{Type: LogTypeError}},
	}}
	require.NoError(t, DB.Model(&User{}).Where("id = ?", 525).UpdateColumn("username", "after-rename").Error)
	_, err = ImportConsoleMigrationHistoryToTarget(ctx, history, target)
	require.ErrorIs(t, err, ErrConsoleMigrationConflict)
	target, err = GetConsoleMigrationHistoryTarget(ctx, 525)
	require.NoError(t, err)
	history.Events[0].Log.Type = LogTypeTopup
	_, err = ImportConsoleMigrationHistoryToTarget(ctx, history, target)
	require.ErrorIs(t, err, ErrConsoleMigrationInvalid)
	var count int64
	require.NoError(t, LOG_DB.Model(&Log{}).Count(&count).Error)
	assert.Zero(t, count)
}

func TestConsoleMigrationOrderReplayFillsWiderHistoryWindow(t *testing.T) {
	ctx := context.Background()
	source := newMigrationTestInstance(t, true)
	target := newMigrationTestInstance(t, true)
	source.activate(t)
	const purchaseAt = 1700000100
	const settledTrade = "fixture-native-subscription"
	require.NoError(t, DB.Create(&User{Id: 2, Username: "source-user", Quota: 90, Status: common.UserStatusEnabled}).Error)
	require.NoError(t, DB.Create(&SubscriptionOrder{UserId: 2, Money: 7.5, CreateTime: purchaseAt, CompleteTime: purchaseAt + 60,
		TradeNo: settledTrade, PaymentProvider: "stripe", Status: common.TopUpStatusSuccess}).Error)
	require.NoError(t, DB.Create(&TopUp{UserId: 2, Amount: 1, Money: 7.5, CreateTime: purchaseAt + 60, CompleteTime: purchaseAt + 60,
		TradeNo: settledTrade, PaymentProvider: "stripe", Status: common.TopUpStatusSuccess}).Error)
	account, err := ExportConsoleMigrationUsers(ctx, []int{2})
	require.NoError(t, err)
	narrow, err := ExportConsoleMigrationHistory(ctx, []int{2}, purchaseAt, purchaseAt+30)
	require.NoError(t, err)
	wide, err := ExportConsoleMigrationHistory(ctx, []int{2}, purchaseAt, purchaseAt+120)
	require.NoError(t, err)
	require.Len(t, narrow.Events, 1)
	require.Len(t, wide.Events, 2)
	assert.Equal(t, narrow.Events[0], wide.Events[1])
	target.activate(t)
	require.NoError(t, DB.Create(&User{Id: 9, Username: "target-user", Quota: 40, Role: common.RoleCommonUser}).Error)
	_, err = ImportConsoleMigrationUsers(ctx, account, []ConsoleMigrationUserTarget{{SourceUserID: 2, TargetUserID: 9, Mode: "merge", Balance: "keep"}})
	require.NoError(t, err)
	for index, pkg := range []ConsoleMigrationHistory{narrow, wide, wide} {
		imported, err := ImportConsoleMigrationHistory(ctx, pkg)
		require.NoError(t, err)
		assert.Equal(t, []int{1, 1, 0}[index], imported)
	}
	var order SubscriptionOrder
	require.NoError(t, DB.Where("user_id = ?", 9).Take(&order).Error)
	topups, total, err := GetUserTopUps(9, &common.PageInfo{Page: 1, PageSize: 10})
	require.NoError(t, err)
	require.EqualValues(t, 1, total)
	require.Len(t, topups, 1)
	assert.NotEqual(t, order.TradeNo, topups[0].TradeNo)
	assert.Equal(t, order.Money, topups[0].Money)
	assert.ErrorIs(t, CompleteSubscriptionOrder(order.TradeNo, "", "", ""), ErrSubscriptionOrderNotFound)
	assert.ErrorIs(t, ManualCompleteTopUp(topups[0].TradeNo, ""), ErrTopUpNotFound)
	var user User
	require.NoError(t, DB.First(&user, 9).Error)
	assert.Equal(t, 40, user.Quota)
}

func TestConsoleMigrationRenameRejectsAnotherUsersLoginEmail(t *testing.T) {
	instance := newMigrationTestInstance(t, false)
	instance.activate(t)
	hash, err := common.Password2Hash("LocalPassword!2329")
	require.NoError(t, err)
	require.NoError(t, DB.Create(&[]User{
		{Id: 2, Username: "fixture-rename", AffCode: "fixture-source", Password: hash, Status: common.UserStatusEnabled},
		{Id: 3, Username: "fixture-email", AffCode: "fixture-email", Email: "login@example.test", Password: hash, Status: common.UserStatusEnabled},
	}).Error)
	user := User{Id: 2, Username: "Login@example.test"}
	assert.ErrorIs(t, user.Edit(false), ErrEmailAlreadyTaken)
	for id, name := range map[int]string{2: "fixture-rename", 3: "login@example.test"} {
		login := User{Username: name, Password: "LocalPassword!2329"}
		require.NoError(t, login.ValidateAndFill())
		assert.Equal(t, id, login.Id)
	}
}

type migrationTestInstance struct {
	primary *gorm.DB
	logs    *gorm.DB
}

func newMigrationTestInstance(t *testing.T, detachedLogs bool) migrationTestInstance {
	t.Helper()
	open := func(file string) *gorm.DB {
		db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), file)), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
		require.NoError(t, err)
		sqlDB, err := db.DB()
		require.NoError(t, err)
		t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
		return db
	}
	primary := open("console.db")
	logs := primary
	if detachedLogs {
		logs = open("logs.db")
	}
	require.NoError(t, primary.AutoMigrate(&User{}, &Channel{}, &Token{}, &TopUp{}, &SubscriptionOrder{}, &ACUUsageFinalize{}, &QuotaData{},
		&ConsoleMigrationIdentity{}, &ConsoleMigrationAccount{}, &ConsoleMigrationEvent{}))
	require.NoError(t, logs.AutoMigrate(&Log{}, &ConsoleMigrationLogReceipt{}))
	return migrationTestInstance{primary, logs}
}

func (instance migrationTestInstance) activate(t *testing.T) {
	t.Helper()
	previousDB, previousLogDB := DB, LOG_DB
	previousMain, previousLog := common.MainDatabaseType(), common.LogDatabaseType()
	previousPassword, previousRedis, previousQuota := common.PasswordLoginEnabled, common.RedisEnabled, common.QuotaPerUnit
	previousGroup := logGroupCol
	t.Cleanup(func() {
		DB, LOG_DB = previousDB, previousLogDB
		common.SetMainDatabaseType(previousMain)
		common.SetLogDatabaseType(previousLog)
		common.PasswordLoginEnabled, common.RedisEnabled, common.QuotaPerUnit = previousPassword, previousRedis, previousQuota
		logGroupCol = previousGroup
	})
	DB, LOG_DB = instance.primary, instance.logs
	common.SetMainDatabaseType(common.DatabaseTypeSQLite)
	common.SetLogDatabaseType(common.DatabaseTypeSQLite)
	common.PasswordLoginEnabled, common.RedisEnabled, common.QuotaPerUnit = true, false, 500000
	logGroupCol = "`group`"
}

func TestConsoleMigrationCreatesUsableAccountAndRestoresHistoryOnce(t *testing.T) {
	ctx := context.Background()
	source := newMigrationTestInstance(t, true)
	target := newMigrationTestInstance(t, true)
	source.activate(t)
	old := time.Now().AddDate(0, 0, -45).Truncate(time.Hour).Unix()
	const secret = "fixture-secret-do-not-export"
	require.NoError(t, DB.Create(&User{Id: 7, Username: "source-user", Password: secret, AffCode: "source-aff", Quota: 1000}).Error)
	require.NoError(t, DB.Create(&[]Token{{Id: 11, UserId: 7, Key: secret, Name: secret}, {Id: 12, UserId: 7, Key: secret + "-acu", Name: secret}}).Error)
	require.NoError(t, LOG_DB.Create(&[]Log{
		{Id: 10, UserId: 7, TokenId: 11, TokenName: secret, CreatedAt: old + 10, Type: LogTypeConsume, ModelName: "synthetic-ordinary", PromptTokens: 11, CompletionTokens: 3, Quota: 120, Group: "default", Content: secret, Ip: "192.0.2.4", Other: `{"prompt":"fixture-secret-do-not-export","user_charge_cny":0.1234567890123456789}`},
		{Id: 11, UserId: 7, TokenId: 12, TokenName: secret, CreatedAt: old - 1, Type: LogTypeConsume, ModelName: "synthetic-acu", RequestId: "synthetic-request", Quota: 90, Other: `{"acu_billing_status":"finalized"}`},
		{Id: 12, UserId: 7, CreatedAt: old + 30, Type: LogTypeRefund, ModelName: "synthetic-ordinary", Quota: 25, Content: secret},
		{Id: 13, UserId: 7, CreatedAt: old + 40, Type: LogTypeLogin, Content: secret, Ip: "192.0.2.4"},
		{Id: 14, UserId: 7, CreatedAt: old + 50, Type: LogTypeTopup, Content: secret},
		{Id: 15, UserId: 7, CreatedAt: old + 60, Type: LogTypeConsume, ModelName: "synthetic-pending", Other: `{"acu_pending_finalize":true}`},
	}).Error)
	require.NoError(t, DB.Create(&ACUUsageFinalize{UserId: 7, TokenId: 12, LogId: "synthetic-request", ReportIdempotencyKey: "synthetic-settlement", LogicalRequestId: "synthetic-logical", ActualModel: "synthetic-acu", Provider: "synthetic", Channel: "local",
		CreatedAt: old + 20, InputTokens: 17, OutputTokens: 13, CachedInputTokens: 3, FinalQuota: 90, UserChargeCny: "0.08", FinalUserCostUsd: "0.01", Status: ACUFinalizeStatusFinalized, CostBreakdownJson: secret}).Error)
	require.NoError(t, DB.Create(&TopUp{UserId: 7, Amount: 2, Money: 3.75, TradeNo: secret, PaymentMethod: "stripe", PaymentProvider: "stripe", Status: common.TopUpStatusSuccess, CreateTime: old + 45, CompleteTime: old + 55}).Error)
	require.NoError(t, DB.Create(&SubscriptionOrder{UserId: 7, Money: 3.75, TradeNo: secret, ProviderPayload: secret, Status: common.TopUpStatusSuccess, CreateTime: old + 45, CompleteTime: old + 55}).Error)

	accounts, err := ExportConsoleMigrationUsers(ctx, []int{7})
	require.NoError(t, err)
	history, err := ExportConsoleMigrationHistory(ctx, []int{7}, old, old+3600)
	require.NoError(t, err)
	require.Len(t, history.Events, 7)
	require.Equal(t, accounts.Source, history.Source)
	for _, pkg := range []any{accounts, history} {
		encoded, err := common.Marshal(pkg)
		require.NoError(t, err)
		assert.NotContains(t, string(encoded), secret)
		assert.NotContains(t, string(encoded), "192.0.2.4")
		assert.NotContains(t, string(encoded), "synthetic-request")
	}

	target.activate(t)
	require.NoError(t, DB.Create(&User{Id: 7, Username: "source-user", AffCode: "target-aff", Quota: 300}).Error)
	otherKey := Token{Id: 12, UserId: 7, Key: "fixture-target-only", Name: "Target account key"}
	require.NoError(t, DB.Create(&otherKey).Error)
	targets := []ConsoleMigrationUserTarget{{SourceUserID: 7, TargetUserID: 41, Username: "target-user", Password: "LocalPassword!2329", Mode: "create", Balance: "copy"}}
	first, err := ImportConsoleMigrationUsers(ctx, accounts, targets)
	require.NoError(t, err)
	require.Equal(t, 41, first[0].TargetUserID)
	account := User{Username: "target-user", Password: "LocalPassword!2329"}
	require.NoError(t, account.ValidateAndFill())
	assert.Equal(t, 1000, account.Quota)
	assert.Equal(t, common.RoleCommonUser, account.Role)
	assert.Equal(t, "default", account.Group)

	_, err = ImportConsoleMigrationUsers(ctx, accounts, targets)
	require.NoError(t, err)
	count, err := ImportConsoleMigrationHistory(ctx, history)
	require.NoError(t, err)
	assert.Equal(t, 7, count)
	count, err = ImportConsoleMigrationHistory(ctx, history)
	require.NoError(t, err)
	assert.Zero(t, count)

	var saved User
	require.NoError(t, DB.First(&saved, 41).Error)
	saved.Username = "renamed-target"
	require.NoError(t, saved.Edit(false))
	require.NoError(t, DB.First(&saved, 41).Error)
	assert.Equal(t, 1000, saved.Quota)
	var untouched User
	require.NoError(t, DB.First(&untouched, 7).Error)
	assert.Equal(t, 300, untouched.Quota)

	userData, err := GetQuotaDataByUsername("renamed-target", old, old+3600)
	require.NoError(t, err)
	require.Len(t, userData, 2)
	assert.Equal(t, QuotaData{UserID: 41, Username: "renamed-target", ModelName: "synthetic-ordinary", CreatedAt: old, Quota: 120, Count: 1, TokenUsed: 14}, *userData[0])
	assert.Equal(t, QuotaData{UserID: 41, Username: "renamed-target", ModelName: "synthetic-acu", CreatedAt: old, Quota: 90, Count: 1, TokenUsed: 30}, *userData[1])
	admin, err := GetQuotaDataGroupByUser(old, old+3600)
	require.NoError(t, err)
	require.Len(t, admin, 2)
	assert.Equal(t, "renamed-target", admin[0].Username)
	assert.Equal(t, "renamed-target", admin[1].Username)
	flow, err := GetFlowQuotaData(old, old+3600, "renamed-target", 0, common.RoleRootUser)
	require.NoError(t, err)
	require.Len(t, flow, 2)
	for _, row := range flow {
		assert.Zero(t, row.TokenID)
		assert.Equal(t, fmt.Sprintf("Historical Key %s:%d", history.Source, map[string]int{"synthetic-ordinary": 11, "synthetic-acu": 12}[row.ModelName]), row.TokenName)
	}
	var tokens []Token
	require.NoError(t, DB.Find(&tokens).Error)
	assert.Equal(t, []Token{otherKey}, tokens)
	for tokenID, modelName := range map[int]string{11: "synthetic-ordinary", 12: "synthetic-acu"} {
		label := fmt.Sprintf("Historical Key %s:%d", history.Source, tokenID)
		logs, total, err := GetUserLogs(41, LogTypeConsume, 0, 0, "", label, 0, 10, "", "", "")
		require.NoError(t, err)
		require.EqualValues(t, 1, total)
		require.Len(t, logs, 1)
		assert.Equal(t, modelName, logs[0].ModelName)
		assert.Equal(t, label, logs[0].TokenName)
		assert.Zero(t, logs[0].TokenId)
	}

	var rows []Log
	require.NoError(t, LOG_DB.Where("user_id = ?", 41).Order("type, created_at").Find(&rows).Error)
	require.Len(t, rows, 5)
	assert.Equal(t, old-1, rows[1].CreatedAt)
	assert.Equal(t, 25, rows[3].Quota)
	assert.Equal(t, LogTypeRefund, rows[3].Type)
	stat, err := SumUsedQuota(LogTypeConsume, old-10, old+3600, "", "renamed-target", "", 0, "")
	require.NoError(t, err)
	assert.Equal(t, "0.2034567890123456789", stat.UserChargeCNY)
	topups, total, err := GetUserTopUps(41, &common.PageInfo{Page: 1, PageSize: 10})
	require.NoError(t, err)
	require.EqualValues(t, 1, total)
	assert.Equal(t, 3.75, topups[0].Money)
	assert.ErrorIs(t, ManualCompleteTopUp(topups[0].TradeNo, ""), ErrTopUpNotFound)
	assert.ErrorIs(t, CompleteSubscriptionOrder(topups[0].TradeNo, "", "stripe", ""), ErrSubscriptionOrderNotFound)
}

func TestConsoleMigrationSameWindowReportsAcrossSources(t *testing.T) {
	ctx := context.Background()
	const hour = 1700002800
	const sourceUser = 7
	const targetUser = 41
	const tokenID = 12
	previousFX := operation_setting.USDExchangeRate
	t.Cleanup(func() { operation_setting.USDExchangeRate = previousFX })
	type snapshot struct {
		accounts ConsoleMigrationUsers
		history  ConsoleMigrationHistory
		overview ACUAccountOverview
	}
	var sources []snapshot
	for _, sourceFX := range []float64{5, 8} {
		newMigrationTestInstance(t, true).activate(t)
		operation_setting.USDExchangeRate = sourceFX
		require.NoError(t, DB.Create(&User{Id: sourceUser, Username: "source-user", Quota: 90}).Error)
		require.NoError(t, DB.Create(&Token{Id: tokenID, UserId: sourceUser, Key: "source-key", Name: "source name"}).Error)
		require.NoError(t, DB.Create(&QuotaData{UserID: sourceUser, TokenID: tokenID, CreatedAt: hour, ModelName: "relay", UseGroup: "default", Count: 1, Quota: 50000, TokenUsed: 13}).Error)
		require.NoError(t, DB.Create(&ACUUsageFinalize{UserId: sourceUser, TokenId: tokenID, LogId: "source-request", ReportIdempotencyKey: "source-settlement",
			ActualModel: "acu-alias", CreatedAt: hour + 20, InputTokens: 4, OutputTokens: 3, FinalQuota: 20, UserChargeCny: "0", FinalUserCostUsd: "0",
			Status: ACUFinalizeStatusFinalized}).Error)
		require.NoError(t, LOG_DB.Create(&[]Log{
			{UserId: sourceUser, TokenId: tokenID, CreatedAt: hour + 10, Type: LogTypeConsume, ModelName: "relay", PromptTokens: 8, CompletionTokens: 5, Quota: 50000, Group: "default"},
			{UserId: sourceUser, TokenId: tokenID, CreatedAt: hour + 20, Type: LogTypeConsume, ModelName: "acu-alias", PromptTokens: 4, CompletionTokens: 3, Quota: 20,
				RequestId: "source-request", Other: `{"acu_billing_status":"finalized","user_charge_cny":"0","acu_cost_breakdown":{"canonical_model":"acu-canonical","retail_reference_amount_cny":0.3141592653589793238,"retail_reference_type":"official","retail_reference_source":"vendor","diagnostic":"sk-privatefixture123"}}`},
			{UserId: sourceUser, CreatedAt: hour + 30, Type: LogTypeRefund, ModelName: "relay", Quota: 25},
			{UserId: sourceUser, CreatedAt: hour + 40, Type: LogTypeConsume, ModelName: "acu-pending", Other: `{"acu_billing_status":"pending"}`},
		}).Error)
		require.NoError(t, DB.Create(&TopUp{UserId: sourceUser, Amount: 2, Money: 3.75, TradeNo: "source-payment", Status: common.TopUpStatusSuccess, CreateTime: hour + 40}).Error)
		accounts, err := ExportConsoleMigrationUsers(ctx, []int{sourceUser})
		require.NoError(t, err)
		history, err := ExportConsoleMigrationHistory(ctx, []int{sourceUser}, hour, hour+3599)
		require.NoError(t, err)
		encoded, err := common.Marshal(history)
		require.NoError(t, err)
		assert.NotContains(t, string(encoded), "sk-privatefixture123")
		require.NoError(t, common.DecodeStrictJson(strings.NewReader(string(encoded)), &history))
		overview, err := GetACUAccountOverview(ctx, sourceUser, hour, hour+3599)
		require.NoError(t, err)
		assert.Equal(t, "0.3141592653589793238", overview.Comparison.ReferenceCNY)
		assert.Equal(t, "acu-canonical", overview.Models[1].Model)
		daily, err := GetQuotaDataByUserId(sourceUser, hour, hour+3599)
		require.NoError(t, err)
		require.Len(t, daily, 2)
		assert.Equal(t, 50020, daily[0].Quota+daily[1].Quota)
		flow, err := GetFlowQuotaData(hour, hour+3599, "", sourceUser, common.RoleCommonUser)
		require.NoError(t, err)
		require.Len(t, flow, 2)
		assert.Equal(t, "source name", flow[0].TokenName)
		assert.Equal(t, "source name", flow[1].TokenName)
		sources = append(sources, snapshot{accounts, history, overview})
	}
	newMigrationTestInstance(t, true).activate(t)
	operation_setting.USDExchangeRate = 7
	require.NoError(t, DB.Create(&User{Id: targetUser, Username: "target-user", Quota: 50}).Error)
	require.NoError(t, DB.Create(&Token{Id: tokenID, UserId: targetUser, Key: "target-key", Name: "target name"}).Error)
	for index, src := range sources {
		_, err := ImportConsoleMigrationUsers(ctx, src.accounts, []ConsoleMigrationUserTarget{{SourceUserID: sourceUser, TargetUserID: targetUser, Mode: "merge", Balance: "keep"}})
		require.NoError(t, err)
		for _, want := range []int{4, 0} {
			count, err := ImportConsoleMigrationHistory(ctx, src.history)
			require.NoError(t, err)
			assert.Equal(t, want, count)
		}
		if index == 0 {
			overview, err := GetACUAccountOverview(ctx, targetUser, hour, hour+3599)
			require.NoError(t, err)
			assert.Equal(t, src.overview, overview)
			require.NoError(t, DB.Model(&QuotaData{}).Where("user_id = ?", targetUser).Update("historical_token_name", nil).Error)
			require.NoError(t, DB.Model(&ACUUsageFinalize{}).Where("user_id = ?", targetUser).Update("historical_token_name", nil).Error)
			require.NoError(t, DB.Model(&ConsoleMigrationEvent{}).Where("target_user_id = ?", targetUser).Update("flow_attributed", nil).Error)
			flow, err := GetFlowQuotaData(hour, hour+3599, "", targetUser, common.RoleCommonUser)
			require.NoError(t, err)
			require.Len(t, flow, 2)
			assert.Empty(t, flow[0].TokenName)
			assert.Empty(t, flow[1].TokenName)
			for range 2 {
				count, err := ImportConsoleMigrationHistory(ctx, src.history)
				require.NoError(t, err)
				assert.Zero(t, count)
			}
		}
	}
	require.NoError(t, DB.Create(&QuotaData{UserID: targetUser, TokenID: tokenID, CreatedAt: hour, ModelName: "relay", UseGroup: "default", Count: 1, Quota: 3, TokenUsed: 2}).Error)
	require.NoError(t, LOG_DB.Create(&Log{UserId: targetUser, TokenId: tokenID, CreatedAt: hour + 55, Type: LogTypeConsume, ModelName: "relay", Quota: 3, PromptTokens: 2, TokenName: "target name", Other: `{"user_charge_cny":"0.1"}`}).Error)
	for _, role := range []int{common.RoleCommonUser, common.RoleAdminUser, common.RoleRootUser} {
		flow, err := GetFlowQuotaData(hour, hour+3599, "target-user", targetUser, role)
		require.NoError(t, err)
		counts := make(map[string]int)
		var quota, tokens int
		for _, row := range flow {
			counts[row.TokenName] += row.Count
			quota += row.Quota
			tokens += row.TokenUsed
			if row.TokenName != "target name" {
				assert.Zero(t, row.TokenID)
			}
			if role == common.RoleCommonUser {
				assert.Zero(t, row.UserID)
				assert.Empty(t, row.NodeName)
			}
		}
		assert.Equal(t, 100043, quota)
		assert.Equal(t, 42, tokens)
		if role == common.RoleAdminUser {
			assert.Equal(t, map[string]int{"": 5}, counts)
		} else {
			assert.Equal(t, map[string]int{"": 1, "target name": 1, "Historical Key " + sources[0].accounts.Source + ":12": 1, "Historical Key " + sources[1].accounts.Source + ":12": 2}, counts)
		}
	}
	require.NoError(t, DB.Create(&QuotaData{UserID: 92, Username: "old-orphan", CreatedAt: hour, ModelName: "orphan", UseGroup: "default", Count: 1, Quota: 6}).Error)
	for _, role := range []int{common.RoleAdminUser, common.RoleRootUser} {
		flow, err := GetFlowQuotaData(hour, hour+3599, "old-orphan", targetUser, role)
		require.NoError(t, err)
		require.Len(t, flow, 1)
		assert.Equal(t, "old-orphan", flow[0].Username)
		assert.Equal(t, 6, flow[0].Quota)
	}
	stat, err := SumUsedQuota(LogTypeConsume, hour, hour+3599, "", "target-user", "", 0, "")
	require.NoError(t, err)
	assert.Equal(t, Stat{Quota: 100043, UserChargeCNY: "1.4", ExactChargeCount: 3, LegacyChargeCount: 2, MigrationEstimateCount: 2}, stat)
	overview, err := GetACUAccountOverview(ctx, targetUser, hour, hour+3599)
	require.NoError(t, err)
	assert.Equal(t, "1.4", overview.ChargeCNY)
	assert.Equal(t, "0.6283185307179586476", overview.Comparison.ReferenceCNY)
	assert.EqualValues(t, 2, overview.Comparison.Count)
	refunds, total, err := GetUserLogs(targetUser, LogTypeRefund, hour, hour+3599, "", "", 0, 10, "", "", "")
	require.NoError(t, err)
	require.EqualValues(t, 2, total)
	assert.Equal(t, 50, refunds[0].Quota+refunds[1].Quota)
	topups, total, err := GetUserTopUps(targetUser, &common.PageInfo{Page: 1, PageSize: 10})
	require.NoError(t, err)
	require.EqualValues(t, 2, total)
	assert.Equal(t, 7.50, topups[0].Money+topups[1].Money)
	var user User
	require.NoError(t, DB.First(&user, targetUser).Error)
	assert.Equal(t, 50, user.Quota)
	var keys []Token
	require.NoError(t, DB.Find(&keys).Error)
	require.Len(t, keys, 1)
	assert.Equal(t, "target-key", keys[0].Key)
}

func TestConsoleMigrationReplayLeavesSurvivingLegacyRelayBucketUnassigned(t *testing.T) {
	ctx := context.Background()
	const hour = 1700002800
	const ownerID = 41
	newMigrationTestInstance(t, true).activate(t)
	for _, database := range []*gorm.DB{DB, LOG_DB} {
		pool, err := database.DB()
		require.NoError(t, err)
		pool.SetMaxOpenConns(1)
	}
	require.NoError(t, DB.Create(&User{Id: ownerID, Username: "legacy-target", AffCode: "target-code", Quota: 50}).Error)
	header := ConsoleMigrationHeader{1, strings.Repeat("a", 32), 500000}
	_, err := ImportConsoleMigrationUsers(ctx, ConsoleMigrationUsers{header, []ConsoleMigrationUser{{ID: 7, Enabled: true}}},
		[]ConsoleMigrationUserTarget{{SourceUserID: 7, TargetUserID: ownerID, Mode: "merge", Balance: "keep"}})
	require.NoError(t, err)
	fields := ConsoleMigrationLogFields{Type: LogTypeConsume, Model: "relay", Group: "default", Input: 9, Quota: 50000}
	history := ConsoleMigrationHistory{header, []ConsoleMigrationHistoryEvent{
		{ID: 1, UserID: 7, At: hour + 10, Kind: consoleMigrationLog, SourceTokenID: 11, Log: &fields},
		{ID: 2, UserID: 7, At: hour + 20, Kind: consoleMigrationLog, SourceTokenID: 12, Log: &fields},
	}}
	imported, err := ImportConsoleMigrationHistory(ctx, history)
	require.NoError(t, err)
	require.Equal(t, 2, imported)
	firstLabel, secondLabel := "Historical Key "+header.Source+":11", "Historical Key "+header.Source+":12"
	removed := DB.Where("user_id = ? AND historical_token_name = ?", ownerID, firstLabel).Delete(&QuotaData{})
	require.NoError(t, removed.Error)
	require.EqualValues(t, 1, removed.RowsAffected)
	survivor := DB.Model(&QuotaData{}).Where("user_id = ? AND historical_token_name = ?", ownerID, secondLabel).UpdateColumn("historical_token_name", nil)
	require.NoError(t, survivor.Error)
	require.EqualValues(t, 1, survivor.RowsAffected)
	require.NoError(t, DB.Model(&ConsoleMigrationEvent{}).Where("target_user_id = ?", ownerID).UpdateColumn("flow_attributed", nil).Error)

	var mainChanges, logChanges int
	require.NoError(t, DB.Raw("SELECT total_changes()").Scan(&mainChanges).Error)
	require.NoError(t, LOG_DB.Raw("SELECT total_changes()").Scan(&logChanges).Error)
	for range 2 {
		imported, err = ImportConsoleMigrationHistory(ctx, history)
		require.NoError(t, err)
		assert.Zero(t, imported)
	}
	var replayMainChanges, replayLogChanges int
	require.NoError(t, DB.Raw("SELECT total_changes()").Scan(&replayMainChanges).Error)
	require.NoError(t, LOG_DB.Raw("SELECT total_changes()").Scan(&replayLogChanges).Error)
	assert.Equal(t, mainChanges, replayMainChanges)
	assert.Equal(t, logChanges, replayLogChanges)

	flow, err := GetFlowQuotaData(hour, hour+3599, "", ownerID, common.RoleCommonUser)
	require.NoError(t, err)
	require.Len(t, flow, 1)
	assert.Equal(t, FlowQuotaData{UseGroup: "default", ModelName: "relay", TokenUsed: 9, Count: 1, Quota: 50000}, *flow[0])
	for _, label := range []string{firstLabel, secondLabel} {
		logs, total, err := GetUserLogs(ownerID, LogTypeConsume, hour, hour+3599, "", label, 0, 10, "", "", "")
		require.NoError(t, err)
		require.EqualValues(t, 1, total)
		require.Len(t, logs, 1)
		assert.Equal(t, label, logs[0].TokenName)
		assert.Zero(t, logs[0].TokenId)
	}
	var user User
	require.NoError(t, DB.First(&user, ownerID).Error)
	assert.Equal(t, 50, user.Quota)
}

func TestConsoleMigrationRetriesAfterIndependentLogCommitError(t *testing.T) {
	instance := newMigrationTestInstance(t, true)
	instance.activate(t)
	ctx := context.Background()
	require.NoError(t, DB.Create(&User{Id: 8, Username: "target", AffCode: "target-aff", Quota: 9}).Error)
	accountPkg := ConsoleMigrationUsers{ConsoleMigrationHeader: ConsoleMigrationHeader{1, "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", 500000}, Users: []ConsoleMigrationUser{{ID: 2, Quota: 11, Enabled: true}}}
	selection := []ConsoleMigrationUserTarget{{SourceUserID: 2, TargetUserID: 8, Mode: "merge", Balance: "add"}}
	_, err := ImportConsoleMigrationUsers(ctx, accountPkg, selection)
	require.NoError(t, err)
	_, err = ImportConsoleMigrationUsers(ctx, accountPkg, selection)
	require.NoError(t, err)
	selection[0].Balance = "keep"
	_, err = ImportConsoleMigrationUsers(ctx, accountPkg, selection)
	require.ErrorIs(t, err, ErrConsoleMigrationConflict)
	selection[0].Balance = "add"
	accountPkg.Users[0].Quota++
	_, err = ImportConsoleMigrationUsers(ctx, accountPkg, selection)
	require.ErrorIs(t, err, ErrConsoleMigrationConflict)

	history := ConsoleMigrationHistory{ConsoleMigrationHeader: accountPkg.ConsoleMigrationHeader, Events: []ConsoleMigrationHistoryEvent{
		{ID: 4, UserID: 2, Kind: consoleMigrationLog, At: 1700000000, Log: &ConsoleMigrationLogFields{Type: LogTypeConsume, Model: "model", Quota: 5}},
	}}
	require.NoError(t, LOG_DB.Callback().Create().Before("gorm:create").Register("test:migration-failure", func(tx *gorm.DB) {
		if tx.Statement.Table == "logs" {
			_ = tx.AddError(errors.New("synthetic log write failure"))
		}
	}))
	_, err = ImportConsoleMigrationHistory(ctx, history)
	require.Error(t, err)
	var count int64
	require.NoError(t, DB.Model(&QuotaData{}).Count(&count).Error)
	assert.Zero(t, count)
	require.NoError(t, LOG_DB.Callback().Create().Remove("test:migration-failure"))
	imported, err := ImportConsoleMigrationHistory(ctx, history)
	require.NoError(t, err)
	assert.Equal(t, 1, imported)
	history.Events[0].Log.Quota++
	_, err = ImportConsoleMigrationHistory(ctx, history)
	require.ErrorIs(t, err, ErrConsoleMigrationConflict)
	var target User
	require.NoError(t, DB.First(&target, 8).Error)
	assert.Equal(t, 20, target.Quota)
}

func TestConsoleMigrationRetainsHistoryOutsideLiveUsage(t *testing.T) {
	ctx := context.Background()
	instance := newMigrationTestInstance(t, true)
	instance.activate(t)
	now := time.Now().Truncate(time.Second)
	require.NoError(t, DB.Create(&User{Id: 8, Username: "target", AffCode: "target-aff", Quota: 50}).Error)
	header := ConsoleMigrationHeader{1, "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", 500000}
	_, err := ImportConsoleMigrationUsers(ctx, ConsoleMigrationUsers{header, []ConsoleMigrationUser{{ID: 2, Enabled: true}}},
		[]ConsoleMigrationUserTarget{{SourceUserID: 2, TargetUserID: 8, Mode: "merge", Balance: "keep"}})
	require.NoError(t, err)
	const model = "synthetic-media"
	require.NoError(t, LOG_DB.Create(&Log{CreatedAt: now.Unix(), UserId: 8, Username: "target", Type: LogTypeConsume, ModelName: model,
		ChannelId: 7, Quota: 30, PromptTokens: 2, CompletionTokens: 3, RequestId: "live"}).Error)
	require.NoError(t, DB.Create(&ACUUsageFinalize{UserId: 8, ReportIdempotencyKey: "live", LogicalRequestId: "live", Channel: "7", ActualModel: model,
		Status: ACUFinalizeStatusFinalized, FinalQuota: 30, UserChargeCny: "1.25", CreatedAt: now.Unix(), CostBreakdownJson: "{}"}).Error)
	history := ConsoleMigrationHistory{header, []ConsoleMigrationHistoryEvent{
		{ID: 1, UserID: 2, Kind: consoleMigrationLog, At: now.Unix(), Log: &ConsoleMigrationLogFields{Type: LogTypeConsume, Model: model, Input: 20, Output: 30, Quota: 300}},
		{ID: 2, UserID: 2, Kind: consoleMigrationLog, At: now.Unix(), Log: &ConsoleMigrationLogFields{Type: LogTypeRefund, Model: model, Quota: 90}},
		{ID: 3, UserID: 2, Kind: consoleMigrationACU, At: now.Unix(), ACU: &ConsoleMigrationACUFields{Model: model, Channel: "7", Input: 20, Output: 30, Quota: 400, UserChargeCNY: "2.50", UserCostUSD: "0.15"}},
	}}
	count, err := ImportConsoleMigrationHistory(ctx, history)
	require.NoError(t, err)
	assert.Equal(t, 3, count)
	charges, err := ACUSupplierChargesInRange(ctx, now.Add(-time.Minute), now.Add(time.Minute), true)
	require.NoError(t, err)
	require.Len(t, charges, 1)
	assert.Equal(t, "1.25", charges[0].ChargeCny)
	media, err := acuMediaEconomicsForModels(ctx, now.Add(-time.Minute), now.Add(time.Minute), map[string]string{model: "image"})
	require.NoError(t, err)
	require.Len(t, media, 1)
	assert.Equal(t, 7, media[0].ChannelID)
	assert.EqualValues(t, 30, media[0].Quota)
	stat, err := SumUsedQuota(LogTypeConsume, now.Unix()-3600, now.Unix()+60, model, "target", "", 0, "")
	require.NoError(t, err)
	assert.Equal(t, 730, stat.Quota)
	assert.Equal(t, 1, stat.Rpm)
	assert.Equal(t, 5, stat.Tpm)
	refunds, total, err := GetUserLogs(8, LogTypeRefund, 0, 0, model, "", 0, 10, "", "", "")
	require.NoError(t, err)
	require.EqualValues(t, 1, total)
	assert.Equal(t, 90, refunds[0].Quota)
}
