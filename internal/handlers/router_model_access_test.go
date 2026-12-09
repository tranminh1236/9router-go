package handlers

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"9router/proxy/internal/db"
	"9router/proxy/internal/middleware"
	"github.com/go-chi/chi/v5"
)

func TestInferenceRoutesApplyImportedKeyPolicy(t *testing.T) {
	database, cleanup := setupTestDB(t)
	defer cleanup()
	repo := db.NewRepo(database)
	if err := repo.CreateApiKey("policy-fixture", "synthetic-policy-key", "fixture", "fixture"); err != nil {
		t.Fatal(err)
	}
	if _, err := database.Exec(`UPDATE apiKeys SET accessRestricted = 1, accessAllow = '[]' WHERE id = 'policy-fixture'`); err != nil {
		t.Fatal(err)
	}
	router := chi.NewRouter()
	router.Use(middleware.RequestLogger)
	SetupServerRouter(router, repo, nil)
	for _, tc := range []struct{ path, body string }{
		{"/v1/chat/completions", `{"model":"openai/fixture","messages":[{"role":"user","content":"hello"}]}`},
		{"/v1/messages", `{"model":"anthropic/fixture","max_tokens":16,"messages":[{"role":"user","content":"hello"}]}`},
		{"/v1/responses", `{"model":"openai/fixture","input":"hello"}`},
		{"/v1/embeddings", `{"model":"openai/fixture","input":"hello"}`},
		{"/v1/rerank", `{"model":"openai/fixture","query":"hello","documents":["document"]}`},
		{"/v1/images/generations", `{"model":"openai/fixture","prompt":"hello"}`},
		{"/v1/audio/speech", `{"model":"xiaomi-mimo/mimo-v2.5-tts","input":"hello"}`},
		{"/v1/audio/music", `{"prompt":"hello"}`},
		{"/v1/audio/sound-generation", `{"text":"hello"}`},
		{"/v1/search", `{"model":"fixture/search","query":"hello"}`},
		{"/v1beta/models/gemini-2.5-flash:generateContent", `{"contents":[{"parts":[{"text":"hello"}]}]}`},
	} {
		t.Run(tc.path, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodPost, tc.path, strings.NewReader(tc.body))
			r.Header.Set("Content-Type", "application/json")
			r.Header.Set("Authorization", "Bearer synthetic-policy-key")
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, r)
			if rec.Code != http.StatusForbidden {
				t.Errorf("status = %d, want 403: %s", rec.Code, rec.Body.String())
			}
		})
	}
}
