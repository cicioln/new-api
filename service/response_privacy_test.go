package service

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestRewriteModelFields(t *testing.T) {
	in := `{"id":"x","model":"group/auto-deepseek-v4-1-flash","choices":[{"delta":{"content":"say \"model\":\"leak\" ok"}}],"message":{"model":"deepseek/deepseek-v4.1-flash-1017-free"}}`
	out := rewriteModelFields(in, "deepseek-v4.1-flash-1017")
	assert.Equal(t, `{"id":"x","model":"deepseek-v4.1-flash-1017","choices":[{"delta":{"content":"say \"model\":\"leak\" ok"}}],"message":{"model":"deepseek-v4.1-flash-1017"}}`, out)

	same := `{"model":"deepseek-v4.1-flash-1017"}`
	assert.Equal(t, same, rewriteModelFields(same, "deepseek-v4.1-flash-1017"))
	assert.Equal(t, "[DONE]", rewriteModelFields("[DONE]", "m"))

	gemini := `{"candidates":[],"modelVersion":"gemini-2.5-pro-preview-06-05"}`
	assert.Equal(t, `{"candidates":[],"modelVersion":"gemini-pro"}`, RewriteModelFields(gemini, "gemini-pro"))
	assert.Equal(t, gemini, RewriteModelFields(gemini, ""), "no requested model leaves payload unchanged")
}

func TestShouldCopyUpstreamHeaderAllowlist(t *testing.T) {
	for _, h := range []string{"Content-Type", "content-disposition", "Cache-Control", "X-Codex-Turn-State"} {
		assert.True(t, ShouldCopyUpstreamHeader(nil, h, []string{"v"}), h)
	}
	for _, h := range []string{"Set-Cookie", "Server", "Cf-Ray", "X-Kenari-Model-Forwarded", "X-Kenari-Balance-Micro-Idr", "X-New-Api-Version", "Content-Length", "X-Ratelimit-Remaining", "Request-Id"} {
		assert.False(t, ShouldCopyUpstreamHeader(nil, h, []string{"v"}), h)
	}
	_ = http.StatusOK
}
