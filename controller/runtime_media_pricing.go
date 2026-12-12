package controller

import (
	"math"
	"slices"
	"strings"

	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/expr-lang/expr/ast"
	"github.com/expr-lang/expr/parser"
)

type runtimeMediaPricing struct {
	Unit          string                 `json:"unit"`
	OutputCNY     float64                `json:"output_cny"`
	InputCNY      *float64               `json:"input_cny_per_million,omitempty"`
	TextOutputCNY *float64               `json:"text_output_cny_per_million,omitempty"`
	Official      *runtimeMediaReference `json:"official_reference,omitempty"`
}

func runtimeMediaPrice(item model.Pricing, usable map[string]string, ratios map[string]float64) *runtimeMediaPricing {
	image := slices.Contains(item.SupportedEndpointTypes, constant.EndpointTypeImageGeneration)
	// Grok's video adaptor multiplies its configured rate by duration and resolution.
	video := slices.Contains(item.SupportedEndpointTypes, constant.EndpointTypeOpenAIVideo) &&
		(strings.HasPrefix(item.ModelName, "grok-imagine-video") ||
			strings.HasPrefix(item.ModelName, "doubao-seedance-"))
	if item.Payable != nil || (!image && !video) {
		return nil
	}
	ratio := math.Inf(1)
	for group, value := range ratios {
		if _, ok := usable[group]; ok && value >= 0 && (slices.Contains(item.EnableGroup, group) || slices.Contains(item.EnableGroup, "all")) {
			ratio = math.Min(ratio, value)
		}
	}
	factor := ratio * operation_setting.USDExchangeRate
	if operation_setting.USDExchangeRate <= 0 || math.IsInf(factor, 0) || math.IsNaN(factor) {
		return nil
	}
	toCNY := func(rate float64) *float64 {
		value := rate * factor
		if value < 0 || math.IsInf(value, 0) || math.IsNaN(value) {
			return nil
		}
		return &value
	}
	if item.BillingMode == "tiered_expr" {
		if !image {
			return nil
		}
		rates := flatImageTokenRates(item.BillingExpr)
		output, ok := rates["img_o"]
		if !ok {
			return nil
		}
		outputCNY := toCNY(output)
		if outputCNY == nil {
			return nil
		}
		price := &runtimeMediaPricing{Unit: "million_image_tokens", OutputCNY: *outputCNY}
		price.Official = officialRuntimeMediaReference(item.ModelName, price.Unit)
		if rate, ok := rates["p"]; ok {
			price.InputCNY = toCNY(rate)
		}
		if rate, ok := rates["c"]; ok {
			price.TextOutputCNY = toCNY(rate)
		}
		return price
	}
	if item.QuotaType != 1 {
		return nil
	}
	unit := "image"
	if video {
		unit = "second"
	}
	outputCNY := toCNY(item.ModelPrice)
	if outputCNY == nil {
		return nil
	}
	official := officialRuntimeMediaReference(item.ModelName, unit)
	if official == nil && strings.HasPrefix(item.ModelName, "doubao-seedance-") {
		official = seedanceReference(item.ModelName)
	}
	return &runtimeMediaPricing{Unit: unit, OutputCNY: *outputCNY, Official: official}
}

// Only publish rates from a single linear tier. Conditional/request-dependent
// prices cannot be represented faithfully as a single set of unit prices.
func flatImageTokenRates(expression string) map[string]float64 {
	_, body := billingexpr.ParseExprVersion(expression)
	tree, err := parser.Parse(body)
	if err != nil {
		return nil
	}
	call, ok := tree.Node.(*ast.CallNode)
	if !ok || len(call.Arguments) != 2 {
		return nil
	}
	callee, ok := call.Callee.(*ast.IdentifierNode)
	if !ok || callee.Value != "tier" {
		return nil
	}
	if _, ok := call.Arguments[0].(*ast.StringNode); !ok {
		return nil
	}
	rates := map[string]float64{}
	var addTerms func(ast.Node) bool
	addTerms = func(node ast.Node) bool {
		term, ok := node.(*ast.BinaryNode)
		if !ok {
			return false
		}
		if term.Operator == "+" {
			return addTerms(term.Left) && addTerms(term.Right)
		}
		variable, ok := term.Left.(*ast.IdentifierNode)
		if !ok || term.Operator != "*" {
			return false
		}
		switch variable.Value {
		case "p", "c", "img_o":
		default:
			return false
		}
		switch rate := term.Right.(type) {
		case *ast.FloatNode:
			rates[variable.Value] += rate.Value
		case *ast.IntegerNode:
			rates[variable.Value] += float64(rate.Value)
		default:
			return false
		}
		return true
	}
	if !addTerms(call.Arguments[1]) {
		return nil
	}
	return rates
}
