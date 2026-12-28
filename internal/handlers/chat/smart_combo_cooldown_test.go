package chat

import (
	"context"
	json "encoding/json/v2"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"9router/proxy/internal/db"
	"9router/proxy/internal/providers"
)

func TestSmartComboCooldownScopeTTLAndPersistence(t *testing.T) {
	database, cleanup := setupChatTestDB(t)
	defer cleanup()
	h := NewChatHandler(db.NewRepo(database))
	ctx := withSmartCombo(context.Background(), true)
	var dbSequence int
	var dbName, dbPath string
	if err := database.QueryRow(`PRAGMA database_list`).Scan(&dbSequence, &dbName, &dbPath); err != nil {
		t.Fatal(err)
	}
	independentDB, err := db.OpenDatabase(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer independentDB.Close()
	cases := []struct {
		name      string
		ue        *upstreamError
		wantScope string
		want      time.Duration
	}{
		{"default 429", &upstreamError{StatusCode: 429, Body: []byte(`{"error":{"message":"busy"}}`)}, "model", 5 * time.Minute},
		{"quota account", &upstreamError{StatusCode: 429, Body: []byte(`{"error":{"code":"insufficient_quota"}}`)}, "account", time.Hour},
		{"gateway", &upstreamError{StatusCode: 503, Body: []byte(`{"error":{"message":"unavailable"}}`)}, "model", 2 * time.Minute},
		{"preoutput 502", &upstreamError{StatusCode: 502, Body: []byte(`{"error":{"code":"empty_content"}}`)}, "model", 2 * time.Minute},
		{"upstream 504", &upstreamError{StatusCode: 504, Body: []byte(`{"error":{"message":"timeout"}}`)}, "model", time.Minute},
		{"provider reset", &upstreamError{StatusCode: 429, Header: http.Header{"Retry-After": {"17"}}, Body: []byte(`{"rate_limit_scope":"provider"}`)}, "provider", 17 * time.Second},
		{"provider quota", &upstreamError{StatusCode: 429, Body: []byte(`{"rate_limit_scope":"provider","error":{"code":"insufficient_quota"}}`)}, "provider", time.Hour},
		{"bad reset", &upstreamError{StatusCode: 429, Header: http.Header{"Retry-After": {"999999999"}}, Body: []byte(`{"error":{"message":"busy"}}`)}, "model", 5 * time.Minute},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := database.Exec(`DELETE FROM kv WHERE scope = ?`, smartComboCooldownScope); err != nil {
				t.Fatal(err)
			}
			h.recordSmartComboFailure(ctx, "ds", "deepseek-chat", "conn-1", tc.ue)
			other := NewChatHandler(db.NewRepo(independentDB))
			records := other.smartComboSnapshot()
			if len(records) != 1 {
				t.Fatalf("persisted records = %d", len(records))
			}
			for _, record := range records {
				if record.Provider != "deepseek" || record.Scope != tc.wantScope || record.Until.Sub(record.FailedAt) != tc.want {
					t.Fatalf("record = %+v", record)
				}
				if _, blocked := smartComboBlocked(records, "deepseek", "deepseek-chat", "conn-2"); blocked != (tc.wantScope == "provider") {
					t.Fatalf("second account blocked = %v", blocked)
				}
				if _, blocked := smartComboBlocked(records, "deepseek", "other-model", "conn-1"); blocked != (tc.wantScope != "model") {
					t.Fatalf("other model blocked = %v", blocked)
				}
			}
		})
	}
	h.recordSmartComboFailure(ctx, "deepseek", "deepseek-chat", "conn-1", context.DeadlineExceeded)
	if !h.smartComboConnectionBlocked("ds", "deepseek-chat", "conn-1") {
		t.Fatal("upstream timeout not cooled")
	}
	if _, err := database.Exec(`DELETE FROM kv WHERE scope = ?`, smartComboCooldownScope); err != nil {
		t.Fatal(err)
	}
	h.recordSmartComboFailure(ctx, "deepseek", "deepseek-chat", "conn-1", &upstreamError{StatusCode: 429, Body: []byte(`{"rate_limit_scope":"request"}`)})
	if len(h.smartComboSnapshot()) != 0 {
		t.Fatal("request-scoped failure was cooled")
	}
	h.recordSmartComboFailure(ctx, "deepseek", "deepseek-chat", "conn-1", &upstreamError{StatusCode: 503, Local: true})
	if len(h.smartComboSnapshot()) != 0 {
		t.Fatal("local failure was cooled")
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	h.recordSmartComboFailure(cancelled, "deepseek", "deepseek-chat", "conn-1", context.Canceled)
	if len(h.smartComboSnapshot()) != 0 {
		t.Fatal("cancelled request was cooled")
	}
}

