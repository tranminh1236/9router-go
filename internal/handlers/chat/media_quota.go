package chat

import (
	"context"
	"net/http"
	"strconv"

	"9router/proxy/internal/handlerutil"
)

// ApplyMediaQuotaCooldown applies the shared account/model cooldown rules to
// a pre-response HTTP 429 from a configured media connection.
func (h *ChatHandler) ApplyMediaQuotaCooldown(ctx context.Context, connID, provider, model string, headers http.Header, body []byte) (retryAfter string, retry bool) {
	err := &upstreamError{StatusCode: http.StatusTooManyRequests, Body: body, Header: headers}
	if wait, ok := retryAfterWait(err); ok {
		retryAfter = strconv.Itoa(ceilSeconds(wait))
	}
	if ctx.Err() != nil || connID == "" || h.Repo == nil || rateLimitScope(body, extractErrorText(body)) == rateLimitRequest {
		return retryAfter, false
	}
	if handlerutil.IsProbeContext(ctx) {
		return retryAfter, true
	}
	var excluded []string
	return retryAfter, h.lockRetryableConnection(ctx, &excluded, connID, provider, model, err)
}
