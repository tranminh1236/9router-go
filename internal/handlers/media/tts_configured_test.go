package media

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"9router/proxy/internal/db"
	"9router/proxy/internal/handlers/chat"
	"9router/proxy/internal/handlerutil"
	"9router/proxy/internal/providers"
)

func TestFishConfiguredTTSAndAccountRecovery(t *testing.T) {
	for _, tc := range []struct {
		name, route, voice, wantModel, wantVoice string
		json, sibling, probe, redirect           bool
	}{
		{name: "known", route: "fish/s1", wantModel: "s1"},
		{name: "body-voice", route: "fish-audio/s2.1-pro", voice: "body-ref", wantModel: "s2.1-pro", wantVoice: "body-ref", json: true},
		{name: "voice-suffix", route: "fish/s2-pro/path/ref", voice: "ignored", wantModel: "s2-pro", wantVoice: "path/ref", sibling: true},
		{name: "default", route: "fish-audio", wantModel: "s2.1-pro-free"},
		{name: "legacy-voice", route: "fish/legacy-ref", wantModel: "s2.1-pro-free", wantVoice: "legacy-ref"},
		{name: "probe", route: "fish/s1", wantModel: "s1", probe: true},
		{name: "redirect", route: "fish/s1", wantModel: "s1", redirect: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			database, err := db.OpenDatabase(filepath.Join(t.TempDir(), "fixture.sqlite"))
			if err != nil {
				t.Fatal(err)
			}
			defer database.Close()
			if err := db.EnsureCoreSchema(database); err != nil {
				t.Fatal(err)
			}
			repo := db.NewRepo(database)
			past := time.Now().Add(-time.Minute).UTC().Format(time.RFC3339)
			future := time.Now().Add(time.Minute).UTC().Format(time.RFC3339)
			state := map[string]any{"apiKey": "fixture-fish", "status": "error", "testStatus": "unavailable",
				"lastError": "fixture previous failure", "backoffLevel": 3, "errorCode": 429, "lastErrorAt": past,
				"modelLock___all": past, "modelLock_old": past, "rateLimitedUntil": past}
			if tc.sibling {
				state["modelLock_sibling"] = future
			}
			raw, _ := json.Marshal(state)
			if err := repo.CreateProviderConnectionFull(t.Context(), "fish-fixture", "fish-audio", "apikey", "Fixture", nil, string(raw)); err != nil {
				t.Fatal(err)
			}
			seen := make(chan *http.Request, 1)
			payloads := make(chan map[string]string, 1)
			redirectHits := make(chan struct{}, 1)
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/v1/tts" {
					redirectHits <- struct{}{}
					w.WriteHeader(http.StatusNotFound)
					return
				}
				seen <- r
				var payload map[string]string
				_ = json.NewDecoder(r.Body).Decode(&payload)
				payloads <- payload
				if tc.redirect {
					http.Redirect(w, r, "/redirect", http.StatusTemporaryRedirect)
					return
				}
				_, _ = io.WriteString(w, "fish-audio")
			}))
			defer upstream.Close()
			cfg := providers.KnownProviders["fish-audio"]
			modified := cfg
			modified.TTSURL = upstream.URL + "/v1/tts"
			providers.KnownProviders["fish-audio"] = modified
			defer func() { providers.KnownProviders["fish-audio"] = cfg }()
			reqBody := map[string]string{"model": tc.route, "input": "xin chào", "voice": tc.voice}
			if tc.json {
				reqBody["response_format"] = "json"
			}
			body, _ := json.Marshal(reqBody)
			req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/audio/speech", strings.NewReader(string(body)))
			req.Header.Set("Content-Type", "application/json")
			if tc.probe {
				req = req.WithContext(handlerutil.WithProbeContext(req.Context()))
			}
			rec := httptest.NewRecorder()
			newTestMediaHandler(repo).HandleAudioSpeech(rec, req)
			if !chat.FlushUsageWrites(time.Second) {
				t.Fatal("usage did not settle")
			}

			select {
			case got := <-seen:
				if got.Header.Get("model") != tc.wantModel || got.Header.Get("Authorization") != "Bearer fixture-fish" {
					t.Fatalf("incorrect Fish request headers: model=%q", got.Header.Get("model"))
				}
				payload := <-payloads
				wantKeys := 2
				if tc.wantVoice != "" {
					wantKeys++
				}
				if len(payload) != wantKeys || payload["format"] != "mp3" || payload["text"] != "xin chào" || payload["reference_id"] != tc.wantVoice {
					t.Fatalf("incorrect Fish request payload: %v", payload)
				}
			default:
				t.Fatalf("Fish was not called: %d %s", rec.Code, rec.Body)
			}

			var usageRows int
			if err := database.QueryRow("SELECT COUNT(*) FROM usageHistory WHERE status='success'").Scan(&usageRows); err != nil {
				t.Fatal(err)
			}
			if (!tc.redirect && usageRows != 1) || (tc.redirect && usageRows != 0) {
				t.Fatalf("usage rows=%d", usageRows)
			}
			if len(redirectHits) != 0 {
				t.Fatal("followed a credentialed redirect")
			}
			conn, err := repo.GetProviderConnectionByID("fish-fixture")
			if err != nil {
				t.Fatal(err)
			}
			var health map[string]any
			_ = json.Unmarshal([]byte(conn.Data), &health)
			if tc.redirect {
				if rec.Code != 502 || health["testStatus"] != "unavailable" {
					t.Fatalf("redirect status=%d health=%v", rec.Code, health["testStatus"])
				}
				return
			}
			want := "fish-audio"
			if tc.json {
				want = "ZmlzaC1hdWRpbw=="
			}
			if rec.Code != 200 || !strings.Contains(rec.Body.String(), want) {
				t.Fatalf("unexpected audio: %d %s", rec.Code, rec.Body)
			}
			if tc.probe {
				if health["testStatus"] != "unavailable" || health["modelLock_old"] != past {
					t.Fatal("probe changed account health")
				}
			} else if tc.sibling {
				if health["modelLock_sibling"] != future || health["modelLock_old"] != nil || health["lastError"] != state["lastError"] {
					t.Fatal("successful speech erased an active sibling lock or retained expired locks")
				}
			} else if health["status"] != "active" || health["testStatus"] != "active" || health["lastError"] != nil ||
				health["errorCode"] != nil || health["modelLock_old"] != nil || health["modelLock___all"] != nil || health["rateLimitedUntil"] != nil {
				t.Fatalf("account not recovered: status=%v testStatus=%v", health["status"], health["testStatus"])
			}
		})
	}
}
