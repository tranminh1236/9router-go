package dashboard

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"9router/proxy/internal/models"
	"9router/proxy/internal/providers"
)

func TestDesearchBalanceProbe(t *testing.T) {
	for _, status := range []int{200, 403, 503, 302} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			calls := make(chan struct{}, 8)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls <- struct{}{}
				if r.URL.Path != "/desearch/balance" || r.Method != "GET" ||
					r.Header.Get("Authorization") != "fixture-balance-key" {
					t.Error("unexpected balance request")
				}
				if status == 302 {
					w.Header().Set("Location", "/unwanted")
				}
				w.WriteHeader(status)
			}))
			defer server.Close()
			cfg := providers.KnownProviders["desearch"]
			old := cfg
			cfg.ValidateURL = server.URL + "/desearch/balance"
			providers.KnownProviders["desearch"] = cfg
			t.Cleanup(func() { providers.KnownProviders["desearch"] = old })

			h := &DashboardHandler{}
			r := httptest.NewRequest("POST", "/api/providers/validate", strings.NewReader(`{"provider":"desearch","apiKey":"fixture-balance-key"}`))
			r = r.WithContext(withProbeClient(r.Context(), server.Client()))
			out := httptest.NewRecorder()
			h.HandleValidateProvider(out, r)
			want := status == 200
			if out.Code != 200 || strings.Contains(out.Body.String(), `"valid":true`) != want || len(calls) != 1 {
				t.Fatalf("validate status %d, body %s, calls %d", out.Code, out.Body, len(calls))
			}
			<-calls
			saved := h.probeAPIKeyConnection(context.Background(), &models.ProviderConnection{Provider: "desearch", AuthType: "apikey"},
				connectionProbeData{APIKey: "fixture-balance-key", ProviderSpecificData: map[string]any{"baseUrl": "https://unused.invalid"}}, nil, server.Client())
			if saved.valid != want || len(calls) != 1 {
				t.Fatalf("saved valid %t, calls %d", saved.valid, len(calls))
			}
		})
	}
}
