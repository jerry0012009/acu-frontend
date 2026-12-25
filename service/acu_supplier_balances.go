package service

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"sync"
	"time"
	"unicode/utf16"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"golang.org/x/sync/singleflight"
)

func ACUSupplierProfiles(ctx context.Context, method, channel string, input map[string]any) ([]map[string]any, error) {
	var body []byte
	var err error
	if input != nil {
		body, err = common.Marshal(input)
		if err != nil {
			return nil, err
		}
	}
	params := url.Values{"channel": {channel}}
	response, err := acuRouterAdminRequestWithTimeout(ctx, 8*time.Second, method, "/internal/admin/execution-profiles/supplier-profiles?"+params.Encode(), body)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		var failure struct {
			Error struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if common.DecodeJson(response.Body, &failure) == nil && failure.Error.Message != "" {
			return nil, errors.New(failure.Error.Message)
		}
		return nil, fmt.Errorf("supplier Profile request failed (HTTP %d)", response.StatusCode)
	}
	var rows []map[string]any
	if err := common.DecodeJson(response.Body, &rows); err != nil {
		return nil, err
	}
	if input != nil {
		clearACUChannelMonitorCache()
	}
	return rows, nil
}

type supplierEconomicsRow struct {
	Kind           string  `json:"kind"`
	Model          string  `json:"model"`
	Calls          string  `json:"calls"`
	Revenue        string  `json:"revenue"`
	Cost           *string `json:"cost"`
	Judge          *string `json:"judge"`
	Unknown        string  `json:"unknown"`
	StatementDebit *string `json:"statementDebit"`
	EstimatedCost  *string `json:"estimatedCost,omitempty"`
	MediaFactor    *string `json:"mediaFactor,omitempty"`
}

var supplierEconomicsCache = struct {
	sync.Mutex
	entries map[int]struct {
		until time.Time
		rows  []supplierEconomicsRow
	}
}{entries: make(map[int]struct {
	until time.Time
	rows  []supplierEconomicsRow
})}
var supplierEconomicsLoads singleflight.Group

type supplierUserChargesEntry struct {
	until time.Time
	rows  []model.ACUSupplierUserChargesRow
}

type supplierChargePeriod struct {
	days          int
	models        bool
	includeTokens bool
}

var supplierUserChargesCache = struct {
	sync.Mutex
	entries map[supplierChargePeriod]supplierUserChargesEntry
}{entries: make(map[supplierChargePeriod]supplierUserChargesEntry)}
var supplierUserChargesLoads singleflight.Group

const supplierUserChargesTimeout = 45 * time.Second
const supplierUserChargesTTL = 10 * time.Minute

func ACUSupplierUserCharges(ctx context.Context, days int, since, until time.Time, includeTokens bool) ([]model.ACUSupplierUserChargesRow, error) {
	if !since.IsZero() {
		ctx, cancel := context.WithTimeout(ctx, 23*time.Second)
		defer cancel()
		rows, err := supplierRangeCharges(ctx, since, until, false, includeTokens)
		if ctx.Err() == context.DeadlineExceeded {
			return nil, fmt.Errorf("Supplier report timed out; select a shorter date range")
		}
		return rows, err
	}
	return supplierCompletedCharges(days, false, includeTokens)
}

func supplierRangeCharges(ctx context.Context, since, until time.Time, models, includeTokens bool) ([]model.ACUSupplierUserChargesRow, error) {
	if !includeTokens && model.DB.Dialector.Name() == "postgres" && supplierChargeOption("ACUSupplierChargeDailyRead") &&
		since.Equal(since.UTC().Truncate(24*time.Hour)) && until.Equal(until.UTC().Truncate(24*time.Hour)) {
		rows, ready, err := model.ACUSupplierDailyCharges(ctx, until, int(until.Sub(since)/(24*time.Hour)), models)
		if ready || err != nil {
			return rows, err
		}
	}
	// For a partially covered interval use one exact scan, never add overlapping totals.
	return model.ACUSupplierChargesInRangeWithTokens(ctx, since, until, models, includeTokens)
}

