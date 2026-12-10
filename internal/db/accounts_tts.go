package db

import (
	"context"
	json "encoding/json/v2"
	"maps"
	"reflect"
	"strings"
	"time"

	"9router/proxy/internal/models"
)

// RecoverSpeechConnection clears the served model and expired locks after a
// successful delivery. A sibling model's active lock or a newer account error
// remains authoritative. The selection snapshot distinguishes old health from
// a failure recorded while the audio was in flight.
func (r *Repo) RecoverSpeechConnection(ctx context.Context, observed *models.ProviderConnection, model string) error {
	before, ok := parseConnData(observed.Data)
	if !ok {
		return nil
	}
	now := time.Now().UTC()
	for range 3 {
		var raw string
		if err := r.db.QueryRowContext(ctx, "SELECT data FROM providerConnections WHERE id = ?", observed.ID).Scan(&raw); err != nil {
			return err
		}
		parsed, ok := parseConnData(raw)
		if !ok {
			return nil
		}
		current := maps.Clone(parsed)
		active := false
		changed := false
		for key := range current {
			if !strings.HasPrefix(key, modelLockPrefix) {
				continue
			}
			expiry, timed := readTimestampField(current, key)
			isActive := timed && expiry.After(now)
			served := model != "" && (key == modelLockPrefix+model || key == modelLockPrefix+"__all")
			if current[key] != nil && ((timed && !isActive) || (served && reflect.DeepEqual(current[key], before[key]))) {
				current[key] = nil
				changed = true
			} else if isActive {
				active = true
			}
		}
		if expiry, ok := readTimestampField(current, "rateLimitedUntil"); ok {
			if expiry.After(now) {
				active = true
			} else {
				current["rateLimitedUntil"] = nil
				changed = true
			}
		}
		if !active && reflect.DeepEqual(before["lastError"], current["lastError"]) &&
			reflect.DeepEqual(before["lastErrorAt"], current["lastErrorAt"]) &&
			reflect.DeepEqual(before["errorCode"], current["errorCode"]) &&
			(changed || current["lastError"] != nil || current["status"] == "error" || current["testStatus"] == "unavailable") {
			current["status"] = "active"
			current["testStatus"] = "active"
			current["backoffLevel"] = 0
			current["lastError"] = nil
			current["errorCode"] = nil
			current["lastErrorAt"] = nil
			changed = true
		}
		if !changed {
			return nil
		}
		next, err := json.Marshal(current)
		if err != nil {
			return err
		}
		result, err := r.db.ExecContext(ctx, "UPDATE providerConnections SET data = ?, updatedAt = ? WHERE id = ? AND data = ?",
			string(next), now.Format(time.RFC3339), observed.ID, raw)
		if err != nil {
			return err
		}
		if changed, err := result.RowsAffected(); err != nil || changed == 1 {
			return err
		}
	}
	return nil
}
