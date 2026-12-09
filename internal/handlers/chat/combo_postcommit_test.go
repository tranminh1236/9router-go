package chat

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestComboStreamTransportFailureAfterCommit(t *testing.T) {
	for _, tc := range []struct {
		name, path, body, errorFrame string
		handle                       func(*ChatHandler, http.ResponseWriter, *http.Request)
	}{
		{
			name: "chat", path: "/v1/chat/completions",
			body:       `{"model":"fixture-combo","stream":true,"messages":[{"role":"user","content":"hello"}]}`,
			errorFrame: `data: {"error":`,
			handle:     (*ChatHandler).HandleChatCompletions,
		},
		{
			name: "messages", path: "/v1/messages",
			body:       `{"model":"fixture-combo","stream":true,"max_tokens":64,"messages":[{"role":"user","content":"hello"}]}`,
			errorFrame: "event: error",
			handle:     (*ChatHandler).HandleMessages,
		},
		{
			name: "responses", path: "/v1/responses",
			body:       `{"model":"fixture-combo","stream":true,"input":"hello"}`,
			errorFrame: "event: response.failed",
			handle:     (*ChatHandler).HandleResponses,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var first, second atomic.Int32
			partial := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				first.Add(1)
				w.Header().Set("Content-Type", "text/event-stream")
				w.Header().Set("Content-Length", "4096")
				_, _ = w.Write([]byte(`data: {"id":"fixture","choices":[{"index":0,"delta":{"content":"fixture-partial"}}]}` + "\n\n"))
				w.(http.Flusher).Flush()
			}))
			defer partial.Close()
			spare := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				second.Add(1)
				w.WriteHeader(http.StatusBadGateway)
			}))
			defer spare.Close()
			repo := seedComboWithTwoUpstreams(t, "fixture-combo", partial.URL, spare.URL, "fixture-combo")
			rec := httptest.NewRecorder()
			tc.handle(NewChatHandler(repo), rec, httptest.NewRequest(http.MethodPost, tc.path, strings.NewReader(tc.body)))
			body := rec.Body.String()
			if rec.Code != http.StatusOK || first.Load() != 1 || second.Load() != 0 {
				t.Fatalf("status=%d first=%d spare=%d body=%s", rec.Code, first.Load(), second.Load(), body)
			}
			if strings.Count(body, "fixture-partial") != 1 || strings.Count(body, tc.errorFrame) != 1 {
				t.Fatalf("expected a partial answer and one terminal error: %s", body)
			}
			if tc.name == "chat" && (strings.Count(body, "data: [DONE]") != 1 || !strings.HasSuffix(body, "data: [DONE]\n\n")) {
				t.Fatalf("expected one final [DONE]: %s", body)
			}
			if tc.name == "messages" && (strings.Contains(body, "event: message_stop") || strings.Contains(body, "[DONE]")) {
				t.Fatalf("expected Anthropic error termination: %s", body)
			}
			if tc.name == "responses" && (strings.Contains(body, "event: response.completed") || strings.Contains(body, "[DONE]")) {
				t.Fatalf("expected Responses failure termination: %s", body)
			}
		})
	}
}
