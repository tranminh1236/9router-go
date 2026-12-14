package chat

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"9router/proxy/internal/models"
	"9router/proxy/internal/providers"
)

func TestRelease061MiniMaxRefreshKeepsLaneAndInvalidates(t *testing.T) {
	var phase atomic.Int64
	var claudeCalls atomic.Int64
	var once sync.Once
	started, resume := make(chan struct{}), make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/models" {
			fmt.Fprint(w, `{"data":[{"id":"open-model"}]}`)
			return
		}
		claudeCalls.Add(1)
		switch phase.Load() {
		case 1:
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		case 2:
			once.Do(func() { close(started); <-resume })
		}
		fmt.Fprint(w, `{"data":[{"id":"claude-model"}]}`)
	}))
	defer server.Close()
	conn := &models.ProviderConnection{ID: "partial-" + server.URL, Provider: "minimax"}
	data := &ConnectionData{APIKey: "first-fixture", BaseURL: server.URL}
	cacheKey := liveCatalogKey("minimax", conn, data)
	h := &ChatHandler{Client: server.Client()}
	has := func(models []LiveModel, id string) bool {
		return slices.ContainsFunc(models, func(m LiveModel) bool { return m.ID == id })
	}
	expire := func() {
		liveCatalogStore.mu.Lock()
		defer liveCatalogStore.mu.Unlock()
		entry := liveCatalogStore.entries[cacheKey]
		entry.expiresAt = time.Now().Add(-time.Second)
		liveCatalogStore.entries[cacheKey] = entry
	}
	if got := h.resolveMiniMaxCatalog(t.Context(), cacheKey, data); !has(got, "claude-model") {
		t.Fatal("cold cache lost working lane")
	}
	phase.Store(1)
	expire()
	if got := h.resolveMiniMaxCatalog(t.Context(), cacheKey, data); !has(got, "claude-model") {
		t.Fatal("stale lane lost before refresh")
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		if cached, ok := liveCatalogCached(cacheKey); ok {
			if !has(cached, "claude-model") || !has(cached, "open-model") || claudeCalls.Load() != 2 {
				t.Fatal("partial refresh lost prior results")
			}
			liveCatalogStore.mu.RLock()
			ttl := time.Until(liveCatalogStore.entries[cacheKey].expiresAt)
			liveCatalogStore.mu.RUnlock()
			if ttl < 25*time.Second || ttl > 30*time.Second {
				t.Fatalf("partial TTL %v", ttl)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("refresh timed out")
		}
		time.Sleep(5 * time.Millisecond)
	}
	other := &ConnectionData{APIKey: "second-fixture", BaseURL: server.URL}
	if got := h.resolveMiniMaxCatalog(t.Context(), liveCatalogKey("minimax", conn, other), other); has(got, "claude-model") {
		t.Fatal("another key inherited stale catalog")
	}

	phase.Store(2)
	expire()
	h.resolveMiniMaxCatalog(t.Context(), cacheKey, data)
	<-started
	liveCatalogStore.mu.RLock()
	generation := liveCatalogStore.miniMaxGeneration
	version := liveCatalogStore.miniMaxVersions[miniMaxAccountKey(cacheKey)]
	liveCatalogStore.mu.RUnlock()
	oldFlight := liveCatalogFlight.DoChan(fmt.Sprintf("%s|%d|%d", cacheKey, generation, version), func() (any, error) {
		return nil, fmt.Errorf("expected refresh already in flight")
	})
	InvalidateLiveCatalog("minimax")
	close(resume)
	if result := <-oldFlight; result.Err != nil {
		t.Fatal(result.Err)
	}
	if _, ok := liveCatalogCached(cacheKey); ok {
		t.Fatal("invalidated refresh repopulated the cache")
	}
}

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
