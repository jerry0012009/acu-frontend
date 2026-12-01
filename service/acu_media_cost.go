package service

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/shopspring/decimal"
	"golang.org/x/sync/errgroup"
	"golang.org/x/sync/singleflight"
	"gorm.io/gorm/clause"
)

const mediaFactorPrefix = "ACUMediaCostFactor:"
const supplierReportTimeout = 23 * time.Second

type mediaJournalEntry struct {
	until time.Time
	rows  []model.ACUMediaEconomicsRow
}

var mediaJournalCache = struct {
	sync.Mutex
	entries map[int]mediaJournalEntry
}{entries: make(map[int]mediaJournalEntry)}
var mediaJournalLoads singleflight.Group

func mediaJournal(ctx context.Context, days int) ([]model.ACUMediaEconomicsRow, error) {
	if days != 7 && days != 30 && days != 90 {
		return nil, errors.New("range must be 7, 30 or 90 days")
	}
	result, err, _ := mediaJournalLoads.Do(fmt.Sprint(days), func() (any, error) {
		mediaJournalCache.Lock()
		cached := mediaJournalCache.entries[days]
		mediaJournalCache.Unlock()
		if time.Now().Before(cached.until) {
			return cached.rows, nil
		}
		bounded, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		rows, err := model.ACUMediaEconomics(bounded, days)
		if err != nil {
			return nil, err
		}
		mediaJournalCache.Lock()
		mediaJournalCache.entries[days] = mediaJournalEntry{time.Now().Add(2 * time.Minute), rows}
		mediaJournalCache.Unlock()
		return rows, nil
	})
	if err != nil {
		return nil, err
	}
	return result.([]model.ACUMediaEconomicsRow), nil
}

func SaveACUMediaCostFactor(name, factor string) error {
	if name == "" || len(name) > 120 || strings.TrimSpace(name) != name || len(factor) > 24 {
		return errors.New("invalid model or factor")
	}
	if strings.Trim(factor, "0123456789.") != "" {
		return errors.New("factor must be a decimal number")
	}
	multiplier, err := decimal.NewFromString(factor)
	if err != nil || !multiplier.IsPositive() || multiplier.GreaterThan(decimal.NewFromInt(10000)) || multiplier.Exponent() < -8 {
		return errors.New("factor must be greater than zero and at most 10000, with up to 8 decimals")
	}
	return model.UpdateOptionsBulk(map[string]string{mediaFactorPrefix + name: multiplier.String()})
}

func mediaEstimate(row model.ACUMediaEconomicsRow, quotaToCny, multiplier decimal.Decimal) decimal.Decimal {
	quota := row.Quota
	cost := decimal.Zero
	endpoint, _ := url.Parse(row.Endpoint)
	// Heju's GPT-image-2 group publishes 0.05 credits/image (0.10 for
	// GPT Image 2 4K); these tariffs only apply to observed image counts.
	if endpoint != nil && endpoint.Hostname() == "www.hejuapi.com" && row.PricedImages > 0 {
		var cents int64
		switch strings.ToLower(row.Model) {
		case "gpt-image-2", "gpt-image-2.5", "gpt-image-2.5-flare", "gpt-image-2.5-sunburst", "gpt-image-2.6", "gpt-image-2.6-flare", "gpt-image-2.6-sunburst":
			cents = 5
		case "gpt-image-2-4k":
			cents = 10
		}
		if cents > 0 {
			cost = decimal.New(cents, -2).Mul(decimal.NewFromInt(row.PricedImages))
			quota -= row.PricedImageQuota
		}
	}
	return cost.Add(decimal.NewFromInt(quota).Mul(quotaToCny)).Mul(multiplier)
}

type supplierPeriodCostRow struct {
	Kind           string  `json:"kind"`
	ChannelID      string  `json:"channelId"`
	Endpoint       string  `json:"endpoint,omitempty"`
	CostCny        string  `json:"costCny"`
	Incomplete     string  `json:"incomplete"`
	MediaCharge    string  `json:"mediaChargeCny,omitempty"`
	Model          string  `json:"model,omitempty"`
	ProfileID      string  `json:"profileId,omitempty"`
	Provider       string  `json:"provider,omitempty"`
	WalletID       string  `json:"walletId,omitempty"`
	Source         string  `json:"source,omitempty"`
	MatchedCostCny *string `json:"matchedCostCny,omitempty"`
	ReferenceCny   *string `json:"referenceCny,omitempty"`
}

