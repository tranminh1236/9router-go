package media

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"9router/proxy/internal/db"
	"9router/proxy/internal/providers"
)

func TestRelease061OpenRouterSpeech(t *testing.T) {
	database, err := db.OpenDatabase(filepath.Join(t.TempDir(), "speech.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	if err := db.EnsureCoreSchema(database); err != nil {
		t.Fatal(err)
	}
	repo := db.NewRepo(database)
	if err := repo.CreateProviderConnectionFull(t.Context(), "openrouter-fixture", "openrouter", "apikey", "Fixture", nil, `{"apiKey":"sample"}`); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/audio/speech" || r.Header.Get("Authorization") != "Bearer sample" {
			t.Error("invalid OpenRouter speech endpoint or authentication")
		}
		var body map[string]string
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body["model"] != "elevenlabs/eleven-v4-turbo" ||
			body["voice"] != "sarah" || body["input"] != "hello" || body["response_format"] != "wav" {
			t.Errorf("invalid OpenRouter speech payload: %v %v", body, err)
		}
		w.Header().Set("Content-Type", "audio/x-wav")
		io.WriteString(w, "wave")
	}))
	defer server.Close()
	cfg := providers.KnownProviders["openrouter"]
	modified := cfg
	modified.TTSURL = server.URL + "/api/v1/audio/speech"
	providers.KnownProviders["openrouter"] = modified
	defer func() { providers.KnownProviders["openrouter"] = cfg }()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/audio/speech",
		strings.NewReader(`{"model":"openrouter/elevenlabs/eleven-v4-turbo/sarah","voice":"ignored","input":"hello","response_format":"wav"}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	newTestMediaHandler(repo).HandleAudioSpeech(w, req)
	if w.Code != 200 || w.Header().Get("Content-Type") != "audio/x-wav" || w.Body.String() != "wave" {
		t.Fatalf("speech result: %d %q %q", w.Code, w.Header().Get("Content-Type"), w.Body.String())
	}
}
