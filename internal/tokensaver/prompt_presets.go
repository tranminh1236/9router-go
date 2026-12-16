package tokensaver

import (
	json "encoding/json/v2"
	"slices"
	"strings"

	"9router/proxy/internal/models"
)

// ApplyPromptPreset runs on the gateway's chat, Messages or Responses body
// before the executor applies its provider-specific translation.
func ApplyPromptPreset(body []byte, claudeNative bool, preset models.PromptPreset) []byte {
	if strings.TrimSpace(preset.System) == "" && len(preset.Pairs) == 0 {
		return body
	}
	var req map[string]any
	if err := json.Unmarshal(body, &req); err != nil || req == nil {
		return body
	}
	key := "messages"
	if req["input"] != nil && req["messages"] == nil {
		key = "input"
	}
	if len(preset.Pairs) > 0 && req["previous_response_id"] == nil && req["conversation"] == nil {
		items := toMessageArray(req[key])
		if text, ok := req[key].(string); ok && key == "input" {
			items = []any{presetMessage(key, "user", text)}
		}
		start := 0
		for start < len(items) {
			m, _ := items[start].(map[string]any)
			if !isSystemRole(m["role"]) {
				break
			}
			start++
		}
		if start < len(items) && !startsWithToolOutput(items[start]) {
			examples := make([]any, 0, 2*len(preset.Pairs))
			for _, pair := range preset.Pairs {
				examples = append(examples, presetMessage(key, "user", pair.User), presetMessage(key, "assistant", pair.Assistant))
			}
			if !samePresetPrefix(items[start:], examples) {
				req[key] = slices.Insert(items, start, examples...)
				if edited, ok := marshalBody(req); ok {
					body = edited
				}
			}
		}
	}
	if key == "input" && strings.TrimSpace(preset.System) != "" && toMessageArray(req[key]) == nil && req["instructions"] == nil {
		req["instructions"] = preset.System
		if edited, ok := marshalBody(req); ok {
			return edited
		}
	}
	if edited, ok := InjectSuffixSystemPrompt(body, preset.System, claudeNative); ok {
		return edited
	}
	return body
}

func presetMessage(key, role, text string) map[string]any {
	if key == "input" {
		kind := "input_text"
		if role == "assistant" {
			kind = "output_text"
		}
		return map[string]any{"type": "message", "role": role, "content": []any{map[string]any{"type": kind, "text": text}}}
	}
	return map[string]any{"role": role, "content": text}
}

func startsWithToolOutput(item any) bool {
	msg, _ := item.(map[string]any)
	if msg == nil || msg["role"] == "tool" || msg["role"] == "function" {
		return true
	}
	switch msg["type"] {
	case "function_call_output", "custom_tool_call_output", "computer_call_output":
		return true
	}
	for _, content := range toMessageArray(msg["content"]) {
		block, _ := content.(map[string]any)
		if block["type"] == "tool_result" {
			return true
		}
	}
	return false
}

func samePresetPrefix(items, examples []any) bool {
	if len(items) < len(examples) {
		return false
	}
	for i, example := range examples {
		want := example.(map[string]any)
		got, _ := items[i].(map[string]any)
		if got["role"] != want["role"] || presetText(got) != presetText(want) {
			return false
		}
	}
	return true
}

func presetText(message map[string]any) string {
	if text, ok := message["content"].(string); ok {
		return text
	}
	if blocks := toMessageArray(message["content"]); len(blocks) == 1 {
		block, _ := blocks[0].(map[string]any)
		text, _ := block["text"].(string)
		return text
	}
	return ""
}
