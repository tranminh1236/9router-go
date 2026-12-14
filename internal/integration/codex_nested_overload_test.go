//go:build integration

package integration

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func TestRelease061NestedCodexOverloadInCombo(t *testing.T) {
	for _, path := range []string{"/v1/chat/completions", "/v1/responses"} {
		for _, code := range []string{"server_is_overloaded", "invalid_request"} {
			t.Run(path+"/"+code, func(t *testing.T) {
				env := codexEnv(t, func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("Content-Type", "text/event-stream")
					fmt.Fprint(w, "data: {\"type\":\"response.created\"}\n\ndata: {\"type\":\"response.metadata\"}\n\n")
					fmt.Fprintf(w, "event: response.failed\ndata: {\"type\":\"response.failed\",\"response\":{\"status\":\"failed\",\"error\":{\"code\":%q,\"message\":\"fixture failed\"}}}\n\n", code)
				})
				second := env.NewUpstream(t, func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("Content-Type", "text/event-stream")
					fmt.Fprint(w, "data: {\"type\":\"response.output_text.delta\",\"delta\":\"second fixture\"}\n\ndata: {\"type\":\"response.completed\",\"response\":{\"id\":\"fixture\",\"status\":\"completed\"}}\n\n")
				})
				rank := 2
				if err := env.Repo.CreateProviderConnectionFull(t.Context(), "secondary-fixture", "codex", "apikey", "Fixture", &rank,
					fmt.Sprintf(`{"apiKey":"synthetic","baseUrl":%q}`, second.URL+"/responses")); err != nil {
					t.Fatal(err)
				}
				if err := env.Repo.CreateCombo("review-codex", "review-codex", "llm", `["cx/gpt-6-sol"]`, "fallback", ""); err != nil {
					t.Fatal(err)
				}
				body := ChatBody("review-codex", true)
				if path == "/v1/responses" {
					body = map[string]any{"model": "review-codex", "input": "hi", "stream": true}
				}
				result := env.Post(t, path, body)
				if result.Status != 200 {
					t.Fatalf("status %d", result.Status)
				}
				if code == "invalid_request" {
					if second.Count() != 0 || !strings.Contains(string(result.Body), "fixture failed") {
						t.Fatalf("ordinary error lost terminal semantics: %s", truncate(result.Body))
					}
				} else if second.Count() != 1 || !strings.Contains(string(result.Body), "second fixture") {
					t.Fatalf("overload did not fall back: calls=%d body=%s", second.Count(), truncate(result.Body))
				}
			})
		}
	}
}
