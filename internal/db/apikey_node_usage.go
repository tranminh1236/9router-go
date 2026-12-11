package db

import (
	"context"
	"fmt"
	"time"

	"9router/proxy/internal/budget"
	"9router/proxy/internal/handlerutil"
	"9router/proxy/internal/models"
)

// MeasureNodeKeyLimit reads one axis from the shared gateway ledger at the
// same local calendar boundary used by Node. Cost uses the stored precision.
func (r *Repo) MeasureNodeKeyLimit(ctx context.Context, rawKey string, limit models.APIKeyUsageLimit, now time.Time) (float64, *time.Time, error) {
	period := limit.Reset
	switch period {
	case "never":
		period = budget.PeriodTotal
	case budget.PeriodDaily, budget.PeriodWeekly, budget.PeriodMonthly:
	default:
		return 0, nil, fmt.Errorf("invalid API key limit period %q", period)
	}
	window := budget.ResolveWindow(period, now)
	var resetAt *time.Time
	var args []any
	column := "cost"
	if limit.Type == "tokens" {
		column = "COALESCE(promptTokens, 0) + COALESCE(completionTokens, 0)"
	} else if limit.Type != "usd" {
		return 0, nil, fmt.Errorf("invalid API key limit type %q", limit.Type)
	}
	masked := handlerutil.MaskAPIKey(rawKey)
	args = append(args, masked, rawKey, masked)
	query := "SELECT COALESCE(SUM(" + column + "), 0) FROM usageHistory WHERE (clientKey = ? OR apiKey = ? OR apiKey = ?)"
	if window.Since != "" {
		query += " AND timestamp >= ?"
		const millisUTC = "2006-01-02T15:04:05.000Z"
		start, err := time.Parse(time.RFC3339, window.Since)
		if err != nil {
			return 0, nil, err
		}
		args = append(args, start.UTC().Format(millisUTC))
		resetAt = new(window.ResetAt.UTC())
	}
	var used float64
	if err := r.db.QueryRowContext(ctx, query, args...).Scan(&used); err != nil {
		return 0, nil, fmt.Errorf("measure API key limit: %w", err)
	}
	return used, resetAt, nil
}
