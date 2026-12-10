package dashboard

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"testing"
)

func TestOpenCodeGoQuotaDashboard(t *testing.T) {
	fixture, err := os.ReadFile("../../../docs/parity/harness/fixtures/v0.5.131/opencode-go-usage.json")
	if err != nil {
		t.Fatal(err)
	}
	var rows []struct {
		Name     string
		Key      string
		Status   int
		Body     json.RawMessage
		Expected map[string]any
	}
	if err := json.Unmarshal(fixture, &rows); err != nil {
		t.Fatal(err)
	}

	fastQuotaGate(t)
	repo, cleanup := setupTestDB(t)
	t.Cleanup(cleanup)
	router := setupTestRouter(repo)
	if openCodeGoUsageURL != "https://opencode.ai/inference/go/v1/usage" {
		t.Fatalf("registry usage URL = %s", openCodeGoUsageURL)
	}
	for _, row := range rows {
		t.Run(row.Name, func(t *testing.T) {
			calls := make(chan string, 10)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls <- strings.Join([]string{r.Method, r.URL.RequestURI(), r.Header.Get("Authorization"), r.Header.Get("Accept")}, "|")
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(row.Status)
				_, _ = w.Write(row.Body)
			}))
			t.Cleanup(server.Close)
			previous := openCodeGoUsageURL
			openCodeGoUsageURL = server.URL + "/inference/go/v1/usage"
			t.Cleanup(func() { openCodeGoUsageURL = previous })

			data, err := json.Marshal(map[string]string{"apiKey": row.Key, "baseUrl": "http://127.0.0.1:1/v1/chat/completions"})
			if err != nil {
				t.Fatal(err)
			}
			if err := repo.CreateProviderConnectionFull(context.Background(), row.Name, "opencode-go", "apikey", row.Name, nil, string(data)); err != nil {
				t.Fatal(err)
			}
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/usage/"+row.Name, nil))
			var got map[string]any
			if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
				t.Fatal(err)
			}
			if rec.Code != http.StatusOK || !reflect.DeepEqual(row.Expected, got) {
				t.Fatalf("HTTP %d, got %v, want %v", rec.Code, got, row.Expected)
			}
			key := strings.TrimSpace(row.Key)
			if key != "" {
				want := "GET|/inference/go/v1/usage|Bearer " + key + "|application/json"
				select {
				case got := <-calls:
					if got != want {
						t.Fatalf("request = %q, want %q", got, want)
					}
				default:
					t.Fatal("missing upstream call")
				}
			}
			if len(calls) != 0 {
				t.Fatalf("unexpected upstream calls: %d", len(calls))
			}
		})
	}
}
