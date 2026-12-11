package service

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
)

var ErrACUFinalizeRetry = errors.New("ACU settlement storage is temporarily unavailable")

func validateACUIdentifier(name, value string) error {
	value = strings.TrimSpace(value)
	if value == "" || len(value) > 128 {
		return fmt.Errorf("%s is invalid", name)
	}
	return nil
}

func parseACUCost(name, value string) (decimal.Decimal, error) {
	if strings.TrimSpace(value) == "" {
		value = "0"
	}
	cost, err := decimal.NewFromString(value)
	if err != nil || cost.IsNegative() {
		return decimal.Zero, fmt.Errorf("%s must be a non-negative decimal", name)
	}
	if cost.Exponent() < -10 {
		return decimal.Zero, fmt.Errorf("%s has more than 10 decimal places", name)
	}
	return cost, nil
}

func parseOptionalACUCost(value interface{}) (decimal.Decimal, bool) {
	switch typed := value.(type) {
	case string:
		cost, err := decimal.NewFromString(strings.TrimSpace(typed))
		return cost, err == nil && !cost.IsNegative()
	case float64:
		if typed < 0 {
			return decimal.Zero, false
		}
		cost, err := decimal.NewFromString(strconv.FormatFloat(typed, 'f', -1, 64))
		return cost, err == nil
	case float32:
		return parseOptionalACUCost(float64(typed))
	case int:
		return decimal.NewFromInt(int64(typed)), typed >= 0
	case int64:
		return decimal.NewFromInt(typed), typed >= 0
	case json.Number:
		cost, err := decimal.NewFromString(string(typed))
		return cost, err == nil && !cost.IsNegative()
	default:
		return decimal.Zero, false
	}
}

func addACUOfficialReferenceCost(
	breakdown map[string]interface{},
	userChargeCny, judgeOfficialPaygEquivalent, judgeCostCurrency string,
	usdExchangeRate float64,
) {
	officialCatalogCost, ok := parseOptionalACUCost(breakdown["official_catalog_cost_usd"])
	if !ok || officialCatalogCost.IsNegative() || usdExchangeRate <= 0 {
		return
	}
	officialReferenceCny := officialCatalogCost.Mul(decimal.NewFromFloat(usdExchangeRate))
	judgeUserCharge, judgeCharged := parseOptionalACUCost(breakdown["judge_user_charge_cny"])
	judgeOfficialCost, judgeReferenceKnown := parseOptionalACUCost(judgeOfficialPaygEquivalent)
	if judgeCharged && !judgeUserCharge.IsZero() {
		if judgeReferenceKnown && judgeCostCurrency == "CNY" && !judgeOfficialCost.IsZero() {
			breakdown["official_judge_reference_cost_usd"] =
				judgeOfficialCost.Div(decimal.NewFromFloat(usdExchangeRate)).StringFixed(10)
			officialReferenceCny = officialReferenceCny.Add(judgeOfficialCost)
		} else {
			return
		}
	}
	if officialReferenceCny.IsZero() {
		return
	}
	officialReferenceUsd := officialReferenceCny.Div(decimal.NewFromFloat(usdExchangeRate))
	breakdown["official_reference_cost_usd"] = officialReferenceUsd.StringFixed(10)
	userCharge, err := decimal.NewFromString(strings.TrimSpace(userChargeCny))
	if err == nil && !userCharge.IsNegative() {
		breakdown["channel_discount_multiplier"] =
			userCharge.Div(officialReferenceCny).StringFixed(10)
	}
}

