package chat

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestReview2TerminalRequestHasNoBorrowedRetryAfter(t *testing.T) {
	for _, stream := range []bool{false, true} {
		for _, test := range []struct {
			status          int
			code, own, want string
		}{
			{503, "request_rate_limit_exceeded", "", ""},
			{503, "request_rate_limit_exceeded", "17", "17"},
			{413, "payload_too_large", "", ""},
			{413, "payload_too_large", "17", "17"},
			{413, "request_rate_limit_exceeded", "17", "17"},
			{429, "request_rate_limit_exceeded", "17", "17"},
		} {
			t.Run(fmt.Sprintf("%d/%s/own=%s/stream=%t", test.status, test.code, test.own, stream), func(t *testing.T) {
				first := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("Content-Type", "application/json")
					if test.own != "" {
						w.Header().Set("Retry-After", test.own)
					}
					w.WriteHeader(test.status)
					fmt.Fprintf(w, `{"error":{"code":%q,"message":"change this request"}}`, test.code)
				}))
				defer first.Close()
				second := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("Content-Type", "application/json")
					w.Header().Set("Retry-After", "60")
					w.WriteHeader(503)
					w.Write([]byte(`{"error":{"code":"insufficient_quota","message":"account spent"}}`))
				}))
				defer second.Close()
				fixture := seedComboWithTwoUpstreams(t, "terminal-slots", first.URL, second.URL, "terminal-slots")
				handler := NewChatHandler(fixture)
				request := fmt.Sprintf(`{"model":"terminal-slots","messages":[{"role":"user","content":"fixture"}],"stream":%t}`, stream)
				rec := httptest.NewRecorder()
				handler.HandleChatCompletions(rec, httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(request)))
				if rec.Code != test.status || !strings.Contains(rec.Body.String(), "change this request") {
					t.Fatalf("selected wrong refusal, status %d: %s", rec.Code, rec.Body.String())
				}
				if header := rec.Header().Get("Retry-After"); header != test.want {
					t.Errorf("terminal Retry-After = %q, want %q", header, test.want)
				}
				if test.code == "payload_too_large" && strings.Contains(rec.Body.String(), `"retry_after"`) {
					t.Error("size refusal picked up a synthesized quota reset")
				}
			})
		}
	}
}
