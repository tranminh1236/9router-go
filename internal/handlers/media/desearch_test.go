package media

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"9router/proxy/internal/db"
	"9router/proxy/internal/handlers/chat"
	"9router/proxy/internal/providers"
)

func TestDesearchSearch(t *testing.T) {
	database, err := db.OpenDatabase(filepath.Join(t.TempDir(), "fixture.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	if err := db.EnsureCoreSchema(database); err != nil {
		t.Fatal(err)
	}
	defer chat.FlushUsageWrites(2 * time.Second)

	seedJSONMediaConn(t, database, "desearch-fixture", "desearch", "desearch-fixture-key", "https://unused.invalid", 1)
	old := providers.KnownProviders["desearch"]
	if old.SearchURL != "https://api.desearch.ai/web" || old.ValidateURL != "https://api.desearch.ai/desearch/balance" {
		t.Fatal("unexpected registry endpoints")
	}
	t.Cleanup(func() { providers.KnownProviders["desearch"] = old })
	calls := make(chan string, 16)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls <- r.URL.RawQuery
		payload, _ := io.ReadAll(r.Body)
		if r.Method != "GET" || r.URL.Path != "/web" || len(payload) != 0 ||
			r.Header.Get("Authorization") != "desearch-fixture-key" || r.Header.Get("Accept") != "application/json" {
			t.Error("unexpected Desearch request")
		}
		switch r.URL.Query().Get("query") {
		case "empty":
			_, _ = io.WriteString(w, `{"data":[]}`)
		case "rejected":
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = io.WriteString(w, "Rejected desearch-fixture-key")
		case "redirect":
			w.Header().Set("Location", "/elsewhere")
			w.WriteHeader(http.StatusTemporaryRedirect)
		default:
			_, _ = io.WriteString(w, `{"data":[{"title":"Article","link":"https://www.example.invalid/article?fixture=1","snippet":"Preview"},{"title":"Another","link":"https://example.invalid/other"}]}`)
		}
	}))
	defer server.Close()
	cfg := old
	cfg.SearchURL = server.URL + "/web"
	providers.KnownProviders["desearch"] = cfg
	handler := newTestMediaHandler(db.NewRepo(database))
	call := func(body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", "/v1/search", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		out := httptest.NewRecorder()
		handler.HandleSearch(out, req)
		return out
	}
	t.Run("results", func(t *testing.T) {
		out := call(`{"provider":"desearch","query":"routing & search","offset":100,"max_results":1}`)
		if out.Code != http.StatusOK {
			t.Fatalf("status %d: %s", out.Code, out.Body)
		}
		if len(calls) != 1 || <-calls != "query=routing+%26+search&start=100" {
			t.Fatal("unexpected query or offset")
		}
		var result struct {
			Provider string
			Results  []struct {
				Title, URL, Snippet string
				DisplayURL          string `json:"display_url"`
				Citation            struct {
					Provider string
					Rank     int
				}
			}
			Metrics map[string]any
		}
		if err := json.Unmarshal(out.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		if result.Provider != "desearch" || len(result.Results) != 1 ||
			result.Results[0].Title != "Article" || result.Results[0].URL != "https://www.example.invalid/article?fixture=1" ||
			result.Results[0].DisplayURL != "example.invalid/article" || result.Results[0].Snippet != "Preview" ||
			result.Results[0].Citation.Provider != "desearch" || result.Results[0].Citation.Rank != 1 ||
			result.Metrics["total_results_available"] != nil {
			t.Fatalf("unexpected normalized result %+v", result)
		}
		out = call(`{"model":"desearch","query":"empty"}`)
		if out.Code != 200 || !strings.Contains(out.Body.String(), `"results":[]`) || len(calls) != 1 || <-calls != "query=empty" {
			t.Fatalf("default offset or empty response: %d %s", out.Code, out.Body)
		}
	})
	t.Run("normalization", func(t *testing.T) {
		out := call(`{"model":"desearch","query":"ＡＢ\r\n  Ｃ"}`)
		if out.Code != 200 || len(calls) != 1 || <-calls != "query=AB+C" {
			t.Fatalf("NFKC and CR/LF normalization: %d %s", out.Code, out.Body)
		}
		out = call(`{"model":"desearch","query":"A\u000bB"}`)
		if out.Code != 400 || len(calls) != 0 {
			t.Fatalf("control character sent upstream: %d %s", out.Code, out.Body)
		}
	})

	t.Run("invalid-offset", func(t *testing.T) {
		for _, offset := range []string{"-1", "1.5", "101"} {
			out := call(`{"model":"desearch","query":"fixture","offset":` + offset + "}")
			if out.Code != 400 || len(calls) != 0 {
				t.Fatalf("invalid offset %s: %d", offset, out.Code)
			}
		}
	})
	t.Run("sensitive-error-and-redirect", func(t *testing.T) {
		out := call(`{"model":"desearch","query":"rejected"}`)
		if out.Code != 401 || strings.Contains(out.Body.String(), "desearch-fixture-key") ||
			!strings.Contains(out.Body.String(), "Rejected [redacted]") || len(calls) != 1 {
			t.Fatalf("redacted error: %d %s", out.Code, out.Body)
		}
		<-calls
		out = call(`{"model":"desearch","query":"redirect"}`)
		if out.Code != 502 || len(calls) != 1 {
			t.Fatalf("redirect response: %d %s", out.Code, out.Body)
		}
		<-calls
	})
}

