//go:build integration

package bootfx

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestUsageDetailsKeepsRollingDayBoundary(t *testing.T) {
	now := time.Now()
	for _, fixture := range []struct {
		id     string
		days   int
		offset time.Duration
	}{
		{"usage-cutoff-recent", 0, -time.Hour},
		{"usage-cutoff-inside", -7, 12 * time.Hour},
		{"usage-cutoff-outside", -7, -12 * time.Hour},
	} {
		stamp := now.AddDate(0, 0, fixture.days).Add(fixture.offset).UTC().Format(time.RFC3339)
		if _, err := repo.RawDB().ExecContext(t.Context(), `INSERT INTO requestDetails
			(id, timestamp, provider, model, status, data) VALUES (?, ?, 'fixture', 'fixture', 'success', '{}')`, fixture.id, stamp); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		if _, err := repo.RawDB().ExecContext(context.Background(), `DELETE FROM requestDetails WHERE provider = 'fixture'`); err != nil {
			t.Error(err)
		}
	})

	client := &http.Client{Timeout: 10 * time.Second}
	login, err := http.NewRequestWithContext(t.Context(), http.MethodPost, baseURL+"/api/auth/login",
		strings.NewReader(`{"password":"bootfx-password"}`))
	if err != nil {
		t.Fatal(err)
	}
	login.Header.Set("Content-Type", "application/json")
	session, err := client.Do(login)
	if err != nil {
		t.Fatal(err)
	}
	session.Body.Close()
	if session.StatusCode != http.StatusOK || len(session.Cookies()) == 0 {
		t.Fatalf("dashboard login returned HTTP %d", session.StatusCode)
	}

	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, baseURL+"/api/usage/request-details?period=7d", nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, cookie := range session.Cookies() {
		req.AddCookie(cookie)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("request details returned HTTP %d", resp.StatusCode)
	}
	var body struct {
		Details []struct{ ID string }
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, row := range body.Details {
		if row.ID == "usage-cutoff-recent" || row.ID == "usage-cutoff-inside" || row.ID == "usage-cutoff-outside" {
			got = append(got, row.ID)
		}
	}
	want := []string{"usage-cutoff-recent", "usage-cutoff-inside"}
	if !slices.Equal(got, want) {
		t.Errorf("fixture rows = %v, want %v", got, want)
	}
}
