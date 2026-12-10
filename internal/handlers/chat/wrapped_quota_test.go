package chat

import (
	"9router/proxy/internal/db"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestIndependentWrappedQuotaScopes(t *testing.T) {
	for _, tc := range []struct {
		name           string
		status         int
		body           string
		model, account bool
	}{
		{"size413", 413, `{"error":{"message":"Payload too large"}}`, false, false},
		{"request413", 413, `{"error":{"scope":"request","message":"requests per minute"}}`, false, false},
		{"model503", 503, `{"error":{"scope":"model","message":"requests per minute"}}`, true, false},
		{"account503", 503, `{"error":{"scope":"account","message":"exceeded your current quota"}}`, true, true},
		{"request503", 503, `{"error":{"scope":"request","message":"requests per minute"}}`, false, false},
		{"wrapped429in503", 503, `{"error":{"message":"[gemini/gemini-3.1-pro-preview] [429]: { \"error\": { \"code\": 429, \"message\": \"You exceeded your current quota, please check your plan and billing details. For more information on this error, head to: https://aistudio.google (reset after 3m 42s)\"}"}}`, true, true},
		{"accountCode503", 503, `{"error":{"code":"insufficient_quota","message":"Limit hit"}}`, true, true},
		{"accountType503", 503, `{"error":{"type":"insufficient_quota","message":"Limit hit"}}`, true, true},
		{"accountShortWrap503", 503, `{"error":{"message":"[429]: {\"code\":\"insufficient_quota\"}"}}`, true, true},
		{"modelCode413", 413, `{"error":{"type":"model_rate_limit_exceeded","message":"Wait"}}`, true, false},
		{"requestCode503", 503, `{"code":"request_rate_limit_exceeded","message":"Wait"}`, false, false},
		{"numericCode503", 503, `{"error":{"code":429,"message":"Wait"}}`, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			refused := newCounter()
			bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				refused.inc()
				w.Header().Set("Retry-After", "60")
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.status)
				w.Write([]byte(tc.body))
			}))
			defer bad.Close()
			good := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"healthy answer\"}}]}\n\ndata: [DONE]\n\n"))
			}))
			defer good.Close()
			repo := seedComboWithTwoUpstreams(t, "review-quota", bad.URL, good.URL, "review-quota")
			handler := NewChatHandler(repo)
			rec := httptest.NewRecorder()
			handler.HandleChatCompletions(rec, httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(`{"model":"review-quota","messages":[{"role":"user","content":"hi"}],"stream":true}`)))
			if rec.Code != 200 || strings.Count(rec.Body.String(), "[DONE]") != 1 || refused.get() != 1 {
				t.Errorf("status=%d refused=%d terminal=%d", rec.Code, refused.get(), strings.Count(rec.Body.String(), "[DONE]"))
			}
			locked, err := repo.IsConnectionModelLocked(t.Context(), "mock-a", "deepseek-chat")
			conn, errConn := repo.GetProviderConnectionByID("mock-a")
			if err != nil || errConn != nil || conn == nil {
				t.Fatalf("read locks: %v %v", err, errConn)
			}
			until, parked := db.ConnectionCooldownUntil(conn.Data)
			if locked != tc.model || parked != tc.account {
				t.Errorf("model lock=%v account lock=%v; expected %v/%v", locked, parked, tc.model, tc.account)
			}
			if locked {
				var data struct {
					ModelLock string `json:"modelLock_deepseek-chat"`
				}
				if err := json.Unmarshal([]byte(conn.Data), &data); err != nil {
					t.Fatal(err)
				}
				reset, err := time.Parse(time.RFC3339, data.ModelLock)
				ttl := time.Until(reset)
				if err != nil || ttl < 55*time.Second || (tc.name != "wrapped429in503" && ttl > 61*time.Second) {
					t.Errorf("model Retry-After TTL=%v, parse error=%v", ttl, err)
				}
			}

			if parked && time.Until(until) < 55*time.Second {
				t.Errorf("account Retry-After expire=%v", until)
			}
		})
	}
}

func TestIndependentQuotaTerminalRetryAfter(t *testing.T) {
	for _, tc := range []struct {
		name    string
		status  int
		stream  bool
		message string
		desired string
	}{
		{"quota413_json", 413, false, "tokens per minute", "60"},
		{"quota413_sse", 413, true, "tokens per minute", "60"},
		{"quota503_json", 503, false, "exceeded your current quota", "60"},
		{"quota503_sse", 503, true, "exceeded your current quota", "60"},
		{"size413_json", 413, false, "payload too large", "60"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ue := &upstreamError{StatusCode: tc.status, Header: http.Header{"Retry-After": []string{"60"}}, Body: []byte(`{"error":{"message":"` + tc.message + `"}}`)}
			rec := httptest.NewRecorder()
			cw := newCommittedResponseWriter(rec)
			cw.stream = tc.stream
			p := passRetry{}
			p.note(ue)
			p.writeError(cw, ue)
			if got := rec.Header().Get("Retry-After"); got != tc.desired || rec.Code != tc.status {
				t.Errorf("status=%d Retry-After=%q, desired %d/%q", rec.Code, got, tc.status, tc.desired)
			}
		})
	}
}
