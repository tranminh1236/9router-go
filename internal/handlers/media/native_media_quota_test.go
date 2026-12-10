package media

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"9router/proxy/internal/db"
	"9router/proxy/internal/handlers/chat"
	"9router/proxy/internal/providers"
)

func TestNativeMediaQuotaFailover(t *testing.T) {
	for _, lane := range []struct{ name, provider, model, path string }{
		{"tts", "xai", "xai/grok-tts", "/v1/audio/speech"},
		{"stt", "xai", "xai/grok-voice-transcribe-2.0", "/v1/audio/transcriptions"},
		{"search", "desearch", "desearch", "/v1/search"},
	} {
		for _, test := range []struct {
			name, scope, pin, header      string
			terminalHeader, terminalDelay string
			all, cancelled                bool
			status                        int
			want                          []string
		}{
			{"account", "account", "", "", "", "", false, false, 200, []string{"first", "second"}},
			{"model", "model", "", "", "", "", false, false, 200, []string{"first", "second"}},
			{"request", "request", "", "91", "75", "91", false, false, 429, []string{"first"}},
			{"pinned", "account", "first", "91", "75", "91", false, false, 429, []string{"first"}},
			{"header-only", "account", "", "75", "75", "", true, false, 429, []string{"first", "second"}},
			{"header-and-body", "account", "", "91", "75", "91", true, false, 429, []string{"first", "second"}},
			{"model-header-and-body", "model", "", "91", "75", "91", true, false, 429, []string{"first", "second"}},
			{"body-only", "model", "", "91", "", "91", true, false, 429, []string{"first", "second"}},
			{"no-terminal-window", "account", "", "", "", "", true, false, 429, []string{"first", "second"}},
			{"malformed-header-only", "account", "", "", "later", "", true, false, 429, []string{"first", "second"}},
			{"malformed-header-body-window", "model", "", "91", "later", "91", true, false, 429, []string{"first", "second"}},
			{"malformed-request-window", "request", "", "", "later", "", false, false, 429, []string{"first"}},
			{"http-date", "account", "", "85", "http-date", "", true, false, 429, []string{"first", "second"}},
			{"cancelled-after-first", "account", "", "", "", "", false, true, 502, []string{"first"}},
		} {
			t.Run(lane.name+"/"+test.name, func(t *testing.T) {
				dbConn, err := db.OpenDatabase(filepath.Join(t.TempDir(), "fixture.sqlite"))
				if err != nil {
					t.Fatal(err)
				}
				defer dbConn.Close()
				if err := db.EnsureCoreSchema(dbConn); err != nil {
					t.Fatal(err)
				}
				repo := db.NewRepo(dbConn)
				for i, id := range []string{"first", "second"} {
					priority := i + 1
					if err := repo.CreateProviderConnectionFull(t.Context(), id, lane.provider, "apikey", id, &priority,
						fmt.Sprintf(`{"apiKey":"synthetic-%s"}`, id)); err != nil {
						t.Fatal(err)
					}
				}
				defer chat.FlushUsageWrites(time.Second)
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				var mu sync.Mutex
				var hits []string
				upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					defer r.Body.Close()
					_, _ = io.Copy(io.Discard, r.Body)
					id := strings.TrimPrefix(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "), "synthetic-")
					mu.Lock()
					hits = append(hits, id)
					mu.Unlock()
					if test.cancelled {
						cancel()
						return
					}
					if id == "first" || test.all {
						w.Header().Set("Content-Type", "application/json")
						wait, delay := "60", ""
						if id == "second" || test.name == "pinned" || test.scope == "request" {
							wait, delay = test.terminalHeader, test.terminalDelay
						}
						if wait == "http-date" {
							wait = time.Now().Add(85 * time.Second).UTC().Format(http.TimeFormat)
						}
						if wait != "" {
							w.Header().Set("Retry-After", wait)
						}
						w.WriteHeader(429)
						body := map[string]any{"error": map[string]string{"message": "fixture throttle", "scope": test.scope}}
						if delay != "" {
							body["retry_after"] = json.Number(delay)
						}
						_ = json.NewEncoder(w).Encode(body)
						return
					}
					switch lane.name {
					case "tts":
						_, _ = io.WriteString(w, "fixture-audio")
					case "stt":
						_, _ = io.WriteString(w, `{"text":"fixture transcript"}`)
					case "search":
						_, _ = io.WriteString(w, `{"data":[]}`)
					}
				}))
				defer upstream.Close()
				old := providers.KnownProviders[lane.provider]
				cfg := old
				cfg.TTSURL, cfg.STTURL, cfg.SearchURL = upstream.URL, upstream.URL, upstream.URL
				providers.KnownProviders[lane.provider] = cfg
				t.Cleanup(func() { providers.KnownProviders[lane.provider] = old })
				handler := newTestMediaHandler(repo)
				call := func(ctx context.Context, pin string) *httptest.ResponseRecorder {
					var body bytes.Buffer
					ct := "application/json"
					switch lane.name {
					case "tts":
						fmt.Fprintf(&body, `{"model":%q,"input":"fixture"}`, lane.model)
					case "search":
						fmt.Fprintf(&body, `{"model":%q,"query":"fixture"}`, lane.model)
					case "stt":
						form := multipart.NewWriter(&body)
						_ = form.WriteField("model", lane.model)
						file, _ := form.CreateFormFile("file", "fixture.wav")
						_, _ = io.WriteString(file, "fixture-audio")
						_ = form.Close()
						ct = form.FormDataContentType()
					}
					req := httptest.NewRequestWithContext(ctx, "POST", lane.path, &body)
					req.Header.Set("Content-Type", ct)
					req.Header.Set("x-connection-id", pin)
					rec := httptest.NewRecorder()
					switch lane.name {
					case "tts":
						handler.HandleAudioSpeech(rec, req)
					case "stt":
						handler.HandleAudioTranscriptions(rec, req)
					case "search":
						handler.HandleSearch(rec, req)
					}
					return rec
				}
				rec := call(ctx, test.pin)
				mu.Lock()
				got := append([]string(nil), hits...)
				mu.Unlock()
				retry := rec.Header().Get("Retry-After")
				retryMatches := retry == test.header
				if test.name == "http-date" {
					seconds, err := strconv.Atoi(retry)
					retryMatches = err == nil && seconds >= 82 && seconds <= 85
				}
				if rec.Code != test.status || !retryMatches || !reflect.DeepEqual(got, test.want) {
					t.Fatalf("status=%d retry=%q hits=%v body=%s", rec.Code, rec.Header().Get("Retry-After"), got, rec.Body)
				}
				if rec.Code == http.StatusTooManyRequests {
					var failure struct {
						Error struct{ Message string } `json:"error"`
					}
					if err := json.Unmarshal(rec.Body.Bytes(), &failure); err != nil || failure.Error.Message == "" {
						t.Fatalf("invalid quota error JSON: %s", rec.Body)
					}
				}
				if !chat.FlushUsageWrites(time.Second) {
					t.Fatal("usage write did not settle")
				}
				var rows int
				if err := dbConn.QueryRow("SELECT COUNT(*) FROM usageHistory").Scan(&rows); err != nil {
					t.Fatal(err)
				}
				if (test.status == 200 && rows != 1) || (test.status != 200 && rows != 0) {
					t.Errorf("usage rows=%d", rows)
				}
				first, err := repo.GetProviderConnectionByID("first")
				if err != nil {
					t.Fatal(err)
				}
				var meta map[string]any
				_ = json.Unmarshal([]byte(first.Data), &meta)
				_, hasAccount := meta["rateLimitedUntil"]
				modelLock := false
				for key := range meta {
					modelLock = modelLock || strings.HasPrefix(key, "modelLock_")
				}
				if hasAccount != (test.scope == "account" && !test.cancelled) || modelLock != (test.scope != "request" && !test.cancelled) {
					t.Fatalf("account=%t model=%t scope=%s", hasAccount, modelLock, test.scope)
				}
				if test.all {
					if test.scope == "account" {
						firstExpiry, _ := time.Parse(time.RFC3339, fmt.Sprint(meta["rateLimitedUntil"]))
						if remaining := time.Until(firstExpiry); remaining < 57*time.Second || remaining > 61*time.Second {
							t.Fatalf("first slot cooldown %s, want around 60s", remaining)
						}
					}
					second, err := repo.GetProviderConnectionByID("second")
					if err != nil {
						t.Fatal(err)
					}
					var meta map[string]any
					_ = json.Unmarshal([]byte(second.Data), &meta)
					var expiry time.Time
					for key, value := range meta {
						if (test.scope == "account" && key == "rateLimitedUntil") ||
							(test.scope == "model" && strings.HasPrefix(key, "modelLock_")) {
							expiry, _ = time.Parse(time.RFC3339, fmt.Sprint(value))
						}
					}
					seconds, _ := strconv.Atoi(retry)
					if seconds == 0 {
						body := []byte(`{"error":{"message":"fixture throttle","scope":"account"}}`)
						class := providers.ClassifyErrorForProvider(http.StatusTooManyRequests, "fixture throttle", 0, lane.provider, body)
						seconds = class.CooldownMs / 1000
					}
					want := time.Duration(seconds) * time.Second
					if remaining := time.Until(expiry); remaining < want-3*time.Second || remaining > want+time.Second {
						t.Fatalf("terminal cooldown %s, want around %s", remaining, want)
					}
				}

				if test.name == "account" || test.name == "pinned" {
					before := len(got)
					rec = call(t.Context(), "first")
					mu.Lock()
					n := len(hits)
					mu.Unlock()
					if rec.Code != 404 || n != before {
						t.Fatalf("cooled pin routed elsewhere: status=%d hits=%d", rec.Code, n)
					}
					rec = call(t.Context(), "")
					mu.Lock()
					last := hits[len(hits)-1]
					n = len(hits)
					mu.Unlock()
					if rec.Code != 200 || n != before+1 || last != "second" {
						t.Fatalf("active cooldown was not skipped: status=%d hits=%d", rec.Code, n)
					}
				}
			})
		}
	}
}
