package middleware

import (
	"math"
	"net/http"
	"strconv"
	"time"

	"9router/proxy/internal/db"
	"9router/proxy/internal/handlerutil"
	"9router/proxy/internal/log"
	"9router/proxy/internal/models"
)

func nodeKeyQuotaExceeded(w http.ResponseWriter, r *http.Request, repo *db.Repo, key *models.APIKey, rawKey string, now time.Time) bool {
	limit := key.UsageLimit
	if limit == nil || limit.Value <= 0 {
		return false
	}
	used, resetsAt, err := repo.MeasureNodeKeyLimitForKey(r.Context(), key.ID, rawKey, *limit, now)
	if err != nil {
		log.Error("auth", "measure per-key quota failed", "keyId", key.ID, "error", err)
		handlerutil.WriteJSONError(w, http.StatusServiceUnavailable, "Unable to verify API key quota.")
		return true
	}
	if used < limit.Value {
		return false
	}
	if resetsAt != nil {
		retry := max(1, int64(math.Ceil(resetsAt.Sub(now).Seconds())))
		w.Header().Set("Retry-After", strconv.FormatInt(retry, 10))
	}
	writeKeyLimitRefusal(w, http.StatusTooManyRequests, "rate_limit_error", "quota_exceeded", "API key usage quota exceeded.")
	return true
}

func writeKeyLimitRefusal(w http.ResponseWriter, status int, errorType, code, message string) {
	w.Header().Set("x-should-retry", "false")
	handlerutil.WriteJSON(w, status, map[string]any{
		"type":  "error",
		"error": map[string]string{"type": errorType, "code": code, "message": message},
	})
}
