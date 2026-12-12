package db

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"fmt"
	"slices"
	"strings"
	"time"

	"9router/proxy/internal/budget"
	"9router/proxy/internal/handlerutil"
	"9router/proxy/internal/models"
)

// MeasureNodeKeyLimit reads one axis from the shared gateway ledger at the
// same local calendar boundary used by Node. Lifetime USD is accumulated at
// one nanodollar per unit in both retained and pruned rows.
func (r *Repo) MeasureNodeKeyLimit(ctx context.Context, rawKey string, limit models.APIKeyUsageLimit, now time.Time) (float64, *time.Time, error) {
	period := limit.Reset
	switch period {
	case "never":
		period = budget.PeriodTotal
	case budget.PeriodDaily, budget.PeriodWeekly, budget.PeriodMonthly:
	default:
		return 0, nil, fmt.Errorf("invalid API key limit period %q", period)
	}
	if rawKey == "" {
		return 0, nil, nil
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
	if period == budget.PeriodTotal {
		return r.measurePortableLifetimeUsage(ctx, rawKey, masked, limit.Type)
	}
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

const portableUSDScale = 1_000_000_000
const portableUSDNanos = "CAST(ROUND(CAST(COALESCE(cost,0) AS DOUBLE PRECISION) * 1000000000) AS BIGINT)"
const portableLedgerTokens = "CAST(COALESCE(promptTokens,0) AS BIGINT) + CAST(COALESCE(completionTokens,0) AS BIGINT)"

func (r *Repo) measurePortableLifetimeUsage(ctx context.Context, rawKey, masked, axis string) (float64, *time.Time, error) {
	column, bank, divisor := portableLedgerTokens, "tokens", 1.0
	if axis == "usd" {
		column, bank, divisor = portableUSDNanos, "usdNanos", portableUSDScale
	}
	// The statement sees history and the carryover at one snapshot.
	query := `SELECT
		(SELECT COALESCE(SUM(` + column + `),0) FROM usageHistory WHERE clientKey = ? OR apiKey = ? OR apiKey = ?) +
		(SELECT COALESCE(SUM(` + bank + `),0) FROM portableKeySpendCarryover
		 WHERE clientKeyDigest = ? OR apiKeyDigest = ? OR apiKeyDigest = ?)`
	var spend float64
	if err := r.db.QueryRowContext(ctx, query, masked, rawKey, masked, portableUsageDigest(masked),
		portableUsageDigest(rawKey), portableUsageDigest(masked)).Scan(&spend); err != nil {
		return 0, nil, fmt.Errorf("measure portable lifetime usage: %w", err)
	}
	return spend / divisor, nil, nil
}

func portableUsageDigest(value string) string {
	if value == "" {
		return ""
	}
	return fmt.Sprintf("%x", sha256.Sum256([]byte(value)))
}

func (r *Repo) takeLedgerRows(ctx context.Context, tx *sql.Tx, ids string) ([]ledgerRow, error) {
	query := r.deleteLedgerChunkStmt() + ` RETURNING id, COALESCE(clientKey,''), COALESCE(apiKey,''),
		COALESCE(provider,''), ` + portableLedgerTokens + ", " + portableUSDNanos
	rows, err := tx.QueryContext(ctx, query, ids)
	if err != nil {
		return nil, fmt.Errorf("delete retained usage rows: %w", err)
	}
	defer rows.Close()
	var deleted []ledgerRow
	for rows.Next() {
		var row ledgerRow
		if err := rows.Scan(&row.rowid, &row.clientKey, &row.apiKey, &row.provider, &row.tokens, &row.usdNanos); err != nil {
			return nil, fmt.Errorf("read deleted usage row: %w", err)
		}
		deleted = append(deleted, row)
	}
	return deleted, rows.Err()
}

func carryPortableKeySpend(ctx context.Context, tx *sql.Tx, rows []ledgerRow) error {
	type attribution struct{ client, api string }
	type spend struct{ tokens, usdNanos int64 }
	sums := make(map[attribution]spend)
	for _, row := range rows {
		if (row.clientKey == "" && row.apiKey == "") || (row.tokens == 0 && row.usdNanos == 0) {
			continue
		}
		id := attribution{portableUsageDigest(row.clientKey), portableUsageDigest(row.apiKey)}
		sum := sums[id]
		sum.tokens += row.tokens
		sum.usdNanos += row.usdNanos
		sums[id] = sum
	}
	keys := make([]attribution, 0, len(sums))
	for key := range sums {
		keys = append(keys, key)
	}
	slices.SortFunc(keys, func(a, b attribution) int {
		if a.client != b.client {
			return strings.Compare(a.client, b.client)
		}
		return strings.Compare(a.api, b.api)
	})
	for _, id := range keys {
		sum := sums[id]
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO portableKeySpendCarryover (clientKeyDigest, apiKeyDigest, tokens, usdNanos) VALUES (?, ?, ?, ?)
			ON CONFLICT (clientKeyDigest, apiKeyDigest) DO UPDATE SET
			tokens = portableKeySpendCarryover.tokens + excluded.tokens,
			usdNanos = portableKeySpendCarryover.usdNanos + excluded.usdNanos`,
			id.client, id.api, sum.tokens, sum.usdNanos); err != nil {
			return fmt.Errorf("carry portable key spend: %w", err)
		}
	}
	return nil
}