func TestSmartComboFilterTwoAccountsAndExpiry(t *testing.T) {
	database, cleanup := setupChatTestDB(t)
	defer cleanup()
	data, _ := json.Marshal(map[string]string{"apiKey": "second"})
	if _, err := database.Exec(`INSERT INTO providerConnections (id, provider, authType, name, priority, isActive, data, createdAt, updatedAt) VALUES ('conn-3','deepseek','apikey','Second',0,1,?,'2026-07-18T00:00:00Z','2026-07-18T00:00:00Z')`, string(data)); err != nil {
		t.Fatal(err)
	}
	h := NewChatHandler(db.NewRepo(database))
	ctx := withSmartCombo(context.Background(), true)
	ue := &upstreamError{StatusCode: 503}
	h.recordSmartComboFailure(ctx, "deepseek", "deepseek-chat", "conn-1", ue)
	entries := []string{"ds/deepseek-chat"}
	kept, _, _ := h.filterSmartComboModels(ctx, entries, nil)
	if len(kept) != 1 {
		t.Fatalf("one healthy account should keep model: %v", kept)
	}
	h.recordSmartComboFailure(ctx, "deepseek", "deepseek-chat", "conn-3", ue)
	kept, _, until := h.filterSmartComboModels(ctx, entries, nil)
	if len(kept) != 0 || until.IsZero() {
		t.Fatalf("all accounts cooled: kept=%v reset=%v", kept, until)
	}
	for _, raw := range h.smartComboSnapshot() {
		raw.Until = time.Now().Add(-time.Second)
		encoded, _ := json.Marshal(raw)
		if err := h.Repo.SetKV(smartComboCooldownScope, smartComboKey(raw.Provider, raw.Model, raw.ConnectionID), string(encoded)); err != nil {
			t.Fatal(err)
		}
	}
	kept, _, _ = h.filterSmartComboModels(ctx, entries, nil)
	if len(kept) != 1 {
		t.Fatal("expired cooldown did not self-recover")
	}
}

func TestSmartComboPinIgnoreAndForceCannotReuseCooldown(t *testing.T) {
	database, cleanup := setupChatTestDB(t)
	defer cleanup()
	if _, err := database.Exec(`UPDATE providerConnections SET data = ? WHERE id = 'conn-1'`, `{"apiKey":"test","ignoreRateLimit":true,"rateLimitedUntil":"2099-01-01T00:00:00Z"}`); err != nil {
		t.Fatal(err)
	}
	seedForceFallback(t, database)
	h := NewChatHandler(db.NewRepo(database))
	ctx := withSmartCombo(context.Background(), true)
	h.recordSmartComboFailure(ctx, "deepseek", "deepseek-chat", "conn-1", &upstreamError{StatusCode: 429})
	if _, _, err := h.getBestConnectionWithContext(ctx, "deepseek", "conn-1", nil, "deepseek-chat"); err == nil {
		t.Fatal("pin selected a cooled Smart seat")
	}
	if _, _, err := h.getBestConnectionWithContext(ctx, "deepseek", "", nil, "deepseek-chat"); err == nil {
		t.Fatal("ignoreRateLimit or forceFallback selected a cooled Smart seat")
	}
}

