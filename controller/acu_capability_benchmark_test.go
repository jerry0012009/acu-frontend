package controller

import (
	"testing"

	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/require"
)

func TestOverlayACUPricingPreservesCapabilityBenchmarkForRuntime(t *testing.T) {
	catalog := &acuPricingCatalog{
		SchemaVersion:  "acu-pricing-static-v1",
		PricingVersion: "fixture-v1",
		Auto:           acuPricingAuto{ModelID: "acu-auto"},
		Responses: []acuPricingResponse{{
			ModelID: "gpt-6.3-astra",
			Payable: &acuCatalogPayable{ModelMultiplier: "0.03", PriceVersion: "fixture-v1", InputCNYPerMillion: 1.6176, OutputCNYPerMillion: 8.088},
			CapabilityBenchmark: &model.PricingCapabilityBenchmark{
				Benchmark:  "Artificial Analysis Intelligence Index v5.0.2",
				Score:      64.0301395661311,
				SourceURL:  "https://artificialanalysis.ai/models/gpt-6-3-astra",
				ObservedAt: "2026-12-13",
				Selection:  "highest_published_configuration",
				Variants: []model.PricingBenchmarkVariant{{
					Name:  "GPT-6.3 Astra (Max)",
					Score: 64.0301395661311,
				}},
			},
		}},
	}

	rows := overlayACUPricing(catalog, []model.Pricing{{ModelName: "gpt-6.3-astra"}})
	require.Len(t, rows, 2)
	row := rows[1]
	require.NotNil(t, row.CapabilityBenchmark)
	require.Equal(t, "Artificial Analysis Intelligence Index v5.0.2", row.CapabilityBenchmark.Benchmark)
	require.Equal(t, 64.0301395661311, row.CapabilityBenchmark.Score)
	require.Equal(t, "https://artificialanalysis.ai/models/gpt-6-3-astra", row.CapabilityBenchmark.SourceURL)
	require.Equal(t, "0.03", row.Payable.ModelMultiplier)
}
