package providers

import "testing"

func TestRelease0613ModelCapabilities(t *testing.T) {
	for _, provider := range []string{"alims-intl", "alitp-intl", "qwencloud"} {
		caps := GetCapabilitiesForModel(provider, "qwen4-35b-a3b")
		detail := GetCapabilitiesDetailForModel(provider, "qwen4-35b-a3b")
		if !caps.Vision || !caps.VideoInput || !caps.Reasoning || caps.ThinkingFormat != "qwen" ||
			detail.ContextWindow != 1000000 || detail.MaxOutput != 262144 {
			t.Errorf("%s Qwen4 capability = %+v, limits = %d/%d", provider, caps, detail.ContextWindow, detail.MaxOutput)
		}
	}
	for _, provider := range []string{"voyage", "voyage-ai"} {
		for _, model := range []string{"voyage-4-large", "voyage-4", "voyage-4-lite"} {
			detail := GetCapabilitiesDetailForModel(provider, model)
			if detail.ContextWindow != 32000 || GetProviderModelKind(provider, model) != "embedding" {
				t.Errorf("%s/%s: context = %d, kind = %q", provider, model, detail.ContextWindow, GetProviderModelKind(provider, model))
			}
		}
	}
}
