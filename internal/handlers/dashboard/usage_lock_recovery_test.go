package dashboard

import (
	"strings"
	"testing"

	"9router/proxy/internal/models"
)

func TestRelease061QuotaObservationKeepsNewerLock(t *testing.T) {
	repo, cleanup := setupSettingsTestDB(t)
	defer cleanup()
	h := &DashboardHandler{Repo: repo}
	const start = `{"errorCode":429,"rateLimitedUntil":"2030-01-01T00:00:00Z","modelLock_fixture":"2030-01-01T00:00:00Z","testStatus":"unavailable","other":"keep"}`
	const newer = `{"errorCode":429,"rateLimitedUntil":"2030-01-02T00:00:00Z","lastErrorAt":"2026-12-11T00:03:00Z"}`
	const auth = `{"errorCode":401,"rateLimitedUntil":"2030-01-01T00:00:00Z"}`
	quota := func(remaining float64) map[string]any {
		return map[string]any{"rolling": map[string]any{"remainingPercentage": remaining}}
	}
	for _, tc := range []struct {
		name, before, current string
		result                usageResult
		clear                 bool
	}{
		{"capacity", start, start, usageResult{quotas: quota(20)}, true},
		{"exhausted", start, start, usageResult{quotas: quota(0)}, false},
		{"ambiguous", start, start, usageResult{quotas: map[string]any{"rolling": map[string]any{}}}, false},
		{"soft failure", start, start, usageResult{quotas: quota(20), message: "usage unavailable"}, false},
		{"authorization", auth, auth, usageResult{quotas: quota(20)}, false},
		{"newer 429", start, newer, usageResult{quotas: quota(20)}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := repo.CreateProviderConnectionFull(t.Context(), tc.name, "opencode-go", "apikey", "Fixture", nil, tc.current); err != nil {
				t.Fatal(err)
			}
			h.applyUsageObservation(t.Context(), &models.ProviderConnection{ID: tc.name, Provider: "opencode-go", AuthType: "apikey", Data: tc.before}, nil, tc.result)
			got, err := repo.GetProviderConnectionByID(tc.name)
			if err != nil {
				t.Fatal(err)
			}
			if tc.clear {
				if got.Data == tc.current || !strings.Contains(got.Data, `"other":"keep"`) || strings.Contains(got.Data, "modelLock_") {
					t.Fatalf("old lock not released or unrelated state lost: %s", got.Data)
				}
			} else if got.Data != tc.current {
				t.Fatalf("changed lock without evidence: %s", got.Data)
			}
		})
	}
}
