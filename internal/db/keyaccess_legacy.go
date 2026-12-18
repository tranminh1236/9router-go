package db

import (
	"database/sql"
	json "encoding/json/v2"
	"fmt"
	"strings"
)

// ReadKeyModelAccess reads both policy stores in one SQLite snapshot.
func (r *Repo) ReadKeyModelAccess(id string) (patterns []string, restricted bool, entries []string, err error) {
	if engineOf(r.db) == EnginePostgres {
		patterns, err = r.GetAllowedModels(id)
		return patterns, false, nil, err
	}
	rows, err := r.db.Query(`SELECT a.model, k.accessRestricted, k.accessAllow
		FROM (SELECT ? AS id) p
		LEFT JOIN apiKeys k ON k.id = p.id
		LEFT JOIN api_key_model_access a ON a.api_key_id = p.id
		ORDER BY a.model`, id)
	if err != nil {
		return nil, false, nil, err
	}
	defer rows.Close()

	var flag any
	var raw sql.NullString
	for rows.Next() {
		var pattern sql.NullString
		if err := rows.Scan(&pattern, &flag, &raw); err != nil {
			return nil, false, nil, err
		}
		if model := strings.TrimSpace(pattern.String); model != "" {
			patterns = append(patterns, model)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, false, nil, err
	}
	if len(patterns) != 0 || !legacyRestrictedFlag(flag) {
		return patterns, false, nil, nil
	}
	entries, _ = parseLegacyAllowList(raw.String)
	return nil, true, entries, nil
}

// SetExactKeyModelAccess replaces both stores atomically when a dashboard
// client writes a Node-shaped access policy into SQLite.
func (r *Repo) SetExactKeyModelAccess(id string, restricted bool, entries []string) error {
	if engineOf(r.db) == EnginePostgres {
		if restricted && len(entries) == 0 {
			entries = []string{SentinelDenyAll}
		}
		return r.SetAllowedModels(id, entries)
	}
	tx, err := r.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := writeExactKeyModelAccess(tx, id, restricted, entries); err != nil {
		return err
	}
	return tx.Commit()
}

func writeExactKeyModelAccess(tx *sql.Tx, id string, restricted bool, entries []string) error {
	flag := 0
	if restricted {
		flag = 1
	} else {
		entries = nil
	}
	if entries == nil {
		entries = []string{}
	}
	encoded, err := json.Marshal(entries)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE apiKeys SET accessRestricted = ?, accessAllow = ? WHERE id = ?`, flag, string(encoded), id); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM api_key_model_access WHERE api_key_id = ?`, id); err != nil {
		return err
	}
	return nil
}

// GetLegacyKeyAccess returns the Node-shaped access policy for one key.
//
// SQLite migrations add these columns with unrestricted defaults.
// A restricted key whose allow list is empty — or unparsable — returns
// restricted=true with no entries, which the caller maps to deny-all: that is
// upstream's own fail-closed rule ("a corrupt or unparsable allow list can
// only ever shrink what a restricted key may call, to nothing").
func (r *Repo) GetLegacyKeyAccess(apiKeyID string) (restricted bool, allow []string, err error) {
	if r == nil || r.db == nil || apiKeyID == "" || engineOf(r.db) == EnginePostgres {
		return false, nil, nil
	}

	var restrictedVal any
	var allowRaw sql.NullString
	err = r.db.QueryRow(
		`SELECT accessRestricted, accessAllow FROM apiKeys WHERE id = ? LIMIT 1`,
		apiKeyID,
	).Scan(&restrictedVal, &allowRaw)
	if err == sql.ErrNoRows {
		return false, nil, nil
	}
	if err != nil {
		return false, nil, fmt.Errorf("get legacy key access %s: %w", apiKeyID, err)
	}
	if !legacyRestrictedFlag(restrictedVal) {
		return false, nil, nil
	}
	parsed, perr := parseLegacyAllowList(allowRaw.String)
	if perr != nil {
		// Fail closed: the key is restricted, but we cannot say to what.
		return true, nil, nil
	}
	return true, parsed, nil
}

// GetLegacyKeyAccessForKeys is the batched form the dashboard listing uses, so
// a page of N keys still costs one query for the legacy columns.
func (r *Repo) GetLegacyKeyAccessForKeys(ids []string) (map[string][]string, error) {
	out := make(map[string][]string, len(ids))
	if r == nil || r.db == nil || len(ids) == 0 || engineOf(r.db) == EnginePostgres {
		return out, nil
	}

	placeholders := make([]string, 0, len(ids))
	args := make([]any, 0, len(ids))
	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		placeholders = append(placeholders, "?")
		args = append(args, id)
	}
	if len(placeholders) == 0 {
		return out, nil
	}

	rows, err := r.db.Query(
		`SELECT id, accessRestricted, accessAllow FROM apiKeys WHERE id IN (`+
			strings.Join(placeholders, ",")+`)`,
		args...,
	)
	if err != nil {
		return nil, fmt.Errorf("get legacy key access for keys: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var id string
		var restrictedVal any
		var allowRaw sql.NullString
		if err := rows.Scan(&id, &restrictedVal, &allowRaw); err != nil {
			return nil, fmt.Errorf("get legacy key access for keys: scan: %w", err)
		}
		if !legacyRestrictedFlag(restrictedVal) {
			continue
		}
		parsed, perr := parseLegacyAllowList(allowRaw.String)
		if perr != nil {
			// Restricted with an unknown list: deny-all for this key.
			out[id] = []string{}
			continue
		}
		if len(parsed) == 0 {
			out[id] = []string{}
			continue
		}
		out[id] = parsed
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("get legacy key access for keys: %w", err)
	}
	return out, nil
}

// legacyRestrictedFlag reads the restricted column the way the rest of the
// package reads isActive: SQLite stores 0/1, PostgreSQL may hand back a bool.
func legacyRestrictedFlag(v any) bool {
	switch value := v.(type) {
	case bool:
		return value
	case int64:
		return value != 0
	case int:
		return value != 0
	case float64:
		return value != 0
	case string:
		s := strings.TrimSpace(strings.ToLower(value))
		return s == "1" || s == "true" || s == "t"
	default:
		return false
	}
}

// parseLegacyAllowList decodes upstream's JSON array. Non-string entries are
// dropped, matching upstream's normalizeAllowList; duplicates are left to the
// caller's matcher.
func parseLegacyAllowList(raw string) ([]string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	var list []any
	if err := json.Unmarshal([]byte(raw), &list); err != nil {
		return nil, err
	}
	out := make([]string, 0, len(list))
	for _, item := range list {
		s, ok := item.(string)
		if !ok {
			continue
		}
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out, nil
}
