package controller

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"slices"
	"sort"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
)

type acuPricingAuto struct {
	ModelID            string `json:"modelId"`
	DisplayName        string `json:"displayName"`
	Description        string `json:"description"`
	PricingLabel       string `json:"pricingLabel"`
	PricingDescription string `json:"pricingDescription"`
}

type acuCatalogPayable struct {
	ModelMultiplier          string                    `json:"modelMultiplier,omitempty"`
	RetailModelMultiplier    string                    `json:"retailModelMultiplier,omitempty"`
	PriceVersion             string                    `json:"priceVersion,omitempty"`
	ContextTiers             *dto.ACUContextTierPrices `json:"contextTiers,omitempty"`
	InputCNYPerMillion       float64                   `json:"inputCnyPerMillion"`
	OutputCNYPerMillion      float64                   `json:"outputCnyPerMillion"`
	CachedInputCNYPerMillion *float64                  `json:"cachedInputCnyPerMillion"`
	CacheWriteCNYPerMillion  *float64                  `json:"cacheWriteCnyPerMillion"`
	PricingPolicyVersion     string                    `json:"pricingPolicyVersion"`
}

func (price *acuCatalogPayable) public() *model.PricingPayable {
	if price == nil {
		return nil
	}
	return &model.PricingPayable{
		ModelMultiplier:       price.ModelMultiplier,
		RetailModelMultiplier: price.RetailModelMultiplier,
		PriceVersion:          price.PriceVersion,
		ContextTiers:          price.ContextTiers,
		InputCNYPerMillion:    price.InputCNYPerMillion, OutputCNYPerMillion: &price.OutputCNYPerMillion,
		CachedInputCNYPerMillion: price.CachedInputCNYPerMillion,
		CacheWriteCNYPerMillion:  price.CacheWriteCNYPerMillion,
		PricingPolicyVersion:     price.PricingPolicyVersion,
	}
}

type acuCatalogReference struct {
	ContextTiers             *dto.ACUContextTierPrices `json:"contextTiers,omitempty"`
	InputCNYPerMillion       float64                   `json:"inputCnyPerMillion"`
	OutputCNYPerMillion      float64                   `json:"outputCnyPerMillion"`
	CachedInputCNYPerMillion *float64                  `json:"cachedInputCnyPerMillion"`
	CacheWriteCNYPerMillion  *float64                  `json:"cacheWriteCnyPerMillion"`
	SourceType               string                    `json:"sourceType"`
	SourceName               string                    `json:"sourceName"`
	ObservedAt               string                    `json:"observedAt"`
	OriginalCurrency         string                    `json:"originalCurrency"`
	FXCNYPerUSD              *float64                  `json:"fxCnyPerUsd"`
}

func (price *acuCatalogReference) public() *model.PricingReference {
	if price == nil {
		return nil
	}
	return &model.PricingReference{
		ContextTiers:       price.ContextTiers,
		InputCNYPerMillion: price.InputCNYPerMillion, OutputCNYPerMillion: price.OutputCNYPerMillion,
		CachedInputCNYPerMillion: price.CachedInputCNYPerMillion, SourceType: price.SourceType,
		SourceName: price.SourceName, ObservedAt: price.ObservedAt, OriginalCurrency: price.OriginalCurrency,
		FXCNYPerUSD:             price.FXCNYPerUSD,
		CacheWriteCNYPerMillion: price.CacheWriteCNYPerMillion,
	}
}