func TestSmartComboJEVFiltersBeforeRetryAndNextRequest(t *testing.T) {
	var failed, served, jev atomic.Int32
	failing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		failed.Add(1)
		w.Header().Set("Retry-After", "60")
		w.WriteHeader(429)
		_, _ = w.Write([]byte(`{"error":{"message":"busy"}}`))
	}))
	defer failing.Close()
	healthy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		served.Add(1)
		_, _ = w.Write([]byte(`{"id":"ok","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`))
	}))
	defer healthy.Close()
	judge := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		jev.Add(1)
		_, _ = w.Write([]byte(`{"answers":{"route":{"choice":"deepseek/deepseek-chat","confidence":0.99}}}`))
	}))
	defer judge.Close()
	previous, known := providers.KnownProviders["opencode"]
	providers.KnownProviders["opencode"] = providers.ProviderConfig{BaseURL: judge.URL + "/v1/chat/completions", NoAuth: true, SystemoneURL: judge.URL + "/v1/systemone"}
	defer func() {
		if known {
			providers.KnownProviders["opencode"] = previous
		} else {
			delete(providers.KnownProviders, "opencode")
		}
	}()
	repo := seedComboWithTwoUpstreams(t, "smart-cooldown", failing.URL, healthy.URL, "smart-cooldown")
	if err := repo.UpdateSettingsRaw(map[string]any{"comboStrategies": map[string]any{"smart-cooldown": map[string]any{"strategy": "smart"}}}); err != nil {
		t.Fatal(err)
	}
	h := NewChatHandler(repo)
	for i := 0; i < 2; i++ {
		rec := httptest.NewRecorder()
		h.HandleChatCompletions(rec, httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(`{"model":"smart-cooldown","messages":[{"role":"user","content":"hi"}]}`)))
		if rec.Code != 200 {
			t.Fatalf("request %d status %d: %s", i, rec.Code, rec.Body.String())
		}
	}
	if failed.Load() != 1 || served.Load() != 2 || jev.Load() != 1 {
		t.Fatalf("upstream calls failed=%d served=%d JEV=%d", failed.Load(), served.Load(), jev.Load())
	}
}

