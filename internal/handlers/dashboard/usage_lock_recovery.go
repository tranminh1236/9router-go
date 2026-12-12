package dashboard

import (
	"context"
	"strings"

	"9router/proxy/internal/codexquota"
	"9router/proxy/internal/log"
	"9router/proxy/internal/models"
	"9router/proxy/internal/providers"
)

type codexRecovery struct{ main, review, spark bool }

func availableCodexWindows(windows ...*codexquota.Window) bool {
	measured := false
	for _, window := range windows {
		if window == nil {
			continue
		}
		if !window.Measured || window.Remaining() <= 0 {
			return false
		}
		measured = true
	}
	return measured
}

func (r codexRecovery) model(model string) bool {
	model = strings.ToLower(model)
	switch {
	case model == "__all":
		return r.main && r.spark && r.review
	case model == providers.CodexAutoReviewModel || strings.HasSuffix(model, "-review"):
		return r.review
	case strings.HasSuffix(model, "-spark"):
		return r.spark
	default:
		return r.main
	}
}

// applyUsageObservation runs for both the initial response and the response
// after refreshing credentials.
func (h *DashboardHandler) applyUsageObservation(ctx context.Context, conn *models.ProviderConnection, expected map[string]any, res usageResult) {
	var plan string
	var account bool
	var modelRecovered func(string) bool
	switch conn.Provider {
	case "codex":
		tier := strings.ToLower(strings.TrimSpace(res.plan))
		if validCodexPlans[tier] {
			plan = tier
		}
		if res.message == "" {
			account, modelRecovered = res.codexRecovered.model("__all"), res.codexRecovered.model
		}
	case "opencode-go", "opencode-zen":
		if res.message == "" && measuredUsageAvailable(res.quotas) {
			account, modelRecovered = true, func(string) bool { return true }
		}
	}
	if plan == "" && !account && modelRecovered == nil {
		return
	}
	if err := h.Repo.UpdateObservedUsage(ctx, conn, expected, plan, account, modelRecovered); err != nil {
		log.Warn("usage", "persist quota observation failed", "id", conn.ID, "error", err)
	}
}

func measuredUsageAvailable(quotas map[string]any) bool {
	measured := false
	for _, value := range quotas {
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
			return false
		}
		measured = true
	}
	return measured
}