func supplierCompletedCharges(days int, models, includeTokens bool) ([]model.ACUSupplierUserChargesRow, error) {
	if days != 7 && days != 30 {
		return nil, fmt.Errorf("range must be 7 or 30 days")
	}
	period := supplierChargePeriod{days: days, models: models, includeTokens: includeTokens}
	until := time.Now().UTC().Truncate(24 * time.Hour)
	if !includeTokens && model.DB.Dialector.Name() == "postgres" && supplierChargeOption("ACUSupplierChargeDailyRead") {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		rows, ready, err := model.ACUSupplierDailyCharges(ctx, until, days, models)
		cancel()
		if ready && err == nil {
			return rows, nil
		}
	}
	result, err, _ := supplierUserChargesLoads.Do(fmt.Sprintf("%d:%t:%t:%d", days, models, includeTokens, until.Unix()), func() (any, error) {
		supplierUserChargesCache.Lock()
		cached := supplierUserChargesCache.entries[period]
		supplierUserChargesCache.Unlock()
		if time.Now().Before(cached.until) {
			return cached.rows, nil
		}
		// A single slow or disconnected browser must not cancel the shared result.
		ctx, cancel := context.WithTimeout(context.Background(), supplierUserChargesTimeout)
		defer cancel()
		rows, err := model.ACUSupplierChargesInRangeWithTokens(ctx, until.AddDate(0, 0, -days), until, models, includeTokens)
		if err != nil {
			return nil, err
		}
		expires := time.Now().Add(supplierUserChargesTTL)
		if midnight := until.Add(24 * time.Hour); expires.After(midnight) {
			expires = midnight
		}
		supplierUserChargesCache.Lock()
		supplierUserChargesCache.entries[period] = supplierUserChargesEntry{
			until: expires,
			rows:  rows,
		}
		supplierUserChargesCache.Unlock()
		return rows, nil
	})
	if err != nil {
		return nil, err
	}
	return result.([]model.ACUSupplierUserChargesRow), nil
}

func ACUSupplierEconomics(ctx context.Context, days int) (any, error) {
	if days != 7 && days != 30 {
		return nil, fmt.Errorf("range must be 7 or 30 days")
	}
	result, err, _ := supplierEconomicsLoads.Do(fmt.Sprint(days), func() (any, error) {
		supplierEconomicsCache.Lock()
		cached := supplierEconomicsCache.entries[days]
		supplierEconomicsCache.Unlock()
		if time.Now().Before(cached.until) {
			return cached.rows, nil
		}
		bounded, cancel := context.WithTimeout(ctx, 26*time.Second)
		defer cancel()
		response, err := acuRouterAdminRequestWithTimeout(bounded, 23*time.Second, http.MethodGet, fmt.Sprintf("/internal/admin/execution-profiles/supplier-economics?days=%d", days), nil)
		if err != nil {
			return nil, err
		}
		defer response.Body.Close()
		if response.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("model economics returned HTTP %d", response.StatusCode)
		}
		rows := make([]supplierEconomicsRow, 0)
		if err := common.DecodeJson(response.Body, &rows); err != nil {
			return nil, err
		}
		media, err := getMediaCosts(bounded, days)
		if err != nil {
			return nil, err
		}
		type mediaTotal struct {
			calls                 int64
			revenue, cost, factor decimal.Decimal
		}
		mediaTotals := make(map[[2]string]mediaTotal)
		for _, row := range media {
			key := [2]string{row.Kind, row.Model}
			total := mediaTotals[key]
			total.calls += row.Calls
			total.revenue = total.revenue.Add(row.Revenue)
			total.cost = total.cost.Add(row.Cost)
			total.factor = row.Factor
			mediaTotals[key] = total
		}
		for key, total := range mediaTotals {
			index := len(rows)
			for i := range rows {
				if rows[i].Kind == key[0] && rows[i].Model == key[1] {
					index = i
					break
				}
			}
			if index == len(rows) {
				rows = append(rows, supplierEconomicsRow{Kind: key[0], Model: key[1], Calls: "0", Revenue: "0", Unknown: "0"})
			}
			existingRevenue, _ := decimal.NewFromString(rows[index].Revenue)
			existingCalls, _ := strconv.ParseInt(rows[index].Calls, 10, 64)
			rows[index].Calls = fmt.Sprint(existingCalls + total.calls)
			rows[index].Revenue = existingRevenue.Add(total.revenue).StringFixed(10)
			cost, factor := total.cost.StringFixed(10), total.factor.String()
			rows[index].EstimatedCost, rows[index].MediaFactor = &cost, &factor
		}
		sort.Slice(rows, func(i, j int) bool {
			if rows[i].Kind != rows[j].Kind {
				return rows[i].Kind < rows[j].Kind
			}
			return rows[i].Model < rows[j].Model
		})
		supplierEconomicsCache.Lock()
		supplierEconomicsCache.entries[days] = struct {
			until time.Time
			rows  []supplierEconomicsRow
		}{time.Now().Add(2 * time.Minute), rows}
		supplierEconomicsCache.Unlock()
		return rows, nil
	})
	return result, err
}

