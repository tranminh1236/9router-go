package db

import (
	"context"
	"database/sql"
	json "encoding/json/v2"
	"errors"
	"fmt"
	"reflect"
	"strconv"
	"strings"

	"9router/proxy/internal/models"
)

// UpdateObservedUsage merges a plan and proven lock recovery against the current
// row. Expected credentials belong to the usage read. Lock values belong to
// the snapshot taken before the read, so a newer error or lock wins.
func (r *Repo) UpdateObservedUsage(ctx context.Context, observed *models.ProviderConnection, expected map[string]any, plan string, account bool, modelRecovered func(string) bool) error {
	before, _ := parseConnData(observed.Data)
	return r.mutateUsageConnection(ctx, observed, false, func(stored, current map[string]any) bool {
		for _, field := range []string{"accessToken", "apiKey", "refreshToken"} {
			if !reflect.DeepEqual(current[field], expected[field]) {
				return false
			}
		}
		changed := false
		if plan != "" {
			psd, _ := stored["providerSpecificData"].(map[string]any)
			if psd == nil {
				psd = map[string]any{}
			}
			expectedPSD, _ := expected["providerSpecificData"].(map[string]any)
			if psd["chatgptPlanType"] != plan && reflect.DeepEqual(psd["chatgptPlanType"], expectedPSD["chatgptPlanType"]) {
				psd["chatgptPlanType"] = plan
				stored["providerSpecificData"] = psd
				changed = true
			}
		}
		return releaseUsageLocks(stored, before, account, modelRecovered) || changed
	})
}

func releaseUsageLocks(current, before map[string]any, account bool, modelRecovered func(string) bool) bool {
	errorFields := []string{"lastError", "lastErrorAt", "errorCode", "status", "testStatus"}
	if usageErrorStatus(before) != 429 || usageErrorStatus(current) != 429 ||
		current["testStatus"] == "reauth_required" {
		return false
	}
	for _, field := range errorFields {
		if !reflect.DeepEqual(before[field], current[field]) {
			return false
		}
	}
	changed, remaining := false, false
	for field, value := range current {
		model, modelLock := strings.CutPrefix(field, modelLockPrefix)
		if !modelLock || value == nil {
			continue
		}
		if modelRecovered != nil && modelRecovered(model) && reflect.DeepEqual(before[field], value) {
			delete(current, field)
			changed = true
		} else {
			remaining = true
		}
	}
	if last, ok := before["lastError"].(map[string]any); ok && modelRecovered != nil {
		if model, _ := last["model"].(string); model != "" {
			account = modelRecovered(model)
		}
	}
	if until := current["rateLimitedUntil"]; until != nil && until != "" {
		if account && reflect.DeepEqual(before["rateLimitedUntil"], until) {
			delete(current, "rateLimitedUntil")
			changed = true
		} else {
			remaining = true
		}
	}
	if !remaining && (changed || account) {
		for _, field := range errorFields {
			delete(current, field)
		}
		current["status"], current["testStatus"], current["backoffLevel"] = "active", "active", 0
		changed = true
	}
	return changed
}

func usageErrorStatus(data map[string]any) int {
	if last, ok := data["lastError"].(map[string]any); ok {
		if status := usageLockStatus(last["status"]); status != 0 {
			return status
		}
	}
	return usageLockStatus(data["errorCode"])
}

func usageLockStatus(value any) int {
	switch v := value.(type) {
	case float64:
		return int(v)
	case string:
		n, _ := strconv.Atoi(v)
		return n
	}
	return 0
}

// MergeUsageCredentials stores a refresh only while the grant that was used
// is still current, preserving request health and unrelated operator fields.
func (r *Repo) MergeUsageCredentials(ctx context.Context, conn *models.ProviderConnection, expectedRefresh string, fields map[string]any) error {
	return r.mutateUsageConnection(ctx, conn, true, func(stored, current map[string]any) bool {
		if expectedRefresh != "" && current["refreshToken"] != expectedRefresh {
			return false
		}
		for key, value := range fields {
			stored[key] = value
		}
		return true
	})
}

func (r *Repo) mutateUsageConnection(ctx context.Context, conn *models.ProviderConnection, credentials bool, mutate func(stored, current map[string]any) bool) error {
	for range 5 {
		raw, before, err := r.rawConnectionSnapshot(ctx, conn.ID)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		stored, ok := decodeObject(raw)
		if !ok {
			return nil
		}
		current, ok := decodeObject(r.openConnectionData(conn.ID, raw, before))
		if !ok || !mutate(stored, current) {
			return nil
		}
		prepared := preparedSeal{sealedPair: before}
		encoded, err := json.Marshal(stored)
		if err != nil {
			return err
		}
		prepared.data = string(encoded)
		if credentials {
			// Preserve other credentials that share a sealed slot (for
			// example authToken beside accessToken).
			for _, slot := range SealedSlots {
				for _, key := range slotFields[slot] {
					if _, changed := stored[key]; !changed && current[key] != nil {
						stored[key] = current[key]
					}
				}
			}
			payload, encodeErr := json.Marshal(stored)
			if encodeErr != nil {
				return encodeErr
			}
			prepared, err = r.prepareSeal(conn.ID, string(payload))
			if err != nil {
				return err
			}
		}
		pair := prepared.sealedPair
		result, err := r.db.ExecContext(ctx, `UPDATE providerConnections SET data = ?, `+sealedColumnsUpdate+`, updatedAt = ?
			WHERE id = ? AND provider = ? AND (authType = ? OR ? = '') AND data = ?
			AND COALESCE(secretWrappedDEK, '') = ? AND COALESCE(secretCiphertext, '') = ?
			AND COALESCE(tokenWrappedDEK, '') = ? AND COALESCE(tokenCiphertext, '') = ?
			AND COALESCE(refreshWrappedDEK, '') = ? AND COALESCE(refreshCiphertext, '') = ?`,
			prepared.data, pair[0], pair[1], pair[2], pair[3], pair[4], pair[5],
			nowUTC(), conn.ID, conn.Provider, conn.AuthType, conn.AuthType, raw, before[0], before[1], before[2], before[3], before[4], before[5])
		if err != nil {
			return err
		}
		if n, err := result.RowsAffected(); err != nil || n == 1 {
			return err
		}
	}
	return fmt.Errorf("connection %s changed during usage update", conn.ID)
}
