package controller

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestOfficialRuntimeMediaReferenceKeepsImageCostScenarios(t *testing.T) {
	for _, tc := range []struct {
		id, basis string
		usd       float64
		family    bool
	}{
		{"gpt-image-2.5-flare-2026-09-08", "image_medium_1k", 0.01317, false},
		{"gpt-image-2.6-sunburst", "image_medium_1k", 0.04347, false},
		{"gpt-image-2-4K", "image_medium_4k", 0.10008, true},
		{"gpt-image-2.6-4k", "image_medium_4k", 0.08565, true},
	} {
		t.Run(tc.id, func(t *testing.T) {
			ref := officialRuntimeMediaReference(tc.id, "image")
			require.NotNil(t, ref)
			require.Equal(t, tc.basis, ref.Basis)
			require.InDelta(t, tc.usd, ref.OutputUSD, 1e-10)
			require.True(t, ref.Estimated)
			require.Equal(t, tc.family, ref.Family)
		})
	}
	require.Nil(t, officialRuntimeMediaReference("gpt-image-2.6-flare", "million_image_tokens"))
	require.Nil(t, officialRuntimeMediaReference("gpt-image-2.6-flare-custom", "image"))
}
