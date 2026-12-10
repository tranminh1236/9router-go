package media

import (
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"9router/proxy/internal/db"
	"9router/proxy/internal/handlers/chat"
	"9router/proxy/internal/providers"
)

func TestXAIAudioRoutes(t *testing.T) {
	database, err := db.OpenDatabase(filepath.Join(t.TempDir(), "fixture.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	if err := db.EnsureCoreSchema(database); err != nil {
		t.Fatal(err)
	}
	defer chat.FlushUsageWrites(2 * time.Second)
	if _, err := database.Exec(`INSERT INTO providerConnections (id, provider, authType, name, priority, isActive, data, createdAt, updatedAt)
	 VALUES ('xai-audio-fixture','xai','apikey','xAI fixture',1,1,'{"apiKey":"synthetic-audio","baseUrl":"https://unused.invalid"}','2026-01-01','2026-01-01')`); err != nil {
		t.Fatal(err)
	}
	old := providers.KnownProviders["xai"]
	t.Cleanup(func() { providers.KnownProviders["xai"] = old })
	type request struct {
		path string
		body map[string]any
		keys []string
	}
	calls := make(chan request, 16)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer synthetic-audio" {
			t.Error("missing configured bearer")
		}
		got := request{path: r.URL.Path}
		defer func() { calls <- got }()
		switch r.URL.Path {
		case "/v1/tts":
			if err := json.NewDecoder(r.Body).Decode(&got.body); err != nil {
				t.Error(err)
			}
			if got.body["text"] == "redirect" {
				w.Header().Set("Location", "/unwanted")
				w.WriteHeader(http.StatusTemporaryRedirect)
			} else if got.body["with_timestamps"] == true {
				_, _ = io.WriteString(w, `{"audio":"ERoq","timestamps":{"graph_times":[0]}}`)
			} else {
				_, _ = w.Write([]byte{17, 26, 42})
			}
		case "/v1/stt":
			reader, err := r.MultipartReader()
			if err != nil {
				t.Error(err)
				return
			}
			for {
				part, err := reader.NextPart()
				if err == io.EOF {
					break
				}
				if err != nil {
					t.Error(err)
					return
				}
				got.keys = append(got.keys, part.FormName())
				if part.FormName() == "redact" {
					data, _ := io.ReadAll(part)
					if string(data) == "error-fixture" {
						w.WriteHeader(http.StatusServiceUnavailable)
						_, _ = io.WriteString(w, "private upstream error fixture")
						return
					}
				}
				if part.FormName() == "file" && part.FileName() != "sample.wav" {
					t.Error("lost filename")
				}
			}
			_, _ = io.WriteString(w, `{"text":"fixture transcript","words":[{"text":"fixture","start":0}]}`)
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
		}
	}))
	defer server.Close()
	cfg := old
	cfg.TTSURL = server.URL + "/v1/tts"
	cfg.STTURL = server.URL + "/v1/stt"
	providers.KnownProviders["xai"] = cfg
	handler := newTestMediaHandler(db.NewRepo(database))
	speech := func(payload string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, "/v1/audio/speech", strings.NewReader(payload))
		r.Header.Set("Content-Type", "application/json")
		out := httptest.NewRecorder()
		handler.HandleAudioSpeech(out, r)
		return out
	}
	transcribe := func(format, timestamp, redaction string) *httptest.ResponseRecorder {
		var body bytes.Buffer
		form := multipart.NewWriter(&body)
		for _, field := range [][2]string{{"model", "xai/" + xaiSTTModel}, {"response_format", format}, {"timestamp_granularities[]", timestamp}, {"language", "en"}, {"keyterm", "A"}, {"keyterm", "B"}, {"redact", redaction}, {"url", "https://unused.invalid"}} {
			_ = form.WriteField(field[0], field[1])
		}
		file, _ := form.CreateFormFile("file", "sample.wav")
		_, _ = io.WriteString(file, "synthetic audio")
		_ = form.Close()
		r := httptest.NewRequest(http.MethodPost, "/v1/audio/transcriptions", &body)
		r.Header.Set("Content-Type", form.FormDataContentType())
		out := httptest.NewRecorder()
		handler.HandleAudioTranscriptions(out, r)
		return out
	}
	t.Run("speech-formats", func(t *testing.T) {
		out := speech(`{"model":"xai/grok-tts","input":"fixture"}`)
		if out.Code != 200 || out.Header().Get("Content-Type") != "audio/mpeg" || !bytes.Equal(out.Body.Bytes(), []byte{17, 26, 42}) {
			t.Fatalf("MP3 status %d: %s", out.Code, out.Body)
		}
		if got := <-calls; got.body["voice_id"] != "eve" || got.body["language"] != "auto" {
			t.Errorf("default body = %v", got.body)
		}
		out = speech(`{"model":"xai/grok-tts/ara","input":"fixture","response_format":"wav","output_format":{"sample_rate":48000},"with_timestamps":true}`)
		if out.Code != 200 || !strings.Contains(out.Body.String(), "graph_times") {
			t.Fatalf("timestamps: %d %s", out.Code, out.Body)
		}
		if got := <-calls; got.body["voice_id"] != "ara" || got.body["output_format"].(map[string]any)["codec"] != "wav" {
			t.Errorf("native options: %v", got.body)
		}
		out = speech(`{"model":"xai/grok-tts","input":"fixture","response_format":"json","output_format":{"codec":"alaw"}}`)
		if out.Code != 200 || !strings.Contains(out.Body.String(), "ERoq") || !strings.Contains(out.Body.String(), "alaw") {
			t.Fatalf("base64: %d %s", out.Code, out.Body)
		}
		<-calls
	})
	t.Run("transcription-formats", func(t *testing.T) {
		for _, format := range []string{"json", "verbose_json", "text"} {
			out := transcribe(format, "word", "pii")
			if out.Code != 200 || !strings.Contains(out.Body.String(), "fixture transcript") {
				t.Fatalf("%s: %d %s", format, out.Code, out.Body)
			}
			if format == "verbose_json" && !strings.Contains(out.Body.String(), `"word":"fixture"`) {
				t.Errorf("word alias missing: %s", out.Body)
			}
			got := <-calls
			want := []string{"model", "language", "keyterm", "keyterm", "redact", "file"}
			if !reflect.DeepEqual(got.keys, want) {
				t.Errorf("fields %v, want %v", got.keys, want)
			}
		}
	})
	t.Run("refusals", func(t *testing.T) {
		for _, payload := range []string{`{"model":"xai/grok-4","input":"fixture"}`, `{"model":"xai/grok-tts","input":"fixture","response_format":"flac"}`} {
			if got := speech(payload); got.Code != 400 {
				t.Errorf("invalid speech: %d %s", got.Code, got.Body)
			}
		}
		if got := transcribe("json", "segment", "pii"); got.Code != 400 {
			t.Errorf("invalid timestamps: %d %s", got.Code, got.Body)
		}
		if len(calls) != 0 {
			t.Fatalf("invalid input reached upstream")
		}
		if got := speech(`{"model":"xai/grok-tts","input":"redirect"}`); got.Code != 502 {
			t.Errorf("redirect response: %d %s", got.Code, got.Body)
		}
		if len(calls) != 1 {
			t.Fatalf("redirect allowed, calls = %d", len(calls))
		}
		<-calls
		if got := transcribe("json", "word", "error-fixture"); got.Code != 503 ||
			!strings.Contains(got.Body.String(), "xAI transcription request failed") ||
			strings.Contains(got.Body.String(), "private upstream error fixture") || len(calls) != 1 {
			t.Fatalf("transcription rejection: %d %s", got.Code, got.Body)
		}
		<-calls
	})
}
