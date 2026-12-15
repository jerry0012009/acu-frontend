package service

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/shopspring/decimal"
	"golang.org/x/sync/errgroup"
)

type supplierInventory struct {
	Wallets []struct {
		ID           string     `json:"id"`
		CalibratedAt *time.Time `json:"calibratedAt"`
		PeriodUntil  *time.Time `json:"periodUntil"`
	} `json:"wallets"`
	Channels []struct {
		ID        string   `json:"id"`
		WalletID  string   `json:"walletId"`
		Endpoints []string `json:"endpoints"`
	} `json:"channels"`
}

type supplierModelTotal struct {
	Model               string          `json:"model"`
	Charge              decimal.Decimal `json:"chargeCny"`
	Cost                decimal.Decimal `json:"costCny"`
	Estimated           decimal.Decimal `json:"estimatedCny"`
	Matched             decimal.Decimal `json:"matchedCny"`
	Reference           decimal.Decimal `json:"referenceCny"`
	Incomplete          int64           `json:"incomplete"`
	ConfiguredEmbedding bool            `json:"configuredEmbedding,omitempty"`
}

func ACUSupplierCalibrations(ctx context.Context, wallet, before string) (any, error) {
	var rows []map[string]any
	err := supplierRead(ctx, "supplier-calibrations?"+url.Values{"wallet": {wallet}, "before": {before}}.Encode(), &rows)
	return rows, err
}

func supplierRead(ctx context.Context, path string, out any) error {
	response, err := acuRouterAdminRequestWithTimeout(ctx, 5*time.Second, http.MethodGet, "/internal/admin/execution-profiles/"+path, nil)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("supplier request failed (HTTP %d)", response.StatusCode)
	}
	return common.DecodeJson(response.Body, out)
}

func ACUSupplierModelDetails(ctx context.Context, wallet string, days int, since, until time.Time) (any, error) {
	var inventory supplierInventory
	if err := supplierRead(ctx, "supplier-balances", &inventory); err != nil {
		return nil, err
	}
	for _, w := range inventory.Wallets {
		if w.ID == wallet {
			if !since.IsZero() && !since.Before(until) {
				return []supplierModelTotal{}, nil
			}
			rows, err := supplierReport(ctx, inventory, wallet, days, since, until, true)
			if err != nil {
				return nil, err
			}
			return includeSupplierEmbeddings(ctx, inventory, wallet, rows)
		}
	}
	return nil, fmt.Errorf("unknown supplier wallet")
}

func includeSupplierEmbeddings(ctx context.Context, inventory supplierInventory, wallet string, rows []supplierModelTotal) ([]supplierModelTotal, error) {
	owners := make(map[string]string)
	for _, channel := range inventory.Channels {
		for _, endpoint := range channel.Endpoints {
			if owner, found := owners[endpoint]; found && owner != channel.WalletID {
				owners[endpoint] = ""
			} else {
				owners[endpoint] = channel.WalletID
			}
		}
	}
	names := make([]string, 0)
	for _, price := range model.GetPricing() {
		if slices.Equal(price.SupportedEndpointTypes, []constant.EndpointType{constant.EndpointTypeEmbeddings}) {
			names = append(names, price.ModelName)
		}
	}
	if len(names) == 0 {
		return rows, nil
	}
	var abilities []struct {
		Name    string
		BaseURL *string
		Type    int
	}
	if err := model.DB.WithContext(ctx).Table("abilities").
		Select("DISTINCT abilities.model AS name, channels.base_url, channels.type").
		Joins("JOIN channels ON abilities.channel_id = channels.id").
		Where("abilities.enabled = ? AND channels.status = ? AND abilities.model IN ?", true, common.ChannelStatusEnabled, names).
		Scan(&abilities).Error; err != nil {
		return nil, err
	}
	seen := make(map[string]bool, len(rows))
	for _, row := range rows {
		seen[row.Model] = true
	}
	var configured []string
	for _, ability := range abilities {
		channel := model.Channel{Type: ability.Type, BaseURL: ability.BaseURL}
		base := channel.GetBaseURL()
		if base == "" {
			base = constant.ChannelBaseURLs[ability.Type]
		}
		endpoint, err := url.Parse(base)
		if err != nil || endpoint.Host == "" || owners[endpoint.Scheme+"://"+endpoint.Host] != wallet || seen[ability.Name] {
			continue
		}
		seen[ability.Name] = true
		configured = append(configured, ability.Name)
	}
	sort.Strings(configured)
	for _, name := range configured {
		rows = append(rows, supplierModelTotal{Model: name, ConfiguredEmbedding: true})
	}
	return rows, nil
}

