package media

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"9router/proxy/internal/db"
	"9router/proxy/internal/handlers/chat"
	"9router/proxy/internal/providers"
)

func TestReview6TTSTruncatedAfterCommit(t *testing.T) {
	for _, tc := range []struct {
		name                                    string
		truncated, clientFailure, empty, asJSON bool
	}{
		{name: "short-content-length", truncated: true},
		{name: "client-write-error", clientFailure: true},
		{name: "client-write-error-json", clientFailure: true, asJSON: true},
		{name: "complete"},
		{name: "complete-json", asJSON: true},
		{name: "empty-binary", empty: true},
		{name: "empty-json", empty: true, asJSON: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testTTSAudioDelivery(t, tc.truncated, tc.clientFailure, tc.empty, tc.asJSON)
		})
	}
}

type ttsWriteError struct{ *httptest.ResponseRecorder }

func (w ttsWriteError) Write([]byte) (int, error) {
	return 0, errors.New("fixture client write failed")
}

func testTTSAudioDelivery(t *testing.T, truncated, clientFailure, empty, asJSON bool) {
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
		if err := repo.CreateProviderConnectionFull(t.Context(), id, "xai", "apikey", id, &priority, fmt.Sprintf(`{"apiKey":"fixture-%s","testStatus":"unavailable","lastError":"fixture old failure"}`, id)); err != nil {
			t.Fatal(err)
		}
	}
	var firstHits, secondHits atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fixture-first" {
			secondHits.Add(1)
			_, _ = io.WriteString(w, "second")
			return
		}
		firstHits.Add(1)
		audio := "audio-prefix"
		if empty {
			audio = ""
		}
		length := len(audio)
		if truncated {
			length = 40
		}
		w.Header().Set("Content-Length", strconv.Itoa(length))
		_, _ = io.WriteString(w, audio)
		w.(http.Flusher).Flush()
	}))
	defer upstream.Close()
	old := providers.KnownProviders["xai"]
	cfg := old
	cfg.TTSURL = upstream.URL
	providers.KnownProviders["xai"] = cfg
	defer func() { providers.KnownProviders["xai"] = old }()
	handler := newTestMediaHandler(repo)
	format := "mp3"
	if asJSON {
		format = "json"
	}
	body := fmt.Sprintf(`{"model":"xai/grok-tts","input":"fixture","response_format":%q}`, format)
	req := httptest.NewRequestWithContext(t.Context(), "POST", "/v1/audio/speech", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	var output http.ResponseWriter = rec
	want := "audio-prefix"
	if empty {
		want = ""
	}
	if asJSON {
		want = `{"audio":"YXVkaW8tcHJlZml4","format":"mp3"}`
		if empty {
			want = `{"audio":"","format":"mp3"}`
		}
	}
	if clientFailure {
		output = ttsWriteError{rec}
		want = ""
	}
	handler.HandleAudioSpeech(output, req)
	got := rec.Body.String()
	if asJSON && !clientFailure {
		var payload map[string]string
		if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
			t.Fatal(err)
		}
		normalized, _ := json.Marshal(payload)
		got = string(normalized)
	}
	if firstHits.Load() != 1 || secondHits.Load() != 0 || rec.Code != 200 || got != want {
		t.Fatalf("wrong post-commit behavior: hits %d/%d status %d body %q", firstHits.Load(), secondHits.Load(), rec.Code, rec.Body.String())
	}
	if !chat.FlushUsageWrites(time.Second) {
		t.Fatal("usage write did not settle")
	}
	var status string
	var rows int
	if err := dbConn.QueryRow("SELECT COUNT(*), COALESCE(MAX(status),'') FROM usageHistory").Scan(&rows, &status); err != nil {
		t.Fatal(err)
	}
	t.Logf("after partial audio: first=%d second=%d status=%d response_bytes=%d usage_rows=%d usage_status=%s", firstHits.Load(), secondHits.Load(), rec.Code, rec.Body.Len(), rows, status)
	if truncated || clientFailure || empty {
		if rows != 0 {
			t.Fatalf("incomplete audio recorded usage: %d %s", rows, status)
		}
	} else if rows != 1 || status != "success" {
		t.Fatalf("complete audio recorded usage: %d %s", rows, status)
	}
	conn, err := repo.GetProviderConnectionByID("first")
	if err != nil {
		t.Fatal(err)
	}
	var state map[string]any
	if err := json.Unmarshal([]byte(conn.Data), &state); err != nil {
		t.Fatal(err)
	}
	if truncated || clientFailure || empty {
		if state["testStatus"] != "unavailable" || state["lastError"] != "fixture old failure" {
			t.Fatalf("incomplete audio changed health: %s", conn.Data)
		}
	} else if state["testStatus"] != "active" || state["lastError"] != nil {
		t.Fatalf("complete audio did not restore health: %s", conn.Data)
	}
}
