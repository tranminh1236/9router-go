package chat

import (
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"net/http"
	"strings"

	"9router/proxy/internal/errclass"
)

type rateLimitScopeKind uint8

const (
	rateLimitUnspecified rateLimitScopeKind = iota
	rateLimitAccount
	rateLimitModel
	rateLimitRequest
)

// rateLimitScope classifies upstream 429. Retry-After supplies the duration.
// Ambiguous throttles keep the account cooldown. An explicit exhaustion
// signal takes precedence over capacity wording.
func rateLimitScope(body []byte, message string) rateLimitScopeKind {
	type detail struct {
		Scope string         `json:"scope"`
		Code  jsontext.Value `json:"code"`
		Type  string         `json:"type"`
	}
	var envelope struct {
		Scope string         `json:"scope"`
		Code  jsontext.Value `json:"code"`
		Type  string         `json:"type"`
		Error *detail        `json:"error"`
	}
	var details []detail
	if json.Unmarshal(body, &envelope) == nil {
		if envelope.Error != nil {
			details = append(details, *envelope.Error)
		}
		details = append(details, detail{Scope: envelope.Scope, Code: envelope.Code, Type: envelope.Type})
	}
	for _, d := range details {
		switch strings.ToLower(d.Scope) {
		case "account", "organization", "credential":
			return rateLimitAccount
		}
		for _, code := range []string{strings.Trim(string(d.Code), "\""), d.Type} {
			if errclass.LooksLikeCreditErrorCodeString(code) {
				return rateLimitAccount
			}
			switch strings.ToLower(code) {
			case "insufficient_quota", "usage_limit_reached", "billing_error", "billing_hard_limit_reached", "insufficient_user_quota", "credit_balance_exhausted", "account_quota_exhausted", "account_rate_limit_exceeded":
				return rateLimitAccount
			}
		}
	}
	lower := strings.ToLower(message)
	if isAccountAuthFailure(lower) ||
		strings.Contains(lower, "account quota") || strings.Contains(lower, "organization quota") ||
		strings.Contains(lower, "account rate limit") || strings.Contains(lower, "organization rate limit") ||
		strings.Contains(lower, "credit balance") || strings.Contains(lower, "out of credits") {
		return rateLimitAccount
	}
	for _, d := range details {
		switch strings.ToLower(d.Scope) {
		case "request":
			return rateLimitRequest
		case "model":
			return rateLimitModel
		}
		for _, code := range []string{strings.Trim(string(d.Code), "\""), d.Type} {
			switch strings.ToLower(code) {
			case "request_rate_limit_exceeded":
				return rateLimitRequest
			case "model_rate_limit_exceeded", "model_capacity_exhausted", "model_at_capacity", "overloaded_error", "server_is_overloaded":
				return rateLimitModel
			}
		}
	}
	if isModelQuotaText(message) || strings.Contains(lower, "overloaded") ||
		strings.Contains(lower, "model capacity") || strings.Contains(lower, "quota exceeded for model") {
		return rateLimitModel
	}
	if errclass.LooksLikeCreditsExhausted(lower) {
		return rateLimitAccount
	}
	return rateLimitUnspecified
}

// quotaThrottleStatus recognizes explicit throttle signals carried in statuses
// that normally indicate a request-size error or a gateway fault.
func quotaThrottleStatus(ue *upstreamError) bool {
	return ue != nil && !ue.Local && errclass.QuotaThrottle(ue.StatusCode, ue.Body)
}

// cooldownStatus shares the 429 backoff and Retry-After rules without changing
// the upstream status returned to clients.
func cooldownStatus(ue *upstreamError) int {
	if quotaThrottleStatus(ue) {
		return http.StatusTooManyRequests
	}
	return ue.StatusCode
}

// isScopedCooldown combines the provider classifier with the 429 envelope.
// An explicit account verdict takes priority over a model-scoped text rule.
func isScopedCooldown(ue *upstreamError, message, model string, classifiedModel bool) bool {
	if cooldownStatus(ue) == http.StatusTooManyRequests {
		switch rateLimitScope(ue.Body, message) {
		case rateLimitAccount:
			return false
		case rateLimitModel:
			return model != ""
		case rateLimitRequest:
			return false
		}
		return classifiedModel || (model != "" && ue.StatusCode != http.StatusTooManyRequests)
	}
	return classifiedModel || isModelScopedError(ue.StatusCode, message, model, ue.Body)
}