type acuPricingResponse struct {
	ModelID                                string                            `json:"modelId"`
	DisplayName                            string                            `json:"displayName"`
	Role                                   string                            `json:"role"`
	InputPricePerMillion                   float64                           `json:"inputPricePerMillion"`
	OutputPricePerMillion                  float64                           `json:"outputPricePerMillion"`
	CachedInputPricePerMillion             float64                           `json:"cachedInputPricePerMillion"`
	EffectiveInputPriceCNYPerMillion       float64                           `json:"effectiveInputPriceCnyPerMillion"`
	EffectiveOutputPriceCNYPerMillion      float64                           `json:"effectiveOutputPriceCnyPerMillion"`
	EffectiveCachedInputPriceCNYPerMillion float64                           `json:"effectiveCachedInputPriceCnyPerMillion"`
	Payable                                *acuCatalogPayable                `json:"payable"`
	PayableByProtocol                      map[string]*acuCatalogPayable     `json:"payableByProtocol"`
	Reference                              *acuCatalogReference              `json:"reference"`
	OfficialReference                      *acuCatalogReference              `json:"officialReference"`
	CostCurrency                           string                            `json:"costCurrency"`
	CostSemantics                          string                            `json:"costSemantics"`
	CurveProfile                           string                            `json:"curveProfile"`
	ProfileConfidence                      string                            `json:"profileConfidence"`
	Curve                                  []acuCurvePoint                   `json:"curve"`
	Protocol                               string                            `json:"protocol"`
	ToolCall                               bool                              `json:"toolCall"`
	Reasoning                              bool                              `json:"reasoning"`
	ActiveInAcuAuto                        bool                              `json:"activeInAcuAuto"`
	Status                                 string                            `json:"status"`
	HealthyChannelCount                    int                               `json:"healthyChannelCount"`
	CurrentlyEligible                      bool                              `json:"currentlyEligible"`
	TemporarilyUnavailableReason           *string                           `json:"temporarilyUnavailableReason"`
	CapabilityBenchmark                    *model.PricingCapabilityBenchmark `json:"capability_benchmark"`
}

type acuCurvePoint = model.ACUPricingCurvePoint

type acuCurveModelStatus struct {
	ModelID                      string   `json:"modelId"`
	Statuses                     []string `json:"statuses"`
	HealthyChannelCount          int      `json:"healthyChannelCount"`
	TemporarilyUnavailableReason *string  `json:"temporarilyUnavailableReason"`
}

type acuPricingCatalog struct {
	SchemaVersion        string                `json:"schemaVersion"`
	SourceCatalogVersion string                `json:"sourceCatalogVersion"`
	PricingVersion       string                `json:"pricingVersion"`
	DisplayMode          string                `json:"displayMode"`
	Auto                 acuPricingAuto        `json:"auto"`
	Responses            []acuPricingResponse  `json:"responses"`
	CurveModelStatuses   []acuCurveModelStatus `json:"curveModelStatuses"`
	HiddenModelIDs       []string              `json:"hiddenModelIds,omitempty"`
}

func loadACUPricingCatalog(ctx context.Context) (*acuPricingCatalog, error) {
	response, err := service.GetACUPublishedPricing(ctx)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("published ACU prices unavailable (HTTP %d)", response.StatusCode)
	}
	var catalog acuPricingCatalog
	if err := common.DecodeJson(response.Body, &catalog); err != nil {
		return nil, err
	}
	if catalog.SchemaVersion != "acu-pricing-static-v1" || catalog.PricingVersion == "" || catalog.Responses == nil {
		return nil, errors.New("invalid published ACU price catalog")
	}
	if err := applyACUPricingDisplayMode(&catalog); err != nil {
		return nil, err
	}
	return &catalog, nil
}

func applyACUPricingDisplayMode(catalog *acuPricingCatalog) error {
	if catalog.DisplayMode == "payable_only" {
		return nil
	}
	if mode := strings.TrimSpace(os.Getenv("ACU_PRICING_DISPLAY_MODE")); mode != "" {
		if mode != "payable_only" && mode != "reference_only" && mode != "comparison" {
			return fmt.Errorf("invalid ACU_PRICING_DISPLAY_MODE %q", mode)
		}
		catalog.DisplayMode = mode
	}
	if catalog.DisplayMode == "" {
		catalog.DisplayMode = "comparison"
	}
	return nil
}

func containsString(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}
func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

