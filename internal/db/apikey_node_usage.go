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

// MeasureNodeKeyLimit resolves the stable key ID from the current secret.
func (r *Repo) MeasureNodeKeyLimit(ctx context.Context, rawKey string, limit models.APIKeyUsageLimit, now time.Time) (float64, *time.Time, error) {
	return r.MeasureNodeKeyLimitForKey(ctx, "", rawKey, limit, now)
}

// MeasureNodeKeyLimitForKey reads one axis from the gateway ledger using
// Node’s local calendar boundaries and nanodollar precision for lifetime USD.
func (r *Repo) MeasureNodeKeyLimitForKey(ctx context.Context, keyID, rawKey string, limit models.APIKeyUsageLimit, now time.Time) (float64, *time.Time, error) {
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
		return r.measurePortableLifetimeUsage(ctx, keyID, rawKey, masked, limit.Type)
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

// A populated legacy clientKey identifies the caller. Only Node-shaped
// rows without that column populated may use apiKey as the caller.
func portableLegacyMatch(client, api, raw, masked string) string {
	return "((" + client + " = " + raw + " OR " + client + " = " + masked + ") OR (" +
		"(" + client + " = '' OR " + client + " IS NULL) AND (" + api + " = " + raw + " OR " + api + " = " + masked + ")))"
}

// A mask is usable only when no other current key can match it and it has
// never been retired. A hash-only key without a recorded mask is ambiguous.
const portableMaskAvailable = `masked <> '***' AND NOT EXISTS (
	SELECT 1 FROM apiKeys k WHERE k.id <> scope.keyID AND (
		(COALESCE(k.keyHash,'') <> '' AND (COALESCE(k.keyDisplay,'') NOT LIKE '________***____' OR k.keyDisplay = scope.masked)) OR
		(length(trim(k.key)) > 8 AND substr(trim(k.key),1,8) || '***' ||
		 substr(trim(k.key),length(trim(k.key))-3,4) = scope.masked)
	)
) AND NOT EXISTS (
	SELECT 1 FROM portableKeySpendCarryover b WHERE b.clientKeyDigest IN (scope.retiredMask, 'retired-mask:unknown') AND b.apiKeyDigest = ''
)`

const portableKeyScope = `WITH scope AS (SELECT
	COALESCE(NULLIF(CAST(? AS TEXT),''),(SELECT id FROM apiKeys WHERE key = ? LIMIT 1),'') AS keyID,
	CAST(? AS TEXT) AS raw, CAST(? AS TEXT) AS masked, CAST(? AS TEXT) AS rawDigest,
	CAST(? AS TEXT) AS maskDigest, CAST(? AS TEXT) AS retiredMask
), owner AS (SELECT scope.*, CASE WHEN ` + portableMaskAvailable + ` THEN 1 ELSE 0 END AS maskOwned FROM scope)`

func portableKeyArgs(keyID, raw, masked string) []any {
	maskDigest := portableUsageDigest(masked)
	return []any{keyID, raw, raw, masked, portableUsageDigest(raw), maskDigest, "retired-mask:" + maskDigest}
}

func portableKeyID(id string) string { return "id:" + id }

func (r *Repo) measurePortableLifetimeUsage(ctx context.Context, keyID, rawKey, masked, axis string) (float64, *time.Time, error) {
	column, bank, divisor := portableLedgerTokens, "tokens", 1.0
	if axis == "usd" {
		column, bank, divisor = portableUSDNanos, "usdNanos", portableUSDScale
	}
	// One snapshot covers key ownership, retained usage, and carryover.
	query := portableKeyScope + ` SELECT
		(SELECT COALESCE(SUM(` + column + `),0) FROM usageHistory WHERE owner.keyID <> '' AND clientKeyId = owner.keyID) +
		(SELECT COALESCE(SUM(` + column + `),0) FROM usageHistory WHERE
		 COALESCE(clientKeyId,'') = '' AND ` + portableLegacyMatch("clientKey", "apiKey", "owner.raw",
		"CASE WHEN owner.maskOwned = 1 THEN owner.masked END") + `) +
		(SELECT COALESCE(SUM(` + bank + `),0) FROM portableKeySpendCarryover WHERE
		 (owner.keyID <> '' AND clientKeyDigest = 'id:' || owner.keyID AND apiKeyDigest = '') OR
		 ` + portableLegacyMatch("clientKeyDigest", "apiKeyDigest", "owner.rawDigest",
		"CASE WHEN owner.maskOwned = 1 THEN owner.maskDigest END") + `) FROM owner`
	var spend float64
	if err := r.db.QueryRowContext(ctx, query, portableKeyArgs(keyID, rawKey, masked)...).Scan(&spend); err != nil {
		return 0, nil, fmt.Errorf("measure portable lifetime usage: %w", err)
	}
	return spend / divisor, nil, nil
}

// movePortableKeySpend runs while the key lifecycle transaction owns the ledger
// write lock. A concurrent prune sees either the legacy row or its stable ID.
func movePortableKeySpend(ctx context.Context, tx *sql.Tx, keyID, raw string) error {
	masked := handlerutil.MaskAPIKey(raw)
	args := portableKeyArgs(keyID, raw, masked)
	if _, err := tx.ExecContext(ctx, portableKeyScope+` UPDATE usageHistory SET clientKeyId = ?
		WHERE COALESCE(clientKeyId,'') = '' AND EXISTS (SELECT 1 FROM owner WHERE `+
		portableLegacyMatch("clientKey", "apiKey", "owner.raw", "CASE WHEN owner.maskOwned = 1 THEN owner.masked END")+`)`,
		append(args, keyID)...); err != nil {
		return err
	}

	rows, err := tx.QueryContext(ctx, portableKeyScope+` DELETE FROM portableKeySpendCarryover
		WHERE EXISTS (SELECT 1 FROM owner WHERE `+
		portableLegacyMatch("clientKeyDigest", "apiKeyDigest", "owner.rawDigest", "CASE WHEN owner.maskOwned = 1 THEN owner.maskDigest END")+`)
		RETURNING tokens, usdNanos`, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	var tokens, usdNanos int64
	for rows.Next() {
		var rowTokens, rowUSD int64
		if err := rows.Scan(&rowTokens, &rowUSD); err != nil {
			return err
		}
		tokens += rowTokens
		usdNanos += rowUSD
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if err := addPortableSpend(ctx, tx, portableKeyID(keyID), "", tokens, usdNanos); err != nil {
		return err
	}
	// A colliding or late legacy mask must never be claimed by a later owner.
	return retirePortableMask(ctx, tx, "retired-mask:"+portableUsageDigest(masked))
}

func retirePortableMask(ctx context.Context, tx *sql.Tx, marker string) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO portableKeySpendCarryover
		(clientKeyDigest, apiKeyDigest, tokens, usdNanos) VALUES (?, '', 0, 0)
		ON CONFLICT (clientKeyDigest, apiKeyDigest) DO NOTHING`, marker)
	return err
}

func portableUsageDigest(value string) string {
	if value == "" {
		return ""
	}
	return fmt.Sprintf("%x", sha256.Sum256([]byte(value)))
}

func (r *Repo) takeLedgerRows(ctx context.Context, tx *sql.Tx, ids string) ([]ledgerRow, error) {
	query := r.deleteLedgerChunkStmt() + ` RETURNING id, COALESCE(clientKey,''), COALESCE(clientKeyId,''), COALESCE(apiKey,''),
		COALESCE(provider,''), ` + portableLedgerTokens + ", " + portableUSDNanos
	rows, err := tx.QueryContext(ctx, query, ids)
	if err != nil {
		return nil, fmt.Errorf("delete retained usage rows: %w", err)
	}
	defer rows.Close()
	var deleted []ledgerRow
	for rows.Next() {
		var row ledgerRow
		if err := rows.Scan(&row.rowid, &row.clientKey, &row.clientKeyID, &row.apiKey, &row.provider, &row.tokens, &row.usdNanos); err != nil {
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
		if (row.clientKeyID == "" && row.clientKey == "" && row.apiKey == "") || (row.tokens == 0 && row.usdNanos == 0) {
			continue
		}
		id := attribution{portableUsageDigest(row.clientKey), portableUsageDigest(row.apiKey)}
		if row.clientKeyID != "" {
			id = attribution{portableKeyID(row.clientKeyID), ""}
		}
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
		if err := addPortableSpend(ctx, tx, id.client, id.api, sum.tokens, sum.usdNanos); err != nil {
			return err
		}
	}
	return nil
}

func addPortableSpend(ctx context.Context, tx *sql.Tx, client, api string, tokens, usdNanos int64) error {
	if tokens == 0 && usdNanos == 0 {
		return nil
	}
	_, err := tx.ExecContext(ctx, `
		INSERT INTO portableKeySpendCarryover (clientKeyDigest, apiKeyDigest, tokens, usdNanos) VALUES (?, ?, ?, ?)
		ON CONFLICT (clientKeyDigest, apiKeyDigest) DO UPDATE SET
		tokens = portableKeySpendCarryover.tokens + excluded.tokens,
		usdNanos = portableKeySpendCarryover.usdNanos + excluded.usdNanos`, client, api, tokens, usdNanos)
	if err != nil {
		return fmt.Errorf("carry portable key spend: %w", err)
	}
	return nil
}
