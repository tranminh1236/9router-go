package db

import (
	"time"

	"9router/proxy/internal/providers"
)

const customCapsRefresh = 5 * time.Second

type customCapsKey struct{ provider, model string }

type customCapsSnapshot struct {
	generation uint64
	expires    time.Time
	rows       map[customCapsKey]providers.Capabilities
}

// DeclaredCapabilities reads the same additive checkbox flags for listings
// and request routing. Explicit limits retain their existing semantics.
func (cm *CustomModel) DeclaredCapabilities() providers.Capabilities {
	flags := cm.Caps
	return providers.Capabilities{
		Vision: flags["vision"], VideoInput: flags["videoInput"], PDF: flags["pdf"],
		AudioInput: flags["audioInput"] || flags["audio"], AudioOutput: flags["audioOutput"],
		ImageOutput: flags["imageOutput"] || flags["image"],
		Reasoning:   flags["reasoning"], Search: flags["search"], Tools: flags["tools"],
		Jailbreak:     flags["jailbreak"] || flags["uncensored"] || flags["unrestricted"],
		ContextWindow: cm.ContextWindow, MaxOutput: cm.MaxOutput,
	}
}

// CustomModelCapabilities reads the same KV data before any catalog or
// dashboard request. An in-process KV write invalidates the snapshot;
// the short expiry also sees edits by other processes and node renames.
func (r *Repo) CustomModelCapabilities(provider, model string) (providers.Capabilities, bool) {
	snapshot := r.customCaps.Load()
	if snapshot == nil || snapshot.generation != r.extraBodyGen.Load() || !time.Now().Before(snapshot.expires) {
		snapshot = r.refreshCustomCaps()
	}
	if snapshot == nil {
		return providers.Capabilities{}, false
	}
	caps, ok := snapshot.rows[customCapsKey{provider, model}]
	return caps, ok
}

func (r *Repo) refreshCustomCaps() *customCapsSnapshot {
	r.customCapsBuild.Lock()
	defer r.customCapsBuild.Unlock()
	gen := r.extraBodyGen.Load()
	previous := r.customCaps.Load()
	expires := time.Now().Add(customCapsRefresh)
	if previous != nil && previous.generation == gen && time.Now().Before(previous.expires) {
		return previous
	}
	customs, customErr := r.GetCustomModels()
	prefixes, prefixErr := r.GetProviderNodePrefixMap()
	if customErr != nil || prefixErr != nil {
		next := &customCapsSnapshot{generation: gen, expires: expires}
		if previous != nil {
			next.rows = previous.rows
		}
		r.customCaps.Store(next)
		return next
	}
	rows := make(map[customCapsKey]providers.Capabilities)
	keys := make([]customCapsKey, 0, len(customs))
	for _, cm := range customs {
		switch cm.Type {
		case "", "chat", "completion", "llm":
		default:
			continue
		}
		key := customCapsKey{cm.ProviderAlias, cm.ID}
		rows[key] = cm.DeclaredCapabilities()
		keys = append(keys, key)
	}
	for _, key := range keys {
		caps := rows[key]
		for _, alias := range []string{canonicalProvider(key.provider), prefixes[key.provider]} {
			aliasKey := customCapsKey{alias, key.model}
			if _, exists := rows[aliasKey]; alias != "" && !exists {
				rows[aliasKey] = caps
			}
		}
	}
	next := &customCapsSnapshot{generation: gen, expires: expires, rows: rows}
	r.customCaps.Store(next)
	return next
}