func acuEndpointTypes(protocol string) []constant.EndpointType {
	if strings.Contains(strings.ToLower(protocol), "system one") {
		return []constant.EndpointType{constant.EndpointTypeSystemOne}
	}
	result := make([]constant.EndpointType, 0, 3)
	if strings.Contains(protocol, "Chat Completions") {
		result = append(result, constant.EndpointTypeOpenAI)
	}
	if strings.Contains(protocol, "Responses") {
		result = append(result, constant.EndpointTypeOpenAIResponse)
	}
	if strings.Contains(protocol, "Messages") {
		result = append(result, constant.EndpointTypeAnthropic)
	}
	if strings.Contains(protocol, "Gemini") {
		result = append(result, constant.EndpointTypeGemini)
	}
	return result
}

func acuDisplayPayable(source acuPricingResponse) *acuCatalogPayable {
	if source.Payable == nil {
		return nil
	}
	protocol := strings.ToLower(strings.TrimSpace(source.Protocol))
	switch {
	case strings.Contains(protocol, "responses"):
		if payable := source.PayableByProtocol["responses"]; payable != nil {
			return payable
		}
	case strings.Contains(protocol, "messages"):
		if payable := source.PayableByProtocol["messages"]; payable != nil {
			return payable
		}
	case strings.Contains(protocol, "chat_completions"):
		if payable := source.PayableByProtocol["chat_completions"]; payable != nil {
			return payable
		}
	case strings.Contains(protocol, "gemini"):
		if payable := source.PayableByProtocol["gemini"]; payable != nil {
			return payable
		}
	}
	return source.Payable
}