func TestSmartComboWalksSecondAccountWithRequestConnectionCache(t *testing.T) {
	var failed, healthy atomic.Int32
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		failed.Add(1)
		w.Header().Set("Retry-After", "60")
		w.WriteHeader(429)
		_, _ = w.Write([]byte(`{"error":{"message":"busy"}}`))
	}))
	defer bad.Close()
	good := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		healthy.Add(1)
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"healthy"}}]}`))
	}))
	defer good.Close()
	database, cleanup := setupChatTestDB(t)
	defer cleanup()
	if _, err := database.Exec(`DELETE FROM providerConnections`); err != nil {
		t.Fatal(err)
	}
	for _, seat := range []struct {
		id, endpoint string
		priority     int
	}{{"first", bad.URL, 0}, {"second", good.URL, 1}} {
		data, _ := json.Marshal(map[string]string{"apiKey": "fixture", "baseUrl": seat.endpoint})
		if _, err := database.Exec(`INSERT INTO providerConnections (id, provider, authType, name, priority, isActive, data, createdAt, updatedAt) VALUES (?, 'deepseek', 'apikey', ?, ?, 1, ?, '2026-07-18T00:00:00Z', '2026-07-18T00:00:00Z')`, seat.id, seat.id, seat.priority, string(data)); err != nil {
			t.Fatal(err)
		}
	}
	repo := db.NewRepo(database)
	h := NewChatHandler(repo)
	for i := 0; i < 2; i++ {
		rec := httptest.NewRecorder()
		h.handleComboFallback(db.WithRequestConnections(context.Background()), rec, []byte(`{"model":"smart-two-accounts","messages":[{"role":"user","content":"hi"}]}`), []string{"deepseek/deepseek-chat"}, "smart", false, false, "smart-two-accounts", 1)
		if rec.Code != 200 || !strings.Contains(rec.Body.String(), "healthy") {
			t.Fatalf("request %d: %d %s", i, rec.Code, rec.Body.String())
		}
	}
	if failed.Load() != 1 || healthy.Load() != 2 {
		t.Fatalf("failed=%d healthy=%d", failed.Load(), healthy.Load())
	}
}

func TestSmartComboCooledConnectionAliasFallsBackToHealthyAccount(t *testing.T) {
	for _, tc := range []struct {
		name, path, body string
		handle           func(*ChatHandler, http.ResponseWriter, *http.Request)
	}{
		{"chat", "/v1/chat/completions", `{"model":"alias-smart","messages":[{"role":"user","content":"hi"}]}`, (*ChatHandler).HandleChatCompletions},
		{"messages", "/v1/messages", `{"model":"alias-smart","max_tokens":32,"messages":[{"role":"user","content":"hi"}]}`, (*ChatHandler).HandleMessages},
		{"responses", "/v1/responses", `{"model":"alias-smart","input":"hi"}`, (*ChatHandler).HandleResponses},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var firstHits, healthyHits atomic.Int32
			first := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { firstHits.Add(1); w.WriteHeader(503) }))
			defer first.Close()
			healthy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				healthyHits.Add(1)
				_, _ = w.Write([]byte(`{"id":"ok","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"healthy alias fallback"},"finish_reason":"stop"}]}`))
			}))
			defer healthy.Close()
			database, cleanup := setupChatTestDB(t)
			defer cleanup()
			if _, err := database.Exec(`DELETE FROM providerConnections`); err != nil {
				t.Fatal(err)
			}
			for _, seat := range []struct {
				id, endpoint string
				priority     int
			}{{"first", first.URL, 0}, {"second", healthy.URL, 1}} {
				data, _ := json.Marshal(map[string]string{"apiKey": "fixture", "baseUrl": seat.endpoint})
				if _, err := database.Exec(`INSERT INTO providerConnections (id, provider, authType, name, priority, isActive, data, createdAt, updatedAt) VALUES (?, 'deepseek', 'apikey', ?, ?, 1, ?, '2026-07-18T00:00:00Z', '2026-07-18T00:00:00Z')`, seat.id, seat.id, seat.priority, string(data)); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := database.Exec(`INSERT INTO combos (id, name, kind, models, createdAt, updatedAt) VALUES ('alias-smart','alias-smart','fallback',?,'2026-07-18T00:00:00Z','2026-07-18T00:00:00Z')`, `["first/deepseek-chat"]`); err != nil {
				t.Fatal(err)
			}
			repo := db.NewRepo(database)
			if err := repo.UpdateSettingsRaw(map[string]any{"comboStrategies": map[string]any{"alias-smart": map[string]any{"strategy": "smart"}}}); err != nil {
				t.Fatal(err)
			}
			h := NewChatHandler(repo)
			h.recordSmartComboFailure(withSmartCombo(context.Background(), true), "deepseek", "deepseek-chat", "first", &upstreamError{StatusCode: 429})
			rec := httptest.NewRecorder()
			tc.handle(h, rec, httptest.NewRequest("POST", tc.path, strings.NewReader(tc.body)))
			if rec.Code != 200 || firstHits.Load() != 0 || healthyHits.Load() != 1 || !strings.Contains(rec.Body.String(), "healthy alias fallback") {
				t.Fatalf("status=%d first=%d healthy=%d body=%s", rec.Code, firstHits.Load(), healthyHits.Load(), rec.Body.String())
			}
		})
	}
}

