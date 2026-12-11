package service

import (
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestRealtimeBillingSettlesCumulativeUsageAndConfirmsLogs(t *testing.T) {
	for _, test := range []struct {
		name       string
		preConsume int
		logFail    bool
		shortfall  bool
	}{
		{name: "reserve cumulative usage", preConsume: 20},
		{name: "refund unused reservation", preConsume: 300},
		{name: "independent log write failed", preConsume: 20, logFail: true},
		{name: "delivered usage exceeds remaining wallet", preConsume: 20, shortfall: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			previousDB, previousLogDB := model.DB, model.LOG_DB
			previousSQLitePath := common.SQLitePath
			common.SQLitePath = filepath.Join(t.TempDir(), "primary.db")
			t.Setenv("SQL_DSN", "")
			t.Setenv("LOG_SQL_DSN", "")
			t.Setenv("SKIP_AUTO_MIGRATE", "true")
			t.Setenv("ACU_MEM_SERVICE_KEY", "")
			t.Setenv("CONSOLE_USER_ID_MAINTENANCE", "false")
			t.Cleanup(func() {
				model.DB, model.LOG_DB = previousDB, previousLogDB
				common.SQLitePath = previousSQLitePath
			})
			require.NoError(t, model.InitDB())
			primaryPool, err := model.DB.DB()
			require.NoError(t, err)
			t.Cleanup(func() { assert.NoError(t, primaryPool.Close()) })
			require.NoError(t, model.DB.AutoMigrate(&model.User{}, &model.Token{}, &model.Channel{}))
			startingQuota := 1_000
			if test.shortfall {
				startingQuota = 200
			}
			seedUser(t, 1, startingQuota)
			seedToken(t, 1, 1, "fixture-realtime-key", 1_000)
			seedChannel(t, 1)

			logs, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "realtime.db")), &gorm.Config{})
			require.NoError(t, err)
			pool, err := logs.DB()
			require.NoError(t, err)
			t.Cleanup(func() { assert.NoError(t, pool.Close()) })
			require.NoError(t, logs.AutoMigrate(&model.Log{}))
			if test.logFail {
				require.NoError(t, logs.Exec(`CREATE TRIGGER fail_consume BEFORE INSERT ON logs BEGIN SELECT RAISE(ABORT, 'fixture log failure'); END`).Error)
			}
			model.LOG_DB = logs
			previousDrainFailure := billingDrainFailed.Swap(false)
			t.Cleanup(func() {
				billingDrainFailed.Store(previousDrainFailure)
			})

			ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
			ctx.Request = httptest.NewRequest("GET", "/v1/realtime", nil)
			ctx.Set(common.RequestIdKey, "fixture-realtime-request")
			const modelName = "gpt-4o-realtime-preview"
			info := &relaycommon.RelayInfo{
				RequestId: "fixture-realtime-request", UserId: 1, TokenId: 1, TokenKey: "fixture-realtime-key",
				UsingGroup: "default", UserGroup: "default", OriginModelName: modelName, StartTime: time.Now(), ForcePreConsume: true,
				UserSetting: dto.UserSetting{BillingPreference: "wallet_only"},
				PriceData:   types.PriceData{ModelRatio: 2.5, GroupRatioInfo: types.GroupRatioInfo{GroupRatio: 1}},
				ChannelMeta: &relaycommon.ChannelMeta{ChannelId: 1, UpstreamModelName: modelName},
			}
			require.Nil(t, PreConsumeBilling(ctx, test.preConsume, info))
			for _, input := range []int{2, 100, 102} {
				if test.shortfall && input >= 100 {
					break
				}
				require.NoError(t, ReserveRealtimeQuota(ctx, info, &dto.RealtimeUsage{
					TotalTokens: input, InputTokens: input, InputTokenDetails: dto.InputTokenDetails{TextTokens: input},
				}))
			}
			usage := &dto.RealtimeUsage{
				TotalTokens: 102, InputTokens: 102, InputTokenDetails: dto.InputTokenDetails{TextTokens: 102},
			}
			expectedCharge := 255
			if test.shortfall {
				require.ErrorContains(t, ReserveRealtimeQuota(ctx, info, usage), "insufficient wallet quota")
				expectedCharge = 20
			}
			PostWssConsumeQuota(ctx, info, modelName, usage, "")

			var user model.User
			var key model.Token
			require.NoError(t, model.DB.First(&user, 1).Error)
			require.NoError(t, model.DB.First(&key, 1).Error)
			assert.Equal(t, startingQuota-expectedCharge, user.Quota)
			assert.Equal(t, 1000-expectedCharge, key.RemainQuota)
			assert.Equal(t, expectedCharge, key.UsedQuota)
			var entries []model.Log
			require.NoError(t, logs.Where("type = ?", model.LogTypeConsume).Find(&entries).Error)
			if test.logFail {
				assert.Empty(t, entries)
				assert.ErrorContains(t, DrainBillingRefunds(), "unconfirmed")
				return
			}
			require.Len(t, entries, 1)
			assert.Equal(t, expectedCharge, entries[0].Quota)
			assert.Equal(t, 102, entries[0].PromptTokens)
			assert.Equal(t, "fixture-realtime-request", entries[0].RequestId)
			if test.shortfall {
				assert.Contains(t, entries[0].Other, `"realtime_unconfirmed_quota":235`)
				assert.ErrorContains(t, DrainBillingRefunds(), "unconfirmed")
			} else {
				assert.NoError(t, DrainBillingRefunds())
			}
		})
	}
}
