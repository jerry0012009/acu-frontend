package middleware

import (
	"encoding/base64"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

const acuMemTinyPNGDataURL = "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg=="

func acuMemChatBody(content string) []byte {
	return []byte(`{"model":"fixture-chat","messages":[{"role":"user","content":` + content + `}],"stream":false,"max_tokens":16}`)
}

func acuMemInlineImageURL(mediaType string, size int) string {
	data := make([]byte, size)
	switch mediaType {
	case "png":
		copy(data, []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a})
	case "jpeg":
		copy(data, []byte{0xff, 0xd8, 0xff})
	case "webp":
		copy(data, []byte("RIFF"))
		copy(data[8:], []byte("WEBP"))
	}
	return "data:image/" + mediaType + ";base64," + base64.RawStdEncoding.EncodeToString(data)
}

func TestValidACUMemMessagesKeepsTextMessagesCompatible(t *testing.T) {
	for _, role := range []string{"system", "user", "assistant", "developer"} {
		t.Run(role, func(t *testing.T) {
			body := []byte(`{"model":"fixture-chat","messages":[{"role":"` + role + `","content":"hello"}],"stream":false}`)
			require.True(t, validACUMemBody(body, true, "fixture-chat"))
		})
	}
}

func TestValidACUMemMessagesAcceptsInlineUserImages(t *testing.T) {
	tests := map[string]string{
		"png":  acuMemTinyPNGDataURL,
		"jpeg": acuMemInlineImageURL("jpeg", 3),
		"webp": acuMemInlineImageURL("webp", 12),
	}
	for mediaType, imageURL := range tests {
		t.Run(mediaType, func(t *testing.T) {
			content := `[{"type":"text","text":"describe this"},{"type":"image_url","image_url":{"url":"` + imageURL + `"}}]`
			require.True(t, validACUMemBody(acuMemChatBody(content), true, "fixture-chat"))
		})
	}
}

func TestValidACUMemMessagesRejectsInvalidInlineImageSignatures(t *testing.T) {
	tests := map[string]string{
		"png":  "data:image/png;base64,AQID",
		"jpeg": "data:image/jpeg;base64,AQID",
		"webp": "data:image/webp;base64,UkVBTElNQUdF",
	}
	for mediaType, imageURL := range tests {
		t.Run(mediaType, func(t *testing.T) {
			content := `[{"type":"image_url","image_url":{"url":"` + imageURL + `"}}]`
			require.False(t, validACUMemBody(acuMemChatBody(content), true, "fixture-chat"))
		})
	}
}

func TestValidACUMemMessagesRejectsUnsupportedImageContent(t *testing.T) {
	tests := map[string]string{
		"remote URL":    `[{"type":"image_url","image_url":{"url":"https://example.com/image.png"}}]`,
		"audio part":    `[{"type":"audio","audio":{"data":"AQID"}}]`,
		"document part": `[{"type":"document","document":{"data":"AQID"}}]`,
		"file ID":       `[{"type":"image_url","image_url":{"file_id":"file_123"}}]`,
		"detail field":  `[{"type":"image_url","image_url":{"url":"` + acuMemTinyPNGDataURL + `","detail":"low"}}]`,
		"system array":  `[{"type":"text","text":"hello"}]`,
	}
	for name, content := range tests {
		t.Run(name, func(t *testing.T) {
			body := acuMemChatBody(content)
			if name == "system array" {
				body = []byte(`{"model":"fixture-chat","messages":[{"role":"system","content":` + content + `}],"stream":false}`)
			}
			require.False(t, validACUMemBody(body, true, "fixture-chat"))
		})
	}
}

func TestValidACUMemMessagesRejectsInlineImageSizeLimits(t *testing.T) {
	singleTooLarge := `[{"type":"image_url","image_url":{"url":"` + acuMemInlineImageURL("png", maxACUMemInlineImageBytes+1) + `"}}]`
	require.False(t, validACUMemBody(acuMemChatBody(singleTooLarge), true, "fixture-chat"))

	totalTooLarge := `[{"type":"image_url","image_url":{"url":"` + acuMemInlineImageURL("png", maxACUMemInlineImageBytes) + `"}},{"type":"image_url","image_url":{"url":"` + acuMemInlineImageURL("png", maxACUMemInlineImageBytes) + `"}},{"type":"image_url","image_url":{"url":"` + acuMemInlineImageURL("png", 1) + `"}}]`
	require.False(t, validACUMemBody(acuMemChatBody(totalTooLarge), true, "fixture-chat"))
}

func TestValidIdleModelBodyUsesThe256KiBLimitOutsideInlineImages(t *testing.T) {
	const idleChatBodyLimit = 256 * 1024
	valid := acuMemChatBody(`"hello"`)
	require.True(t, validIdleModelBody(true, valid))

	longText := acuMemChatBody(`"` + strings.Repeat("x", idleChatBodyLimit-512) + `"`)
	require.Greater(t, len(longText), 96*1024)
	require.LessOrEqual(t, len(longText), idleChatBodyLimit)
	require.True(t, validIdleModelBody(true, longText))

	oversized := acuMemChatBody(`"` + strings.Repeat("x", idleChatBodyLimit+1) + `"`)
	require.False(t, validIdleModelBody(true, oversized))

	imageURL := acuMemInlineImageURL("png", 100*1024)
	imageBody := acuMemChatBody(`[{"type":"image_url","image_url":{"url":"` + imageURL + `"}}]`)
	require.Greater(t, len(imageBody), 96*1024)
	require.True(t, validACUMemBody(imageBody, true, "fixture-chat"))
	require.True(t, validIdleModelBody(true, imageBody))
}

func TestValidIdleModelBodyKeepsThe96KiBLimitForEmbeddings(t *testing.T) {
	body := []byte(`{"model":"fixture-embedding","input":"` + strings.Repeat("x", 96*1024) + `"}`)
	require.False(t, validIdleModelBody(false, body))
}
