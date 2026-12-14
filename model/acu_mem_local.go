package model

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
)

const ACUMemLocalEmbeddingModel = "local/multilingual-e5-small-u8-761b726d"
const ACUMemLocalEmbeddingDimensions = 384
const ACUMemTraceHeader = "X-ACU-Mem-Trace-ID"

func ValidACUMemTraceID(value string) bool {
	const prefix = "qt503_"
	if len(value) != len(prefix)+32 || !strings.HasPrefix(value, prefix) {
		return false
	}
	for _, char := range value[len(prefix):] {
		if !((char >= '0' && char <= '9') || (char >= 'a' && char <= 'f')) {
			return false
		}
	}
	return true
}

func ACUMemLocalEmbeddingSocket(userID, tokenID int) string {
	if userID <= 0 || tokenID <= 0 {
		return ""
	}
	socket := os.Getenv("ACU_MEM_LOCAL_EMBEDDING_SOCKET")
	if !filepath.IsAbs(socket) || filepath.Clean(socket) != socket {
		return ""
	}
	identity := strconv.Itoa(userID) + ":" + strconv.Itoa(tokenID)
	for _, caller := range strings.Split(os.Getenv("ACU_MEM_LOCAL_EMBEDDING_CALLERS"), ",") {
		if strings.TrimSpace(caller) == identity {
			return socket
		}
	}
	return ""
}

func VerifiedACUMemLocalEmbedding(c *gin.Context) (string, bool) {
	call, verified := VerifiedACUMemCall(c)
	if !verified || call.Endpoint != ACUMemEmbeddingEndpoint || call.Model != ACUMemLocalEmbeddingModel || !ACUMemLocalEmbeddingChannel(call.ChannelID) {
		return "", false
	}
	socket := ACUMemLocalEmbeddingSocket(call.UserID, call.TokenID)
	return socket, socket != ""
}

func ACUMemLocalEmbeddingChannel(id int) bool {
	return id > 0 && id == ACUMemLocalEmbeddingChannelID()
}

func ACUMemLocalEmbeddingChannelID() int {
	id, _ := strconv.Atoi(os.Getenv("ACU_MEM_LOCAL_EMBEDDING_CHANNEL_ID"))
	return id
}
