package chat

import "testing"

func TestNodeKeyAccessUsesResolvedIdentity(t *testing.T) {
	h := newProbeHandler(t)
	repo := h.Repo
	key := newMemoKey(t, h, "imported-fixture")
	if err := repo.CreateCombo("combo-fixture", "FixtureCombo", "chat", `["openai/synthetic"]`, "fallback", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.RawDB().Exec(`INSERT INTO kv(scope, key, value) VALUES
		('modelAliases', 'fixture-alias', '"openai/synthetic"'),
		('modelAliases', 'FIXTURECOMBO', '"openai/another"')`); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name, raw, requested string
		allow                bool
	}{
		{"combo grants configured routing", `["FIXTURECOMBO"]`, "FixtureCombo", true},
		{"combo does not grant direct member", `["FixtureCombo"]`, "openai/synthetic", false},
		{"combo name does not grant alias collision", `["FIXTURECOMBO"]`, "FIXTURECOMBO", false},
		{"member does not grant combo", `["openai/synthetic"]`, "FixtureCombo", false},
		{"alias grants resolved model", `["fixture-alias"]`, "openai/synthetic", true},
		{"model grants equivalent alias", `["openai/SYNTHETIC"]`, "fixture-alias", true},
		{"model does not grant another provider", `["openai/synthetic"]`, "anthropic/synthetic", false},
		{"glob stays literal", `["openai/*"]`, "openai/synthetic", false},
		{"empty list denies", `[]`, "openai/synthetic", false},
		{"invalid list denies", `{"broken":true}`, "openai/synthetic", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := repo.RawDB().Exec(`UPDATE apiKeys SET accessRestricted = 1, accessAllow = ? WHERE id = ?`, tc.raw, key.ID); err != nil {
				t.Fatal(err)
			}
			err := h.checkModelAccess(key, tc.requested)
			if tc.allow && err != nil || !tc.allow && !IsModelNotAllowed(err) {
				t.Fatalf("allow=%v: %v", tc.allow, err)
			}
		})
	}
	if err := repo.SetAllowedModels(key.ID, nil); err != nil {
		t.Fatal(err)
	}
	if err := h.checkModelAccess(key, "openai/synthetic"); err != nil {
		t.Fatalf("explicit clear should restore default access: %v", err)
	}
}
