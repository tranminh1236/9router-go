package chat

import (
	"net/http"
	"testing"
)

func TestRateLimitScope(t *testing.T) {
	for _, tc := range []struct {
		name string
		body string
		want rateLimitScopeKind
	}{
		{"Node parity fixture", "{\"error\":{\"message\":\"mock overloaded\",\"type\":\"rate_limit_error\",\"code\":\"rate_limit_exceeded\"}}", rateLimitModel},
		{"explicit model with numeric code", "{\"error\":{\"scope\":\"model\",\"code\":429,\"message\":\"quota exceeded\"}}", rateLimitModel},
		{"account quota outranks model hint", "{\"scope\":\"account\",\"error\":{\"scope\":\"model\",\"message\":\"model overloaded\"}}", rateLimitAccount},
		{"billing code outranks overload", "{\"error\":{\"code\":\"insufficient_quota\",\"message\":\"model overloaded\"}}", rateLimitAccount},
		{"request scope", "{\"error\":{\"code\":\"request_rate_limit_exceeded\",\"message\":\"Too many requests\"}}", rateLimitRequest},
		{"ambiguous throttle", "{\"error\":{\"code\":\"rate_limit_exceeded\",\"message\":\"Too many requests\"}}", rateLimitUnspecified},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ue := &upstreamError{Body: []byte(tc.body), StatusCode: http.StatusTooManyRequests}
			msg := extractErrorText(ue.Body)
			if got := rateLimitScope(ue.Body, msg); got != tc.want {
				t.Fatalf("scope = %d, want %d", got, tc.want)
			}
			if got := isScopedCooldown(ue, msg, "model", false); got != (tc.want == rateLimitModel) {
				t.Errorf("model cooldown = %t", got)
			}
		})
	}
}
