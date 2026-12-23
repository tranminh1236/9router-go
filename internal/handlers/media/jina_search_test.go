package media

import (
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
