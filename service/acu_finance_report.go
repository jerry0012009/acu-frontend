package service

import (
	"bytes"
	"context"
	_ "embed"
	"errors"
	"fmt"
	"math"
	"net/http"
	"os"
	"os/exec"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/shopspring/decimal"
)

//go:embed acu_finance_pdf.py
var financePDFScript string

var FinanceReportZone = time.FixedZone("UTC+8", 8*60*60)

type financeTokenRates struct {
	Input  *float64 `json:"input"`
	Output *float64 `json:"output"`
	Read   *float64 `json:"read"`
	Write  *float64 `json:"write"`
}

type financeRate struct {
	Threshold int64              `json:"threshold"`
	Standard  financeTokenRates  `json:"standard"`
	Long      *financeTokenRates `json:"long,omitempty"`
}

type financeSupplierTier struct {
	Tier      string `json:"tier"`
	Threshold int64  `json:"thresholdTokens"`
	Prices    struct {
		Input  *float64 `json:"inputPricePerMillion"`
		Output *float64 `json:"outputPricePerMillion"`
		Read   *float64 `json:"cachedInputPricePerMillion"`
		Write  *float64 `json:"cacheWritePricePerMillion"`
	} `json:"prices"`
}

func financeCashRates(ctx context.Context) string {
	if strings.TrimSpace(os.Getenv("ACU_ROUTER_INTERNAL_URL")) == "" {
		return "{}"
	}
	response, err := acuRouterAdminRequestWithTimeout(ctx, 35*time.Second, http.MethodGet, "/internal/admin/channel-monitor?view=pricing&protocol=all", nil)
	if err != nil {
		common.SysLog("ACU finance report: current supply rates unavailable")
		return "{}"
	}
	defer response.Body.Close()
	var report struct {
		Profiles []struct {
			ID          string   `json:"executionProfileId"`
			Model       string   `json:"canonicalModel"`
			Protocols   []string `json:"executableProtocols"`
			Rank        *int     `json:"profileRank"`
			Eligibility string   `json:"routingEligibility"`
			Pricing     struct {
				Currency string                `json:"currency"`
				Tiers    []financeSupplierTier `json:"tiers"`
			} `json:"supplierPricing"`
		} `json:"profiles"`
	}
	if response.StatusCode != http.StatusOK {
		common.SysLog(fmt.Sprintf("ACU finance report: supply rate HTTP %d", response.StatusCode))
		return "{}"
	}
	if err := common.DecodeJson(response.Body, &report); err != nil {
		common.SysLog("ACU finance report: invalid supply rate response")
		return "{}"
	}
	type candidate struct {
		rank int
		id   string
		rate financeRate
	}
	rates := make(map[string]financeRate)
	modelRates := make(map[string]candidate)
	for _, p := range report.Profiles {
		if p.Pricing.Currency != "CNY" || p.ID == "" || p.Model == "" {
			continue
		}
		var rate financeRate
		for _, tier := range p.Pricing.Tiers {
			price := financeTokenRates{tier.Prices.Input, tier.Prices.Output, tier.Prices.Read, tier.Prices.Write}
			for _, component := range []**float64{&price.Input, &price.Output, &price.Read, &price.Write} {
				if *component != nil && (**component < 0 || math.IsNaN(**component) || math.IsInf(**component, 0)) {
					*component = nil
				}
			}
			switch tier.Tier {
			case "standard":
				rate.Standard = price
				rate.Threshold = tier.Threshold
			case "long_context":
				rate.Long = &price
			}
		}
		if rate.Standard.Input == nil || rate.Standard.Output == nil {
			continue
		}
		modelID := strings.ToLower(p.Model)
		rates["p|"+p.ID+"|"+modelID] = rate
		if p.Eligibility != "eligible" && p.Eligibility != "degraded" {
			continue
		}
		rank := math.MaxInt
		if p.Rank != nil && *p.Rank > 0 {
			rank = *p.Rank
		}
		for _, protocol := range append(p.Protocols, "") {
			key := "m|" + modelID + "|" + protocol
			if previous, ok := modelRates[key]; !ok || rank < previous.rank || (rank == previous.rank && p.ID < previous.id) {
				modelRates[key] = candidate{rank, p.ID, rate}
			}
		}
	}
	for key, chosen := range modelRates {
		rates[key] = chosen.rate
	}
	encoded, err := common.Marshal(rates)
	if err != nil {
		return "{}"
	}
	return string(encoded)
}

