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
const ACUMemLocalEmbeddingCallerKey = "acu_mem_local_embedding_caller"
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

func ACUMemLocalEmbeddingRequired() bool {
	return os.Getenv("ACU_MEM_LOCAL_EMBEDDING_SOCKET") != "" || os.Getenv("ACU_MEM_LOCAL_EMBEDDING_CHANNEL_ID") != "" ||
		os.Getenv("ACU_MEM_EMBEDDING_MODEL") == ACUMemLocalEmbeddingModel
}

func ACUMemLocalEmbeddingSocket() string {
	socket := os.Getenv("ACU_MEM_LOCAL_EMBEDDING_SOCKET")
	if !filepath.IsAbs(socket) || filepath.Clean(socket) != socket || ACUMemLocalEmbeddingChannelID() <= 0 {
		return ""
	}
	return socket
}

func VerifiedACUMemLocalEmbedding(c *gin.Context) (string, bool) {
	call, verified := VerifiedACUMemCall(c)
	caller, _ := c.Get(ACUMemLocalEmbeddingCallerKey)
	if !verified || call.UserID <= 0 || call.TokenID <= 0 || caller != [2]int{call.UserID, call.TokenID} ||
		call.Endpoint != ACUMemEmbeddingEndpoint || call.Model != ACUMemLocalEmbeddingModel || !ACUMemLocalEmbeddingChannel(call.ChannelID) {
		return "", false
	}
	socket := ACUMemLocalEmbeddingSocket()
	return socket, socket != ""
}

func ACUMemLocalEmbeddingChannel(id int) bool {
	return id > 0 && id == ACUMemLocalEmbeddingChannelID()
}

func ACUMemLocalEmbeddingChannelID() int {
	id, err := strconv.Atoi(os.Getenv("ACU_MEM_LOCAL_EMBEDDING_CHANNEL_ID"))
	if err != nil {
		return 0
	}
	return id
}
