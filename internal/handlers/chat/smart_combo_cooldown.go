package chat

import (
	"context"
	json "encoding/json/v2"
	"errors"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"9router/proxy/internal/log"
	"9router/proxy/internal/providers"
)

const smartComboCooldownScope = "smartComboCooldown"

type smartComboContextKey struct{}

func withSmartCombo(ctx context.Context, enabled bool) context.Context {
	return context.WithValue(ctx, smartComboContextKey{}, enabled)
}

func isSmartCombo(ctx context.Context) bool {
	v, _ := ctx.Value(smartComboContextKey{}).(bool)
	return v
}

type smartComboCooldown struct {
	Provider           string    `json:"provider"`
	Model              string    `json:"model"`
	ConnectionID       string    `json:"connectionId"`
	FailedModel        string    `json:"failedModel"`
	FailedConnectionID string    `json:"failedConnectionId"`
	Scope              string    `json:"scope"`
	Reason             string    `json:"reason"`
	FailedAt           time.Time `json:"failedAt"`
	Until              time.Time `json:"until"`
}

func smartComboKey(provider, model, connID string) string {
	// JSON encoding makes names containing separators unambiguous.
	b, _ := json.Marshal([]string{provider, model, connID})
	return string(b)
}

func smartComboDuration(ue *upstreamError, timeout bool) time.Duration {
	if timeout {
		return time.Minute
	}
	status := cooldownStatus(ue)
	base := 2 * time.Minute
	if status == http.StatusGatewayTimeout {
		base = time.Minute
	}
	if status == http.StatusTooManyRequests {
		base = 5 * time.Minute
		if smartCooldownScope(ue) == "account" || rateLimitScope(ue.Body, extractErrorText(ue.Body)) == rateLimitAccount {
			base = time.Hour
		}
	}
	if wait, ok := retryAfterWait(ue); ok && wait > 0 && wait <= maxResetCooldown {
		return wait
	}
	if wait, ok := extractResetDuration(ue.Body); ok && wait > 0 && wait <= maxResetCooldown {
		return wait
	}
	return base
}

func smartCooldownScope(ue *upstreamError) string {
	if ue == nil {
		return "model"
	}
	var envelope struct {
		Scope string `json:"rate_limit_scope"`
		Error struct {
			Scope string `json:"rate_limit_scope"`
		} `json:"error"`
	}
	if json.Unmarshal(ue.Body, &envelope) == nil {
		for _, scope := range []string{envelope.Scope, envelope.Error.Scope} {
			switch strings.ToLower(strings.TrimSpace(scope)) {
			case "provider":
				return "provider"
			case "account", "credential", "organization":
				return "account"
			case "model":
				return "model"
			case "request":
				return "request"
			}
		}
	}
	if cooldownStatus(ue) == http.StatusTooManyRequests {
		switch rateLimitScope(ue.Body, extractErrorText(ue.Body)) {
		case rateLimitAccount:
			return "account"
		case rateLimitRequest:
			return "request"
		}
	}
	return "model"
}

func (h *ChatHandler) recordSmartComboFailure(ctx context.Context, provider, model, connID string, err error) {
	if !isSmartCombo(ctx) || h.Repo == nil || provider == "" || model == "" || connID == "" || err == nil || ctx.Err() != nil {
		return
	}
	var ue *upstreamError
	timeout := errors.Is(err, context.DeadlineExceeded)
	var networkErr net.Error
	if errors.As(err, &networkErr) && networkErr.Timeout() {
		timeout = true
	}
	if !errors.As(err, &ue) && !timeout {
		return
	}
	if ue != nil {
		if ue.Local || isRequestScopedComboError(ue) || isGuardrailBlock(err) {
			return
		}
		status := cooldownStatus(ue)
		if status != http.StatusTooManyRequests && (status < 500 || status > 504) {
			return
		}
		if smartCooldownScope(ue) == "request" {
			return
		}
	}
	provider = resolveProviderAlias(provider)
	model = canonicalLockModel(provider, model)
	failedModel, failedConnID := model, connID
	scope := "model"
	reason := "upstream_timeout"
	if ue != nil {
		reason = strconv.Itoa(cooldownStatus(ue))
		scope = smartCooldownScope(ue)
		if scope == "account" || scope == "provider" {
			model = "*"
		}
		if scope == "provider" {
			connID = "*"
		}
	}
	now := time.Now().UTC()
	record := smartComboCooldown{Provider: provider, Model: model, ConnectionID: connID, FailedModel: failedModel, FailedConnectionID: failedConnID, Scope: scope, Reason: reason, FailedAt: now, Until: now.Add(smartComboDuration(ue, timeout))}
	key := smartComboKey(provider, model, connID)
	if previous, readErr := h.Repo.GetKVContext(context.Background(), smartComboCooldownScope, key); readErr == nil && previous != "" {
		var earlier smartComboCooldown
		if json.Unmarshal([]byte(previous), &earlier) == nil && earlier.Until.After(record.Until) {
			return
		}
	}
	data, marshalErr := json.Marshal(record)
	if marshalErr != nil {
		return
	}
	// The shared kv table is read afresh on each dispatch; request_connections
	// snapshots and process-local caches cannot resurrect a failed seat.
	if writeErr := h.Repo.SetKVContext(context.Background(), smartComboCooldownScope, key, string(data)); writeErr != nil {
		log.Warn("combo", "smart cooldown write failed", "provider", provider, "model", failedModel, "conn", failedConnID, "error", writeErr)
		return
	}
	log.Warn("combo", "smart cooldown", "provider", provider, "model", failedModel, "conn", failedConnID, "scope", scope, "reason", reason, "failedAt", now.Format(time.RFC3339), "until", record.Until.Format(time.RFC3339))
}