func TestDesearchComboUnavailableAccount(t *testing.T) {
	for _, tc := range []struct {
		name, pin, fields           string
		cooldown, egress, cancelled bool
		status, wantHits            int
	}{
		{name: "missing account", status: 200, wantHits: 1},
		{name: "cooldown", cooldown: true, status: 200, wantHits: 1},
		{name: "missing pin", pin: "missing", status: 404},
		{name: "cooled pin", cooldown: true, pin: "desearch-fixture", status: 404},
		{name: "invalid input without account", fields: `,"offset":101`, status: 400},
		{name: "egress refusal", egress: true, status: 502},
		{name: "cancelled", cancelled: true, status: 502},
	} {
		t.Run(tc.name, func(t *testing.T) {
			database, err := db.OpenDatabase(filepath.Join(t.TempDir(), "fixture.sqlite"))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = database.Close() })
			if err := db.EnsureCoreSchema(database); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { chat.FlushUsageWrites(time.Second) })
			repo := db.NewRepo(database)
			if err := repo.CreateCombo("fixture-search", "fixture-search", "webSearch", `["desearch","brave-search/search"]`, "fallback", ""); err != nil {
				t.Fatal(err)
			}

			var hits atomic.Int32
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				hits.Add(1)
				if r.Method != http.MethodGet || r.URL.Path != "/brave" || r.URL.Query().Get("q") != "fixture" {
					t.Errorf("unexpected search request: %s %s", r.Method, r.URL.Path)
				}
				_, _ = io.WriteString(w, `{"fixture":"brave"}`)
			}))
			t.Cleanup(upstream.Close)
			for provider, path := range map[string]string{"desearch": "/unexpected", "brave-search": "/brave"} {
				old := providers.KnownProviders[provider]
				cfg := old
				cfg.SearchURL = upstream.URL + path
				providers.KnownProviders[provider] = cfg
				t.Cleanup(func() { providers.KnownProviders[provider] = old })
			}
			seedJSONMediaConn(t, database, "brave-fixture", "brave-search", "fixture-brave", "", 1)
			if tc.cooldown || tc.egress {
				data := `{"apiKey":"fixture-desearch"}`
				if tc.egress {
					data = `{"apiKey":"fixture-desearch","proxyPoolId":"missing-fixture-pool"}`
				}
				if err := repo.CreateProviderConnectionFull(t.Context(), "desearch-fixture", "desearch", "apikey", "Fixture", nil, data); err != nil {
					t.Fatal(err)
				}
				if tc.cooldown {
					if err := repo.LockConnectionModel(t.Context(), "desearch-fixture", "search", 60, 1); err != nil {
						t.Fatal(err)
					}
				}
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if tc.cancelled {
				cancel()
			}
			req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/v1/search",
				strings.NewReader(`{"model":"fixture-search","query":"fixture"`+tc.fields+`}`))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("x-connection-id", tc.pin)
			out := httptest.NewRecorder()
			newTestMediaHandler(repo).HandleSearch(out, req)
			if out.Code != tc.status || int(hits.Load()) != tc.wantHits {
				t.Fatalf("HTTP %d, hits %d: %s", out.Code, hits.Load(), out.Body)
			}
		})
	}
}