func overlayACUPricing(catalog *acuPricingCatalog, current []model.Pricing) []model.Pricing {
	if catalog == nil {
		return current
	}
	byName := make(map[string]model.Pricing, len(current))
	for _, item := range current {
		byName[item.ModelName] = item
	}
	auto := byName[catalog.Auto.ModelID]
	auto.ModelName = catalog.Auto.ModelID
	auto.DisplayName = catalog.Auto.DisplayName
	auto.Description = catalog.Auto.Description
	auto.PricingLabel = catalog.Auto.PricingLabel
	auto.PricingDescription = catalog.Auto.PricingDescription
	auto.BillingMode = "acu_dynamic"
	auto.QuotaType = 0
	auto.ModelRatio = 0
	auto.CompletionRatio = 0
	auto.ModelPrice = 0
	auto.PricingVersion = catalog.PricingVersion
	auto.EnableGroup = []string{"default"}
	auto.SupportedEndpointTypes = []constant.EndpointType{constant.EndpointTypeOpenAIResponse}
	result := []model.Pricing{auto}
	for _, source := range catalog.Responses {
		item := byName[source.ModelID]
		item.ModelName = source.ModelID
		item.DisplayName = source.DisplayName
		capabilities := []string{source.Role, source.Protocol}
		if source.ToolCall {
			capabilities = append(capabilities, "Tool Call")
		}
		if source.Reasoning {
			capabilities = append(capabilities, "Reasoning")
		}
		if source.ActiveInAcuAuto {
			capabilities = append(capabilities, "ACU Auto")
		}
		capabilities = append(capabilities, source.Status)
		item.Description = strings.Join(capabilities, " · ")
		item.Tags = strings.Join(capabilities, ",")
		// Public compatibility fields always represent the routed/payable
		// estimate. Reference pricing remains comparison metadata only and
		// must never flow back into a public ACU model's effective price.
		displayPrice := acuDisplayPayable(source)
		item.QuotaType = 0
		if displayPrice != nil {
			item.ModelRatio = displayPrice.InputCNYPerMillion / 2
			item.CompletionRatio = displayPrice.OutputCNYPerMillion / displayPrice.InputCNYPerMillion
			cachePrice := displayPrice.CachedInputCNYPerMillion
			if cachePrice != nil {
				cacheRatio := *cachePrice / displayPrice.InputCNYPerMillion
				item.CacheRatio = &cacheRatio
				item.CachedPricePerMillion = cachePrice
			}
			if displayPrice.CacheWriteCNYPerMillion != nil {
				createCacheRatio := *displayPrice.CacheWriteCNYPerMillion / displayPrice.InputCNYPerMillion
				item.CreateCacheRatio = &createCacheRatio
			}
			item.InputPricePerMillion = &displayPrice.InputCNYPerMillion
			item.OutputPricePerMillion = &displayPrice.OutputCNYPerMillion
			item.Payable = displayPrice.public()
		}
		item.PayableByProtocol = make(map[string]*model.PricingPayable, len(source.PayableByProtocol))
		for protocol, payable := range source.PayableByProtocol {
			item.PayableByProtocol[protocol] = payable.public()
		}
		item.Reference = source.Reference.public()
		item.OfficialReference = source.OfficialReference.public()
		item.PriceCurrency = source.CostCurrency
		item.PriceSemantics = source.CostSemantics
		item.ACUCurveProfile = source.CurveProfile
		item.ACUProfileConfidence = source.ProfileConfidence
		item.ACUCurve = source.Curve
		item.CapabilityBenchmark = source.CapabilityBenchmark
		item.ACURole = source.Role
		item.ACUProtocol = source.Protocol
		item.ACUToolCall = &source.ToolCall
		item.ACUReasoning = &source.Reasoning
		item.ACUActive = &source.ActiveInAcuAuto
		item.ACUCurrentlyEligible = &source.CurrentlyEligible
		if catalog.SchemaVersion == "acu-pricing-static-v1" {
			// Published prices do not assert live supplier health.
			item.ACUCurrentlyEligible = nil
		}
		item.ACUTemporarilyUnavailableReason = source.TemporarilyUnavailableReason
		item.ACUStatus = source.Status
		item.PricingVersion = catalog.PricingVersion
		item.EnableGroup = []string{"default"}
		item.SupportedEndpointTypes = acuEndpointTypes(source.Protocol)
		result = append(result, item)
	}
	for _, item := range current {
		seedance := strings.HasPrefix(item.ModelName, "doubao-seedance-") && slices.Contains(item.SupportedEndpointTypes, constant.EndpointTypeOpenAIVideo)
		if !isEmbeddingPricing(item) && !common.IsImageGenerationModel(item.ModelName) && !strings.HasPrefix(item.ModelName, "grok-imagine-video") && !seedance {
			continue
		}
		if slices.ContainsFunc(result, func(existing model.Pricing) bool { return existing.ModelName == item.ModelName }) {
			continue
		}
		result = append(result, item)
	}
	return result
}

func acuCurveStatusCounts(catalog *acuPricingCatalog) map[string]int {
	counts := map[string]int{
		"active_responses":       0,
		"active_messages":        0,
		"curve_only":             0,
		"provider_unavailable":   0,
		"responses_incompatible": 0,
		"messages_incompatible":  0,
		"preflight_failed":       0,
		"blocked":                0,
		"missing_price":          0,
	}
	if catalog == nil {
		return counts
	}
	for _, item := range catalog.CurveModelStatuses {
		for _, status := range item.Statuses {
			counts[status]++
		}
	}
	return counts
}

func sortedCurveStatuses(catalog *acuPricingCatalog) []acuCurveModelStatus {
	if catalog == nil {
		return nil
	}
	statuses := append([]acuCurveModelStatus(nil), catalog.CurveModelStatuses...)
	sort.Slice(statuses, func(i, j int) bool { return statuses[i].ModelID < statuses[j].ModelID })
	return statuses
}

func acuCurveModelIDSet(catalog *acuPricingCatalog) map[string]struct{} {
	result := make(map[string]struct{})
	if catalog == nil {
		return result
	}
	for _, item := range catalog.CurveModelStatuses {
		if modelID := strings.TrimSpace(item.ModelID); modelID != "" {
			result[modelID] = struct{}{}
		}
	}
	return result
}