type financeTotals struct {
	Calls      int64           `json:"calls"`
	Input      int64           `json:"input"`
	Output     int64           `json:"output"`
	CacheRead  int64           `json:"cache_read"`
	CacheWrite int64           `json:"cache_write"`
	Revenue    decimal.Decimal `json:"revenue"`
	Cost       decimal.Decimal `json:"cost"`
}

type financePDFModel struct {
	Model string `json:"model"`
	financeTotals
}

type financePDFAccount struct {
	Username   string          `json:"username"`
	Email      string          `json:"email"`
	Status     string          `json:"status"`
	Role       string          `json:"role"`
	Registered string          `json:"registered"`
	Credit     decimal.Decimal `json:"credit"`
	Consumed   decimal.Decimal `json:"consumed"`
	Balance    decimal.Decimal `json:"balance"`
}

type financePDFLabel struct {
	Label                     string `json:"label"`
	Count                     int    `json:"count"`
	Credit, Consumed, Balance decimal.Decimal
}

type financePDFReport struct {
	Scope       string              `json:"scope"`
	Snapshot    string              `json:"snapshot"`
	Start       string              `json:"start"`
	End         string              `json:"end"`
	Accounts    []financePDFAccount `json:"accounts"`
	Labels      []financePDFLabel   `json:"labels"`
	Models      []financePDFModel   `json:"models"`
	Total       financeTotals       `json:"total"`
	HasCost     bool                `json:"has_cost"`
	HasFallback bool                `json:"has_fallback"`
}

func maskFinanceUsername(value string) string {
	runes := []rune(value)
	switch {
	case len(runes) > 6:
		return string(runes[:3]) + "**" + string(runes[len(runes)-3:])
	case len(runes) > 2:
		return string(runes[0]) + "**" + string(runes[len(runes)-1])
	case len(runes) > 0:
		return "**"
	default:
		return "-"
	}
}

func maskFinanceEmail(value string) string {
	at := strings.LastIndexByte(value, '@')
	if at < 0 {
		return "-"
	}
	runes := []rune(value[:at])
	return string(runes[:min(2, len(runes))]) + "***" + value[at:]
}

