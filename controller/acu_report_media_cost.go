package controller

import (
	"math"
	"net/url"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
)

type reportMediaCost struct {
	ChannelID          int     `json:"channelId"`
	Unit               string  `json:"unit"`
	CreditsPerCny      float64 `json:"creditsPerCny"`
	Multiplier         float64 `json:"multiplier"`
	CostCny            float64 `json:"costCny"`
	ReferenceCny       float64 `json:"referenceCny"`
	OfficialMultiplier float64 `json:"officialMultiplier"`
}

// Native channels are not Router text profiles. Use their own nominal tariffs
// and group multipliers (WAWA / Sub2API acceptance and Heju image journal).
// Estimates are admin-only and never enter task settlement or routing.
func reportMediaCosts(channels []model.Channel) map[string][]reportMediaCost {
	result := make(map[string][]reportMediaCost)
	finite := func(value float64) bool {
		return !math.IsNaN(value) && !math.IsInf(value, 0)
	}
	common.OptionMapRWMutex.RLock()
	defer common.OptionMapRWMutex.RUnlock()
	for _, channel := range channels {
		endpoint, err := url.Parse(channel.GetBaseURL())
		if err != nil {
			continue
		}
		for _, name := range channel.GetModels() {
			if strings.HasPrefix(name, "doubao-seedance-") {
				nominal, ok := ratio_setting.GetModelPrice(name, false)
				if !ok || operation_setting.USDExchangeRate <= 0 {
					continue
				}
				multiplier := ratio_setting.GetGroupRatio(channel.Group)
				costCny := nominal * multiplier * operation_setting.USDExchangeRate
				referenceCny := mediaTariffs[name].outputUSD * mediaFX
				officialMultiplier := costCny / referenceCny
				if !finite(nominal) || !finite(multiplier) || !finite(costCny) ||
					!finite(referenceCny) || !finite(officialMultiplier) {
					continue
				}
				result[name] = append(result[name], reportMediaCost{
					ChannelID: channel.Id, Unit: "second", CreditsPerCny: 1,
					Multiplier: multiplier, CostCny: costCny,
					ReferenceCny: referenceCny, OfficialMultiplier: officialMultiplier,
				})
				continue
			}
			listed := name
			if alias, ok := mediaReferenceAliases[name]; ok {
				listed = alias
			}
			tariff, ok := mediaTariffs[listed]
			if !ok {
				continue
			}
			nominal, multiplier := tariff.outputUSD, 1.0
			switch endpoint.Hostname() {
			case "sub2api":
				if tariff.unit == "image" && strings.HasPrefix(name, "gpt-image-") {
					nominal, multiplier = 0.201, 0.3
				}
			case "www.hejuapi.com":
				if tariff.unit == "image" && strings.HasPrefix(name, "gpt-image-") {
					nominal = 0.05
					if strings.HasSuffix(strings.ToLower(name), "-4k") {
						nominal = 0.10
					}
				}
			case "direct.wawazz.xyz":
				if tariff.unit == "million_image_tokens" {
					multiplier = 2.5
					if strings.Contains(strings.ToLower(channel.Name), "banana") {
						multiplier = 0.15
					}
				}
			}
			if factor, err := strconv.ParseFloat(common.OptionMap["ACUMediaCostFactor:"+name], 64); err == nil && factor > 0 && factor <= 10000 {
				multiplier *= factor
			}
			if !finite(nominal) || !finite(multiplier) || !finite(tariff.outputUSD) ||
				!finite(mediaFX) || mediaFX <= 0 || tariff.outputUSD <= 0 {
				continue
			}
			row := reportMediaCost{ChannelID: channel.Id, Unit: tariff.unit, CreditsPerCny: 1, Multiplier: multiplier}
			row.CostCny = nominal * row.Multiplier / row.CreditsPerCny
			row.OfficialMultiplier = row.CostCny / (tariff.outputUSD * mediaFX)
			if finite(row.CostCny) && finite(row.OfficialMultiplier) && row.OfficialMultiplier > 0 {
				result[name] = append(result[name], row)
			}
		}
	}
	return result
}

func seedanceReference(model string) *runtimeMediaReference {
	tariff, ok := mediaTariffs[model]
	if !ok || !strings.HasPrefix(model, "doubao-seedance-") {
		return nil
	}
	return &runtimeMediaReference{
		Unit: tariff.unit, OutputUSD: tariff.outputUSD, FX: mediaFX, FXDate: mediaFXDate,
		ObservedAt: "2026-12-13", SourceURL: tariff.source, Model: tariff.model,
		Basis: tariff.basis, Family: true,
	}
}
