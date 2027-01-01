package media

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"9router/proxy/internal/db"
)

func TestVoyage4Embeddings(t *testing.T) {
	var calls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		body, _ := io.ReadAll(r.Body)
		if r.URL.Path != "/v1/embeddings" || r.Header.Get("Authorization") != "Bearer fixture-key" {
			t.Error("unexpected Voyage endpoint or authorization")
		}
		if got := string(body); got != `{"encoding_format":"base64","input":["first","second"],"input_type":"document","model":"voyage-4","output_dimension":512}` {
			t.Errorf("Voyage body = %s", got)
		}
		_, _ = io.WriteString(w, `{"data":[{"index":0,"embedding":"AACAPw=="}],"usage":{"total_tokens":2}}`)
	}))
	defer upstream.Close()

	database, cleanup := setupEmbeddingsTestDB(t)
	defer cleanup()
	seedJSONMediaConn(t, database, "fixture-voyage", "voyage-ai", "fixture-key", upstream.URL+"/v1", 1)
	handler := newTestMediaHandler(db.NewRepo(database))
	for _, tc := range []struct {
		options string
		status  int
	}{
		{`"dimensions":"512","input_type":" DOCUMENT ","encoding_format":"base64"`, http.StatusOK},
		{`"dimensions":768`, http.StatusBadRequest},
		{`"input_type":"passage"`, http.StatusBadRequest},
		{`"encoding_format":"int8"`, http.StatusBadRequest},
	} {
		rec := httptest.NewRecorder()
		body := `{"model":"voyage/voyage-4","input":["first","second"],` + tc.options + `}`
		handler.HandleEmbeddings(rec, httptest.NewRequest(http.MethodPost, "/v1/embeddings", strings.NewReader(body)))
		if rec.Code != tc.status {
			t.Errorf("%s: status %d, want %d", tc.options, rec.Code, tc.status)
		}
		if tc.status == http.StatusOK && !strings.Contains(rec.Body.String(), `"prompt_tokens":2`) {
			t.Error("Voyage response must include prompt tokens")
		}
	}
	if calls.Load() != 1 {
		t.Errorf("upstream calls = %d, want one", calls.Load())
	}
}

func TestRetiredStabilityImageReturnsGone(t *testing.T) {
	database, cleanup := setupEmbeddingsTestDB(t)
	defer cleanup()
	handler := newTestMediaHandler(db.NewRepo(database))
	rec := httptest.NewRecorder()
	handler.HandleImages(rec, httptest.NewRequest(http.MethodPost, "/v1/images/generations",
		strings.NewReader(`{"model":"stability/stable-image-core","prompt":"fixture"}`)))
	if rec.Code != http.StatusGone || !strings.Contains(rec.Body.String(), "Select a different image provider") {
		t.Errorf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
}

func TestOllamaWebFetchChecksEnvelope(t *testing.T) {
	for _, body := range []string{`{"content":"fixture","links":[]}`, `{"content":" "}`, "<p>not an envelope</p>"} {
		resp := httptest.NewRecorder()
		resp.Header().Set("Content-Type", "text/html")
		_, _ = io.WriteString(resp, body)
		got, err := readOllamaWebFetch(resp.Body)
		if strings.Contains(body, "fixture") {
			if err != nil || string(got) != body {
				t.Fatalf("valid JSON envelope: result = %s, error = %v", got, err)
			}
		} else if err == nil {
			t.Errorf("invalid envelope accepted: %s", body)
		}
	}
}

func TestVideoCreationDoesNotReplayOrAdvanceOnEOF(t *testing.T) {
	var first, second atomic.Int32
	failed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		first.Add(1)
		conn, _, err := http.NewResponseController(w).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		_ = conn.Close()
	}))
	defer failed.Close()
	fallback := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		second.Add(1)
		_, _ = io.WriteString(w, `{"id":"unexpected-job"}`)
	}))
	defer fallback.Close()

	repo, cleanup := setupMediaTestDB(t)
	defer cleanup()
	seedJSONMediaConn(t, repo.RawDB(), "fixture-video-a", "openai", "fixture-a", failed.URL, 1)
	seedJSONMediaConn(t, repo.RawDB(), "fixture-video-b", "xai", "fixture-b", fallback.URL, 1)
	if err := repo.CreateCombo("fixture-video", "fixture-video", "video", `["openai/sora-2","xai/grok-imagine-video"]`, "fallback", ""); err != nil {
		t.Fatal(err)
	}
	handler := newTestMediaHandler(repo)
	for _, model := range []string{"openai/sora-2", "fixture-video"} {
		rec := httptest.NewRecorder()
		handler.HandleVideoGenerations(rec, httptest.NewRequest(http.MethodPost, "/v1/videos/generations",
			strings.NewReader(`{"model":"`+model+`","prompt":"fixture"}`)))
		if rec.Code != http.StatusBadGateway {
			t.Errorf("%s: status = %d, body = %s", model, rec.Code, rec.Body.String())
		}
	}
	if first.Load() != 2 || second.Load() != 0 {
		t.Errorf("upstream calls = %d primary / %d fallback, want 2 / 0", first.Load(), second.Load())
	}
}
