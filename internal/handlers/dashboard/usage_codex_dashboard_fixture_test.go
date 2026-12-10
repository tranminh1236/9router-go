package dashboard

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"testing"

	"9router/proxy/internal/codexquota"
)

func TestCodexQuotaDashboardFixture(t *testing.T) {
	raw, err := os.ReadFile("../../../docs/parity/harness/fixtures/v0.5.131/codex-quota.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Upstream json.RawMessage
		Expected map[string]any
	}
	if err := json.Unmarshal(raw, &fixture); err != nil {
		t.Fatal(err)
	}
	withCodexUsageServer(t, 200, string(fixture.Upstream))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer server.Close()
	prev := codexquota.SubscriptionURL
	codexquota.SubscriptionURL = server.URL
	defer func() { codexquota.SubscriptionURL = prev }()
	fastQuotaGate(t)
	repo, cleanup := setupTestDB(t)
	t.Cleanup(cleanup)
	if err := repo.CreateProviderConnectionFull(t.Context(), "codex-quota-fixture", "codex", "oauth", "Codex", nil, `{"accessToken":"tok"}`); err != nil {
		t.Fatal(err)
	}
	out := httptest.NewRecorder()
	setupTestRouter(repo).ServeHTTP(out, httptest.NewRequest("GET", "/api/usage/codex-quota-fixture", nil))
	var got map[string]any
	if err := json.Unmarshal(out.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if out.Code != 200 || !reflect.DeepEqual(got, fixture.Expected) {
		t.Fatalf("HTTP %d, quota = %v, want %v", out.Code, got, fixture.Expected)
	}
}
