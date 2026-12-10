package db

import (
	"testing"

	"9router/proxy/internal/providers"
)

func TestPersistedCustomModelCapabilitiesOnColdAndWarmLookup(t *testing.T) {
	database, closeDB := setupTestDB(t)
	defer closeDB()
	repo := NewRepo(database)
	const node, prefix, model = "openai-compatible-caps-test", "fixture-prefix", "fixture-model"
	if _, err := repo.CreateProviderNode(node, "openai-compatible", "Fixture", `{"prefix":"fixture-prefix"}`); err != nil {
		t.Fatal(err)
	}
	store := func(key, row string) {
		t.Helper()
		if err := repo.SetKV("customModels", key, row); err != nil {
			t.Fatal(err)
		}
	}
	store(node+"|"+model+"|llm", `{"caps":{"vision": true,"pdf":true,"videoInput":true,"audio":false,"audioInput":true,"reasoning":"true","jailbreak":null},"contextWindow":321000}`)
	store(node+"|"+model+"|tts", `{"id":"fixture-model","providerAlias":"openai-compatible-caps-test","kind":"tts","caps":{"audioOutput":true}}`)
	providers.SetCustomCapsSource(repo.CustomModelCapabilities)
	defer providers.SetCustomCapsSource(nil)
	for _, provider := range []string{node, prefix} {
		got := providers.GetCapabilitiesForModel(provider, model)
		if !got.Vision || !got.AudioInput || !got.VideoInput || !got.PDF || got.AudioOutput || got.Reasoning || got.Jailbreak || got.ContextWindow != 321000 {
			t.Fatalf("%s cold lookup = %+v", provider, got)
		}
	}
	store(node+"|"+model+"|llm", `{"caps":{"vision":false,"reasoning":true}}`)
	if got := providers.GetCapabilitiesForModel(prefix, model); got.Vision || !got.Reasoning || got.AudioInput {
		t.Fatalf("changed caps hidden by cache: %+v", got)
	}
	if err := repo.DeleteKV("customModels", node+"|"+model+"|llm"); err != nil {
		t.Fatal(err)
	}
	if got := providers.GetCapabilitiesForModel(prefix, model); got.Vision || got.Reasoning || got.AudioOutput {
		t.Fatalf("deleted registration or TTS caps leaked into chat: %+v", got)
	}
	store(node+"|gpt-5|llm", `{"caps":{"vision":false}}`)
	if got := providers.GetCapabilitiesForModel(prefix, "gpt-5"); !got.Vision {
		t.Fatal("unchecked vision removed the model family capability")
	}
}
