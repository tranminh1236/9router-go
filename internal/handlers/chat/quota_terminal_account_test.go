package chat

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestReview3TerminalAccountQuotaDoesNotBorrowWindow(t *testing.T) {
	for _, stream := range []string{"false", "true"} {
		for _, tc := range []struct{ code, own string }{
			{"insufficient_quota", ""}, {"insufficient_quota", "17"},
			{"model_rate_limit_exceeded", ""}, {"model_rate_limit_exceeded", "17"},
		} {
			t.Run(tc.code+"/own="+tc.own+"/stream="+stream, func(t *testing.T) {
				first := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("Retry-After", "60")
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(503)
					w.Write([]byte(`{"error":{"code":"insufficient_quota","message":"first quota slot"}}`))
				}))
				defer first.Close()
				last := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if tc.own != "" {
						w.Header().Set("Retry-After", tc.own)
					}
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(503)
					fmt.Fprintf(w, `{"error":{"code":%q,"message":"last quota slot"}}`, tc.code)
				}))
				defer last.Close()
				handler := NewChatHandler(seedComboWithTwoUpstreams(t, "account-slots", first.URL, last.URL, "account-slots"))
				rec := httptest.NewRecorder()
				handler.HandleChatCompletions(rec, httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(`{"model":"account-slots","messages":[{"role":"user","content":"fixture"}],"stream":`+stream+`}`)))
				if rec.Code != 503 || !strings.Contains(rec.Body.String(), "last quota slot") {
					t.Fatalf("wrong terminal: %d %s", rec.Code, rec.Body.String())
				}
				if header := rec.Header().Get("Retry-After"); header != tc.own {
					t.Errorf("terminal window %q; expected %q", header, tc.own)
				}
				if tc.own == "" && (strings.Contains(rec.Body.String(), `"retry_after"`) || strings.Contains(rec.Body.String(), `"reset_at"`)) {
					t.Error("terminal body borrowed reset metadata")
				}
			})
		}
	}
}
