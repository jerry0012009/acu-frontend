package channel

import (
	"crypto/aes"
	"crypto/cipher"
	"encoding/base64"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestACUMemCallerHandoffToConfiguredRouter(t *testing.T) {
	key := strings.Repeat("bf", 32)
	token := strings.Repeat("Abcd09", 8)
	t.Setenv("ACU_MEM_ROUTER_HANDOFF_KEY", key)
	t.Setenv("ACU_ROUTER_INTERNAL_URL", "http://acu-release-proxy:8403")
	path := "/v1/responses/compact"
	request := httptest.NewRequest(http.MethodPost, "http://acu-release-proxy:8403"+path, nil)
	attachACUMemCaller(request, token, "101", "201", "fixture", "timestamp", "hash")
	header := request.Header.Get(acuMemCallerHeader)
	require.Len(t, header, 102)
	require.NotContains(t, header, token)
	wire, err := base64.RawURLEncoding.DecodeString(header)
	require.NoError(t, err)
	decodedKey, err := hex.DecodeString(key)
	require.NoError(t, err)
	block, err := aes.NewCipher(decodedKey)
	require.NoError(t, err)
	gcm, err := cipher.NewGCM(block)
	require.NoError(t, err)
	additional := []byte("acu-mem-caller-v1\n101\n201\nfixture\ntimestamp\nhash\n" + path)
	plaintext, err := gcm.Open(nil, wire[:12], wire[12:], additional)
	require.NoError(t, err)
	require.Equal(t, token, string(plaintext))
	for _, target := range []string{"http://other:8403/v1/responses", "http://acu-release-proxy:8403/internal/logs", "http://acu-release-proxy:8403/v1beta/models/foo:countTokens"} {
		untrusted := httptest.NewRequest(http.MethodPost, target, nil)
		attachACUMemCaller(untrusted, token, "101", "201", "fixture", "timestamp", "hash")
		require.Empty(t, untrusted.Header.Get(acuMemCallerHeader))
	}
}
