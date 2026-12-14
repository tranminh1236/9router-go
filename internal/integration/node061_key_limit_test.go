//go:build integration

package integration

import (
	"encoding/json"
	"net/http"
	"testing"
)

func TestRelease061KeyLimitExpiryAndNote(t *testing.T) {
	env, upstream := newProviderEnv(t)
	created := env.Dashboard(t).Post(t, "/api/keys", map[string]any{
		"name": "portable fixture", "limit": map[string]any{"type": "tokens", "value": 1, "reset": "daily"},
	})
	if created.Status != http.StatusOK {
		t.Fatalf("create key: %d %s", created.Status, truncate(created.Body))
	}
	var key struct {
		ID  string
		Key string
	}
	if err := json.Unmarshal(created.Body, &key); err != nil || key.Key == "" {
		t.Fatalf("create response has no key: %v", err)
	}
	request := ChatBody("deepseek/deepseek-chat", false)
	first := env.Post(t, "/v1/chat/completions", request, WithAPIKey(key.Key))
	if first.Status != http.StatusOK {
		t.Fatalf("first request: %d %s", first.Status, truncate(first.Body))
	}
	waitForKeyUsage(t, env, key.ID)
	hits := upstream.Count()
	rejected := env.Get(t, "/v1/models", WithAPIKey(key.Key))
	if rejected.Status != http.StatusTooManyRequests || rejected.Header.Get("x-should-retry") != "false" ||
		rejected.Header.Get("Retry-After") == "" || refusalType(t, rejected) != "rate_limit_error" ||
		!containsErrorCode(rejected.Body, "quota_exceeded") || upstream.Count() != hits {
		t.Fatalf("quota refusal: %d %s", rejected.Status, truncate(rejected.Body))
	}
	path := "/api/keys/" + key.ID
	deniedEdit := env.Dashboard(t).Put(t, path, map[string]any{"note": "fixture", "limit": map[string]any{"type": "tokens", "reset": "daily", "value": 1.5}})
	if deniedEdit.Status != http.StatusBadRequest {
		t.Fatalf("invalid limit update: %d %s", deniedEdit.Status, truncate(deniedEdit.Body))
	}
	put := env.Dashboard(t).Put(t, path, map[string]any{"name": "renamed fixture", "note": "  fixture note  ", "limit": nil, "expiresAt": "2000-01-01"})
	if put.Status != http.StatusOK {
		t.Fatalf("edit key: %d %s", put.Status, truncate(put.Body))
	}
	expired := env.Post(t, "/v1/chat/completions", request, WithAPIKey(key.Key))
	if expired.Status != http.StatusUnauthorized || expired.Header.Get("x-should-retry") != "false" || !containsErrorCode(expired.Body, "key_expired") {
		t.Fatalf("expiry refusal: %d %s", expired.Status, truncate(expired.Body))
	}
	list := env.Dashboard(t).Get(t, "/api/keys")
	var rows []struct {
		ID          string
		Name        string
		Note        *string
		Limit       any
		LimitStatus *struct{ Expired bool }
	}
	if err := json.Unmarshal(list.Body, &rows); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, row := range rows {
		if row.ID == key.ID {
			found = row.Name == "renamed fixture" && row.Note != nil && *row.Note == "fixture note" &&
				row.Limit == nil && row.LimitStatus != nil && row.LimitStatus.Expired
		}
	}
	if !found {
		t.Fatal("edited key or limit status missing")
	}
	put = env.Dashboard(t).Put(t, path, map[string]any{"expiresAt": nil, "note": nil})
	if put.Status != http.StatusOK {
		t.Fatalf("clear expiry and note: %d %s", put.Status, truncate(put.Body))
	}
	resumed := env.Post(t, "/v1/chat/completions", request, WithAPIKey(key.Key))
	if resumed.Status != http.StatusOK {
		t.Fatalf("request after clear: %d %s", resumed.Status, truncate(resumed.Body))
	}
}

func containsErrorCode(body []byte, code string) bool {
	var reply struct{ Error struct{ Code string } }
	return json.Unmarshal(body, &reply) == nil && reply.Error.Code == code
}

func TestRelease061LifetimeLimitThroughKeyRotation(t *testing.T) {
	env, upstream := newProviderEnv(t)
	type key struct{ ID, Key string }
	create := func(name string) key {
		t.Helper()
		reply := env.Dashboard(t).Post(t, "/api/keys", map[string]any{
			"name": name, "limit": map[string]any{"type": "tokens", "value": 1, "reset": "never"},
		})
		var row key
		if err := json.Unmarshal(reply.Body, &row); err != nil || reply.Status != http.StatusOK || row.Key == "" {
			t.Fatalf("create key: %d, %v", reply.Status, err)
		}
		return row
	}
	rotated, sibling := create("rotate fixture"), create("sibling fixture")
	request := ChatBody("deepseek/deepseek-chat", false)
	if first := env.Post(t, "/v1/chat/completions", request, WithAPIKey(rotated.Key)); first.Status != http.StatusOK {
		t.Fatalf("first request: %d %s", first.Status, truncate(first.Body))
	}
	waitForKeyUsage(t, env, rotated.ID)
	hits := upstream.Count()
	for range 2 {
		reply := env.Dashboard(t).Post(t, "/api/keys/"+rotated.ID+"/rotate", nil)
		var next key
		if err := json.Unmarshal(reply.Body, &next); err != nil || reply.Status != http.StatusOK || next.ID != rotated.ID || next.Key == "" || next.Key == rotated.Key {
			t.Fatalf("rotate key: %d, %v", reply.Status, err)
		}
		if blocked := env.Post(t, "/v1/chat/completions", request, WithAPIKey(next.Key)); blocked.Status != http.StatusTooManyRequests ||
			!containsErrorCode(blocked.Body, "quota_exceeded") || upstream.Count() != hits {
			t.Fatalf("lifetime quota after rotation: %d %s", blocked.Status, truncate(blocked.Body))
		}
		rotated = next
	}
	if allowed := env.Post(t, "/v1/chat/completions", request, WithAPIKey(sibling.Key)); allowed.Status != http.StatusOK {
		t.Fatalf("sibling request: %d %s", allowed.Status, truncate(allowed.Body))
	}
}
