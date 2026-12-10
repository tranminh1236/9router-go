package db

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"
)

func TestSpeechRecoveryKeepsConcurrentCooldownAndSiblingLock(t *testing.T) {
	database, cleanup := setupTestDB(t)
	defer cleanup()
	repo := NewRepo(database)
	ctx := t.Context()
	future := time.Now().Add(time.Minute).UTC().Format(time.RFC3339)
	past := time.Now().Add(-time.Minute).UTC().Format(time.RFC3339)
	row := fmt.Sprintf(`{"status":"error","testStatus":"unavailable","lastError":"old","modelLock_voice":%q,"modelLock_sibling":%q,"modelLock_old":%q}`, future, future, past)
	if err := repo.CreateProviderConnectionFull(ctx, "speech", "fixture", "apikey", "Fixture", nil, row); err != nil {
		t.Fatal(err)
	}
	observed, err := repo.GetProviderConnectionByID("speech")
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.LockConnectionRateLimit(ctx, "speech", time.Now().Add(2*time.Minute), 5, 429, "new error"); err != nil {
		t.Fatal(err)
	}
	if err := repo.RecoverSpeechConnection(ctx, observed, "voice"); err != nil {
		t.Fatal(err)
	}
	conn, err := repo.GetProviderConnectionByID("speech")
	if err != nil {
		t.Fatal(err)
	}
	until, ok := ConnectionCooldownUntil(conn.Data)
	if !ok || !until.After(time.Now()) {
		t.Fatal("lost concurrent account cooldown")
	}
	var health map[string]any
	if err := json.Unmarshal([]byte(conn.Data), &health); err != nil {
		t.Fatal(err)
	}
	if health["modelLock_voice"] != nil || health["modelLock_old"] != nil || health["modelLock_sibling"] != future ||
		health["status"] != "error" || health["backoffLevel"] != float64(5) {
		t.Fatalf("wrong resulting connection health: %s", conn.Data)
	}
}
