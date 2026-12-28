package db

import (
	"context"
	json "encoding/json/v2"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestUpsertSmartComboCooldownConcurrentKeepsLatest(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cooldown.sqlite")
	firstDB, err := OpenDatabase(path)
	if err != nil {
		t.Fatal(err)
	}
	defer firstDB.Close()
	if err := EnsureCoreSchema(firstDB); err != nil {
		t.Fatal(err)
	}
	secondDB, err := OpenDatabase(path)
	if err != nil {
		t.Fatal(err)
	}
	defer secondDB.Close()
	repos := []*Repo{NewRepo(firstDB), NewRepo(secondDB)}
	const scope, key = "smartComboCooldown", `["deepseek","model","conn"]`
	base := time.Now().UTC().Truncate(time.Second)
	encode := func(until time.Time) string {
		value, err := json.Marshal(struct {
			Until time.Time `json:"until"`
		}{until})
		if err != nil {
			t.Fatal(err)
		}
		return string(value)
	}
	// A row from the previous implementation has no new schema field. A
	// shorter concurrent write must still leave its later expiry untouched.
	legacy := base.Add(45 * time.Minute)
	if err := repos[0].SetKV(scope, key, encode(legacy)); err != nil {
		t.Fatal(err)
	}
	if written, err := repos[1].UpsertSmartComboCooldown(context.Background(), scope, key, encode(base.Add(5*time.Minute)), base.Add(5*time.Minute)); err != nil || written {
		t.Fatalf("legacy row shortened: written=%v err=%v", written, err)
	}

	latest := base.Add(time.Hour)
	shortValue, longValue := encode(base.Add(5*time.Minute)), encode(latest)
	var start sync.WaitGroup
	start.Add(1)
	var workers sync.WaitGroup
	errors := make(chan error, 64)
	for i := 0; i < 64; i++ {
		workers.Add(1)
		go func(i int) {
			defer workers.Done()
			start.Wait()
			until := base.Add(5 * time.Minute)
			value := shortValue
			if i == 0 {
				until, value = latest, longValue
			}
			_, err := repos[i%len(repos)].UpsertSmartComboCooldown(context.Background(), scope, key, value, until)
			if err != nil {
				errors <- err
			}
		}(i)
	}
	start.Done()
	workers.Wait()
	close(errors)
	for err := range errors {
		t.Error(err)
	}
	raw, err := repos[1].GetKV(scope, key)
	if err != nil {
		t.Fatal(err)
	}
	var stored struct {
		Until time.Time `json:"until"`
	}
	if err := json.Unmarshal([]byte(raw), &stored); err != nil {
		t.Fatal(err)
	}
	if !stored.Until.Equal(latest) {
		t.Fatalf("persisted until = %s, want %s", stored.Until, latest)
	}
	if written, err := repos[0].UpsertSmartComboCooldown(context.Background(), scope, key, encode(base.Add(5*time.Minute)), base.Add(5*time.Minute)); err != nil || written {
		t.Fatalf("shorter late write changed cooldown: written=%v err=%v", written, err)
	}
}