func loadMediaEconomics(ctx context.Context, days int, since, until time.Time) ([]model.ACUMediaEconomicsRow, map[string]decimal.Decimal, decimal.Decimal, error) {
	var rows []model.ACUMediaEconomicsRow
	var err error
	if since.IsZero() {
		rows, err = mediaJournal(ctx, days)
	} else {
		rows, err = model.ACUMediaEconomicsInRange(ctx, since, until)
	}
	if err != nil {
		return nil, nil, decimal.Zero, err
	}
	if common.QuotaPerUnit <= 0 || operation_setting.USDExchangeRate <= 0 ||
		math.IsNaN(operation_setting.USDExchangeRate) || math.IsInf(operation_setting.USDExchangeRate, 0) {
		return nil, nil, decimal.Zero, errors.New("invalid media revenue conversion")
	}
	var options []model.Option
	if err := model.DB.WithContext(ctx).Where(clause.Like{Column: clause.Column{Name: "key"}, Value: mediaFactorPrefix + "%"}).Find(&options).Error; err != nil {
		return nil, nil, decimal.Zero, err
	}
	factors := make(map[string]decimal.Decimal, len(options))
	for _, option := range options {
		if len(option.Value) > 24 || strings.Trim(option.Value, "0123456789.") != "" {
			continue
		}
		factor, err := decimal.NewFromString(option.Value)
		if err == nil && factor.IsPositive() && factor.LessThanOrEqual(decimal.NewFromInt(10000)) && factor.Exponent() >= -8 {
			factors[strings.TrimPrefix(option.Key, mediaFactorPrefix)] = factor
		}
	}
	return rows, factors, decimal.NewFromFloat(operation_setting.USDExchangeRate).DivRound(decimal.NewFromFloat(common.QuotaPerUnit), 20), nil
}

type mediaCostRow struct {
	model.ACUMediaEconomicsRow
	Revenue, Cost, Factor decimal.Decimal
}

type ACURetailMediaCost struct {
	model.ACUMediaEconomicsRow
	Revenue, Cost, Factor, QuotaToCny decimal.Decimal
}

// Reuse the supplier journal cache, including its bounded time window.
func GetACURetailMediaCosts(ctx context.Context, days int) ([]ACURetailMediaCost, error) {
	rows, factors, conversion, err := loadMediaEconomics(ctx, days, time.Time{}, time.Time{})
	if err != nil {
		return nil, err
	}
	result := make([]ACURetailMediaCost, 0, len(rows))
	for _, row := range rows {
		if row.Quota <= 0 {
			continue
		}
		factor, ok := factors[row.Model]
		if !ok {
			factor = decimal.NewFromInt(1)
		}
		result = append(result, ACURetailMediaCost{row, decimal.NewFromInt(row.Quota).Mul(conversion), mediaEstimate(row, conversion, factor), factor, conversion})
	}
	return result, nil
}

func (row ACURetailMediaCost) ComparableCost(quota int64, images int64) decimal.Decimal {
	if quota <= 0 || quota > row.Quota {
		return decimal.Zero
	}
	sample := row.ACUMediaEconomicsRow
	sample.Quota, sample.PricedImageQuota, sample.PricedImages = quota, quota, images
	return mediaEstimate(sample, row.QuotaToCny, row.Factor)
}

func getMediaCosts(ctx context.Context, days int) ([]mediaCostRow, error) {
	return getMediaCostsInRange(ctx, days, time.Time{}, time.Time{})
}

func getMediaCostsInRange(ctx context.Context, days int, since, until time.Time) ([]mediaCostRow, error) {
	rows, factors, quotaToCny, err := loadMediaEconomics(ctx, days, since, until)
	if err != nil {
		return nil, err
	}
	result := make([]mediaCostRow, 0, len(rows))
	for _, row := range rows {
		factor, ok := factors[row.Model]
		if !ok {
			factor = decimal.NewFromInt(1)
		}
		result = append(result, mediaCostRow{row, decimal.NewFromInt(row.Quota).Mul(quotaToCny), mediaEstimate(row, quotaToCny, factor), factor})
	}
	return result, nil
}

func ACUSupplierPeriodCosts(ctx context.Context, days int, since, until time.Time) ([]supplierPeriodCostRow, error) {
	return acuSupplierCostsInRange(ctx, days, false, since, until)
}

func acuSupplierCostsInRange(ctx context.Context, days int, models bool, since, until time.Time) ([]supplierPeriodCostRow, error) {
	params := url.Values{"days": {fmt.Sprint(days)}}
	if models {
		params.Set("models", "1")
	}
	if !since.IsZero() {
		params.Set("since", since.Format(time.RFC3339))
		params.Set("until", until.Format(time.RFC3339))
	}
	rows := make([]supplierPeriodCostRow, 0)
	var media []mediaCostRow
	group, bounded := errgroup.WithContext(ctx)
	group.Go(func() error {
		response, err := acuRouterAdminRequestWithTimeout(bounded, supplierReportTimeout, http.MethodGet,
			"/internal/admin/execution-profiles/supplier-period-costs?"+params.Encode(), nil)
		if err != nil {
			return err
		}
		defer response.Body.Close()
		if response.StatusCode != http.StatusOK {
			var failure struct {
				Error struct {
					Message string `json:"message"`
				} `json:"error"`
			}
			if common.DecodeJson(response.Body, &failure) == nil && strings.Contains(failure.Error.Message, "statement timeout") {
				return errors.New("Supplier report timed out; select a shorter date range")
			}
			return errors.New("Supplier upstream cost report unavailable")
		}
		return common.DecodeJson(response.Body, &rows)
	})
	group.Go(func() error {
		var err error
		media, err = getMediaCostsInRange(bounded, days, since, until)
		return err
	})
	if err := group.Wait(); err != nil {
		return nil, err
	}
	for _, row := range media {
		rows = append(rows, supplierPeriodCostRow{
			Kind: row.Kind, Endpoint: row.Endpoint, CostCny: row.Cost.StringFixed(10), Model: row.Model,
			Incomplete: "0", MediaCharge: row.Revenue.StringFixed(10),
		})
	}
	return rows, nil
}
