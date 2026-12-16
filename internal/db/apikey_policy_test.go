package db

import (
	"context"
	"testing"
)

func TestAPIKeyPolicyRollsBackWithModelWrite(t *testing.T) {
	repo := openEphemeralSchemaDB(t)
	if err := repo.CreateApiKey("key", "synthetic", "original", "machine"); err != nil {
		t.Fatal(err)
	}
	if err := repo.SetAllowedModels("key", []string{"old-model"}); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.RawDB().Exec(`CREATE TRIGGER reject_new_model BEFORE INSERT ON api_key_model_access
		WHEN NEW.model = 'new-model' BEGIN SELECT RAISE(ABORT, 'fixture write failure'); END`); err != nil {
		t.Fatal(err)
	}
	name, rpm, models := "edited", 12, []string{"new-model"}
	err := repo.UpdateAPIKeyPolicy(context.Background(), "key", APIKeyPolicyPatch{Name: &name, RPM: &rpm, Models: &models})
	if err == nil {
		t.Fatal("expected the model write to fail")
	}
	key, err := repo.GetApiKeyByID("key")
	if err != nil || key == nil || key.Name == nil || *key.Name != "original" || (key.RateLimitRPM != nil && *key.RateLimitRPM != 0) {
		t.Fatalf("policy was partially updated: %+v, %v", key, err)
	}
	got, err := repo.GetAllowedModels("key")
	if err != nil || len(got) != 1 || got[0] != "old-model" {
		t.Fatalf("stored models changed: %v, %v", got, err)
	}
}
