package controller

import (
	"net/url"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestParseACUMemAdminQueryBindsOneTargetAndReaderFilters(t *testing.T) {
	userID, username, filters, err := parseACUMemAdminQuery("user_id=123&kind=episodic&offset=20&project=runtime&q=meeting&entry=42")
	require.NoError(t, err)
	require.Equal(t, 123, userID)
	require.Empty(t, username)
	require.Equal(t, url.Values{
		"kind": {"episodic"}, "offset": {"20"}, "project": {"runtime"}, "q": {"meeting"}, "entry": {"42"},
	}, filters)

	userID, username, filters, err = parseACUMemAdminQuery("username=ExactUser&kind=semantic")
	require.NoError(t, err)
	require.Zero(t, userID)
	require.Equal(t, "ExactUser", username)
	require.Equal(t, url.Values{"kind": {"semantic"}}, filters)
}

func TestParseACUMemAdminQueryRejectsAmbiguousAndUnsafeRequests(t *testing.T) {
	for _, query := range []string{
		"kind=semantic",
		"user_id=1&username=user",
		"user_id=1&user_id=2",
		"user_id=1&kind=tag",
		"user_id=1&offset=100001",
		"user_id=1&offset=-1",
		"username=user&entry=../../other",
		"user_id=1&unknown=value",
		"username=%00",
		"username=somebody&q=" + string(make([]byte, 121)),
	} {
		t.Run(query, func(t *testing.T) {
			_, _, _, err := parseACUMemAdminQuery(query)
			require.Error(t, err)
		})
	}
}
