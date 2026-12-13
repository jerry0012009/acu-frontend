package service

import "fmt"

// ACUHiddenPriceModelIDs treats Runtime's confirmed price alias as the same listing.
func ACUHiddenPriceModelIDs(modelIDs []string) map[string]struct{} {
	hidden := make(map[string]struct{}, len(modelIDs))
	for _, id := range modelIDs {
		hidden[id] = struct{}{}
		if id == "claude-opus-5-5" {
			hidden["claude-opus-5.5"] = struct{}{}
		}
	}
	return hidden
}

// PublicACUPricingCorridor replaces internal profile identities and forwards
// only the route fields needed by pricing. Admin monitor data stays unchanged.
func PublicACUPricingCorridor(result map[string]interface{}) error {
	notes, err := acuProfilePublicNotes()
	if err != nil {
		return err
	}
	var hiddenIDs []string
	if ids, ok := result["hiddenModelIds"].([]interface{}); ok {
		for _, id := range ids {
			if modelID, ok := id.(string); ok {
				hiddenIDs = append(hiddenIDs, modelID)
			}
		}
	}
	delete(result, "hiddenModelIds")
	hidden := ACUHiddenPriceModelIDs(hiddenIDs)
	if len(hidden) > 0 {
		series, _ := result["series"].(map[string]interface{})
		for _, points := range series {
			hideACUCorridorPointPrices(points, hidden)
		}
		hideACUCorridorPointPrices(result["effective"], hidden)
		presets, _ := result["executionPresetSeries"].([]interface{})
		for _, raw := range presets {
			preset, _ := raw.(map[string]interface{})
			modelID, _ := preset["modelId"].(string)
			if _, ok := hidden[modelID]; !ok {
				continue
			}
			points, _ := preset["points"].([]interface{})
			for _, raw := range points {
				point, _ := raw.(map[string]interface{})
				delete(point, "estimatedCallCost")
				delete(point, "estimatedPayableCost")
			}
		}
	}
	pricing, _ := result["pricing"].(map[string]interface{})
	publicPricing := make(map[string]interface{}, len(pricing))
	for modelID, raw := range pricing {
		if _, ok := hidden[modelID]; ok {
			continue
		}
		price, ok := raw.(map[string]interface{})
		if !ok {
			continue
		}
		publicPrice := map[string]interface{}{}
		for _, field := range []string{
			"modelId", "candidateId", "payableInputPriceCnyPerMillion",
			"payableOutputPriceCnyPerMillion", "payableCachedInputPriceCnyPerMillion",
			"payableCacheWritePriceCnyPerMillion", "payableContextTiers",
			"billingContextTokens", "billingContextTier",
			"modelMultiplier", "priceVersion",
			"retailReference", "currentlyEligible",
		} {
			if value, exists := price[field]; exists {
				publicPrice[field] = value
			}
		}
		if id, ok := price["executionProfileId"].(string); ok && id != "" {
			publicPrice["executionProfileId"], _ = anonymousACUPricingRoute(id)
		}
		routes, _ := price["routes"].([]interface{})
		publicRoutes := make([]interface{}, 0, len(routes))
		for _, rawRoute := range routes {
			route, ok := rawRoute.(map[string]interface{})
			if !ok {
				continue
			}
			id, _ := route["executionProfileId"].(string)
			if id == "" {
				continue
			}
			publicID, code := anonymousACUPricingRoute(id)
			publicRoute := map[string]interface{}{
				"executionProfileId": publicID,
				"lineCode":           code,
				"displayName":        "Line " + code,
				"publicNote":         notes[id],
			}
			for _, field := range []string{
				"selected", "firstTokenLatencyMs", "firstTokenLatencySource", "firstTokenSampleCount",
			} {
				if value, exists := route[field]; exists {
					publicRoute[field] = value
				}
			}
			if payable, ok := route["payable"].(map[string]interface{}); ok {
				publicPayable := map[string]interface{}{}
				for _, field := range []string{
					"inputCnyPerMillion", "outputCnyPerMillion", "cachedInputCnyPerMillion",
					"cacheWriteCnyPerMillion", "contextTiers", "status", "pricingPolicyVersion",
					"modelMultiplier", "retailModelMultiplier", "priceVersion",
				} {
					if value, exists := payable[field]; exists {
						publicPayable[field] = value
					}
				}
				publicRoute["payable"] = publicPayable
			}
			publicRoutes = append(publicRoutes, publicRoute)
		}
		publicPrice["routes"] = publicRoutes
		publicPricing[modelID] = publicPrice
	}
	result["pricing"] = publicPricing
	return nil
}

func hideACUCorridorPointPrices(rawPoints interface{}, hidden map[string]struct{}) {
	points, _ := rawPoints.([]interface{})
	for _, raw := range points {
		point, _ := raw.(map[string]interface{})
		selected, _ := point["selectedModelId"].(string)
		if _, ok := hidden[selected]; ok {
			delete(point, "selectedCostCny")
		}
		candidates, _ := point["candidates"].([]interface{})
		for _, raw := range candidates {
			candidate, _ := raw.(map[string]interface{})
			modelID, _ := candidate["modelId"].(string)
			if _, ok := hidden[modelID]; ok {
				delete(candidate, "estimatedCallCost")
				delete(candidate, "costCny")
			}
		}
	}
}

func anonymousACUPricingRoute(profileID string) (string, string) {
	// Match the existing monitor's anonymousACULineId numbering.
	var hash uint32 = 2166136261
	for _, character := range profileID {
		hash ^= uint32(character)
		hash *= 16777619
	}
	return fmt.Sprintf("line-%08x", hash), fmt.Sprintf("%04d", hash%10000)
}
