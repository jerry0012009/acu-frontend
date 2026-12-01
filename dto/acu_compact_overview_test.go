package dto

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/require"
)

func TestACUCompactOverviewPreservesDisabledProfiles(t *testing.T) {
	rank := 3
	input := ACUChannelMonitor{View: "overview", Profiles: []ACUChannelMonitorProfile{{
		ExecutionProfileID: "profile-1", CanonicalModel: "model-1", RoutingEnabled: false,
		RoutingEligible: true, ExplicitRoutingEligible: false, ProfileRank: &rank,
	}}}
	encoded, err := common.Marshal(ACUCompactOverview(input))
	require.NoError(t, err)
	var output ACUChannelMonitor
	require.NoError(t, common.Unmarshal(encoded, &output))
	require.Len(t, output.Profiles, 1)
	require.Equal(t, "profile-1", output.Profiles[0].ExecutionProfileID)
	require.False(t, output.Profiles[0].RoutingEnabled)
	require.False(t, output.Profiles[0].ExplicitRoutingEligible)
	require.Equal(t, &rank, output.Profiles[0].ProfileRank)
}
