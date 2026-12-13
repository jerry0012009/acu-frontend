package model

import (
	"context"
	"database/sql"
	"errors"
	"regexp"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/shopspring/decimal"
	"golang.org/x/sync/errgroup"
	"gorm.io/gorm"
)

type FinanceReportFilter struct {
	Scope string
	Start int64
	End   int64
}

type FinanceReportAccount struct {
	User
	Label string
}

type FinanceReportUsage struct {
	Cohort                                                 int
	Model, Kind, Protocol                                  string
	Calls, Input, Output, CacheRead, CacheWrite            int64
	Revenue, Cost, KnownCost, KnownRevenue, MissingRevenue decimal.Decimal
	KnownCalls, MissingCalls                               int64
}

// ReadFinanceReport aggregates the log for every account scope in one read.
// Accounts and logs share a snapshot when they use the same database.
func ReadFinanceReport(ctx context.Context, filter FinanceReportFilter, quotaToCNY decimal.Decimal, cashRates string) ([]FinanceReportAccount, []FinanceReportUsage, error) {
	var accounts []FinanceReportAccount
	var usage []FinanceReportUsage
	readLog := func(tx *gorm.DB) error {
		var err error
		shortRange := filter.Start != 0 && filter.End != 0 && filter.End-filter.Start < 8*86400
		if tx.Dialector.Name() == "postgres" && !shortRange {
			usage, err = financePostgresHistory(tx, filter, accounts, quotaToCNY, cashRates)
		} else {
			usage, err = financeUsage(tx, filter, accounts, quotaToCNY, cashRates, DB == LOG_DB, 0, 0)
		}
		return err
	}
	err := financeReadOnly(DB.WithContext(ctx), "", func(tx *gorm.DB) error {
		groups, err := loadUserLabelGroups(tx)
		if err != nil {
			return err
		}
		var users []User
		q := tx.Unscoped().Select("id", "username", "email", "status", "role", "created_at", "deleted_at", "quota", "used_quota", "aff_code").
			Order("used_quota DESC, id ASC").Limit(10001)
		if err := q.Find(&users).Error; err != nil {
			return err
		}
		if len(users) > 10000 {
			return errors.New("finance report account limit exceeded")
		}
		accounts = make([]FinanceReportAccount, 0, len(users))
		for _, user := range users {
			accounts = append(accounts, FinanceReportAccount{User: user, Label: groups.LabelFor(&user)})
		}
		if DB == LOG_DB {
			return readLog(tx)
		}
		return nil
	})
	if err == nil && DB != LOG_DB {
		err = financeReadOnly(LOG_DB.WithContext(ctx), "", readLog)
	}
	return accounts, usage, err
}

func financeReadOnly(db *gorm.DB, snapshot string, read func(*gorm.DB) error) error {
	isolation := sql.LevelRepeatableRead
	if db.Dialector.Name() == "sqlite" {
		isolation = sql.LevelSerializable
	}
	return db.Transaction(func(tx *gorm.DB) error {
		switch db.Dialector.Name() {
		case "postgres":
			if snapshot != "" {
				if err := tx.Exec("SET TRANSACTION SNAPSHOT '" + snapshot + "'").Error; err != nil {
					return err
				}
			}
			if err := tx.Exec("SET LOCAL statement_timeout = '200s'").Error; err != nil {
				return err
			}
			if err := tx.Exec("SET LOCAL lock_timeout = '1s'").Error; err != nil {
				return err
			}
			if err := tx.Exec("SET LOCAL work_mem = '24MB'").Error; err != nil {
				return err
			}
		}
		return read(tx)
	}, &sql.TxOptions{ReadOnly: true, Isolation: isolation})
}

