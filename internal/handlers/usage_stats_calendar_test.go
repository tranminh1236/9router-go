package handlers

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"9router/proxy/internal/db"
)

func TestUsageStatsSparseCalendarWindow(t *testing.T) {
	database, cleanup := setupTestDB(t)
	defer cleanup()
	repo := db.NewRepo(database)
	now := time.Now()
	for _, row := range []struct {
		age  int
		data string
	}{
		{0, `{"byProvider":{"opencode-go":{"requests":1,"promptTokens":23,"completionTokens":4}}}`},
		{6, `{"byProvider":{"opencode-go":{"requests":1,"promptTokens":2,"completionTokens":1}}}`},
		{7, `{"byProvider":{"opencode-go":{"requests":1,"promptTokens":11,"completionTokens":3}}}`},
	} {
		if err := repo.UpsertUsageDaily(now.AddDate(0, 0, -row.age).Format("2006-01-02"), row.data); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		period   string
		expected [3]int64
	}{
		{"7d", [3]int64{2, 25, 5}},
		{"30d", [3]int64{3, 36, 8}},
		{"all", [3]int64{3, 36, 8}},
	} {
		t.Run(tc.period, func(t *testing.T) {
			rec := statsRequest(t, repo, tc.period)
			var reply UsageStatsResponse
			if err := json.Unmarshal(rec.Body.Bytes(), &reply); err != nil {
				t.Fatal(err)
			}
			actual := [3]int64{int64(reply.TotalRequests), reply.TotalPromptTokens, reply.TotalCompletionTokens}
			if rec.Code != http.StatusOK || actual != tc.expected {
				t.Fatalf("status=%d totals=%v want %v", rec.Code, actual, tc.expected)
			}
		})
	}
}

func TestUsageStatsMidnightMixedTimestampPrecision(t *testing.T) {
	database, cleanup := setupTestDB(t)
	defer cleanup()
	repo := db.NewRepo(database)
	d := time.Now()
	midnight := time.Date(d.Year(), d.Month(), d.Day(), 0, 0, 0, 0, d.Location()).UTC()
	for _, row := range []struct {
		timestamp, provider string
		prompt              int
	}{
		{midnight.Add(-time.Millisecond).Format("2006-01-02T15:04:05.000Z"), "groq", 11},
		{midnight.Format("2006-01-02T15:04:05.000Z"), "glm", 13},
		{midnight.Format(time.RFC3339), "codex", 19},
		{midnight.Add(time.Millisecond).Format("2006-01-02T15:04:05.000Z"), "opencode-go", 17},
	} {
		if _, err := database.Exec(`INSERT INTO usageHistory(timestamp, provider, model, promptTokens, completionTokens, cost, status)
			VALUES (?, ?, 'fixture', ?, 0, 0, 'ok')`, row.timestamp, row.provider, row.prompt); err != nil {
			t.Fatal(err)
		}
	}

	rec := statsRequest(t, repo, "today")
	var stats UsageStatsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &stats); err != nil {
		t.Fatal(err)
	}
	if rec.Code != http.StatusOK || stats.TotalRequests != 3 || stats.TotalPromptTokens != 49 ||
		len(stats.ByProvider) != 3 || stats.ByProvider["glm"].PromptTokens != 13 ||
		stats.ByProvider["codex"].PromptTokens != 19 || stats.ByProvider["opencode-go"].PromptTokens != 17 {
		t.Fatalf("midnight buckets for %s: %d %s", d.Location(), rec.Code, rec.Body)
	}
}