func (h *ChatHandler) smartComboSnapshot() map[string]smartComboCooldown {
	result := map[string]smartComboCooldown{}
	if h.Repo == nil {
		return result
	}
	rows, err := h.Repo.GetKVScope(smartComboCooldownScope)
	if err != nil {
		log.Warn("combo", "smart cooldown read failed", "error", err)
		return result
	}
	now := time.Now()
	for key, raw := range rows {
		var record smartComboCooldown
		if json.Unmarshal([]byte(raw), &record) == nil && record.Until.After(now) {
			result[key] = record
		}
	}
	return result
}

func smartComboBlocked(records map[string]smartComboCooldown, provider, model, connID string) (time.Time, bool) {
	provider = resolveProviderAlias(provider)
	model = canonicalLockModel(provider, model)
	var until time.Time
	for _, key := range []string{smartComboKey(provider, model, connID), smartComboKey(provider, "*", connID), smartComboKey(provider, "*", "*")} {
		if record, ok := records[key]; ok && (until.IsZero() || record.Until.After(until)) {
			until = record.Until
		}
	}
	return until, !until.IsZero()
}

func (h *ChatHandler) smartComboConnectionBlocked(provider, model, connID string) bool {
	_, blocked := smartComboBlocked(h.smartComboSnapshot(), provider, model, connID)
	return blocked
}

// Only remove a member when every eligible account for it is cooling down.
func (h *ChatHandler) filterSmartComboModels(ctx context.Context, entries, adapters []string) ([]string, []string, time.Time) {
	if !isSmartCombo(ctx) || h.Repo == nil {
		return entries, adapters, time.Time{}
	}
	records := h.smartComboSnapshot()
	var earliest time.Time
	filter := func(input []string) []string {
		kept := make([]string, 0, len(input))
		for _, entry := range input {
			info := h.resolveModelEntry(ctx, entry)
			if info == nil {
				kept = append(kept, entry)
				continue
			}
			provider := resolveProviderAlias(info.Provider)
			conns, err := h.Repo.GetProviderConnections(provider, true)
			if err == nil && len(conns) == 0 {
				if fallbackProvider, ok := CredentialFallbacks[provider]; ok {
					conns, err = h.Repo.GetProviderConnections(fallbackProvider, true)
				}
			}
			if err != nil || len(conns) == 0 {
				if cfg, ok := providers.KnownProviders[provider]; ok && (cfg.NoAuth || cfg.DefaultAPIKey != "") {
					if until, blocked := smartComboBlocked(records, provider, info.Model, "noauth"); !blocked {
						kept = append(kept, entry)
					} else if earliest.IsZero() || until.Before(earliest) {
						earliest = until
					}
					continue
				}
				if err != nil {
					kept = append(kept, entry)
				}
				continue
			}
			conns = filterConnectionsForModel(provider, conns, info.Model, h.settingsForRequest(ctx))
			conns = filterConnectionsByEnabledModels(provider, conns, info.Model)
			conns = filterExpiredQoderConnections(provider, conns)
			if len(conns) == 0 {
				continue
			}
			available := false
			var memberEarliest time.Time
			for _, conn := range conns {
				if info.ConnectionID != "" && conn.ID != info.ConnectionID {
					continue
				}
				if !codexAccountServesModel(conn, info.Model) || h.connectionModelBlocked(conn, provider, info.Model) {
					continue
				}
				until, blocked := smartComboBlocked(records, provider, info.Model, conn.ID)
				if !blocked {
					available = true
					break
				}
				if memberEarliest.IsZero() || until.Before(memberEarliest) {
					memberEarliest = until
				}
			}
			if available || memberEarliest.IsZero() {
				kept = append(kept, entry)
			} else if earliest.IsZero() || memberEarliest.Before(earliest) {
				earliest = memberEarliest
			}
		}
		return kept
	}
	return filter(entries), filter(adapters), earliest
}

func smartComboUnavailable(until time.Time) *upstreamError {
	ue := allComboModelsUnavailableError()
	if until.IsZero() {
		return ue
	}
	ue.Header = make(http.Header)
	ue.Header.Set("Retry-After", strconv.Itoa(ceilSeconds(time.Until(until))))
	return ue
}