func financeEconomics(rows []model.FinanceReportUsage) ([]financePDFModel, financeTotals, bool, bool) {
	type sample struct {
		cost, revenue decimal.Decimal
		calls         int64
	}
	addSample := func(s sample, row model.FinanceReportUsage) sample {
		s.cost = s.cost.Add(row.KnownCost)
		s.revenue = s.revenue.Add(row.KnownRevenue)
		s.calls += row.KnownCalls
		return s
	}
	sameProtocol := make(map[[3]string]sample)
	sameModel := make(map[[2]string]sample)
	var overall sample
	for _, row := range rows {
		protocol := [3]string{row.Model, row.Kind, row.Protocol}
		key := [2]string{row.Model, row.Kind}
		sameProtocol[protocol] = addSample(sameProtocol[protocol], row)
		sameModel[key] = addSample(sameModel[key], row)
		overall = addSample(overall, row)
	}
	models := make(map[string]financeTotals)
	var total financeTotals
	available, missing := false, false
	for _, row := range rows {
		cost := row.Cost
		available = available || row.KnownCalls > 0 || cost.IsPositive()
		if row.MissingCalls > 0 {
			peer := sameProtocol[[3]string{row.Model, row.Kind, row.Protocol}]
			if peer.calls == 0 {
				peer = sameModel[[2]string{row.Model, row.Kind}]
			}
			switch {
			case row.Kind != "token" && peer.calls > 0:
				cost = cost.Add(peer.cost.Mul(decimal.NewFromInt(row.MissingCalls)).DivRound(decimal.NewFromInt(peer.calls), 12))
			case peer.calls > 0 && peer.revenue.IsPositive() && row.MissingRevenue.IsPositive():
				cost = cost.Add(peer.cost.Mul(row.MissingRevenue).DivRound(peer.revenue, 12))
			case peer.calls > 0:
				cost = cost.Add(peer.cost.Mul(decimal.NewFromInt(row.MissingCalls)).DivRound(decimal.NewFromInt(peer.calls), 12))
			case overall.revenue.IsPositive() && row.MissingRevenue.IsPositive():
				cost = cost.Add(overall.cost.Mul(row.MissingRevenue).DivRound(overall.revenue, 12))
			default:
				missing = true
			}
		}
		total.Calls += row.Calls
		total.Input += row.Input
		total.Output += row.Output
		total.CacheRead += row.CacheRead
		total.CacheWrite += row.CacheWrite
		total.Revenue = total.Revenue.Add(row.Revenue)
		total.Cost = total.Cost.Add(cost)
		item := models[row.Model]
		item.Calls += row.Calls
		item.Input += row.Input
		item.Output += row.Output
		item.CacheRead += row.CacheRead
		item.CacheWrite += row.CacheWrite
		item.Revenue = item.Revenue.Add(row.Revenue)
		item.Cost = item.Cost.Add(cost)
		models[row.Model] = item
	}
	items := make([]financePDFModel, 0, len(models))
	for name, m := range models {
		if m.Revenue.IsZero() && m.Cost.IsZero() {
			continue
		}
		items = append(items, financePDFModel{name, m})
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].Cost.Equal(items[j].Cost) {
			return items[i].Model < items[j].Model
		}
		return items[i].Cost.GreaterThan(items[j].Cost)
	})
	return items, total, available, missing
}

// The scopes use the same date journal and account snapshot. Reuse its small
// aggregate for consecutive downloads without repeating the historical scan.
var financeSnapshot = struct {
	sync.Mutex
	filter            model.FinanceReportFilter
	conversion        decimal.Decimal
	snapshot, expires time.Time
	accounts          []model.FinanceReportAccount
	usage             []model.FinanceReportUsage
}{}

