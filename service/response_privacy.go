package service

import (
	"net/http"
	"regexp"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"

	"github.com/gin-gonic/gin"
)

// allowedUpstreamResponseHeaders is the allowlist of upstream response headers
// forwarded to clients. Everything else (cookies, provider X-* headers, server
// and CDN fingerprints, upstream rate-limit/balance headers) is dropped so the
// upstream provider cannot be identified from a response.
var allowedUpstreamResponseHeaders = map[string]struct{}{
	http.CanonicalHeaderKey("Content-Type"):         {},
	http.CanonicalHeaderKey("Content-Disposition"):  {},
	http.CanonicalHeaderKey("Cache-Control"):        {},
	http.CanonicalHeaderKey("X-Reasoning-Included"): {},
	http.CanonicalHeaderKey("X-Codex-Turn-State"):   {},
}

func isAllowedUpstreamResponseHeader(k string) bool {
	_, ok := allowedUpstreamResponseHeaders[http.CanonicalHeaderKey(k)]
	return ok
}

// modelFieldPattern matches a JSON "model":"..." member (and Gemini's
// "modelVersion"). The leading group rejects an escaped quote so "model" text
// inside JSON string values (which appears as \"model\") is left untouched.
var modelFieldPattern = regexp.MustCompile(`(^|[^\\])("(?:model|modelVersion)"\s*:\s*")((?:[^"\\]|\\.)*)(")`)

// RewriteResponseModel replaces every JSON "model" member in an upstream
// response payload with the model name the client requested, so upstream model
// names (mapped names, provider paths, pool groups) never reach the client.
func RewriteResponseModel(c *gin.Context, payload string) string {
	if c == nil || !strings.Contains(payload, `"model`) {
		return payload
	}
	return RewriteModelFields(payload, common.GetContextKeyString(c, constant.ContextKeyOriginalModel))
}

// RewriteModelFields rewrites JSON "model"/"modelVersion" members in payload
// to requested. It is a no-op when requested is empty.
func RewriteModelFields(payload, requested string) string {
	if requested == "" || !strings.Contains(payload, `"model`) {
		return payload
	}
	return rewriteModelFields(payload, requested)
}

// WriteRewrittenBody writes a JSON body built by a channel adaptor after
// rewriting its model fields to the requested model.
func WriteRewrittenBody(c *gin.Context, body []byte) (int, error) {
	return c.Writer.Write(RewriteResponseModelBytes(c, nil, body))
}

func rewriteModelFields(payload, requested string) string {
	encoded, err := common.Marshal(requested)
	if err != nil {
		return payload
	}
	replacement := string(encoded[1 : len(encoded)-1])
	matches := modelFieldPattern.FindAllStringSubmatchIndex(payload, -1)
	if len(matches) == 0 {
		return payload
	}
	var b strings.Builder
	b.Grow(len(payload))
	last := 0
	for _, m := range matches {
		valueStart, valueEnd := m[6], m[7]
		if payload[valueStart:valueEnd] == replacement {
			continue
		}
		b.WriteString(payload[last:valueStart])
		b.WriteString(replacement)
		last = valueEnd
	}
	if last == 0 {
		return payload
	}
	b.WriteString(payload[last:])
	return b.String()
}

// RewriteResponseModelBytes is RewriteResponseModel for JSON response bodies.
func RewriteResponseModelBytes(c *gin.Context, src *http.Response, data []byte) []byte {
	if src != nil {
		ct := strings.ToLower(src.Header.Get("Content-Type"))
		if ct != "" && !strings.Contains(ct, "json") && !strings.Contains(ct, "event-stream") {
			return data
		}
	}
	rewritten := RewriteResponseModel(c, string(data))
	if len(rewritten) == len(data) && rewritten == string(data) {
		return data
	}
	return []byte(rewritten)
}
