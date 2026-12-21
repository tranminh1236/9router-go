package media

import (
	"bytes"
	"context"
	json "encoding/json/v2"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"9router/proxy/internal/db"
	"9router/proxy/internal/providers"
	"github.com/go-chi/chi/v5"
)

func deepgramTestBody(t *testing.T) (*bytes.Buffer, string) {
	t.Helper()
	b := &bytes.Buffer{}
	b.WriteString("--test\r\nContent-Disposition: form-data; name=\"model\"\r\n\r\ndeepgram/nova-2\r\n")
	b.WriteString("--test\r\nContent-Disposition: form-data; name=\"language\"\r\n\r\nen\r\n")
	b.WriteString("--test\r\nContent-Disposition: form-data; name=\"file\"; filename=\"voice.wav\"\r\nContent-Type: audio/wav\r\n\r\nFAKEAUDIO\r\n--test--\r\n")
	return b, "multipart/form-data; boundary=test"
}

func TestDeepgramTranscriptionRouter(t *testing.T) {
	for _, tc := range []struct {
		name         string
		vendorBody   string
		vendorStatus int
		wantStatus   int
		wantText     string
	}{
		{"success", `{"results":{"channels":[{"alternatives":[{"transcript":"hello"}]}]}}`, 200, 200, "hello"},
		{"upstream error", `{"error":"private vendor detail"}`, 401, 502, ""},
		{"empty response", `{}`, 200, 502, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var hit bool
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				hit = true
				if r.URL.Path != "/v1/listen" || r.URL.Query().Get("model") != "nova-2" || r.URL.Query().Get("language") != "en" || r.URL.Query().Get("smart_format") != "true" || r.URL.Query().Get("punctuate") != "true" {
					t.Errorf("wrong Deepgram URL: %s", r.URL.String())
				}
				if r.Header.Get("Authorization") != "Token fixture-key" || r.Header.Get("Content-Type") != "audio/wav" {
					t.Errorf("wrong Deepgram headers")
				}
				body, _ := io.ReadAll(r.Body)
				if string(body) != "FAKEAUDIO" {
					t.Errorf("expected raw audio, got %q", body)
				}
				w.WriteHeader(tc.vendorStatus)
				_, _ = w.Write([]byte(tc.vendorBody))
			}))
			defer upstream.Close()
			orig := providers.KnownProviders["deepgram"]
			cfg := orig
			cfg.BaseURL, cfg.STTURL = upstream.URL, upstream.URL+"/v1/listen"
			providers.KnownProviders["deepgram"] = cfg
			defer func() { providers.KnownProviders["deepgram"] = orig }()
			database, cleanup := setupMultimodalTestDB(t)
			defer cleanup()
			repo := db.NewRepo(database)
			if err := repo.CreateProviderConnection(context.Background(), "deepgram-fixture", "deepgram", "apikey", "Fixture", "fixture-key"); err != nil {
				t.Fatal(err)
			}
			h := newTestMediaHandler(repo)
			router := chi.NewRouter()
			router.Post("/v1/audio/transcriptions", h.HandleAudioTranscriptions)
			body, contentType := deepgramTestBody(t)
			req := httptest.NewRequest(http.MethodPost, "/v1/audio/transcriptions", body)
			req.Header.Set("Content-Type", contentType)
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			if !hit || rec.Code != tc.wantStatus {
				t.Fatalf("upstream hit=%t status=%d body=%s", hit, rec.Code, rec.Body.String())
			}
			if tc.wantText != "" {
				var result map[string]any
				if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil || result["text"] != tc.wantText {
					t.Fatalf("wrong normalized response: %s", rec.Body.String())
				}
			}
			if strings.Contains(rec.Body.String(), "private vendor detail") {
				t.Fatal("upstream error leaked")
			}
		})
	}
}