var financeSnapshotID = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{8}-[0-9]{1,10}$`)

// Keep broad reports on indexed, bounded primary-key ranges. Import the same
// read-only snapshot in both readers so open billing activity cannot move a
// log or its settlement across batches.
func financePostgresHistory(tx *gorm.DB, filter FinanceReportFilter, accounts []FinanceReportAccount, conversion decimal.Decimal, rates string) ([]FinanceReportUsage, error) {
	var bounds struct{ First, Last int64 }
	q := tx.Table("logs").Select("COALESCE(MIN(id),0) AS first,COALESCE(MAX(id),0) AS last")
	if filter.Start != 0 {
		q = q.Where("created_at >= ?", filter.Start)
	}
	if filter.End != 0 {
		q = q.Where("created_at < ?", filter.End)
	}
	if err := q.Take(&bounds).Error; err != nil {
		return nil, err
	}
	if bounds.Last == 0 {
		return nil, nil
	}
	size := max(int64(40000), (bounds.Last-bounds.First)/64+1)
	batches := make([][]FinanceReportUsage, (bounds.Last-bounds.First)/size+1)
	db, err := LOG_DB.DB()
	if err != nil {
		return nil, err
	}
	openLimit := db.Stats().MaxOpenConnections
	if len(batches) == 1 || (openLimit > 0 && openLimit < 4) {
		for index := range batches {
			first := bounds.First + int64(index)*size
			last := min(first+size-1, bounds.Last)
			rows, err := financeUsage(tx, filter, accounts, conversion, rates, DB == LOG_DB, first, last)
			if err != nil {
				return nil, err
			}
			batches[index] = rows
		}
	} else {
		var snapshot string
		if err := tx.Raw("SELECT pg_export_snapshot()").Scan(&snapshot).Error; err != nil {
			return nil, err
		}
		if !financeSnapshotID.MatchString(snapshot) {
			return nil, errors.New("invalid PostgreSQL finance snapshot")
		}
		group, ctx := errgroup.WithContext(tx.Statement.Context)
		group.SetLimit(2)
		for index := range batches {
			if ctx.Err() != nil {
				break
			}
			first := bounds.First + int64(index)*size
			last := min(first+size-1, bounds.Last)
			group.Go(func() error {
				return financeReadOnly(LOG_DB.WithContext(ctx), snapshot, func(batch *gorm.DB) error {
					var err error
					batches[index], err = financeUsage(batch, filter, accounts, conversion, rates, DB == LOG_DB, first, last)
					return err
				})
			})
		}
		if err := group.Wait(); err != nil {
			return nil, err
		}
		if err := tx.Statement.Context.Err(); err != nil {
			return nil, err
		}
	}
	var totals []FinanceReportUsage
	for _, rows := range batches {
		totals = append(totals, rows...)
	}
	return totals, nil
}

func financeUsage(tx *gorm.DB, filter FinanceReportFilter, accounts []FinanceReportAccount, quotaToCNY decimal.Decimal, cashRates string, joinLedger bool, firstID, lastID int64) ([]FinanceReportUsage, error) {
	dialect := tx.Dialector.Name()
	var safeJSON func(string) string
	var field func(string, string) string
	var number func(string) string
	var concat func(...string) string
	var lookup func(string, string) string
	var rateNumber func(string) string
	cashBook := "?"
	switch dialect {
	case "postgres":
		safeJSON = func(s string) string { return "CASE WHEN left(" + s + ",1) = '{' THEN " + s + "::jsonb END" }
		field = func(s, path string) string { return "(" + s + " #>> '{" + strings.ReplaceAll(path, ".", ",") + "}') " }
		number = func(s string) string {
			return "CASE WHEN " + s + " ~ '^[0-9]{1,19}([.][0-9]{1,24}){0,1}$' THEN (" + s + ")::numeric END"
		}
		concat = func(parts ...string) string { return strings.Join(parts, " || ") }
		lookup = func(s, key string) string { return "(" + s + " -> (" + key + "))" }
		cashBook = "CAST(? AS jsonb)"
		rateNumber = func(s string) string { return "(" + s + ")::numeric" }
	case "mysql":
		safeJSON = func(s string) string { return "CASE WHEN JSON_VALID(" + s + ") THEN " + s + " END" }
		field = func(s, path string) string {
			return "NULLIF(JSON_UNQUOTE(JSON_EXTRACT(" + s + ", '$." + path + "')), 'null')"
		}
		number = func(s string) string {
			return "CASE WHEN " + s + " REGEXP '^[0-9]{1,19}([.][0-9]{1,24}){0,1}$' THEN CAST(" + s + " AS DECIMAL(44,24)) END"
		}
		concat = func(parts ...string) string { return "CONCAT(" + strings.Join(parts, ", ") + ")" }
		lookup = func(s, key string) string { return "JSON_EXTRACT(" + s + ", CONCAT('$.', JSON_QUOTE(" + key + ")))" }
		rateNumber = func(s string) string { return "CAST(" + s + " AS DECIMAL(44,24))" }
	case "sqlite":
		safeJSON = func(s string) string { return "CASE WHEN json_valid(" + s + ") THEN " + s + " END" }
		field = func(s, path string) string { return "json_extract(" + s + ", '$." + path + "')" }
		number = func(s string) string {
			return "CASE WHEN CAST(" + s + " AS TEXT) GLOB '*[0-9]*' AND CAST(" + s + " AS TEXT) NOT GLOB '*[^0-9.]*' THEN CAST(" + s + " AS NUMERIC) END"
		}
		concat = func(parts ...string) string { return strings.Join(parts, " || ") }
		lookup = func(s, key string) string { return "json_extract(" + s + ", '$.' || json_quote(" + key + "))" }
		rateNumber = func(s string) string { return s }
	default:
		return nil, errors.New("finance report requires a relational usage log")
	}

	args := []any{}
	var where strings.Builder
	where.WriteString(" WHERE l.type IN (2,5,6)")
	if lastID != 0 {
		where.WriteString(" AND l.id >= ? AND l.id <= ?")
		args = append(args, firstID, lastID)
	}
	if filter.Start != 0 {
		where.WriteString(" AND l.created_at >= ?")
		args = append(args, filter.Start)
	}
	if filter.End != 0 {
		where.WriteString(" AND l.created_at < ?")
		args = append(args, filter.End)
	}
	cohort := "CASE WHEN u.id IS NOT NULL AND COALESCE(u.status,0)<>2 THEN 1 ELSE 0 END + CASE WHEN u.used_quota>0 THEN 2 ELSE 0 END"
	userJoin := " LEFT JOIN users u ON u.id=l.user_id"
	if !joinLedger {
		userJoin = ""
		enabled, consumed := []int{-1}, []int{-1}
		for _, account := range accounts {
			if account.Status != common.UserStatusDisabled {
				enabled = append(enabled, account.Id)
			}
			if account.UsedQuota > 0 {
				consumed = append(consumed, account.Id)
			}
		}
		cohort = "CASE WHEN l.user_id IN ? THEN 1 ELSE 0 END + CASE WHEN l.user_id IN ? THEN 2 ELSE 0 END"
		args = append([]any{enabled, consumed}, args...)
	}
	ledger := ""
	ledgerFields := "CAST(NULL AS DECIMAL(24,16)) AS ledger_cost, CAST(NULL AS DECIMAL(24,16)) AS ledger_charge, CAST(NULL AS DECIMAL(24,16)) AS ledger_provider_cost"
	if joinLedger {
		identity := "f.log_id=l.request_id AND f.user_id=l.user_id AND f.token_id=l.token_id"
		if dialect == "postgres" {
			guard := ""
			if lastID != 0 {
				// Most matched settlements cluster near the call timestamps.
				// Read these through the paid-settlement index in one pass.
				// The exact identity lookup still covers delayed and free rows.
				var times struct{ First, Last int64 }
				if err := tx.Table("logs").Select("COALESCE(MIN(created_at),0) AS first,COALESCE(MAX(created_at),0) AS last").
					Where("id >= ? AND id <= ?", firstID, lastID).Take(&times).Error; err != nil {
					return nil, err
				}
				ledger = " LEFT JOIN (SELECT DISTINCT ON (log_id,user_id,token_id) log_id,user_id,token_id,actual_total_cash_cost_cny, user_charge_cny, effective_provider_cash_cost_cny FROM acu_usage_finalizes WHERE status='finalized' AND final_quota>0 AND created_at>=? AND created_at<=? ORDER BY log_id,user_id,token_id,id DESC) batch_ledger" +
					" ON batch_ledger.log_id=l.request_id AND batch_ledger.user_id=l.user_id AND batch_ledger.token_id=l.token_id"
				args = append([]any{times.First - 86400, times.Last + 86400}, args...)
				guard = "batch_ledger.log_id IS NULL AND "
			}
			ledger += " LEFT JOIN LATERAL (SELECT actual_total_cash_cost_cny AS ledger_cost, user_charge_cny AS ledger_charge, effective_provider_cash_cost_cny AS ledger_provider_cost FROM acu_usage_finalizes f WHERE " +
				guard + identity + " AND status='finalized' ORDER BY f.id DESC LIMIT 1) f ON TRUE"
			ledgerFields = "f.ledger_cost, f.ledger_charge, f.ledger_provider_cost"
			if lastID != 0 {
				ledgerFields = "COALESCE(batch_ledger.actual_total_cash_cost_cny,f.ledger_cost) AS ledger_cost, COALESCE(batch_ledger.user_charge_cny,f.ledger_charge) AS ledger_charge, COALESCE(batch_ledger.effective_provider_cash_cost_cny,f.ledger_provider_cost) AS ledger_provider_cost"
			}
		} else {
			// A single row per log identity keeps a delayed retry from
			// multiplying the original request's financial facts.
			ledger = " LEFT JOIN (SELECT log_id, user_id, token_id, MAX(actual_total_cash_cost_cny) AS ledger_cost, MAX(user_charge_cny) AS ledger_charge, MAX(effective_provider_cash_cost_cny) AS ledger_provider_cost FROM acu_usage_finalizes WHERE status='finalized' GROUP BY log_id,user_id,token_id) f ON " + identity
			ledgerFields = "f.ledger_cost, f.ledger_charge, f.ledger_provider_cost"
		}
	}

	metadata := safeJSON("l.other")
	lateral := ""
	if dialect == "postgres" {
		lateral = " CROSS JOIN LATERAL (SELECT " + metadata + " AS j OFFSET 0) metadata"
		metadata = "metadata.j"
	}
	raw := "SELECT (" + cohort + ") AS cohort, l.type, l.model_name, COALESCE(l.quota,0) AS quota, COALESCE(l.prompt_tokens,0) AS prompt, COALESCE(l.completion_tokens,0) AS output, " +
		"COALESCE(l.request_id,'') AS request_id, " + ledgerFields + ", " + metadata + " AS j FROM logs l" + userJoin + ledger + lateral + where.String()
	b := func(key string) string {
		return "COALESCE(NULLIF(" + field("j", "admin_info.acu_cost_breakdown."+key) + ",''),NULLIF(" + field("j", "acu_cost_breakdown."+key) + ",''))"
	}
	j := func(key string) string { return field("j", key) }
	coalesce := func(expressions ...string) string { return "COALESCE(" + strings.Join(expressions, ",") + ")" }
	path := "LOWER(" + coalesce(b("protocol"), j("request_path"), "''") + ")"
	model := "LOWER(" + coalesce(b("canonical_model"), "NULLIF("+j("actual_model")+",'')", "NULLIF(model_name,'')", "'—'") + ")"
	precisionWrite := "(" + coalesce(number(j("cache_creation_tokens_5m")), "0") + "+" + coalesce(number(j("cache_creation_tokens_1h")), "0") + ")"
	cacheWrite := coalesce("NULLIF("+precisionWrite+",0)", number(j("cache_creation_tokens")), number(j("cache_write_tokens")), number(b("cache_creation_input_tokens")), "0")
	protocol := "CASE WHEN " + path + " LIKE '%messages%' THEN 'messages' WHEN " + path + " LIKE '%responses%' THEN 'responses' WHEN " + path + " LIKE '%chat%completions%' THEN 'chat_completions' WHEN " + path + " LIKE '%gemini%' OR " + path + " LIKE '%generatecontent%' THEN 'gemini' WHEN " + path + " LIKE '%systemone%' THEN 'systemone' ELSE '' END"
	fields := "SELECT cohort,type, quota, prompt, output, " + model + " AS model, " + protocol + " AS protocol, " +
		coalesce(number(j("cached_input_tokens")), number(j("cache_tokens")), number(b("cached_input_tokens")), "0") + " AS cache_read, " + cacheWrite + " AS cache_write, " +
		b("execution_profile_id") + " AS profile, " + coalesce(b("input_token_accounting_mode"), b("retail_input_accounting_mode"), j("usage_semantic"), "''") + " AS accounting, " +
		coalesce(b("costCompletenessStatus"), b("cost_status"), "''") + " AS completeness, " +
		coalesce("NULLIF("+number(j("actual_total_cash_cost_cny"))+",0)", "NULLIF("+number(b("actual_total_cash_cost_cny"))+",0)", "ledger_cost") + " AS real_cost, " +
		coalesce(number(b("effective_provider_cash_cost_cny")), "ledger_provider_cost", "0") + " AS real_provider, " +
		coalesce(number(j("user_charge_cny")), number(j("migration_estimated_charge_cny")), "NULLIF(ledger_charge,0)") + " AS exact_charge, " +
		coalesce(j("acu_billing_status"), "''") + " AS billing_status, " +
		coalesce(number(b("provider_credit_cash_cost_cny")), "0") + " AS cash_rate, " + number(b("billing_multiplier")) + " AS rate_multiplier, " +
		b("provider_balance_currency") + " AS supplier_currency, " +
		number(b("billing_prices.inputPricePerMillion")) + " AS stamp_input, " + number(b("billing_prices.outputPricePerMillion")) + " AS stamp_output, " +
		number(b("billing_prices.cachedInputPricePerMillion")) + " AS stamp_read, " + number(b("billing_prices.cacheWritePricePerMillion")) + " AS stamp_write, " +
		"CASE WHEN request_id LIKE 'migration:%' THEN 1 ELSE 0 END AS imported, " +
		"CASE WHEN " + j("actual_quota") + " IS NOT NULL THEN 1 ELSE 0 END AS adjustment, " +
		"CASE WHEN " + j("violation_fee") + " IN ('true','1') THEN 1 ELSE 0 END AS violation FROM (" + raw + ") raw"
	if dialect == "sqlite" {
		fields = strings.ReplaceAll(fields, "IN ('true','1')", "IN ('true','1',1)")
	}

	// For SQL engines which inline derived tables, avoid expanding large JSON
	// expressions throughout the price and aggregation stages on PostgreSQL.
	from := func(name, query string) string { return "(" + query + ") " + name }
	with := ""
	var ctes []string
	stage := func(name, query string) string { return "(" + query + ") " + name }
	if dialect == "postgres" {
		// Deferred string assembly keeps placeholders in the order they appear.
		var version int
		if err := tx.Raw("SELECT current_setting('server_version_num')::integer").Scan(&version).Error; err != nil {
			return nil, err
		}
		materialized := ""
		if version >= 110000 {
			if err := tx.Exec("SET LOCAL jit = off").Error; err != nil {
				return nil, err
			}
		}
		if version >= 120000 {
			materialized = " MATERIALIZED"
		}
		ctes = append(ctes, "finance_fields AS"+materialized+" ("+fields+")")
		stage = func(name, query string) string {
			barrier := ""
			if name == "p" {
				barrier = materialized
			}
			ctes = append(ctes, name+" AS"+barrier+" ("+query+")")
			return name
		}
		from = func(name, query string) string {
			if name == "finance_fields" {
				return name
			}
			return "(" + query + ") " + name
		}
	}
	greatest := "GREATEST"
	if dialect == "sqlite" {
		greatest = "MAX"
	}
	normalized := "SELECT finance_fields.*, CASE WHEN accounting IN ('excludes_cached','anthropic') OR (accounting='' AND (protocol='messages' OR (imported=1 AND protocol='' AND model LIKE 'claude-%'))) THEN prompt ELSE " + greatest + "(prompt-cache_read-cache_write,0) END AS input, " +
		"CASE WHEN model LIKE 'doubao-seedance%' OR model LIKE 'grok-imagine-video%' OR model LIKE 'veo%' OR model LIKE 'sora%' OR model LIKE 'kling%' OR model LIKE 'wan2%' THEN 'video' " +
		"WHEN model LIKE 'gpt-image%' OR model LIKE 'grok-imagine-image%' OR model LIKE 'imagen%' OR model LIKE '%-image%' OR model LIKE '%nano-banana%' THEN 'image' ELSE 'token' END AS kind, " +
		"CASE WHEN type=6 THEN -quota * CAST(? AS DECIMAL(24,16)) WHEN type=2 AND billing_status NOT IN ('pending','unsettled') THEN COALESCE(exact_charge, quota * CAST(? AS DECIMAL(24,16))) ELSE 0 END AS revenue " +
		"FROM " + from("finance_fields", fields)
	conversion := quotaToCNY.String()
	if dialect == "postgres" {
		args = append(args, conversion, conversion)
	} else {
		args = append([]any{conversion, conversion}, args...)
	}

	tariff := "COALESCE(" + lookup("book", concat("'p|'", "COALESCE(profile,'')", "'|'", "model")) + "," +
		lookup("book", concat("'m|'", "model", "'|'", "protocol")) + "," + lookup("book", concat("'m|'", "model", "'|'")) + ")"
	normalizedSource := stage("n", normalized)
	priceBook := " CROSS JOIN (SELECT " + cashBook + " AS book) price_book"
	if dialect == "postgres" {
		// Materialize the single JSON book row so a bound parameter is decoded
		// once, even when thousands of historical calls need a current tariff.
		ctes = append(ctes, "price_book AS (SELECT "+cashBook+" AS book OFFSET 0)")
		priceBook = " CROSS JOIN price_book"
	}
	pricing := "SELECT n.*, CASE WHEN type<>2 OR adjustment=1 OR violation=1 OR input+output+cache_read+cache_write=0 OR (real_cost>0 AND completeness NOT IN ('provider_cost_unknown','partially_estimated')) OR completeness='complete' THEN NULL ELSE " + tariff + " END AS rate " +
		"FROM " + normalizedSource + priceBook
	args = append(args, cashRates)
	tiers := "SELECT p.*, CASE WHEN " + rateNumber(field("rate", "threshold")) + ">0 AND input+cache_read+cache_write>" + rateNumber(field("rate", "threshold")) +
		" THEN " + lookup("rate", "'long'") + " ELSE " + lookup("rate", "'standard'") + " END AS tier FROM " + stage("p", pricing)
	multiply := func(rates [4]string) string {
		var products []string
		for i, tokens := range []string{"input", "output", "cache_read", "cache_write"} {
			products = append(products, "CASE WHEN "+tokens+"=0 THEN 0 ELSE "+tokens+" * "+rates[i]+" END")
		}
		return "(" + strings.Join(products, " + ") + ")/1000000.0"
	}
	stamped := multiply([4]string{"stamp_input", "stamp_output", "stamp_read", "stamp_write"})
	current := multiply([4]string{rateNumber(field("tier", "input")), rateNumber(field("tier", "output")), rateNumber(field("tier", "read")), rateNumber(field("tier", "write"))})
	resolved := "SELECT t.*, COALESCE(CASE WHEN input+output+cache_read+cache_write>0 AND (supplier_currency IN ('CNY','CNY-denominated credits') OR (cash_rate>0 AND rate_multiplier>0)) THEN " + stamped +
		" * CASE WHEN supplier_currency IN ('CNY','CNY-denominated credits') THEN 1 ELSE cash_rate*rate_multiplier END END," + current + ") AS estimated FROM " + stage("t", tiers)
	cost := "SELECT r.*, CASE WHEN type=6 OR adjustment=1 OR violation=1 THEN 0 WHEN completeness='complete' AND imported=0 THEN COALESCE(real_cost,0) " +
		"WHEN real_cost>0 AND completeness NOT IN ('provider_cost_unknown','partially_estimated') THEN real_cost " +
		"WHEN real_provider>0 AND real_cost>0 THEN real_cost " +
		"WHEN estimated IS NOT NULL THEN " + greatest + "(COALESCE(real_cost,0)-real_provider,0)+estimated " +
		"WHEN revenue>0 OR (type=2 AND input+output+cache_read+cache_write>0) THEN NULL ELSE COALESCE(real_cost,0) END AS resolved_cost FROM " + stage("r", resolved)
	costs := stage("costs", cost)
	if len(ctes) > 0 {
		with = "WITH " + strings.Join(ctes, ", ") + " "
	}
	query := with + "SELECT cohort,model,kind,protocol,COUNT(CASE WHEN type=2 AND adjustment=0 THEN 1 END) AS calls, " +
		"COALESCE(SUM(input),0) AS input, COALESCE(SUM(output),0) AS output, COALESCE(SUM(cache_read),0) AS cache_read, COALESCE(SUM(cache_write),0) AS cache_write, " +
		"COALESCE(SUM(revenue),0) AS revenue, COALESCE(SUM(COALESCE(resolved_cost," + greatest + "(COALESCE(real_cost,0)-real_provider,0))),0) AS cost, " +
		"COALESCE(SUM(CASE WHEN type=2 AND adjustment=0 AND violation=0 AND resolved_cost IS NOT NULL AND revenue>0 THEN resolved_cost ELSE 0 END),0) AS known_cost, " +
		"COALESCE(SUM(CASE WHEN type=2 AND adjustment=0 AND violation=0 AND resolved_cost IS NOT NULL AND revenue>0 THEN revenue ELSE 0 END),0) AS known_revenue, " +
		"COALESCE(SUM(CASE WHEN resolved_cost IS NULL AND revenue>0 THEN revenue ELSE 0 END),0) AS missing_revenue, " +
		"COUNT(CASE WHEN type=2 AND adjustment=0 AND violation=0 AND resolved_cost IS NOT NULL AND revenue>0 THEN 1 END) AS known_calls, " +
		"COUNT(CASE WHEN resolved_cost IS NULL THEN 1 END) AS missing_calls FROM " + costs + " GROUP BY cohort,model,kind,protocol LIMIT 10001"
	var rows []FinanceReportUsage
	if err := tx.Raw(query, args...).Scan(&rows).Error; err != nil {
		return nil, err
	}
	if len(rows) > 10000 {
		return nil, errors.New("finance report model limit exceeded")
	}
	return rows, nil
}