func InvalidateACUSupplierEconomics() {
	supplierEconomicsCache.Lock()
	clear(supplierEconomicsCache.entries)
	supplierEconomicsCache.Unlock()
}

var (
	absoluteBalancePattern = regexp.MustCompile(`^[0-9]{1,12}(\.[0-9]{1,10})?$`)
	ErrCalibrationReload   = errors.New("Reload the page before calibrating again.")
	ErrCalibrationChanged  = errors.New("Calibration changed. Check calibration history before saving again.")
	ErrCalibrationUnknown  = errors.New("Calibration result unknown. Check calibration history before saving again.")
	ErrCalibrationNotSaved = errors.New("Calibration was not saved.")
)

func ACUSupplierBalances(ctx context.Context, method string, input map[string]any) (map[string]any, error) {
	if method == http.MethodPut && input["action"] == "media-cost-factor" {
		name, _ := input["model"].(string)
		factor, _ := input["factor"].(string)
		if err := SaveACUMediaCostFactor(name, factor); err != nil {
			return nil, err
		}
		InvalidateACUSupplierEconomics()
		return map[string]any{"saved": true}, nil
	}
	var body []byte
	calibrating := method == http.MethodPut && input["action"] == "calibrate"
	if method == http.MethodPut {
		if input["action"] == "calibrate-absolute" {
			return nil, ErrCalibrationReload
		}
		if calibrating {
			if mode, supplied := input["calibrationMode"]; supplied && mode != "absolute" {
				return nil, ErrCalibrationReload
			}
			expected, supplied := input["expectedCalibratedAt"]
			if !supplied {
				return nil, ErrCalibrationReload
			}
			if input["calibrationMode"] == "absolute" {
				id, _ := input["id"].(string)
				amount, _ := input["balanceCny"].(string)
				note, valid := input["note"].(string)
				if len(id) != 36 || uuid.Validate(id) != nil || !absoluteBalancePattern.MatchString(amount) ||
					(!valid && input["note"] != nil) || len(utf16.Encode([]rune(note))) > 500 {
					return nil, ErrCalibrationNotSaved
				}
				if expected != nil {
					version, _ := expected.(string)
					if _, err := time.Parse("2006-01-02T15:04:05.000Z", version); err != nil {
						return nil, ErrCalibrationReload
					}
				}
				// The Router locks the wallet and compares the original version atomically.
				input = map[string]any{
					"action": "calibrate-absolute", "id": id, "balanceCny": amount, "note": note,
					"previous": expected, "until": time.Now().UTC().Format(time.RFC3339Nano),
				}
			} else if err := snapshotSupplierCalibration(ctx, input); err != nil {
				if errors.Is(err, ErrCalibrationChanged) {
					return nil, err
				}
				return nil, ErrCalibrationNotSaved
			}
		}
		var err error
		body, err = common.Marshal(input)
		if err != nil {
			return nil, err
		}
	}
	response, err := acuRouterAdminRequestWithTimeout(ctx, 5*time.Second, method, "/internal/admin/execution-profiles/supplier-balances", body)
	if calibrating {
		if err != nil {
			return nil, ErrCalibrationUnknown
		}
		defer response.Body.Close()
		if response.StatusCode == http.StatusBadRequest {
			var failure struct {
				Error struct {
					Message string `json:"message"`
				} `json:"error"`
			}
			if common.DecodeJson(response.Body, &failure) == nil &&
				failure.Error.Message == "Supplier calibration changed or expired; reload and try again" {
				return nil, ErrCalibrationChanged
			}
		}
		var receipt struct {
			Saved bool `json:"saved"`
		}
		if response.StatusCode != http.StatusOK || common.DecodeJson(response.Body, &receipt) != nil || !receipt.Saved {
			return nil, ErrCalibrationUnknown
		}
		return map[string]any{"saved": true}, nil
	}
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("supplier wallet request failed (HTTP %d)", response.StatusCode)
	}
	var result map[string]any
	if err := common.DecodeJson(response.Body, &result); err != nil {
		return nil, err
	}
	if input["action"] == "statement" {
		InvalidateACUSupplierEconomics()
	}
	return result, nil
}