func FinalizeACUUsage(request dto.ACUUsageFinalizeRequest, payloadHash string) (dto.ACUUsageFinalizeResponse, error) {
	for name, value := range map[string]string{
		"report_idempotency_key": request.ReportIdempotencyKey,
		"logical_request_id":     request.LogicalRequestID,
		"newapi_log_id":          request.NewAPILogID,
		"actual_model":           request.ActualModel,
		"provider":               request.Provider,
		"channel":                request.Channel,
	} {
		if err := validateACUIdentifier(name, value); err != nil {
			return dto.ACUUsageFinalizeResponse{}, err
		}
	}
	userID, err := strconv.Atoi(request.NewAPIUserID)
	if err != nil || userID <= 0 {
		return dto.ACUUsageFinalizeResponse{}, errors.New("newapi_user_id is invalid")
	}
	tokenID, err := strconv.Atoi(request.NewAPITokenID)
	if err != nil || tokenID <= 0 {
		return dto.ACUUsageFinalizeResponse{}, errors.New("newapi_token_id is invalid")
	}
	usageValues := []int64{request.Usage.InputTokens, request.Usage.CachedInputTokens, request.Usage.OutputTokens,
		request.Usage.ReasoningTokens, request.JudgeInputTokens, request.JudgeOutputTokens}
	for _, value := range usageValues {
		if value < 0 || value > int64(common.MaxQuota) {
			return dto.ACUUsageFinalizeResponse{}, errors.New("ACU usage token count is out of range")
		}
	}
	judgeCost, err := parseACUCost("judge_cost_usd", request.JudgeCostUSD)
	if err != nil {
		return dto.ACUUsageFinalizeResponse{}, err
	}
	providerCost, err := parseACUCost("provider_cost_usd", request.ProviderCostUSD)
	if err != nil {
		return dto.ACUUsageFinalizeResponse{}, err
	}
	failedCost, err := parseACUCost("failed_billed_cost_usd", request.FailedBilledCostUSD)
	if err != nil {
		return dto.ACUUsageFinalizeResponse{}, err
	}
	finalCost, err := parseACUCost("final_user_cost_usd", request.FinalUserCostUSD)
	if err != nil {
		return dto.ACUUsageFinalizeResponse{}, err
	}
	actualCashV2 := strings.TrimSpace(request.ActualTotalCashCostCNY) != "" || strings.TrimSpace(request.UserChargeCNY) != ""
	nominalProviderCost := providerCost
	providerBalanceCharge := decimal.Zero
	providerCreditCashCost := decimal.Zero
	providerBalanceCurrency := strings.TrimSpace(request.ProviderBalanceCurrency)
	effectiveProviderCash := decimal.Zero
	judgeCash := decimal.Zero
	failedAttemptCash := decimal.Zero
	actualTotalCash := decimal.Zero
	userChargeCny := decimal.Zero
	counterfactualCost := decimal.Zero
	judgeOfficialPaygEquivalent := decimal.Zero
	judgeCostCurrency := strings.TrimSpace(request.JudgeCostCurrency)
	judgeCostStatus := strings.TrimSpace(request.JudgeCostStatus)
	judgeCostSource := strings.TrimSpace(request.JudgeCostSource)
	if actualCashV2 {
		providerBalanceChargeRaw := request.ProviderBalanceCharge
		legacyProviderBalance := strings.TrimSpace(providerBalanceChargeRaw) == ""
		if legacyProviderBalance {
			providerBalanceChargeRaw = request.ProviderBalanceChargeUSD
		}
		for name, raw := range map[string]string{
			"nominal_provider_cost_usd":        request.NominalProviderCostUSD,
			"provider_balance_charge":          providerBalanceChargeRaw,
			"provider_credit_cash_cost_cny":    request.ProviderCreditCashCostCNY,
			"effective_provider_cash_cost_cny": request.EffectiveProviderCashCostCNY,
			"judge_cash_cost_cny":              request.JudgeCashCostCNY,
			"failed_attempt_cash_cost_cny":     request.FailedAttemptCashCostCNY,
			"actual_total_cash_cost_cny":       request.ActualTotalCashCostCNY,
			"user_charge_cny":                  request.UserChargeCNY,
		} {
			value, parseErr := parseACUCost(name, raw)
			if parseErr != nil {
				return dto.ACUUsageFinalizeResponse{}, parseErr
			}
			switch name {
			case "nominal_provider_cost_usd":
				nominalProviderCost = value
			case "provider_balance_charge":
				providerBalanceCharge = value
			case "provider_credit_cash_cost_cny":
				providerCreditCashCost = value
			case "effective_provider_cash_cost_cny":
				effectiveProviderCash = value
			case "judge_cash_cost_cny":
				judgeCash = value
			case "failed_attempt_cash_cost_cny":
				failedAttemptCash = value
			case "actual_total_cash_cost_cny":
				actualTotalCash = value
			case "user_charge_cny":
				userChargeCny = value
			}
		}
		if strings.TrimSpace(request.CounterfactualQualityCeilingCostCNY) != "" {
			counterfactualCost, err = parseACUCost("counterfactual_quality_ceiling_cost_cny", request.CounterfactualQualityCeilingCostCNY)
			if err != nil {
				return dto.ACUUsageFinalizeResponse{}, err
			}
		}
		judgeOfficialPaygEquivalent, err = parseACUCost(
			"judge_official_payg_equivalent_cost", request.JudgeOfficialPaygEquivalentCost,
		)
		if err != nil {
			return dto.ACUUsageFinalizeResponse{}, err
		}
		if judgeCostCurrency == "" {
			judgeCostCurrency = "CNY"
		}
		if judgeCostStatus == "" {
			if judgeCash.IsZero() {
				judgeCostStatus = "not_applicable"
			} else {
				judgeCostStatus = "verified"
			}
		}
		if judgeCostSource == "" {
			judgeCostSource = "legacy_closeai_cash_semantics"
		}
		if judgeCostCurrency != "CNY" {
			return dto.ACUUsageFinalizeResponse{}, errors.New("judge_cost_currency must be CNY")
		}
		validJudgeCostStatus := map[string]bool{
			"estimated_blended": true, "estimated_upper_bound": true,
			"verified": true, "mixed": true, "not_applicable": true,
		}
		if !validJudgeCostStatus[judgeCostStatus] {
			return dto.ACUUsageFinalizeResponse{}, errors.New("judge_cost_status is invalid")
		}
		if judgeCostSource == "" || len(judgeCostSource) > 256 {
			return dto.ACUUsageFinalizeResponse{}, errors.New("judge_cost_source is invalid")
		}
		if !nominalProviderCost.Equal(providerCost) {
			return dto.ACUUsageFinalizeResponse{}, errors.New("nominal_provider_cost_usd does not match provider_cost_usd")
		}
		if providerBalanceCurrency != "USD-denominated credits" {
			if legacyProviderBalance && providerBalanceCurrency == "" {
				providerBalanceCurrency = "USD-denominated credits"
			}
		}
		if providerBalanceCurrency != "USD-denominated credits" {
			return dto.ACUUsageFinalizeResponse{}, errors.New("provider_balance_currency must be USD-denominated credits")
		}
		if legacyProviderBalance && strings.TrimSpace(request.ProviderCreditCashCostCNY) == "" && !providerBalanceCharge.IsZero() {
			providerCreditCashCost = effectiveProviderCash.Div(providerBalanceCharge)
		}
		if providerBalanceCharge.Mul(providerCreditCashCost).Sub(effectiveProviderCash).Abs().
			GreaterThan(decimal.New(1, -10)) {
			return dto.ACUUsageFinalizeResponse{}, errors.New("effective_provider_cash_cost_cny does not match Provider Credits conversion")
		}
		if !effectiveProviderCash.Add(judgeCash).Add(failedAttemptCash).Equal(actualTotalCash) {
			return dto.ACUUsageFinalizeResponse{}, errors.New("actual_total_cash_cost_cny does not match the cash cost components")
		}
		if operation_setting.USDExchangeRate <= 0 {
			return dto.ACUUsageFinalizeResponse{}, errors.New("USD/CNY exchange rate is invalid")
		}
		finalCost = userChargeCny.Div(decimal.NewFromFloat(operation_setting.USDExchangeRate))
		if request.CostBreakdown == nil {
			request.CostBreakdown = map[string]interface{}{}
		}
		addACUOfficialReferenceCost(
			request.CostBreakdown,
			request.UserChargeCNY,
			request.JudgeOfficialPaygEquivalentCost,
			judgeCostCurrency,
			operation_setting.USDExchangeRate,
		)
		if version, _ := request.CostBreakdown["retail_price_version"].(string); version != "" {
			lockedFX, fxValid := parseOptionalACUCost(request.CostBreakdown["retail_fx_cny_per_usd"])
			multiplier, valid := parseOptionalACUCost(request.CostBreakdown["retail_model_multiplier"])
			reference, referenceValid := parseOptionalACUCost(request.CostBreakdown["retail_reference_amount_cny"])
			if !fxValid || lockedFX.IsZero() || !valid || multiplier.IsZero() || !referenceValid ||
				reference.Mul(multiplier).Sub(userChargeCny).Abs().GreaterThan(decimal.New(1, -8)) {
				return dto.ACUUsageFinalizeResponse{}, errors.New("invalid fixed model retail charge")
			}
			request.CostBreakdown["channel_discount_multiplier"] = multiplier.String()
			request.CostBreakdown["official_reference_cost_usd"] = reference.Div(lockedFX).StringFixed(10)
			finalCost = userChargeCny.Div(lockedFX)
		}
	} else if !judgeCost.Add(providerCost).Add(failedCost).Equal(finalCost) {
		return dto.ACUUsageFinalizeResponse{}, errors.New("final_user_cost_usd does not match the cost components")
	}
	if judgeCostCurrency == "" {
		judgeCostCurrency = "CNY"
	}
	if judgeCostStatus == "" {
		judgeCostStatus = "not_applicable"
	}
	if judgeCostSource == "" {
		judgeCostSource = "legacy_nominal_usd_semantics"
	}
	quotaDecimal := finalCost.Mul(decimal.NewFromFloat(common.QuotaPerUnit))
	finalQuota, clamp := common.QuotaFromDecimalChecked(quotaDecimal)
	if clamp != nil {
		return dto.ACUUsageFinalizeResponse{}, clamp
	}
	costBreakdown, err := common.Marshal(request.CostBreakdown)
	if err != nil {
		return dto.ACUUsageFinalizeResponse{}, err
	}
	chargeInput := model.ACUUsageChargeInput{
		ReportIdempotencyKey:                strings.TrimSpace(request.ReportIdempotencyKey),
		LogicalRequestId:                    strings.TrimSpace(request.LogicalRequestID),
		PayloadHash:                         payloadHash,
		UserId:                              userID,
		TokenId:                             tokenID,
		LogId:                               strings.TrimSpace(request.NewAPILogID),
		ActualModel:                         strings.TrimSpace(request.ActualModel),
		Provider:                            strings.TrimSpace(request.Provider),
		Channel:                             strings.TrimSpace(request.Channel),
		InputTokens:                         request.Usage.InputTokens,
		CachedInputTokens:                   request.Usage.CachedInputTokens,
		OutputTokens:                        request.Usage.OutputTokens,
		ReasoningTokens:                     request.Usage.ReasoningTokens,
		JudgeCostUsd:                        judgeCost.StringFixed(10),
		ProviderCostUsd:                     providerCost.StringFixed(10),
		FailedBilledCostUsd:                 failedCost.StringFixed(10),
		FinalUserCostUsd:                    finalCost.StringFixed(10),
		NominalProviderCostUsd:              nominalProviderCost.StringFixed(10),
		ProviderBalanceChargeUsd:            providerBalanceCharge.StringFixed(10),
		ProviderBalanceCharge:               providerBalanceCharge.StringFixed(10),
		ProviderBalanceCurrency:             providerBalanceCurrency,
		ProviderCreditCashCostCny:           providerCreditCashCost.StringFixed(10),
		EffectiveProviderCashCostCny:        effectiveProviderCash.StringFixed(10),
		JudgeCashCostCny:                    judgeCash.StringFixed(10),
		JudgeInputTokens:                    request.JudgeInputTokens,
		JudgeOutputTokens:                   request.JudgeOutputTokens,
		JudgeOfficialPaygEquivalentCost:     judgeOfficialPaygEquivalent.StringFixed(10),
		JudgeCostCurrency:                   judgeCostCurrency,
		JudgeCostStatus:                     judgeCostStatus,
		JudgeCostSource:                     judgeCostSource,
		JudgeProvider:                       strings.TrimSpace(request.JudgeProvider),
		JudgeModel:                          strings.TrimSpace(request.JudgeModel),
		FailedAttemptCashCostCny:            failedAttemptCash.StringFixed(10),
		ActualTotalCashCostCny:              actualTotalCash.StringFixed(10),
		UserChargeCny:                       userChargeCny.StringFixed(10),
		CounterfactualQualityCeilingCostCny: counterfactualCost.StringFixed(10),
		FinalQuota:                          finalQuota,
		CostBreakdownJson:                   string(costBreakdown),
	}
	record, alreadyProcessed, err := model.ApplyACUUsageCharge(chargeInput)
	if err != nil {
		if errors.Is(err, model.ErrACUInsufficientWallet) || errors.Is(err, model.ErrACUInsufficientToken) {
			if logErr := model.RecordACUUnsettledUsage(chargeInput); logErr != nil {
				if !errors.Is(logErr, gorm.ErrRecordNotFound) {
					return dto.ACUUsageFinalizeResponse{}, errors.Join(ErrACUFinalizeRetry, err, logErr)
				}
				return dto.ACUUsageFinalizeResponse{}, fmt.Errorf("%w; failed to record validated usage snapshot: %v", err, logErr)
			}
		} else if !errors.Is(err, model.ErrACUFinalizeRejected) && !errors.Is(err, gorm.ErrRecordNotFound) {
			return dto.ACUUsageFinalizeResponse{}, errors.Join(ErrACUFinalizeRetry, err)
		}
		return dto.ACUUsageFinalizeResponse{}, err
	}
	if err := model.CompleteACUUsage(record); err != nil {
		return dto.ACUUsageFinalizeResponse{}, errors.Join(ErrACUFinalizeRetry, err)
	}
	return dto.ACUUsageFinalizeResponse{Status: "acknowledged", AlreadyProcessed: alreadyProcessed}, nil
}
