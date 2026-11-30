package service

import (
	"context"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/require"
)

func TestACUMediaFactorRepricesReportWithoutChangingChargeJournal(t *testing.T) {
	setupACUFinalizeTestDB(t)
	previousOptions := common.OptionMap
	common.OptionMap = make(map[string]string)
	t.Cleanup(func() { common.OptionMap = previousOptions })
	require.NoError(t, model.DB.AutoMigrate(&model.Option{}, &model.Channel{}))
	require.NoError(t, model.DB.Create(&model.Channel{Name: "fixture", Models: "grok-imagine-video"}).Error)
	require.NoError(t, model.DB.Create(&model.Log{
		ModelName: "grok-imagine-video", Type: model.LogTypeConsume,
		Quota: 100000, CreatedAt: time.Now().UTC().Truncate(24*time.Hour).Unix() - 1,
	}).Error)
	mediaJournalCache.Lock()
	clear(mediaJournalCache.entries)
	mediaJournalCache.Unlock()
	t.Cleanup(func() {
		mediaJournalCache.Lock()
		clear(mediaJournalCache.entries)
		mediaJournalCache.Unlock()
	})
	rows, err := getMediaCosts(context.Background(), 7)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	require.Equal(t, "1", rows[0].Cost.String())
	require.Error(t, SaveACUMediaCostFactor("grok-imagine-video", "1e999999999"))
	require.NoError(t, SaveACUMediaCostFactor("grok-imagine-video", "0.75"))
	rows, err = getMediaCosts(context.Background(), 7)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	require.Equal(t, "0.75", rows[0].Cost.String())
	require.Equal(t, "1", rows[0].Revenue.String())
	var count int64
	require.NoError(t, model.LOG_DB.Model(&model.Log{}).Count(&count).Error)
	require.EqualValues(t, 1, count)
}

func TestMediaEstimateUsesObservedImagesAndKeepsNetQuotaForOtherCalls(t *testing.T) {
	row := model.ACUMediaEconomicsRow{
		Model: "gpt-image-2.6", Endpoint: "https://www.hejuapi.com",
		PricedImages: 2, PricedImageQuota: 200, Quota: 240,
	}
	quotaToCny := decimal.New(1, -4)
	factor := decimal.New(125, -2)
	require.Equal(t, "0.13", mediaEstimate(row, quotaToCny, factor).String())
	row.Model = "gpt-image-2-4K"
	require.Equal(t, "0.255", mediaEstimate(row, quotaToCny, factor).String())
	row.Endpoint = "https://other.example"
	require.Equal(t, "0.03", mediaEstimate(row, quotaToCny, factor).String())
}

func TestMediaEstimateNetsVideoRefundsWithoutChangingUserCharges(t *testing.T) {
	row := model.ACUMediaEconomicsRow{Kind: "video", Model: "doubao-seedance-2.5", Quota: 360}
	require.Equal(t, "0.018", mediaEstimate(row, decimal.New(1, -4), decimal.New(5, -1)).String())
	row.Quota = -40
	require.Equal(t, "-0.002", mediaEstimate(row, decimal.New(1, -4), decimal.New(5, -1)).String())
}