func TestSmartComboExhaustionSkipsJEVAndUpstreamOnAllLanes(t *testing.T) {
	var upstreamCalls, jevCalls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamCalls.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer upstream.Close()
	judge := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		jevCalls.Add(1)
		_, _ = w.Write([]byte(`{"answers":{"route":{"choice":"deepseek/deepseek-chat"}}}`))
	}))
	defer judge.Close()
	previous, known := providers.KnownProviders["opencode"]
	providers.KnownProviders["opencode"] = providers.ProviderConfig{BaseURL: judge.URL + "/v1/chat/completions", NoAuth: true, SystemoneURL: judge.URL + "/v1/systemone"}
	defer func() {
		if known {
			providers.KnownProviders["opencode"] = previous
		} else {
			delete(providers.KnownProviders, "opencode")
		}
	}()
	repo := seedComboWithTwoUpstreams(t, "smart-full", upstream.URL, upstream.URL, "smart-full")
	if err := repo.UpdateSettingsRaw(map[string]any{"comboStrategies": map[string]any{"smart-full": map[string]any{"strategy": "smart"}}}); err != nil {
		t.Fatal(err)
	}
	h := NewChatHandler(repo)
	ctx := withSmartCombo(context.Background(), true)
	for _, item := range []struct{ provider, model, conn string }{{"deepseek", "deepseek-chat", "mock-a"}, {"groq", "qwen3-32b", "mock-b"}} {
		h.recordSmartComboFailure(ctx, item.provider, item.model, item.conn, &upstreamError{StatusCode: 503})
	}
	for _, tc := range []struct {
		name, path, body, frame string
		handle                  func(*ChatHandler, http.ResponseWriter, *http.Request)
	}{
		{"chat", "/v1/chat/completions", `{"model":"smart-full","messages":[{"role":"user","content":"hi"}],"stream":true}`, "data:", (*ChatHandler).HandleChatCompletions},
		{"messages", "/v1/messages", `{"model":"smart-full","max_tokens":32,"messages":[{"role":"user","content":"hi"}],"stream":true}`, "data:", (*ChatHandler).HandleMessages},
		{"responses", "/v1/responses", `{"model":"smart-full","input":"hi","stream":true}`, "data:", (*ChatHandler).HandleResponses},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			tc.handle(h, rec, httptest.NewRequest("POST", tc.path, strings.NewReader(tc.body)))
			if rec.Code != 503 || !strings.Contains(rec.Body.String(), tc.frame) || rec.Header().Get("Retry-After") == "" {
				t.Fatalf("status=%d Retry-After=%q body=%s", rec.Code, rec.Header().Get("Retry-After"), rec.Body.String())
			}
		})
	}
	if upstreamCalls.Load() != 0 || jevCalls.Load() != 0 {
		t.Fatalf("upstream=%d JEV=%d", upstreamCalls.Load(), jevCalls.Load())
	}
}

func TestSmartComboCommittedStreamDoesNotReplay(t *testing.T) {
	var first, spare atomic.Int32
	partial := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		first.Add(1)
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Content-Length", "4096")
		_, _ = w.Write([]byte("data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"partial\"}}]}\n\n"))
		w.(http.Flusher).Flush()
	}))
	defer partial.Close()
	backup := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		spare.Add(1)
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"backup"}}]}`))
	}))
	defer backup.Close()
	repo := seedComboWithTwoUpstreams(t, "smart-partial", partial.URL, backup.URL, "smart-partial")
	if err := repo.UpdateSettingsRaw(map[string]any{"comboStrategies": map[string]any{"smart-partial": map[string]any{"strategy": "smart"}}}); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	NewChatHandler(repo).HandleChatCompletions(rec, httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(`{"model":"smart-partial","messages":[{"role":"user","content":"hi"}],"stream":true}`)))
	if rec.Code != 200 || first.Load() != 1 || spare.Load() != 0 || strings.Count(rec.Body.String(), "partial") != 1 || strings.Contains(rec.Body.String(), "backup") {
		t.Fatalf("status=%d first=%d spare=%d body=%s", rec.Code, first.Load(), spare.Load(), rec.Body.String())
	}
}
