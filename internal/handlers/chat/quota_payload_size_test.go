package chat

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"9router/proxy/internal/db"
)

func TestReview2StructuredPayloadTooLargeWithQuotaWording(t *testing.T) {
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Retry-After", "60")
		w.WriteHeader(413)
		w.Write([]byte(`{"error":{"code":"payload_too_large","message":"Per-request payload size quota exceeded"}}`))
	}))
	defer bad.Close()
	good := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"healthy\"}}]}\n\ndata: [DONE]\n\n"))
	}))
	defer good.Close()
	repo := seedComboWithTwoUpstreams(t, "payload-fixture", bad.URL, good.URL, "payload-fixture")
	rec := httptest.NewRecorder()
	NewChatHandler(repo).HandleChatCompletions(rec, httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(`{"model":"payload-fixture","stream":true,"messages":[{"role":"user","content":"fixture"}]}`)))
	if rec.Code != 200 || strings.Count(rec.Body.String(), "[DONE]") != 1 {
		t.Fatalf("fallback status %d", rec.Code)
	}
	locked, err := repo.IsConnectionModelLocked(t.Context(), "mock-a", "deepseek-chat")
	conn, connErr := repo.GetProviderConnectionByID("mock-a")
	if err != nil || connErr != nil {
		t.Fatalf("read fixture: %v %v", err, connErr)
	}
	_, parked := db.ConnectionCooldownUntil(conn.Data)
	if locked || parked {
		t.Errorf("structured payload error wrote model lock=%v account cooldown=%v", locked, parked)
	}
}
