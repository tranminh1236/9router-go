package dashboard

import (
	"context"

	"9router/proxy/internal/providers"
)

var openCodeGoUsageURL = providers.KnownProviders["opencode-go"].UsageURL

func fetchOpenCodeGoUsage(ctx context.Context, apiKey string) usageResult {
	res := fetchOpenCodeUsage(ctx, apiKey, openCodeGoUsageURL, "OpenCode Go", "subscription", goQuotaWindow)
	res.bare = true
	return res
}

func goQuotaWindow(quota map[string]any) (float64, any, bool) {
	switch quota["percent"].(type) {
	case float64, string:
	default:
		return 0, nil, false
	}
	percent, ok := usageFiniteNum(quota["percent"])
	var resetAt any
	switch quota["resetsAt"] {
	case nil, float64(0), "":
	default:
		if reset, valid := parseUsageResetTime(quota["resetsAt"]); valid && reset.Year() >= 0 && reset.Year() <= 9999 {
			resetAt = reset.Format("2006-01-02T15:04:05.000Z")
		}
	}
	return percent, resetAt, ok
}
