package chat

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"9router/proxy/internal/db"
	"9router/proxy/internal/providers"
)

func TestColdCustomCapsPreserveImageOnChatWire(t *testing.T) {
	database, cleanup := setupChatTestDB(t)
	defer cleanup()
	repo := db.NewRepo(database)
	defer FlushUsageWrites(time.Second)
	wire := make(chan string, 2)
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		wire <- string(body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"fixture","object":"chat.completion","model":"fixture-model","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`)
	}))
	defer mock.Close()
	const node = "openai-compatible-chat-fixture"
	if _, err := repo.CreateProviderNode(node, "openai-compatible", "Fixture",
		fmt.Sprintf(`{"prefix":"to-fixture","baseUrl":%q,"apiType":"chat"}`, mock.URL)); err != nil {
		t.Fatal(err)
	}
	if err := repo.CreateProviderConnectionFull(t.Context(), "fixture-connection", node, "apikey", "Fixture", nil,
		`{"apiKey":"fixture-key"}`); err != nil {
		t.Fatal(err)
	}
	const key = node + "|fixture-model|llm"
	if err := repo.SetKV("customModels", key, `{"caps":{"vision":true}}`); err != nil {
		t.Fatal(err)
	}
	providers.SetCustomCapsSource(repo.CustomModelCapabilities)
	defer providers.SetCustomCapsSource(nil)
	handler := NewChatHandler(repo)
	call := func() string {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/chat/completions", strings.NewReader(`{
			"model":"to-fixture/fixture-model",
			"messages":[
				{"role":"user","content":[{"type":"text","text":"fixture old turn"},{"type":"image_url","image_url":{"url":"data:image/png;base64,AA=="}}]},
				{"role":"assistant","content":"ok"},
				{"role":"user","content":"fixture latest turn"}
			]
		}`))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		handler.HandleChatCompletions(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("chat status %d: %s", rec.Code, rec.Body)
		}
		select {
		case body := <-wire:
			return body
		default:
			t.Fatal("mock upstream was not called")
			return ""
		}
	}
	if got := call(); !strings.Contains(got, "data:image/png;base64,AA==") {
		t.Fatalf("cold chat lost declared vision: %s", got)
	}
	if err := repo.SetKV("customModels", key, `{"caps":{"vision":false}}`); err != nil {
		t.Fatal(err)
	}
	if got := call(); strings.Contains(got, "data:image/png;base64,AA==") {
		t.Fatalf("stale vision survived KV update: %s", got)
	}
}
