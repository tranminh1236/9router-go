package dashboard

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"9router/proxy/internal/handlers/chat"
)

func TestRelease061MiniMaxConnectionEditFencesOldCatalog(t *testing.T) {
	for _, change := range []string{"credential", "url", "delete"} {
		t.Run(change, func(t *testing.T) {
			repo, cleanup := setupTestDB(t)
			defer cleanup()
			var calls atomic.Int64
			started, release := make(chan struct{}), make(chan struct{})
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				id := "old-model"
				if r.Header.Get("Authorization") == "Bearer replacement" || r.Header.Get("x-api-key") == "replacement" ||
					strings.HasPrefix(r.URL.Path, "/new/") {
					id = "new-model"
				} else if strings.Contains(r.Header.Get("Authorization"), "fixture-a") && calls.Add(1) == 1 {
					close(started)
					select {
					case <-release:
					case <-r.Context().Done():
					}
				}
				fmt.Fprintf(w, `{"data":[{"id":%q}]}`, id)
			}))
			defer server.Close()
			h := NewDashboardHandler(repo)
			h.ChatH = &chat.ChatHandler{Client: server.Client()}
			a, b := "minimax-edit-"+change, "minimax-edit-sibling-"+change
			for id, key := range map[string]string{a: "fixture-a", b: "fixture-b"} {
				if err := repo.CreateProviderConnectionFull(t.Context(), id, "minimax", "apikey", "Fixture", nil,
					fmt.Sprintf(`{"apiKey":%q,"baseUrl":%q}`, key, server.URL)); err != nil {
					t.Fatal(err)
				}
			}
			get := func(id string) []chat.LiveModel {
				conn, err := repo.GetProviderConnectionByID(id)
				if err != nil || conn == nil {
					t.Errorf("lookup %s: %v", id, err)
					return nil
				}
				return h.ChatH.MiniMaxConnectionModels(t.Context(), conn)
			}
			has := func(models []chat.LiveModel, id string) bool {
				return slices.ContainsFunc(models, func(m chat.LiveModel) bool { return m.ID == id })
			}
			if !has(get(b), "old-model") {
				t.Fatal("sibling discovery failed")
			}
			result := make(chan []chat.LiveModel, 1)
			go func() { result <- get(a) }()
			<-started
			method, body := http.MethodPut, `{"apiKey":"replacement"}`
			switch change {
			case "url":
				body = fmt.Sprintf(`{"data":{"baseUrl":%q}}`, server.URL+"/new")
			case "delete":
				method, body = http.MethodDelete, ""
			}
			rec := httptest.NewRecorder()
			setupTestRouterWith(repo, h).ServeHTTP(rec, httptest.NewRequest(method, "/api/connections/"+a, strings.NewReader(body)))
			close(release)
			if rec.Code != http.StatusOK {
				t.Fatalf("connection %s: %d %s", change, rec.Code, rec.Body.String())
			}
			if got := <-result; len(got) != 0 {
				t.Errorf("invalidated flight delivered %v", got)
			}
			if change != "delete" && !has(get(a), "new-model") {
				t.Errorf("updated connection did not discover its own catalog")
			}
			if !has(get(b), "old-model") {
				t.Errorf("sibling catalog changed")
			}
		})
	}
}
