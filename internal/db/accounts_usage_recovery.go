package db

import (
	"context"
	json "encoding/json/v2"
	"strconv"
	"strings"
	"time"

	"9router/proxy/internal/models"
)

// ReleaseObservedRateLimit only clears the 429 state that was read before the
// quota request. A concurrent connection update wins the compare-and-swap.
func (r *Repo) ReleaseObservedRateLimit(ctx context.Context, observed *models.ProviderConnection) error {
	data, ok := parseConnData(observed.Data)
	if !ok {
		return nil
	}
	status := usageLockStatus(data["errorCode"])
	if status == 0 {
		if last, ok := data["lastError"].(map[string]any); ok {
			status = usageLockStatus(last["status"])
		}
	}
	if status != 429 {
		return nil
	}
	for k := range data {
		if strings.HasPrefix(k, modelLockPrefix) {
			delete(data, k)
		}
	}
	for _, k := range []string{"rateLimitedUntil", "lastError", "lastErrorAt", "errorCode"} {
		delete(data, k)
	}
	data["status"], data["testStatus"], data["backoffLevel"] = "active", "active", 0
	next, err := json.Marshal(data)
	if err != nil {
		return err
	}
	_, err = r.db.ExecContext(ctx, "UPDATE providerConnections SET data = ?, updatedAt = ? WHERE id = ? AND data = ?",
		string(next), time.Now().UTC().Format(time.RFC3339Nano), observed.ID, observed.Data)
	return err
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
