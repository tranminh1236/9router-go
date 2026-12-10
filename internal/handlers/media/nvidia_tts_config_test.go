package media

import (
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"9router/proxy/internal/db"
	"9router/proxy/internal/handlers/chat"
	"9router/proxy/internal/providers"
)

func TestNvidiaConfiguredSpeechWire(t *testing.T) {
	audio := "RIFF" + strings.Repeat("a", 124)
	for _, tc := range []struct {
		name, model, bodyVoice, wantModel, wantVoice string
		override                                     bool
	}{
		{"body-voice", "fastpitch", "fixture-body", "fastpitch", "fixture-body", false},
		{"suffix-priority", "tacotron2/fixture-suffix", "fixture-body", "tacotron2", "fixture-suffix", false},
		{"bare-default-voice", "fastpitch", "", "fastpitch", "default", false},
		{"self-hosted-custom", "fixture-model", "fixture-body", "fixture-model", "fixture-body", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			type request struct {
				path, auth string
				body       struct {
					Input        map[string]string
					Model, Voice string
				}
			}
			seen := make(chan request, 1)
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var got request
				got.path, got.auth = r.URL.Path, r.Header.Get("Authorization")
				if err := json.NewDecoder(r.Body).Decode(&got.body); err != nil {
					t.Error(err)
				}
				seen <- got
				w.Header().Set("Content-Type", "audio/wav")
				_, _ = io.WriteString(w, audio)
			}))
			defer upstream.Close()
			cfg := providers.KnownProviders["nvidia"]
			old := cfg
			cfg.BaseURL = upstream.URL + "/v1/chat/completions"
			cfg.TTSURL = upstream.URL + "/v1/audio/speech"
			providers.KnownProviders["nvidia"] = cfg
			defer func() { providers.KnownProviders["nvidia"] = old }()

			database, cleanup := setupMultimodalTestDB(t)
			defer cleanup()
			repo := db.NewRepo(database)
			data := map[string]string{"apiKey": "fixture-nvidia"}
			wantPath := "/v1/audio/speech"
			if tc.override {
				wantPath = "/fixture/tts"
				data["baseUrl"] = upstream.URL + wantPath
			}
			raw, _ := json.Marshal(data)
			if err := repo.CreateProviderConnectionFull(t.Context(), "fixture-nvidia", "nvidia", "apikey", "Fixture", nil, string(raw)); err != nil {
				t.Fatal(err)
			}
			payload, _ := json.Marshal(map[string]string{"model": "nvidia/" + tc.model, "input": "fixture speech", "voice": tc.bodyVoice, "response_format": "json"})
			req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/audio/speech", strings.NewReader(string(payload)))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			newTestMediaHandler(repo).HandleAudioSpeech(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("HTTP %d: %s", rec.Code, rec.Body)
			}
			select {
			case got := <-seen:
				if got.path != wantPath || got.auth != "Bearer fixture-nvidia" ||
					got.body.Model != tc.wantModel || got.body.Voice != tc.wantVoice || got.body.Input["text"] != "fixture speech" {
					t.Fatalf("unexpected request: %+v", got)
				}
			default:
				t.Fatal("fixture endpoint was not called")
			}
			var reply map[string]string
			if err := json.Unmarshal(rec.Body.Bytes(), &reply); err != nil || reply["format"] != "wav" ||
				reply["audio"] != base64.StdEncoding.EncodeToString([]byte(audio)) {
				t.Fatalf("unexpected audio response: %s", rec.Body)
			}
			if !chat.FlushUsageWrites(time.Second) {
				t.Fatal("usage did not settle")
			}
		})
	}
}
