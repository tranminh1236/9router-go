package db

import (
	"path/filepath"
	"sync"
	"testing"
	"time"

	"9router/proxy/internal/handlerutil"
	"9router/proxy/internal/models"
)

func TestRelease061PortableLifetimeRotation(t *testing.T) {
	for _, engine := range []string{"sqlite", "postgres"} {
		t.Run(engine, func(t *testing.T) {
			var repo *Repo
			if engine == "postgres" {
				repo = pgProbeRepo(t)
			} else {
				repo = openEphemeralSchemaDB(t)
			}
			const a, b, c = "pgprobe-rotation-a", "pgprobe-rotation-b", "pgprobe-rotation-c"
			const first, second, third = "fixture-a-secret-2468", "fixture-next-secret-1357", "fixture-final-secret-5678"
			const sibling, collision = "fixture-b-secret-3579", "fixture-a-collision-2468"
			mask := handlerutil.MaskAPIKey(first)
			ctx := t.Context()
			now := time.Now()
			old := now.AddDate(0, 0, -45).UTC().Format(time.RFC3339)
			stamp := now.UTC().Format(time.RFC3339)
			defer pgProbeCleanup(t, repo,
				"DELETE FROM usageHistory WHERE clientKeyId IN ('"+a+"','"+b+"','"+c+"') OR model = 'pgprobe-rotation'",
				"DELETE FROM apiKeys WHERE id IN ('"+a+"','"+b+"','"+c+"')",
				"DELETE FROM portableKeySpendCarryover WHERE clientKeyDigest IN ('id:"+a+"','id:"+b+"','id:"+c+"','retired-mask:"+portableUsageDigest(mask)+"','retired-mask:"+portableUsageDigest(handlerutil.MaskAPIKey(second))+"','"+portableUsageDigest(mask)+"') OR apiKeyDigest = '"+portableUsageDigest(first)+"'",
			)
			seedProbeKey(t, repo, a, first)
			seedProbeKey(t, repo, b, sibling)
			add := func(date, id, client, key string, tokens int, usd float64) {
				t.Helper()
				mustExec(t, repo.db, `INSERT INTO usageHistory
					(timestamp, model, clientKeyId, clientKey, apiKey, promptTokens, cost)
					VALUES (?, 'pgprobe-rotation', ?, ?, ?, ?, ?)`, date, id, client, key, tokens, usd)
			}
			check := func(r *Repo, key string, wantTokens, wantUSD float64) {
				t.Helper()
				for _, axis := range []struct {
					kind string
					want float64
				}{{"tokens", wantTokens}, {"usd", wantUSD}} {
					got, _, err := r.MeasureNodeKeyLimit(ctx, key, models.APIKeyUsageLimit{Type: axis.kind, Reset: "never"}, now)
					if err != nil || got != axis.want {
						t.Errorf("%s %s = %v, want %v, error %v", key, axis.kind, got, axis.want, err)
					}
				}
			}
			add(old, "", "", first, 4, 0.25)
			add(stamp, "", mask, first, 2, 0.125)
			add(old, a, mask, "", 3, 0.5)
			add(stamp, b, handlerutil.MaskAPIKey(sibling), first, 9, 1.5)
			check(repo, first, 9, 0.875)
			prune := func() error {
				_, err := repo.PruneUsageHistory(ctx, 30*24*time.Hour)
				return err
			}
			start := make(chan struct{})
			var wg sync.WaitGroup
			wg.Go(func() {
				<-start
				if err := prune(); err != nil {
					t.Error(err)
				}
			})
			wg.Go(func() {
				<-start
				if err := repo.RotateApiKeySecret(a, second, handlerutil.MaskAPIKey(second)); err != nil {
					t.Error(err)
				}
			})
			wg.Go(func() {
				<-start
				// This was authenticated before the rotation. Its async
				// usage writer may commit on either side of the cutover.
				if err := repo.WriteUsageBundle(UsageBundleWrite{
					Model: "pgprobe-rotation", ClientKey: mask, ClientKeyID: a, PromptTokens: 7, Cost: 1,
				}); err != nil {
					t.Error(err)
				}
			})
			close(start)
			wg.Wait()
			check(repo, second, 16, 1.875)
			check(repo, sibling, 9, 1.5)

			if err := repo.RotateApiKeySecret(a, third, handlerutil.MaskAPIKey(third)); err != nil {
				t.Fatal(err)
			}
			check(repo, third, 16, 1.875)
			check(repo, sibling, 9, 1.5)

			// The old mask is insufficient to claim later writes to the
			// mask, even if it now belongs to another account.
			seedProbeKey(t, repo, c, collision)
			add(old, "", mask, "", 32, 2)
			if err := prune(); err != nil {
				t.Fatal(err)
			}
			check(repo, collision, 0, 0)
			check(repo, third, 16, 1.875)
			if engine == "sqlite" {
				path := filepath.Join(t.TempDir(), "rotation.sqlite")
				mustExec(t, repo.db, "VACUUM INTO ?", path)
				restored, err := OpenDatabase(path)
				if err != nil {
					t.Fatal(err)
				}
				defer restored.Close()
				check(NewRepo(restored), third, 16, 1.875)
				check(NewRepo(restored), sibling, 9, 1.5)
			}
		})
	}
}

func TestRelease061PortableRotationSkipsAmbiguousMask(t *testing.T) {
	repo := openEphemeralSchemaDB(t)
	const first, second, replacement = "fixture-first-2468", "fixture-other-2468", "fixture-renewed-1357"
	seedProbeKey(t, repo, "first", first)
	seedProbeKey(t, repo, "second", second)
	mask := handlerutil.MaskAPIKey(first)
	now := time.Now()
	old := now.AddDate(0, 0, -45).UTC().Format(time.RFC3339)
	mustExec(t, repo.db, `INSERT INTO usageHistory(timestamp, clientKey, apiKey, promptTokens, cost)
		VALUES (?, ?, NULL, 40, 2), (?, NULL, ?, 7, 0.5)`, old, mask, old, first)
	if _, err := repo.PruneUsageHistory(t.Context(), 30*24*time.Hour); err != nil {
		t.Fatal(err)
	}
	if err := repo.RotateApiKeySecret("first", replacement, handlerutil.MaskAPIKey(replacement)); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		key, axis string
		want      float64
	}{{replacement, "tokens", 7}, {replacement, "usd", 0.5}, {second, "tokens", 0}, {second, "usd", 0}} {
		got, _, err := repo.MeasureNodeKeyLimit(t.Context(), tc.key, models.APIKeyUsageLimit{Type: tc.axis, Reset: "never"}, now)
		if err != nil || got != tc.want {
			t.Errorf("%s %s = %v, want %v, error %v", tc.key, tc.axis, got, tc.want, err)
		}
	}
}
