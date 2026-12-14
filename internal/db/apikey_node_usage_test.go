package db

import (
	"math"
	"path/filepath"
	"testing"
	"time"

	"9router/proxy/internal/models"
)

func TestRelease061PortableKeyLimitsDatabase(t *testing.T) {
	t.Run("sqlite", func(t *testing.T) {
		database, err := OpenDatabase(filepath.Join(t.TempDir(), "fixture.sqlite"))
		if err != nil {
			t.Fatal(err)
		}
		defer database.Close()
		if err := EnsureCoreSchema(database); err != nil {
			t.Fatal(err)
		}
		checkPortableKeyLimit(t, NewRepo(database))
	})
	t.Run("postgres", func(t *testing.T) { checkPortableKeyLimit(t, pgProbeRepo(t)) })
}

func checkPortableKeyLimit(t *testing.T, repo *Repo) {
	const id, raw = "pgprobe-node061-key", "synthetic-node061-budget"
	defer pgProbeCleanup(t, repo, `DELETE FROM usageHistory WHERE apiKey = 'synthetic-node061-budget'`, `DELETE FROM apiKeys WHERE id = 'pgprobe-node061-key'`)
	note, expires := "fixture", "2030-01-01T00:00:00Z"
	limit := models.APIKeyUsageLimit{Type: "usd", Value: 0.125, Reset: "weekly"}
	if err := repo.CreateApiKeyWithLimits(t.Context(), CreateApiKeyParams{ID: id, Key: raw, Note: &note, ExpiresAt: &expires, UsageLimit: &limit}); err != nil {
		t.Fatal(err)
	}
	got, err := repo.GetApiKeyByID(id)
	if err != nil || got == nil || got.Note == nil || *got.Note != note || got.UsageLimit == nil || *got.UsageLimit != limit {
		t.Fatalf("portable key columns failed to round trip: %v", err)
	}
	const insert = `INSERT INTO usageHistory (timestamp, apiKey, promptTokens, completionTokens, cost) VALUES (?, ?, ?, ?, ?)`
	mustExec(t, repo.db, insert, "2026-12-06T16:59:59.999Z", raw, 50, 60, 0.99)
	mustExec(t, repo.db, insert, "2026-12-06T17:00:00.000Z", raw, 10, 20, 0.075)
	mustExec(t, repo.db, insert, "2026-12-08T17:00:00Z", raw, 1, 2, 0.05)
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.FixedZone("fixture", 7*60*60))
	used, reset, err := repo.MeasureNodeKeyLimit(t.Context(), raw, limit, now)
	if err != nil || math.Abs(used-0.125) > 1e-12 || reset == nil || reset.Format(time.RFC3339) != "2026-12-13T17:00:00Z" {
		t.Fatalf("weekly USD: got %f, %v, %v", used, reset, err)
	}
	used, reset, err = repo.MeasureNodeKeyLimit(t.Context(), raw, models.APIKeyUsageLimit{Type: "tokens", Value: 200, Reset: "never"}, now)
	if err != nil || used != 143 || reset != nil {
		t.Fatalf("total tokens: got %f, %v, %v", used, reset, err)
	}
}
