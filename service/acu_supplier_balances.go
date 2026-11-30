package service

import (
	"context"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"golang.org/x/sync/singleflight"
)

type supplierEconomicsRow struct {
	Kind           string  `json:"kind"`
	Model          string  `json:"model"`
	Calls          string  `json:"calls"`
	Revenue        string  `json:"revenue"`
	Cost           *string `json:"cost"`
	Judge          *string `json:"judge"`
	Unknown        string  `json:"unknown"`
	StatementDebit *string `json:"statementDebit"`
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

var supplierUserChargesCache = struct {
	sync.Mutex
	entries map[int]supplierUserChargesEntry
}{entries: make(map[int]supplierUserChargesEntry)}
var supplierUserChargesLoads singleflight.Group

func ACUSupplierUserCharges(days int) ([]model.ACUSupplierUserChargesRow, error) {
	if days != 7 && days != 30 {
		return nil, fmt.Errorf("range must be 7 or 30 days")
	}
	result, err, _ := supplierUserChargesLoads.Do(fmt.Sprint(days), func() (any, error) {
		supplierUserChargesCache.Lock()
		cached := supplierUserChargesCache.entries[days]
		supplierUserChargesCache.Unlock()
		if time.Now().Before(cached.until) {
			return cached.rows, nil
		}
		// A single slow or disconnected browser must not cancel the shared result.
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		rows, err := model.ACUSupplierUserCharges(ctx, days)
		if err != nil {
			return nil, err
		}
		supplierUserChargesCache.Lock()
		supplierUserChargesCache.entries[days] = supplierUserChargesEntry{
			until: time.Now().Add(2 * time.Minute),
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
		media, err := model.ACUMediaEconomics(bounded, days)
		if err != nil {
			return nil, err
		}
		if common.QuotaPerUnit <= 0 || operation_setting.USDExchangeRate <= 0 {
			return nil, fmt.Errorf("invalid media revenue conversion")
		}
		for _, row := range media {
			index := len(rows)
			for i := range rows {
				if rows[i].Kind == row.Kind && rows[i].Model == row.Model {
					index = i
					break
				}
			}
			if index == len(rows) {
				rows = append(rows, supplierEconomicsRow{Kind: row.Kind, Model: row.Model})
			}
			rows[index].Calls = fmt.Sprint(row.Calls)
			rows[index].Revenue = fmt.Sprintf("%.10f", float64(row.Quota)/common.QuotaPerUnit*operation_setting.USDExchangeRate)
			rows[index].Unknown = fmt.Sprint(row.Calls)
		}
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

func ACUSupplierBalances(ctx context.Context, method string, input map[string]any) (map[string]any, error) {
	var body []byte
	if method == http.MethodPut {
		var err error
		body, err = common.Marshal(input)
		if err != nil {
			return nil, err
		}
	}
	response, err := acuRouterAdminRequestWithTimeout(ctx, 5*time.Second, method, "/internal/admin/execution-profiles/supplier-balances", body)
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
		supplierEconomicsCache.Lock()
		clear(supplierEconomicsCache.entries)
		supplierEconomicsCache.Unlock()
	}
	return result, nil
}
