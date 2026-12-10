package providers

import "testing"

func TestGLM54MediaCapabilities(t *testing.T) {
	for _, provider := range []string{"glm", "glm-cn", "zcode"} {
		t.Run(provider, func(t *testing.T) {
			got := GetCapabilitiesForModel(provider, "glm-5.4")
			if !got.Vision || !got.VideoInput || !got.PDF || !got.Reasoning ||
				!got.ThinkingEffortSupported || got.ThinkingCanDisable == nil || *got.ThinkingCanDisable ||
				got.ContextWindow != 1_000_000 {
				t.Fatalf("GLM-5.4 capability = %+v", got)
			}
		})
	}
	if got := GetCapabilitiesForModel("glm", "glm-5"); got.VideoInput || got.PDF || got.ContextWindow != 200000 {
		t.Fatalf("GLM-5 changed: %+v", got)
	}
}
