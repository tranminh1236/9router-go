package chat

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync/atomic"
	"testing"

	"9router/proxy/internal/models"
	"9router/proxy/internal/providers"
)

func TestRelease061MiniMaxCatalogMergesLanes(t *testing.T) {
	var requests atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		switch r.URL.Path {
		case "/v1/models":
			if r.Header.Get("Authorization") != "Bearer sample" || r.Header.Get("x-api-key") != "" {
				t.Error("unexpected OpenAI model-list authorization")
			}
			fmt.Fprint(w, `{"data":[{"id":"new-model","context_length":900000,"max_output_tokens":300000}]}`)
		case "/anthropic/v1/models":
			if r.Header.Get("x-api-key") != "sample" || r.Header.Get("anthropic-version") == "" || r.Header.Get("Authorization") != "" {
				t.Error("unexpected Anthropic model-list authorization")
			}
			fmt.Fprint(w, `{"data":[{"id":"new-model","display_name":"Fixture Model"}]}`)
		default:
			t.Error("unexpected model-list path")
			w.WriteHeader(404)
		}
	}))
	defer server.Close()
	conn := &models.ProviderConnection{ID: "fixture-" + server.URL, Provider: "minimax",
		Data: fmt.Sprintf(`{"apiKey":"sample","baseUrl":%q}`, server.URL)}
	h := &ChatHandler{Client: server.Client()}
	for range 2 {
		items := h.MiniMaxConnectionModels(t.Context(), conn)
		i := slices.IndexFunc(items, func(m LiveModel) bool { return m.ID == "new-model" })
		if i < 0 || items[i].Name != "Fixture Model" || items[i].MaxOutput != 300000 || items[i].ContextLength != 900000 {
			t.Fatalf("missing merged model: %+v", items)
		}
		if !slices.ContainsFunc(items, func(m LiveModel) bool { return m.ID == "MiniMax-M4" }) {
			t.Fatal("missing static model")
		}
	}
	if requests.Load() != 2 {
		t.Fatalf("expected one request per lane, got %d", requests.Load())
	}
	for _, provider := range []string{"minimax", "minimax-cn"} {
		got := providers.GetCapabilitiesDetailForModel(provider, "MiniMax-M4")
		if got.ContextWindow != 1000000 || got.MaxOutput != 262144 {
			t.Fatalf("%s M4: %+v", provider, got)
		}
	}
}
