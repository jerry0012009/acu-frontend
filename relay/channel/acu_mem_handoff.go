package channel

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"

	"github.com/gin-gonic/gin"
)

const acuMemCallerHeader = "X-ACU-Mem-Caller"

var acuMemCallerKey = regexp.MustCompile(`^[A-Za-z0-9]{48}$`)

func forwardACUMemContinuity(req *http.Request, c *gin.Context) {
	for _, name := range []string{"Thread-Id", "Session-Id"} {
		value := c.Request.Header.Get(name)
		if len(value) > 0 && len(value) <= 128 && !strings.ContainsAny(value, "\r\n") {
			req.Header.Set(name, value)
		}
	}
}

// The capsule is valid only for the already authenticated Router request.
// This path is optional so a memory integration fault cannot block inference.
func attachACUMemCaller(req *http.Request, token, userID, tokenID, requestID, timestamp, bodyHash string) {
	key, err := hex.DecodeString(os.Getenv("ACU_MEM_ROUTER_HANDOFF_KEY"))
	if err != nil || len(key) != 32 || req.Method != http.MethodPost || !acuMemCallerKey.MatchString(token) {
		return
	}
	destination, err := url.Parse(os.Getenv("ACU_ROUTER_INTERNAL_URL"))
	if err != nil || destination.Host == "" || destination.User != nil || req.URL.User != nil ||
		(destination.Scheme != "http" && destination.Scheme != "https") ||
		req.URL.Host != destination.Host || req.URL.Scheme != destination.Scheme {
		return
	}
	path := req.URL.EscapedPath()
	switch path {
	case "/v1/chat/completions", "/v1/messages", "/v1/responses", "/v1/responses/compact":
	default:
		if !strings.HasPrefix(path, "/v1beta/models/") ||
			(!strings.HasSuffix(path, ":generateContent") && !strings.HasSuffix(path, ":streamGenerateContent")) {
			return
		}
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return
	}
	additional := strings.Join([]string{"acu-mem-caller-v1", userID, tokenID, requestID, timestamp, bodyHash, path}, "\n")
	sealed := gcm.Seal(nonce, nonce, []byte(token), []byte(additional))
	req.Header.Set(acuMemCallerHeader, base64.RawURLEncoding.EncodeToString(sealed))
}