func snapshotSupplierCalibration(ctx context.Context, input map[string]any) error {
	wallet, _ := input["id"].(string)
	expected, supplied := input["expectedCalibratedAt"]
	if !supplied {
		return ErrCalibrationChanged
	}
	var inventory supplierInventory
	if err := supplierRead(ctx, "supplier-balances?calibrationWallet="+url.QueryEscape(wallet), &inventory); err != nil {
		return err
	}
	for _, w := range inventory.Wallets {
		if w.ID != wallet {
			continue
		}
		until := time.Now().UTC().Truncate(time.Second)
		input["until"] = until.Format(time.RFC3339)
		input["previous"] = nil
		if w.CalibratedAt != nil {
			input["previous"] = w.CalibratedAt.UTC().Format("2006-01-02T15:04:05.000Z")
		}
		// A retry must never adopt the version created by its own lost response.
		if expected != input["previous"] {
			return ErrCalibrationChanged
		}
		if w.CalibratedAt == nil {
			return nil
		}
		since := w.CalibratedAt.UTC().Truncate(time.Second)
		if w.PeriodUntil != nil {
			since = w.PeriodUntil.UTC().Truncate(time.Second)
		}
		if !until.After(since) {
			return fmt.Errorf("calibration interval is too short; try again")
		}
		rows, err := supplierReport(ctx, inventory, w.ID, 7, since, until, false)
		if err != nil {
			return err
		}
		charge, cost := decimal.Zero, decimal.Zero
		for _, row := range rows {
			charge = charge.Add(row.Charge)
			cost = cost.Add(row.Cost)
		}
		input["chargeCny"], input["costCny"] = charge.StringFixed(10), cost.StringFixed(10)
		return nil
	}
	return fmt.Errorf("unknown supplier wallet")
}

func supplierReport(ctx context.Context, inventory supplierInventory, wallet string, days int, since, until time.Time, models bool) ([]supplierModelTotal, error) {
	ctx, cancel := context.WithTimeout(ctx, 26*time.Second)
	defer cancel()
	group, bounded := errgroup.WithContext(ctx)
	var charges []model.ACUSupplierUserChargesRow
	var costs []supplierPeriodCostRow
	group.Go(func() error {
		var err error
		if since.IsZero() {
			charges, err = supplierCompletedCharges(days, models)
		} else {
			charges, err = supplierRangeCharges(bounded, since, until, models)
		}
		return err
	})
	group.Go(func() error {
		var err error
		costs, err = acuSupplierCostsInRange(bounded, days, models, since, until)
		return err
	})
	if err := group.Wait(); err != nil {
		return nil, err
	}
	return aggregateSupplierModels(inventory, wallet, charges, costs), nil
}

func aggregateSupplierModels(inventory supplierInventory, wallet string, charges []model.ACUSupplierUserChargesRow, costs []supplierPeriodCostRow) []supplierModelTotal {
	channels := make(map[string]string)
	endpoints := make(map[string]string)
	for _, channel := range inventory.Channels {
		channels[channel.ID] = channel.WalletID
		for _, endpoint := range channel.Endpoints {
			if owner, exists := endpoints[endpoint]; exists && owner != channel.WalletID {
				endpoints[endpoint] = ""
			} else {
				endpoints[endpoint] = channel.WalletID
			}
		}
	}
	byModel := make(map[string]*supplierModelTotal)
	total := func(name string) *supplierModelTotal {
		if byModel[name] == nil {
			byModel[name] = &supplierModelTotal{Model: name}
		}
		return byModel[name]
	}
	for _, row := range charges {
		if channels[row.ChannelID] == wallet {
			entry := total(row.Model)
			charge, _ := decimal.NewFromString(row.ChargeCny)
			entry.Charge = entry.Charge.Add(charge)
		}
	}
	for _, row := range costs {
		owner := channels[row.ChannelID]
		if row.Endpoint != "" {
			owner = endpoints[row.Endpoint]
		}
		if row.ChannelID == "" && row.Endpoint == "" {
			owner = row.WalletID
		}
		if owner != wallet {
			continue
		}
		entry := total(row.Model)
		cost, _ := decimal.NewFromString(row.CostCny)
		entry.Cost = entry.Cost.Add(cost)
		if row.MediaCharge != "" {
			charge, _ := decimal.NewFromString(row.MediaCharge)
			entry.Charge = entry.Charge.Add(charge)
			entry.Estimated = entry.Estimated.Add(cost)
		}
		if row.ReferenceCny != nil && row.MatchedCostCny != nil {
			ref, _ := decimal.NewFromString(*row.ReferenceCny)
			matched, _ := decimal.NewFromString(*row.MatchedCostCny)
			entry.Reference = entry.Reference.Add(ref)
			entry.Matched = entry.Matched.Add(matched)
		}
		incomplete, _ := decimal.NewFromString(row.Incomplete)
		entry.Incomplete += incomplete.IntPart()
	}
	rows := make([]supplierModelTotal, 0, len(byModel))
	for _, row := range byModel {
		rows = append(rows, *row)
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].Cost.Equal(rows[j].Cost) {
			return rows[i].Model < rows[j].Model
		}
		return rows[i].Cost.GreaterThan(rows[j].Cost)
	})
	return rows
}
