package db

import (
	"context"
	"testing"
	"time"

	"9router/proxy/internal/analyticsrange"
)

func TestHeadroomUsageWindowAndIdempotence(t *testing.T) {
	database, cleanup := setupTestDB(t)
	defer cleanup()
	if err := EnsureCoreSchema(database); err != nil {
		t.Fatal(err)
	}
	repo := NewRepo(database)
	ctx := context.Background()
	now := time.Now()
	empty, err := repo.GetHeadroomUsage(ctx, analyticsrange.Resolve("24h", now))
	if err != nil || empty.Requests != 0 {
		t.Fatalf("empty: %+v, %v", empty, err)
	}
	for i := 0; i < 2; i++ {
		if err := repo.InsertHeadroomUsage(ctx, "same-request", 100, 60); err != nil {
			t.Fatal(err)
		}
	}
	if err := repo.InsertHeadroomUsage(ctx, "skipped", 100, 100); err != nil {
		t.Fatal(err)
	}
	if _, err := database.Exec(`UPDATE headroomUsage SET timestamp = ? WHERE requestId = ?`, now.Add(-48*time.Hour).UTC().Format(time.RFC3339), "same-request"); err != nil {
		t.Fatal(err)
	}
	old, err := repo.GetHeadroomUsage(ctx, analyticsrange.Resolve("24h", now))
	if err != nil || old.Requests != 0 {
		t.Fatalf("bounded: %+v, %v", old, err)
	}
	all, err := repo.GetHeadroomUsage(ctx, analyticsrange.Resolve("all", now))
	if err != nil || all.Requests != 1 || all.BeforeTokens != 100 || all.AfterTokens != 60 || all.SavedTokens != 40 || all.ReductionPct != 40 {
		t.Fatalf("all: %+v, %v", all, err)
	}
}
