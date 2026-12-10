package media

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"9router/proxy/internal/db"
	"9router/proxy/internal/handlerutil"
	"9router/proxy/internal/middleware"
	"9router/proxy/internal/models"
)

func TestSystemoneDirectUsage(t *testing.T) {
	for _, tc := range []struct {
		name, reply   string
		status        int
		probe, record bool
	}{
		{"reported", `{"answers":{"match":{"noul":0.9}},"usage":{"input_tokens":23,"output_tokens":4}}`, 200, false, true},
		{"reported zero", `{"answers":{},"usage":{"input_tokens":0,"output_tokens":0}}`, 200, false, true},
		{"missing", `{"answers":{}}`, 200, false, false},
		{"malformed", `{"usage":{"input_tokens":"23","output_tokens":4}}`, 200, false, false},
		{"partial", `{"usage":{"input_tokens":23}}`, 200, false, false},
		{"negative", `{"usage":{"input_tokens":-23,"output_tokens":4}}`, 200, false, false},
		{"failed", `{"usage":{"input_tokens":23,"output_tokens":4}}`, 400, false, false},
		{"probe", `{"usage":{"input_tokens":23,"output_tokens":4}}`, 200, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.reply))
			}))
			defer upstream.Close()
			database, err := db.OpenDatabase(filepath.Join(t.TempDir(), "fixture.sqlite"))
			if err != nil {
				t.Fatal(err)
			}
			defer database.Close()
			if err := db.EnsureCoreSchema(database); err != nil {
				t.Fatal(err)
			}
			repo := db.NewRepo(database)
			if err := repo.CreateProviderConnectionFull(t.Context(), "fixture-ocg", "opencode-go", "apikey", "fixture", nil,
				`{"baseUrl":"`+upstream.URL+`/v1/systemone","apiKey":"fixture-upstream"}`); err != nil {
				t.Fatal(err)
			}
			h := newTestMediaHandler(repo)
			client := models.APIKey{ID: "fixture-client-id", Key: "sk-test-client-fixture"}
			req := httptest.NewRequest("POST", "/v1/systemone",
				strings.NewReader(`{"model":"ocg/jev-1.14","state":"fixture","questions":{"match":{"type":"noul"}}}`))
			req.URL.Path = "/systemone" // chi strips the public route prefix
			ctx := context.WithValue(req.Context(), middleware.ApiKeyContextKey, &client)
			if tc.probe {
				ctx = handlerutil.WithProbeContext(ctx)
			}
			rec := httptest.NewRecorder()
			h.HandleSystemone(rec, req.WithContext(ctx))
			if rec.Code != tc.status || rec.Body.String() != tc.reply {
				t.Fatalf("response = %d %s", rec.Code, rec.Body.String())
			}
			history, err := repo.GetRecentUsageHistory(10)
			if err != nil {
				t.Fatal(err)
			}
			if !tc.record {
				if len(history) != 0 {
					t.Errorf("recorded an invalid/probe attempt: %v", history)
				}
				return
			}
			if len(history) != 1 {
				t.Fatalf("expected one row, got %d", len(history))
			}
			input, output := 23, 4
			if tc.name == "reported zero" {
				input, output = 0, 0
			}
			row := history[0]
			if row.PromptTokens != input || row.CompletionTokens != output || row.ConnectionID != "fixture-ocg" ||
				row.Provider != "opencode-go" || row.Model != "jev-1.14" || row.Endpoint != "/v1/systemone" ||
				row.APIKey != handlerutil.MaskAPIKey("fixture-upstream") {
				t.Errorf("incorrect history row: %+v", row)
			}
			var dailyRequests, dailyInput, dailyOutput int
			err = database.QueryRow(`SELECT json_extract(data, '$.totalRequests'),
				json_extract(data, '$.totalPromptTokens'), json_extract(data, '$.totalCompletionTokens') FROM usageDaily`).
				Scan(&dailyRequests, &dailyInput, &dailyOutput)
			if err != nil || dailyRequests != 1 || dailyInput != input || dailyOutput != output {
				t.Errorf("daily usage = %d/%d/%d, err=%v", dailyRequests, dailyInput, dailyOutput, err)
			}

			var key, keyID string
			err = database.QueryRow(`SELECT clientKey, json_extract(meta, '$.apiKeyId') FROM usageHistory`).Scan(&key, &keyID)
			if err != nil || key != handlerutil.MaskAPIKey(client.Key) || keyID != client.ID {
				t.Errorf("client attribution = %q, %q, %v", key, keyID, err)
			}
		})
	}
}
