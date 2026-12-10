package chat

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"9router/proxy/internal/db"
	"9router/proxy/internal/handlers/shared"
	"9router/proxy/internal/models"
)

func TestHandleModels_KiroCatalogCredentials(t *testing.T) {
	raw, err := os.ReadFile("../../../docs/parity/harness/fixtures/v0.5.131/kiro-catalog.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Response json.RawMessage
		Cases    []struct {
			Name, TokenType, ProfileArn, Bearer, Location string
			Status                                        int
			Credentials                                   json.RawMessage
		}
	}
	if err := json.Unmarshal(raw, &fixture); err != nil {
		t.Fatal(err)
	}
	for _, redirect := range []struct{ name, location string }{
		{"same-origin", "/another-catalog"},
		{"different-host", "https://catalog.invalid/another-catalog"},
		{"different-port", "http://127.0.0.1:1/another-catalog"},
		{"different-scheme", "https://127.0.0.1/another-catalog"},
	} {
		row := fixture.Cases[0]
		row.Name = redirect.name
		row.TokenType = "API_KEY"
		row.Status = http.StatusTemporaryRedirect
		row.Location = redirect.location
		fixture.Cases = append(fixture.Cases, row)
	}
	for _, row := range fixture.Cases {
		t.Run(row.Name, func(t *testing.T) {
			resetLiveCatalog(t)
			requests := make(chan struct{}, 8)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests <- struct{}{}
				q := r.URL.Query()
				if r.Method != "GET" || r.URL.Path != "/us-east-1/ListAvailableModels" || q.Get("origin") != "AI_EDITOR" ||
					q.Get("profileArn") != row.ProfileArn || q.Has("profileArn") != (row.ProfileArn != "") ||
					r.Header.Get("Authorization") != "Bearer "+row.Bearer || r.Header.Get("TokenType") != row.TokenType {
					t.Errorf("unexpected catalog wire contract for %s", row.Name)
				}
				w.Header().Set("Content-Type", "application/json")
				if row.Location != "" {
					w.Header().Set("Location", row.Location)
				}
				w.WriteHeader(row.Status)
				if row.Status == http.StatusOK {
					_, _ = w.Write(fixture.Response)
				}
			}))
			t.Cleanup(srv.Close)
			kiroCatalogBaseURL = srv.URL + "/%s"

			database, cleanup := setupChatTestDB(t)
			t.Cleanup(cleanup)
			if _, err := database.Exec(`DELETE FROM providerConnections`); err != nil {
				t.Fatal(err)
			}
			authType := "oauth"
			if row.TokenType == "API_KEY" {
				authType = "api_key"
			}
			if _, err := database.Exec(`INSERT INTO providerConnections (id, provider, authType, name, priority, isActive, data, createdAt, updatedAt)
				VALUES (?, 'kiro', ?, 'Kiro Fixture', 1, 1, ?, '2026-07-18T00:00:00Z', '2026-07-18T00:00:00Z')`, row.Name, authType, string(row.Credentials)); err != nil {
				t.Fatal(err)
			}
			h := NewChatHandler(db.NewRepo(database))
			h.Client = srv.Client()
			calledSharedPolicy := false
			h.Client.CheckRedirect = func(*http.Request, []*http.Request) error {
				calledSharedPolicy = true
				return nil
			}
			catalog := strings.Join(modelsIDs(t, h), "\n")
			if calledSharedPolicy {
				t.Fatal("catalog used the shared redirect policy")
			}
			if len(requests) != 1 {
				t.Fatalf("upstream calls = %d, want 1", len(requests))
			}
			containsStatic := strings.Contains(catalog, "kr/claude-opus-5")
			if row.Status == http.StatusOK {
				if !strings.Contains(catalog, "kr/auto-thinking") || containsStatic {
					t.Fatal("expected discovered variants in place of the static catalog")
				}
				_ = modelsIDs(t, h)
				if len(requests) != 1 {
					t.Fatal("a warm catalog should reuse the discovered models")
				}
			} else if !containsStatic {
				t.Fatal("expected the static catalog after upstream rejection")
			}
		})
	}
}

type kiroCatalogTestTransport func(*http.Request) (*http.Response, error)

func (f kiroCatalogTestTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func TestKiroCatalogCredentialOrigin(t *testing.T) {
	for _, tc := range []struct{ region, host string }{
		{"us-east-1", "q.us-east-1.amazonaws.com"},
		{"eu-central-1", "q.eu-central-1.amazonaws.com"},
		{"unused-region", "q.us-east-1.amazonaws.com"},
	} {
		t.Run(tc.region, func(t *testing.T) {
			called := false
			h := &ChatHandler{Client: &http.Client{Transport: kiroCatalogTestTransport(func(r *http.Request) (*http.Response, error) {
				called = true
				if r.URL.Scheme != "https" || r.URL.Host != tc.host || r.URL.User != nil ||
					r.URL.Path != "/ListAvailableModels" || r.Header.Get("Authorization") != "Bearer synthetic" {
					t.Errorf("catalog request did not use the selected HTTPS origin")
				}
				return &http.Response{StatusCode: http.StatusForbidden, Body: http.NoBody, Header: make(http.Header)}, nil
			})}}
			h.fetchKiroLiveCatalog(context.Background(), &models.ProviderConnection{}, &shared.ConnectionData{
				BaseURL:              "https://ignored.invalid:9443",
				ProviderSpecificData: map[string]any{"profileArn": "arn:aws:codewhisperer:" + tc.region + ":000000000000:profile/test"},
			}, "synthetic")
			if !called {
				t.Fatal("catalog did not make its initial request")
			}
		})
	}
}
