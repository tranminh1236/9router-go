package dashboard

import (
	"context"

	"9router/proxy/internal/log"
	"9router/proxy/internal/models"
)

// Use current, measured limits to release an account lock. Cached or
// provider-specific windows need their own evidence before they can do so.
func (h *DashboardHandler) releaseConfirmedUsageLock(ctx context.Context, conn *models.ProviderConnection, res usageResult) {
	if res.message != "" || len(res.quotas) == 0 {
		return
	}
	switch conn.Provider {
	case "codex":
		if res.codexLimitReached == nil || *res.codexLimitReached {
			return
		}
	case "opencode-go", "opencode-zen":
		// These usage readers return the current plan windows without cache.
	default:
		return
	}
	measured := false
	for _, value := range res.quotas {
		row, ok := value.(map[string]any)
		if !ok || row["unlimited"] == true {
			continue
		}
		remaining, ok := row["remainingPercentage"].(float64)
		if !ok {
			remaining, ok = row["remaining"].(float64)
		}
		if !ok {
			total, hasTotal := row["total"].(float64)
			used, hasUsed := row["used"].(float64)
			if !hasTotal || !hasUsed || total <= 0 {
				continue
			}
			remaining = total - used
		}
		if !(remaining > 0) {
			return
		}
		measured = true
	}
	if measured {
		if err := h.Repo.ReleaseObservedRateLimit(ctx, conn); err != nil {
			log.Warn("usage", "release observed 429 lock failed", "id", conn.ID, "error", err)
		}
	}
}