func GenerateFinanceReport(ctx context.Context, filter model.FinanceReportFilter) ([]byte, error) {
	fx, quota := operation_setting.USDExchangeRate, common.QuotaPerUnit
	if fx <= 0 || quota <= 0 || math.IsNaN(fx) || math.IsNaN(quota) || math.IsInf(fx, 0) || math.IsInf(quota, 0) {
		return nil, errors.New("invalid finance report conversion")
	}
	conversion := decimal.NewFromFloat(fx).DivRound(decimal.NewFromFloat(quota), 16)
	financeSnapshot.Lock()
	snapshot := financeSnapshot.snapshot
	accounts, usage := financeSnapshot.accounts, financeSnapshot.usage
	key := filter
	key.Scope = ""
	reuse := key == financeSnapshot.filter && financeSnapshot.conversion.Equal(conversion) && time.Now().Before(financeSnapshot.expires)
	financeSnapshot.Unlock()
	if !reuse {
		rates := financeCashRates(ctx)
		snapshot = time.Now().In(FinanceReportZone)
		var err error
		accounts, usage, err = model.ReadFinanceReport(ctx, key, conversion, rates)
		if err != nil {
			return nil, err
		}
		financeSnapshot.Lock()
		financeSnapshot.filter, financeSnapshot.conversion = key, conversion
		financeSnapshot.snapshot, financeSnapshot.expires = snapshot, time.Now().Add(2*time.Minute)
		financeSnapshot.accounts, financeSnapshot.usage = accounts, usage
		financeSnapshot.Unlock()
		time.AfterFunc(2*time.Minute, func() {
			financeSnapshot.Lock()
			defer financeSnapshot.Unlock()
			if !time.Now().Before(financeSnapshot.expires) {
				financeSnapshot.accounts, financeSnapshot.usage = nil, nil
			}
		})
	}
	cohort := 0
	switch filter.Scope {
	case "enabled":
		cohort = 1
	case "consumed":
		cohort = 2
	}
	if cohort != 0 {
		scopeUsage := make([]model.FinanceReportUsage, 0, len(usage))
		for _, row := range usage {
			if row.Cohort&cohort != 0 {
				scopeUsage = append(scopeUsage, row)
			}
		}
		usage = scopeUsage
	}
	report := financePDFReport{
		Scope: filter.Scope, Snapshot: snapshot.Format("2006-01-02 15:04:05"),
		Accounts: make([]financePDFAccount, 0, len(accounts)),
	}
	report.Models, report.Total, report.HasCost, report.HasFallback = financeEconomics(usage)
	if filter.Start != 0 {
		report.Start = time.Unix(filter.Start, 0).In(FinanceReportZone).Format(time.DateOnly)
	}
	if filter.End != 0 {
		report.End = time.Unix(filter.End-1, 0).In(FinanceReportZone).Format(time.DateOnly)
	}
	labels := make(map[string]financePDFLabel)
	for _, user := range accounts {
		if filter.Scope == "enabled" && user.Status == common.UserStatusDisabled ||
			filter.Scope == "consumed" && user.UsedQuota <= 0 {
			continue
		}
		status := map[int]string{common.UserStatusEnabled: "正常", common.UserStatusDisabled: "禁用"}[user.Status]
		if user.DeletedAt.Valid {
			status = "已删除"
		}
		if status == "" {
			status = "未知"
		}
		role := map[int]string{common.RoleCommonUser: "用户", common.RoleAdminUser: "管理员", common.RoleRootUser: "超级管理员"}[user.Role]
		if role == "" {
			role = "其他"
		}
		registered := "未记录"
		if user.CreatedAt > 0 {
			registered = time.Unix(user.CreatedAt, 0).In(FinanceReportZone).Format(time.DateOnly)
		}
		consumed := decimal.NewFromInt(int64(user.UsedQuota)).Mul(conversion)
		balance := decimal.NewFromInt(int64(user.Quota)).Mul(conversion)
		credit := balance.Add(consumed)
		report.Accounts = append(report.Accounts, financePDFAccount{
			maskFinanceUsername(user.Username), maskFinanceEmail(user.Email), status, role, registered, credit, consumed, balance,
		})
		label := labels[user.Label]
		label.Label = user.Label
		label.Count++
		label.Credit = label.Credit.Add(credit)
		label.Consumed = label.Consumed.Add(consumed)
		label.Balance = label.Balance.Add(balance)
		labels[user.Label] = label
	}
	for _, label := range labels {
		report.Labels = append(report.Labels, label)
	}
	sort.Slice(report.Labels, func(i, j int) bool { return report.Labels[i].Label < report.Labels[j].Label })
	payload, err := common.Marshal(report)
	if err != nil {
		return nil, err
	}
	command := exec.CommandContext(ctx, "python3", "-c", financePDFScript)
	command.Stdin = bytes.NewReader(payload)
	pdf, err := command.Output()
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return nil, fmt.Errorf("finance PDF renderer: %w: %s", err, exit.Stderr)
		}
		return nil, fmt.Errorf("finance PDF renderer: %w", err)
	}
	if !bytes.HasPrefix(pdf, []byte("%PDF-")) || len(pdf) > 16<<20 {
		return nil, errors.New("invalid finance PDF output")
	}
	return pdf, nil
}
