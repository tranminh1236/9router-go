package db

import (
	"context"
	"database/sql"
	json "encoding/json/v2"
	"errors"
	"fmt"
	"time"
)

// UpsertSmartComboCooldown keeps the later expiry across processes. The
// compare-and-swap uses only SQL common to SQLite and PostgreSQL, and compares
// the decoded timestamp in Go so legacy JSON rows need no migration.
func (r *Repo) UpsertSmartComboCooldown(ctx context.Context, scope, key, value string, until time.Time) (bool, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	for {
		var old string
		err := r.db.QueryRowContext(ctx, `SELECT value FROM kv WHERE scope = ? AND key = ?`, scope, key).Scan(&old)
		var result sql.Result
		switch {
		case errors.Is(err, sql.ErrNoRows):
			result, err = r.db.ExecContext(ctx, `INSERT INTO kv (scope, key, value) VALUES (?, ?, ?) ON CONFLICT(scope, key) DO NOTHING`, scope, key, value)
		case err != nil:
			return false, fmt.Errorf("read smart combo cooldown: %w", err)
		default:
			var previous struct {
				Until time.Time `json:"until"`
			}
			if json.Unmarshal([]byte(old), &previous) == nil && !until.After(previous.Until) {
				return false, nil
			}
			result, err = r.db.ExecContext(ctx, `UPDATE kv SET value = ? WHERE scope = ? AND key = ? AND value = ?`, value, scope, key, old)
		}
		if err != nil {
			return false, fmt.Errorf("write smart combo cooldown: %w", err)
		}
		rows, err := result.RowsAffected()
		if err != nil {
			return false, fmt.Errorf("count smart combo cooldown write: %w", err)
		}
		if rows != 0 {
			return true, nil
		}
		if err := ctx.Err(); err != nil {
			return false, err
		}
		// A concurrent writer changed the row after the read. Re-read its new
		// expiry before deciding whether this failure can extend it.
	}
}
