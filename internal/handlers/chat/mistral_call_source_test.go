package chat

import (
	json "encoding/json/v2"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"9router/proxy/internal/db"
)

func TestMistralCallSourceThroughChatAndResponsesHandlers(t *testing.T) {
	for _, tc := range []struct {
		name, lane, endpoint, fields, wantSource string
	}{
		{"chat-vibe", "vibe", "/v1/chat/completions", `"messages":[{"role":"user","content":"hi"}]`, "vibe_code"},
		{"responses-vibe", "vibe", "/v1/responses", `"input":"hi","metadata":{"user_id":"fixture"}`, "vibe_code"},
		{"responses-explicit", "vibe", "/v1/responses", `"input":"hi","metadata":{"call_source":"custom","user_id":"fixture"}`, "custom"},
		{"chat-api", "api", "/v1/chat/completions", `"messages":[{"role":"user","content":"hi"}]`, ""},
		{"responses-api", "api", "/v1/responses", `"input":"hi"`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			database, cleanup := setupChatTestDB(t)
			defer cleanup()
			repo := db.NewRepo(database)
			seen := make(chan []byte, 1)
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Authorization") != "Bearer fixture" || r.URL.Path != "/v1/chat/completions" {
					t.Errorf("unexpected Mistral route: %s", r.URL.Path)
				}
				body, _ := io.ReadAll(r.Body)
				seen <- body
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, `{"id":"fixture","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`)
			}))
			defer upstream.Close()
			data, _ := json.Marshal(map[string]any{
				"apiKey": "fixture", "baseUrl": upstream.URL + "/v1",
				"providerSpecificData": map[string]string{"usageLane": tc.lane},
			})
			if err := repo.CreateProviderConnectionFull(t.Context(), "fixture-mistral", "mistral", "apikey", "Fixture", nil, string(data)); err != nil {
				t.Fatal(err)
			}
			h := NewChatHandler(repo)
			req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, tc.endpoint,
				strings.NewReader(`{"model":"mistral/mistral-small-latest",`+tc.fields+`}`))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			if tc.endpoint == "/v1/responses" {
				h.HandleResponses(rec, req)
			} else {
				h.HandleChatCompletions(rec, req)
			}
			if rec.Code != http.StatusOK {
				t.Fatalf("HTTP %d: %s", rec.Code, rec.Body)
			}
			select {
			case raw := <-seen:
				var body map[string]any
				if err := json.Unmarshal(raw, &body); err != nil {
					t.Fatal(err)
				}
				metadata, _ := body["metadata"].(map[string]any)
				source, _ := metadata["call_source"].(string)
				if source != tc.wantSource || (tc.wantSource == "" && metadata != nil) ||
					(strings.Contains(tc.fields, "user_id") && metadata["user_id"] != "fixture") {
					t.Fatalf("unexpected metadata: %v", metadata)
				}
			default:
				t.Fatal("upstream was not called")
			}
			if !FlushUsageWrites(time.Second) {
				t.Fatal("usage writes did not settle")
			}
		})
	}
}
