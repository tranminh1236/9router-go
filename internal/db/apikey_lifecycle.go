package db

import (
	"context"
	"database/sql"
	"fmt"

	"9router/proxy/internal/handlerutil"
)

const portableKeyColumns = `SELECT id, key, COALESCE(keyHash,''), COALESCE(keyDisplay,'') FROM apiKeys`

type portableKey struct {
	id, raw, hash, display string
}

func readPortableKey(ctx context.Context, tx *sql.Tx, id string) (portableKey, error) {
	var key portableKey
	err := tx.QueryRowContext(ctx, portableKeyColumns+" WHERE id = ?", id).
		Scan(&key.id, &key.raw, &key.hash, &key.display)
	return key, err
}

// lockPortableKeyLifecycle serializes ownership changes with writes and prune.
// Take it before any reads to avoid upgrading a stale SQLite read snapshot.
func (r *Repo) lockPortableKeyLifecycle(ctx context.Context, tx *sql.Tx) error {
	stmt := `UPDATE apiKeys SET id = id WHERE 1 = 0`
	if r.Engine() == EnginePostgres {
		stmt = `LOCK TABLE usageHistory, apiKeys IN SHARE ROW EXCLUSIVE MODE`
	}
	if _, err := tx.ExecContext(ctx, stmt); err != nil {
		return fmt.Errorf("lock API key lifecycle: %w", err)
	}
	return nil
}

func (key portableKey) retire(ctx context.Context, tx *sql.Tx) error {
	switch {
	case key.hash != "":
		marker := "retired-mask:unknown"
		runes := []rune(key.display)
		if len(runes) == 15 && string(runes[8:11]) == "***" {
			marker = "retired-mask:" + portableUsageDigest(key.display)
		}
		if err := retirePortableMask(ctx, tx, marker); err != nil {
			return fmt.Errorf("retire legacy API key mask %s: %w", key.id, err)
		}
	case key.raw != "":
		if err := movePortableKeySpend(ctx, tx, key.id, key.raw); err != nil {
			return fmt.Errorf("preserve API key spend %s: %w", key.id, err)
		}
	}
	return nil
}

// PrepareApiKeyReplacement preserves ledger ownership for keys that a
// configuration restore will remove or replace. It must run in the same
// transaction, before modifying the key list. An unchanged key also converts
// its proven spend if the replacement introduces a collision. The returned IDs can be invalidated after
// commit if the caller's authentication cache contains their old policies.
func (r *Repo) PrepareApiKeyReplacement(ctx context.Context, tx *sql.Tx, replacements map[string]string) ([]string, error) {
	if err := r.lockPortableKeyLifecycle(ctx, tx); err != nil {
		return nil, err
	}
	replacementMasks := make(map[string]int)
	for _, raw := range replacements {
		replacementMasks[handlerutil.MaskAPIKey(raw)]++
	}
	rows, err := tx.QueryContext(ctx, portableKeyColumns+" ORDER BY id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	var retired []portableKey
	for rows.Next() {
		var key portableKey
		if err := rows.Scan(&key.id, &key.raw, &key.hash, &key.display); err != nil {
			return nil, err
		}
		ids = append(ids, key.id)
		replacement, exists := replacements[key.id]
		mask := handlerutil.MaskAPIKey(key.raw)
		if !exists || replacement != key.raw || key.hash != "" || (mask != "***" && replacementMasks[mask] > 1) {
			retired = append(retired, key)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	// Every original key is still present while each legacy row is resolved.
	// A collision stays ambiguous even when both contenders are being removed.
	for _, key := range retired {
		if err := key.retire(ctx, tx); err != nil {
			return nil, err
		}
	}
	return ids, nil
}
