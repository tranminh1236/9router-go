package dashboard

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"9router/proxy/internal/auth"
	"9router/proxy/internal/db"
	"9router/proxy/internal/handlerutil"
	"9router/proxy/internal/models"
)

func TestRelease061LegacyKeyLifecycleRestore(t *testing.T) {
	for _, engine := range []string{"sqlite", "postgres"} {
		t.Run(engine, func(t *testing.T) {
			dsn := filepath.Join(t.TempDir(), "lifecycle.sqlite")
			if engine == "postgres" {
				dsn = os.Getenv("TEST_PG_RESTORE_DSN")
				if dsn == "" {
					t.Skip("set TEST_PG_RESTORE_DSN to a disposable PostgreSQL database")
				}
			}
			database, err := db.OpenDatabase(dsn)
			if err != nil {
				t.Fatal(err)
			}
			defer database.Close()
			if err := db.EnsureCoreSchema(database); err != nil {
				t.Fatal(err)
			}
			ctx := t.Context()
			repo := db.NewRepo(database)
			authTestEnv(t)

			const removed, sibling, changed, untouched = "lifecycle-a", "lifecycle-b", "lifecycle-c", "lifecycle-d"
			const a, b = "fixture-first-a-2468", "fixture-second-b-2468"
			const c, nextC = "fixture-third-c-3579", "renewed-third-c-4680"
			const d, revivedA = "fixture-fourth-d-5801", "renewed-first-a-6912"
			const newCollider, e = "lifecycle-e", "fixture-fifth-e-5801"
			for id, key := range map[string]string{removed: a, sibling: b, changed: c, untouched: d} {
				if err := repo.CreateApiKey(id, key, "Fixture", ""); err != nil {
					t.Fatal(err)
				}
			}
			now := time.Now()
			old := now.AddDate(0, 0, -45).UTC().Format(time.RFC3339)
			recent := now.UTC().Format(time.RFC3339)
			mask := handlerutil.MaskAPIKey(a)
			const insert = `INSERT INTO usageHistory(timestamp, clientKeyId, clientKey, apiKey, promptTokens, cost)
				VALUES (?, ?, ?, ?, ?, ?)`
			for _, date := range []string{old, recent} {
				add := func(id, client, raw string, tokens int, cost float64) {
					t.Helper()
					if _, err := database.Exec(insert, date, id, client, raw, tokens, cost); err != nil {
						t.Fatal(err)
					}
				}
				add("", mask, "", 40, 2)
				add(sibling, mask, "", 3, 0.25)
				add("", "", b, 5, 0.5)
				add("", "", a, 7, 0.75)
				add("", handlerutil.MaskAPIKey(c), "", 11, 1)
				add("", handlerutil.MaskAPIKey(d), "", 13, 1.25)
			}
			if result, err := repo.PruneUsageHistory(ctx, 30*24*time.Hour); err != nil || result.Rows != 6 {
				t.Fatalf("first prune = %+v, %v", result, err)
			}

			server := httptest.NewServer(setupTestRouter(repo))
			defer server.Close()
			request := func(method, path string, payload any, want int) {
				t.Helper()
				body, err := json.Marshal(payload)
				if err != nil {
					t.Fatal(err)
				}
				req, err := http.NewRequestWithContext(ctx, method, server.URL+path, bytes.NewReader(body))
				if err != nil {
					t.Fatal(err)
				}
				req.Header.Set(cliTokenHeader, auth.CLIToken())
				req.Header.Set("Content-Type", "application/json")
				resp, err := server.Client().Do(req)
				if err != nil {
					t.Fatal(err)
				}
				defer resp.Body.Close()
				if resp.StatusCode != want {
					data, _ := io.ReadAll(resp.Body)
					t.Fatalf("%s %s = %d, want %d: %s", method, path, resp.StatusCode, want, data)
				}
			}
			key := func(id, secret string) map[string]any {
				return map[string]any{"id": id, "key": secret, "isActive": true}
			}
			payload := func(keys ...map[string]any) map[string]any { return map[string]any{"apiKeys": keys} }
			check := func(r *db.Repo, raw string, tokens, usd float64) {
				t.Helper()
				for axis, expected := range map[string]float64{"tokens": tokens, "usd": usd} {
					got, _, err := r.MeasureNodeKeyLimit(ctx, raw, models.APIKeyUsageLimit{Type: axis, Reset: "never"}, now)
					if err != nil || got != expected {
						t.Errorf("%s %s = %v, want %v, error %v", raw, axis, got, expected, err)
					}
				}
			}
			const restore = "/api/settings/database"
			replacement := payload(key(sibling, b), key(changed, nextC), key(untouched, d), key(newCollider, e))
			request(http.MethodPost, restore+"?dryRun=true", replacement, http.StatusOK)
			request(http.MethodPost, restore, payload(key(sibling, b), key(changed, b)), http.StatusBadRequest)
			row, err := repo.GetApiKeyByID(removed)
			if err != nil || row == nil || row.Key != a {
				t.Fatalf("dry run or failed import changed original key: %v", err)
			}
			check(repo, a, 14, 1.5)
			check(repo, b, 16, 1.5)
			check(repo, c, 22, 2)
			check(repo, d, 26, 2.5)
			var attributed int
			if err := database.QueryRow(`SELECT COUNT(*) FROM usageHistory WHERE clientKeyId IN (?,?)`, removed, changed).
				Scan(&attributed); err != nil || attributed != 0 {
				t.Fatalf("dry run or failed import moved %d ledger rows: %v", attributed, err)
			}

			// The restore retires A and replaces C while usage from requests
			// that were authenticated earlier can still reach the ledger.
			var writers sync.WaitGroup
			writers.Go(func() {
				if err := repo.WriteUsageBundle(db.UsageBundleWrite{ClientKey: mask, ClientKeyID: removed, PromptTokens: 2, Cost: 0.125}); err != nil {
					t.Error(err)
				}
			})
			request(http.MethodPost, restore, replacement, http.StatusOK)
			writers.Wait()
			row, err = repo.GetApiKeyByID(removed)
			if err != nil || row != nil {
				t.Fatalf("restore did not remove omitted key: %v", err)
			}
			check(repo, b, 16, 1.5)
			check(repo, nextC, 22, 2)
			check(repo, d, 26, 2.5)
			check(repo, e, 0, 0)
			// A late completion still carries A's original authenticated ID.
			if err := repo.WriteUsageBundle(db.UsageBundleWrite{ClientKey: mask, ClientKeyID: removed, PromptTokens: 4, Cost: 0.375}); err != nil {
				t.Fatal(err)
			}

			request(http.MethodDelete, "/api/keys/"+sibling, nil, http.StatusOK)
			request(http.MethodPost, restore, payload(key(sibling, b), key(removed, revivedA), key(changed, nextC), key(untouched, d)), http.StatusOK)
			check(repo, b, 16, 1.5)
			check(repo, revivedA, 20, 2)
			check(repo, nextC, 22, 2)
			check(repo, d, 26, 2.5)
			var ambiguousRows int
			if err := database.QueryRow(`SELECT COUNT(*) FROM usageHistory WHERE clientKey = ? AND clientKeyId = ''`, mask).
				Scan(&ambiguousRows); err != nil || ambiguousRows != 1 {
				t.Fatalf("ambiguous retained rows = %d, want 1: %v", ambiguousRows, err)
			}
			if engine == "sqlite" {
				snapshot := filepath.Join(t.TempDir(), "lifecycle-snapshot.sqlite")
				if _, err := database.Exec("VACUUM INTO ?", snapshot); err != nil {
					t.Fatal(err)
				}
				copy, err := db.OpenDatabase(snapshot)
				if err != nil {
					t.Fatal(err)
				}
				defer copy.Close()
				check(db.NewRepo(copy), b, 16, 1.5)
				check(db.NewRepo(copy), revivedA, 20, 2)
			}
		})
	}
}
