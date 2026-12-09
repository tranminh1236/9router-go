package chat

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"9router/proxy/internal/db"
)

func TestUnresolvedModelsStayLocalWithConfiguredOpenAI(t *testing.T) {
	database, cleanup := setupChatTestDB(t)
	defer cleanup()

	var hits atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, "{\"choices\":[{\"message\":{\"role\":\"assistant\",\"content\":\"ok\"}}]}")
	}))
	defer upstream.Close()

	data := fmt.Sprintf("{\"apiKey\":\"sk-fixture\",\"baseUrl\":%q}", upstream.URL)
	if _, err := database.Exec("INSERT INTO providerConnections (id, provider, authType, name, priority, isActive, data, createdAt, updatedAt) VALUES ('fixture-openai', 'openai', 'apikey', 'Fixture', 1, 1, ?, datetime('now'), datetime('now'))", data); err != nil {
		t.Fatal(err)
	}
	h := NewChatHandler(db.NewRepo(database))
	for _, tc := range []struct {
		path, payload string
		handle        func(http.ResponseWriter, *http.Request)
	}{
		{"/v1/chat/completions", "\"messages\":[{\"role\":\"user\",\"content\":\"hi\"}]", h.HandleChatCompletions},
		{"/v1/messages", "\"messages\":[{\"role\":\"user\",\"content\":\"hi\"}],\"max_tokens\":16", h.HandleMessages},
		{"/v1/responses", "\"input\":\"hi\"", h.HandleResponses},
	} {
		for _, model := range []string{"nope/unknown", "unregistered-fixture-model", "gpt-unregistered-fixture"} {
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPost, tc.path, strings.NewReader(fmt.Sprintf("{\"model\":%q,%s}", model, tc.payload)))
			tc.handle(rec, req)
			if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "\"model_not_found\"") {
				t.Errorf("%s %s returned %d: %s", tc.path, model, rec.Code, rec.Body.String())
			}
		}
	}
	if n := hits.Load(); n != 0 {
		t.Fatalf("unresolved models sent %d calls to the configured upstream", n)
	}

	for _, model := range []string{"gpt-4o", "oa/vendor/model:preview"} {
		rec := httptest.NewRecorder()
		h.HandleChatCompletions(rec, httptest.NewRequest(http.MethodPost, "/v1/chat/completions",
			strings.NewReader(fmt.Sprintf("{\"model\":%q,\"messages\":[{\"role\":\"user\",\"content\":\"hi\"}]}", model))))
		if rec.Code != http.StatusOK {
			t.Errorf("configured model %s returned %d: %s", model, rec.Code, rec.Body.String())
		}
	}
	if n := hits.Load(); n != 2 {
		t.Errorf("configured models sent %d upstream calls, want 2", n)
	}
}
