package tokensaver

import (
	"bytes"
	"strings"
	"testing"

	"9router/proxy/internal/models"
)

func TestPromptPresetRequestShapes(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		claude     bool
	}{
		{"Chat", `{"messages":[{"role":"developer","content":"Original policy"},{"role":"user","content":"Original question"}]}`, false},
		{"Messages", `{"system":"Original policy","messages":[{"role":"user","content":"Original question"}]}`, true},
		{"Responses", `{"instructions":"Original policy","input":"Original question"}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			preset := models.PromptPreset{System: "Preset policy", Pairs: []models.PromptPair{{User: "Example question", Assistant: "Example answer"}}}
			got := ApplyPromptPreset([]byte(tc.body), tc.claude, preset)
			i, j, k := bytes.Index(got, []byte("Example question")), bytes.Index(got, []byte("Example answer")), bytes.Index(got, []byte("Original question"))
			if i < 0 || j <= i || k <= j || !strings.Contains(string(got), "Preset policy") || !strings.Contains(string(got), "Original policy") {
				t.Fatalf("unexpected prompt layout: %s", got)
			}
			if again := ApplyPromptPreset(got, tc.claude, preset); !bytes.Equal(again, got) {
				t.Fatalf("second pass changed the preset: %s", again)
			}
		})
	}
}

func TestPromptPresetPreservesContinuedConversations(t *testing.T) {
	for _, body := range []string{
		`{"messages":[{"role":"tool","content":"result"}]}`,
		`{"messages":[{"role":"user","content":[{"type":"tool_result","content":"result"}]}]}`,
		`{"input":[{"type":"function_call_output","output":"result"}]}`,
		`{"input":"New message","previous_response_id":"previous"}`,
	} {
		preset := models.PromptPreset{Pairs: []models.PromptPair{{User: "Example question", Assistant: "Example answer"}}}
		if got := ApplyPromptPreset([]byte(body), false, preset); string(got) != body {
			t.Fatalf("changed an existing continuation: %s", got)
		}
	}
}
