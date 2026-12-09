package chat

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"9router/proxy/internal/db"
	"9router/proxy/internal/proxy/executor"
)

func TestZcodeStartPlanDoesNotDialFromInferenceRoutes(t *testing.T) {
	executor.RegisterAll()
	database, cleanup := setupChatTestDB(t)
	defer cleanup()
	var calls atomic.Int32
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer mock.Close()
	conn := fmt.Sprintf(`{"apiKey":"synthetic-plan-token","baseUrl":%q}`, mock.URL)
	if _, err := database.Exec(`INSERT INTO providerConnections (id, provider, authType, name, priority, isActive, data, createdAt, updatedAt) VALUES ('fixture-zcode', 'zcode', 'apikey', 'Fixture', 1, 1, ?, datetime('now'), datetime('now'))`, conn); err != nil {
		t.Fatal(err)
	}
	h := NewChatHandler(db.NewRepo(database))
	for _, tc := range []struct {
		path   string
		handle func(http.ResponseWriter, *http.Request)
	}{
		{"/v1/chat/completions", h.HandleChatCompletions},
		{"/v1/messages", h.HandleMessages},
	} {
		w := httptest.NewRecorder()
		tc.handle(w, httptest.NewRequest(http.MethodPost, tc.path, strings.NewReader(`{"model":"zcode/glm-5.3","messages":[{"role":"user","content":"fixture"}],"max_tokens":32}`)))
		if w.Code != http.StatusNotImplemented || !strings.Contains(w.Body.String(), "provider_unavailable") {
			t.Fatalf("%s: expected local provider refusal, got %d: %s", tc.path, w.Code, w.Body.String())
		}
	}
	if n := calls.Load(); n != 0 {
		t.Fatalf("start-plan route made %d calls to the mock", n)
	}
}
