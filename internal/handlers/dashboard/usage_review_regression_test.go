package dashboard

import (
	"context"
	json "encoding/json/v2"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"9router/proxy/internal/codexquota"
	"9router/proxy/internal/proxy/oauth"
)

func TestRelease061UsageObservationAfterRefresh(t *testing.T) {
	for _, scenario := range []string{"refresh", "concurrent error", "spark blocked", "spark unmeasured", "spark recovered", "spark account lock", "concurrent model lock", "legacy spark blocked", "legacy unknown", "legacy recovered", "legacy concurrent error"} {
		t.Run(scenario, func(t *testing.T) {
			repo, cleanup := setupTestDB(t)
			defer cleanup()
			const id = "fixture-review-codex"
			original := map[string]any{
				"accessToken": "old-fixture", "refreshToken": "grant-fixture", "errorCode": 429,
				"providerSpecificData": map[string]any{"chatgptPlanType": "free"},
				"modelLock_gpt-5.4":    "2030-01-01T00:00:00Z",
			}
			switch scenario {
			case "spark blocked", "spark unmeasured", "spark recovered", "spark account lock", "concurrent model lock":
				original["modelLock_gpt-5.3-codex-spark"] = "2030-01-01T00:00:00Z"
				original["rateLimitedUntil"] = "2030-01-01T00:00:00Z"
				original["lastError"] = map[string]any{"status": 429, "model": "gpt-5.4"}
			case "legacy spark blocked", "legacy unknown", "legacy recovered", "legacy concurrent error":
				original["rateLimitedUntil"] = "2030-01-01T00:00:00Z"
			}
			if scenario == "spark account lock" {
				original["lastError"] = map[string]any{"status": 429, "model": "gpt-5.3-codex-spark"}
			}
			raw, _ := json.Marshal(original)
			for _, conn := range []string{id, "fixture-sibling"} {
				if err := repo.CreateProviderConnectionFull(t.Context(), conn, "codex", "oauth", "Fixture", nil, string(raw)); err != nil {
					t.Fatal(err)
				}
			}
			registerStubRefresher(t, "codex", func(_ context.Context, p *oauth.Params) (*oauth.TokenResult, error) {
				if p.RefreshToken != "grant-fixture" {
					t.Error("unexpected refresh grant")
				}
				return &oauth.TokenResult{AccessToken: "new-fixture", RefreshToken: "next-fixture", ExpiresIn: 3600}, nil
			})
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/subscription" {
					w.WriteHeader(http.StatusNotFound)
					return
				}
				if r.Header.Get("Authorization") != "Bearer new-fixture" {
					w.WriteHeader(http.StatusUnauthorized)
					return
				}
				if scenario == "concurrent error" || scenario == "legacy concurrent error" {
					if err := repo.RecordConnectionError(r.Context(), id, 503, "fixture newer failure", 2); err != nil {
						t.Error(err)
					}
				}
				if scenario == "concurrent model lock" {
					if err := repo.LockConnectionModel(r.Context(), id, "gpt-5.3-codex-spark", 3600, 3); err != nil {
						t.Error(err)
					}
				}
				extra := ""
				switch scenario {
				case "spark blocked", "spark account lock", "legacy spark blocked":
					extra = `,"additional_rate_limits":[{"limit_name":"Spark","metered_feature":"codex_spark","rate_limit":{"limit_reached":true}}]`
				case "spark unmeasured":
					extra = `,"additional_rate_limits":[{"limit_name":"Spark","metered_feature":"codex_spark","rate_limit":{"limit_reached":false,"primary_window":{"reset_at":1900000000}}}]`
				case "spark recovered", "concurrent model lock", "legacy recovered", "legacy concurrent error":
					extra = `,"additional_rate_limits":[{"limit_name":"Spark","metered_feature":"codex_spark","rate_limit":{"limit_reached":false,"primary_window":{"used_percent":15,"reset_at":1900000000}}}]`
				}
				if scenario == "legacy recovered" || scenario == "legacy concurrent error" {
					extra += `,"code_review_rate_limit":{"limit_reached":false,"primary_window":{"used_percent":20,"reset_at":1900000000}}`
				}
				fmt.Fprint(w, `{"plan_type":"plus","rate_limit":{"limit_reached":false,"primary_window":{"used_percent":10,"reset_at":1900000000}}`+extra+"}")
			}))
			defer server.Close()
			oldUsage, oldSubscription := codexquota.UsageURL, codexquota.SubscriptionURL
			codexquota.UsageURL, codexquota.SubscriptionURL = server.URL+"/usage", server.URL+"/subscription"
			defer func() { codexquota.UsageURL, codexquota.SubscriptionURL = oldUsage, oldSubscription }()
			w := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodGet, "/api/usage/"+id, nil)
			setupTestRouterWith(repo, NewDashboardHandler(repo)).ServeHTTP(w, req)
			if w.Code != 200 {
				t.Fatalf("usage response status %d", w.Code)
			}
			conn, err := repo.GetProviderConnectionByID(id)
			if err != nil {
				t.Fatal(err)
			}
			var got map[string]any
			if err := json.Unmarshal([]byte(conn.Data), &got); err != nil {
				t.Fatal(err)
			}
			psd, _ := got["providerSpecificData"].(map[string]any)
			if psd["chatgptPlanType"] != "plus" || got["accessToken"] != "new-fixture" || got["refreshToken"] != "next-fixture" {
				t.Fatal("refreshed credentials or observed plan were not persisted")
			}
			switch scenario {
			case "concurrent error", "legacy concurrent error":
				last, _ := got["lastError"].(map[string]any)
				if last["status"] != float64(503) || got["modelLock_gpt-5.4"] == nil ||
					(scenario == "legacy concurrent error" && got["rateLimitedUntil"] == nil) {
					t.Fatal("new 503 or unmatched lock was changed")
				}
			default:
				wantSpark := scenario == "spark blocked" || scenario == "spark unmeasured" || scenario == "spark account lock" || scenario == "concurrent model lock"
				if got["modelLock_gpt-5.4"] != nil || (got["modelLock_gpt-5.3-codex-spark"] != nil) != wantSpark ||
					(got["rateLimitedUntil"] != nil) != (scenario == "spark account lock" || scenario == "legacy spark blocked" || scenario == "legacy unknown") {
					t.Fatal("incorrect model or account lock scope")
				}
			}
			sibling, err := repo.GetProviderConnectionByID("fixture-sibling")
			if err != nil || sibling == nil || sibling.Data != string(raw) {
				t.Fatal("sibling account was modified")
			}
		})
	}
}
