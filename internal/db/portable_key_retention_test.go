package db

import (
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"9router/proxy/internal/handlerutil"
	"9router/proxy/internal/models"
)

func TestRelease061PortableLifetimeRetention(t *testing.T) {
	for _, engine := range []string{"sqlite", "postgres"} {
		t.Run(engine, func(t *testing.T) {
			var repo *Repo
			if engine == "postgres" {
				repo = pgProbeRepo(t)
			} else {
				repo = openEphemeralSchemaDB(t)
			}
			now := time.Now()
			key := "synthetic-review-retention"
			mask := handlerutil.MaskAPIKey(key)
			ctx := t.Context()
			defer pgProbeCleanup(t, repo,
				`DELETE FROM usageHistory WHERE apiKey = 'synthetic-review-retention'`,
				fmt.Sprintf("DELETE FROM portableKeySpendCarryover WHERE apiKeyDigest = '%s'", portableUsageDigest(key)))
			const insert = "INSERT INTO usageHistory (timestamp, clientKey, apiKey, promptTokens, completionTokens, cost) VALUES (?, ?, ?, ?, ?, ?)"
			old := now.AddDate(0, 0, -45).UTC().Format(time.RFC3339)
			today := now.UTC().Format(time.RFC3339)
			mustExec(t, repo.db, insert, old, mask, key, 5, 4, 1.25)
			mustExec(t, repo.db, insert, old, mask, key, 0, 0, 0.000000007)
			mustExec(t, repo.db, insert, today, mask, key, 2, 1, 0.15)
			check := func(r *Repo) error {
				for _, axis := range []struct {
					kind string
					want float64
				}{{"tokens", 12}, {"usd", 1.400000007}} {
					used, reset, err := r.MeasureNodeKeyLimit(ctx, key, models.APIKeyUsageLimit{Type: axis.kind, Reset: "never"}, now)
					if err != nil || reset != nil || used != axis.want {
						return fmt.Errorf("%s spend = %.12f, want %.12f, reset %v, err %v", axis.kind, used, axis.want, reset, err)
					}
				}
				return nil
			}
			if err := check(repo); err != nil {
				t.Fatal(err)
			}
			watchA, err := repo.ledgerWatchedKeys(ctx)
			if err != nil {
				t.Fatal(err)
			}
			watchB, err := repo.ledgerWatchedKeys(ctx)
			if err != nil {
				t.Fatal(err)
			}
			chunk, err := repo.readLedgerChunk(ctx, 0, ledgerCutoff(30*24*time.Hour))
			if err != nil || len(chunk) != 2 {
				t.Fatalf("selected %d rows, err %v", len(chunk), err)
			}
			start := make(chan struct{})
			var wg sync.WaitGroup
			wg.Go(func() {
				<-start
				if _, err := repo.deleteLedgerChunk(ctx, chunk, watchA); err != nil {
					t.Error(err)
				}
			})
			wg.Go(func() {
				<-start
				if _, err := repo.deleteLedgerChunk(ctx, chunk, watchB); err != nil {
					t.Error(err)
				}
			})
			wg.Go(func() {
				<-start
				for range 10 {
					if err := check(repo); err != nil {
						t.Error(err)
						return
					}
				}
			})
			close(start)
			wg.Wait()
			if err := check(repo); err != nil {
				t.Fatal(err)
			}
			pruned, err := repo.PruneUsageHistory(ctx, 30*24*time.Hour)
			if err != nil || pruned.Rows != 0 {
				t.Fatalf("repeated retention %+v %v", pruned, err)
			}
			used, _, err := repo.MeasureNodeKeyLimit(ctx, key, models.APIKeyUsageLimit{Type: "tokens", Reset: "daily"}, now)
			if err != nil || used != 3 {
				t.Fatalf("expired rows entered daily quota: %v %v", used, err)
			}
			if engine == "sqlite" {
				path := filepath.Join(t.TempDir(), "portable-lifetime.sqlite")
				mustExec(t, repo.db, "VACUUM INTO '"+strings.ReplaceAll(path, "'", "''")+"'")
				restored, err := OpenDatabase(path)
				if err != nil {
					t.Fatal(err)
				}
				defer restored.Close()
				if err := check(NewRepo(restored)); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}
