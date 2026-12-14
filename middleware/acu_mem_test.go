package middleware

import (
	"encoding/base64"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func acuMemChatBody(content string) []byte {
	return []byte(`{"model":"fixture-chat","messages":[{"role":"user","content":` + content + `}],"stream":false,"max_tokens":16}`)
}

func acuMemInlineImageURL(size int) string {
	data := base64.RawStdEncoding.EncodeToString(make([]byte, size))
	return "data:image/png;base64," + data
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
	for _, mediaType := range []string{"png", "jpeg", "webp"} {
		t.Run(mediaType, func(t *testing.T) {
			content := `[{"type":"text","text":"describe this"},{"type":"image_url","image_url":{"url":"data:image/` + mediaType + `;base64,AQID"}}]`
			require.True(t, validACUMemBody(acuMemChatBody(content), true, "fixture-chat"))
		})
	}
}

func TestValidACUMemMessagesRejectsUnsupportedImageContent(t *testing.T) {
	tests := map[string]string{
		"remote URL":    `[{"type":"image_url","image_url":{"url":"https://example.com/image.png"}}]`,
		"audio part":    `[{"type":"audio","audio":{"data":"AQID"}}]`,
		"document part": `[{"type":"document","document":{"data":"AQID"}}]`,
		"file ID":       `[{"type":"image_url","image_url":{"file_id":"file_123"}}]`,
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
	singleTooLarge := `[{"type":"image_url","image_url":{"url":"` + acuMemInlineImageURL(maxACUMemInlineImageBytes+1) + `"}}]`
	require.False(t, validACUMemBody(acuMemChatBody(singleTooLarge), true, "fixture-chat"))

	totalTooLarge := `[{"type":"image_url","image_url":{"url":"` + acuMemInlineImageURL(maxACUMemInlineImageBytes) + `"}},{"type":"image_url","image_url":{"url":"` + acuMemInlineImageURL(maxACUMemInlineImageBytes) + `"}},{"type":"image_url","image_url":{"url":"` + acuMemInlineImageURL(1) + `"}}]`
	require.False(t, validACUMemBody(acuMemChatBody(totalTooLarge), true, "fixture-chat"))
}

func TestValidIdleModelBodyKeepsThe96KiBLimit(t *testing.T) {
	valid := acuMemChatBody(`"hello"`)
	require.True(t, validIdleModelBody(true, valid))

	oversized := acuMemChatBody(`"` + strings.Repeat("x", 96*1024) + `"`)
	require.False(t, validIdleModelBody(true, oversized))
}
