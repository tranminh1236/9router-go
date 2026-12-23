package media

import (
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"9router/proxy/internal/db"
	"9router/proxy/internal/providers"
)

func TestHandleSearch_JinaNews(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.EscapedPath() != "/ti%E1%BA%BFng%20Vi%E1%BB%87t%2FGo" {
			t.Errorf("unexpected upstream request: %s %s", r.Method, r.URL.EscapedPath())
		}
		if r.Header.Get("Authorization") != "Bearer jina-fixture" || r.Header.Get("Accept") != "application/json" ||
			r.Header.Get("X-Respond-With") != "no-content" {
			t.Errorf("unexpected upstream headers: %v", r.Header)
		}
		q := r.URL.Query()
		if !reflect.DeepEqual(q["site"], []string{"example.org", "example.net"}) ||
			q.Get("type") != "news" || q.Get("num") != "20" || q.Get("gl") != "vn" || q.Get("hl") != "vi" {
			t.Errorf("unexpected upstream query: %v", q)
		}
		_, _ = io.WriteString(w, `{"data":[{"title":"Tin","url":"https://www.example.org/go?ref=test","description":"Tin Go","date":"2026-12-22"}]}`)
	}))
	defer upstream.Close()

	original := providers.KnownProviders[jinaSearchProvider]
	config := original
	config.SearchURL = upstream.URL
	providers.KnownProviders[jinaSearchProvider] = config
	t.Cleanup(func() { providers.KnownProviders[jinaSearchProvider] = original })

	database, cleanup := setupMultimodalTestDB(t)
	defer cleanup()
	seedFetchConn(t, database, jinaSearchProvider, "jina-fixture-connection", "jina-fixture")
	handler := newTestMediaHandler(db.NewRepo(database))
	body := `{"provider":"jina-reader","query":" tiếng Việt/Go ","domain_filter":["example.org","-excluded.test","example.net"],"search_type":"news","max_results":42,"country":"VN","language":"vi"}`
	req := httptest.NewRequest(http.MethodPost, "/v1/search", strings.NewReader(body))
	rec := httptest.NewRecorder()
	handler.HandleSearch(rec, req)
	var response struct {
		Provider string `json:"provider"`
		Query    string `json:"query"`
		Results  []struct {
			Snippet     string `json:"snippet"`
			DisplayURL  string `json:"display_url"`
			PublishedAt string `json:"published_at"`
		} `json:"results"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("expected Jina Search results, got %d: %s (%v)", rec.Code, rec.Body, err)
	}
	if response.Provider != jinaSearchProvider || response.Query != "tiếng Việt/Go" || len(response.Results) != 1 {
		t.Fatalf("unexpected result envelope: %+v", response)
	}
	result := response.Results[0]
	if result.Snippet != "Tin Go" || result.DisplayURL != "example.org/go" || result.PublishedAt != "2026-12-22" {
		t.Errorf("unexpected result: %+v", result)
	}
}

func TestHandleSearch_JinaDiagnosticAndEmptyData(t *testing.T) {
	const key = "jina-synthetic"
	for _, fixture := range []struct {
		name, body, diagnostic string
		status                 int
		total                  string
	}{
		{"plain payment error", "Payment required\n" + key, "Payment required [redacted]", 402, ""},
		{"structured payment error", `{"message":"Payment required jina-synthetic","account":"private fixture field"}`, "Payment required [redacted]", 402, ""},
		{"html payment error", "<html>private fixture field</html>", "", 402, ""},
		{"object data", `{"data":{}}`, "", 200, "null"},
		{"scalar data", `{"data":true}`, "", 200, "null"},
		{"null data", `{"data":null}`, "", 200, "null"},
		{"missing data", `{}`, "", 200, "null"},
		{"empty array", `{"data":[]}`, "", 200, "0"},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(fixture.status)
				_, _ = io.WriteString(w, fixture.body)
			}))
			defer upstream.Close()
			req := httptest.NewRequest(http.MethodPost, "/v1/search", nil)
			rec := httptest.NewRecorder()
			if failure := tryJinaSearch(rec, req, upstream.Client(), []byte(`{"query":"fixture"}`), upstream.URL, key); failure != nil {
				failure.write(rec)
			}
			if rec.Code != fixture.status {
				t.Fatalf("got status %d, want %d", rec.Code, fixture.status)
			}
			if fixture.status == http.StatusPaymentRequired {
				want := "Jina Search returned 402"
				if fixture.diagnostic != "" {
					want += ": " + fixture.diagnostic
				}
				if !strings.Contains(rec.Body.String(), want) || strings.Contains(rec.Body.String(), key) ||
					strings.Contains(rec.Body.String(), "private fixture field") {
					t.Error("expected only the sanitized diagnostic")
				}
				return
			}
			var result struct {
				Results jsontext.Value `json:"results"`
				Metrics struct {
					Total jsontext.Value `json:"total_results_available"`
				} `json:"metrics"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
				t.Fatal(err)
			}
			if string(result.Results) != "[]" || string(result.Metrics.Total) != fixture.total {
				t.Errorf("expected empty results and total %s, got %s and %s", fixture.total, result.Results, result.Metrics.Total)
			}
		})
	}
}
