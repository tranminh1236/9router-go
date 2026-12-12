package dashboard

import (
	"context"
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"fmt"
	"math"
	"strings"
	"time"
	"unicode/utf16"

	"9router/proxy/internal/db"
	"9router/proxy/internal/log"
	"9router/proxy/internal/models"
)

type nodeKeyFields struct {
	Note      jsontext.Value `json:"note"`
	Limit     jsontext.Value `json:"limit"`
	ExpiresAt jsontext.Value `json:"expiresAt"`
}

func optionalKeyString(field string, value jsontext.Value) (*string, error) {
	switch value.Kind() {
	case jsontext.KindInvalid:
		return nil, nil
	case jsontext.KindNull:
		return new(""), nil
	case jsontext.KindString:
		var s string
		if err := json.Unmarshal(value, &s); err == nil {
			return new(strings.TrimSpace(s)), nil
		}
	}
	return nil, fmt.Errorf("%s must be a string or null", field)
}

func (f nodeKeyFields) validate() (db.NodeKeyPatch, error) {
	var p db.NodeKeyPatch
	var err error
	if p.Note, err = optionalKeyString("note", f.Note); err != nil {
		return p, err
	}
	if p.Note != nil && len(utf16.Encode([]rune(*p.Note))) > 500 {
		return p, fmt.Errorf("note must be at most 500 characters")
	}
	if p.ExpiresAt, err = optionalKeyString("expiresAt", f.ExpiresAt); err != nil {
		return p, err
	}
	if p.ExpiresAt != nil && *p.ExpiresAt != "" {
		expiry, err := time.Parse(time.RFC3339, *p.ExpiresAt)
		if err != nil {
			expiry, err = time.Parse(time.DateOnly, *p.ExpiresAt)
		}
		if err != nil {
			return p, validateAPIKeyExpiry(*p.ExpiresAt)
		}
		p.ExpiresAt = new(expiry.UTC().Format(time.RFC3339Nano))
	}
	if f.Limit.Kind() == jsontext.KindInvalid {
		return p, nil
	}
	p.SetUsageLimit = true
	if f.Limit.Kind() == jsontext.KindNull {
		return p, nil
	}
	var limit models.APIKeyUsageLimit
	if err := json.Unmarshal(f.Limit, &limit); err != nil {
		return p, fmt.Errorf("limit must contain a type, numeric value and reset period")
	}
	switch limit.Reset {
	case "never", "daily", "weekly", "monthly":
	default:
		return p, fmt.Errorf("limit.reset must be never, daily, weekly or monthly")
	}
	switch limit.Type {
	case "usd":
		if limit.Value <= 0 || limit.Value > 1_000_000 {
			return p, fmt.Errorf("USD limit must be greater than zero and at most 1000000")
		}
	case "tokens":
		if limit.Value <= 0 || limit.Value > 1_000_000_000_000 || math.Trunc(limit.Value) != limit.Value {
			return p, fmt.Errorf("token limit must be a positive whole number up to 1000000000000")
		}
	default:
		return p, fmt.Errorf("limit.type must be usd or tokens")
	}
	p.UsageLimit = &limit
	return p, nil
}

func (h *DashboardHandler) nodeKeyLimitStatus(ctx context.Context, k *models.APIKey, now time.Time) any {
	expiry := stringOrEmpty(k.ExpiresAt)
	if expiry == "" && k.UsageLimit == nil {
		return nil
	}
	expiresAt, err := time.Parse(time.RFC3339, expiry)
	status := map[string]any{"expired": err == nil && !now.Before(expiresAt), "expiresAt": k.ExpiresAt, "limit": k.UsageLimit}
	if k.UsageLimit != nil {
		if db.IsHashedKeyRow(k) {
			status["usageUnavailable"] = true
			return status
		}
		used, resetAt, err := h.Repo.MeasureNodeKeyLimitForKey(ctx, k.ID, k.Key, *k.UsageLimit, now)
		if err != nil {
			log.Warn("apikeys", "measure portable limit", "id", k.ID, "error", err)
			status["usageUnavailable"] = true
			return status
		}
		status["used"] = used
		status["ratio"] = used / k.UsageLimit.Value
		status["blocked"] = used >= k.UsageLimit.Value
		status["resetsAt"] = resetAt
	}
	return status
}
