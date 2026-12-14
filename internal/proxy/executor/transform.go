package executor

import (
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"regexp"
	"strings"

	"9router/proxy/internal/providers"
)

// ExtractSimpleText extracts text from jsontext.Value (string or array[text]).
func ExtractSimpleText(raw jsontext.Value) string {
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return s
	}
	var blocks []map[string]any
	if err := json.Unmarshal(raw, &blocks); err == nil {
		for _, b := range blocks {
			if t, ok := b["text"].(string); ok && t != "" {
				return t
			}
		}
	}
	return ""
}

// convertUserContent converts OpenAI user message content to Responses API format.
func convertUserContent(raw jsontext.Value) map[string]any {
	result := map[string]any{
		"type": "message",
		"role": "user",
	}

	var text string
	if err := json.Unmarshal(raw, &text); err == nil && text != "" {
		result["content"] = []map[string]any{
			{"type": "input_text", "text": text},
		}
		return result
	}

	var blocks []map[string]any
	if err := json.Unmarshal(raw, &blocks); err == nil {
		var content []map[string]any
		for _, b := range blocks {
			if t, ok := b["text"].(string); ok && t != "" {
				content = append(content, map[string]any{
					"type": "input_text",
					"text": t,
				})
			}
			if img, ok := b["image_url"].(map[string]any); ok {
				if url, ok := img["url"].(string); ok {
					content = append(content, map[string]any{
						"type":      "input_image",
						"image_url": url,
					})
				}
			}
		}
		if len(content) > 0 {
			result["content"] = content
		} else {
			result["content"] = []map[string]any{
				{"type": "input_text", "text": "..."},
			}
		}
		return result
	}

	result["content"] = []map[string]any{
		{"type": "input_text", "text": "..."},
	}
	return result
}

// cleanResponsesModel strips the request modifiers a 9router client may wrap a
// model id in: the opencode provider prefix, and the "(level)" thinking
// override. Neither is part of the wire id.
func cleanResponsesModel(model string) string {
	clean := strings.TrimPrefix(model, "oc/")
	clean = strings.TrimPrefix(clean, "opencode/")
	if idx := strings.IndexByte(clean, '('); idx != -1 {
		clean = clean[:idx]
	}
	return clean
}

// codexUpstreamModel resolves a codex catalog id to the id the ChatGPT backend
// expects. The catalog publishes ids that are not wire ids — the `[1m]`
// extended-context variants and the synthesized `-review` ones — and the
// backend answers 400 when those reach it verbatim. It runs after
// cleanResponsesModel, so the "(level)" suffix is already gone here.
func codexUpstreamModel(model string) string {
	return providers.CodexUpstreamModelID(model)
}

// rewriteCodexUpstreamModel replaces the body's `model` with the id the codex
// backend expects. A body the gateway does not shape (unparseable, or one with
// no model field) is returned untouched rather than replaced with a guess.
func rewriteCodexUpstreamModel(body []byte) []byte {
	var m map[string]any
	if err := json.Unmarshal(body, &m); err != nil {
		return body
	}
	model, ok := m["model"].(string)
	if !ok || model == "" {
		return body
	}
	upstream := codexUpstreamModel(model)
	if upstream == model {
		return body
	}
	m["model"] = upstream
	out, err := marshalStable(m)
	if err != nil {
		return body
	}
	return out
}

// maxCallIDLen clamps Responses API call_id values; longer IDs are truncated.
const maxCallIDLen = 64

func clampCallID(id string) string {
	if len(id) > maxCallIDLen {
		return id[:maxCallIDLen]
	}
	return id
}

// responsesTextFormat maps a Chat Completions response_format onto the
// Responses API's text.format object (#2896). It reports false when the
// request carries nothing mappable: no response_format at all, an unknown
// type, or a json_schema with no schema (the Responses API has no way to
// express strict output without one), in which case no "text" field is added.
func responsesTextFormat(raw jsontext.Value) (map[string]any, bool) {
	if isAbsentJSON(raw) {
		return nil, false
	}
	var rf struct {
		Type       string         `json:"type"`
		JSONSchema jsontext.Value `json:"json_schema"`
	}
	if err := json.Unmarshal(raw, &rf); err != nil {
		return nil, false
	}

	switch rf.Type {
	case "json_object":
		return map[string]any{"type": "json_object"}, true
	case "json_schema":
	default:
		return nil, false
	}

	if isAbsentJSON(rf.JSONSchema) {
		return nil, false
	}
	var schema struct {
		Name   string         `json:"name"`
		Strict *bool          `json:"strict"`
		Schema jsontext.Value `json:"schema"`
	}
	if err := json.Unmarshal(rf.JSONSchema, &schema); err != nil {
		return nil, false
	}
	if isAbsentJSON(schema.Schema) {
		return nil, false
	}

	name := schema.Name
	if name == "" {
		name = "response"
	}
	// Chat Completions treats a missing strict flag as strict on Codex, so
	// only an explicit false turns it off.
	strict := schema.Strict == nil || *schema.Strict

	format := map[string]any{
		"type":   "json_schema",
		"name":   name,
		"strict": strict,
		"schema": schema.Schema,
	}
	return format, true
}

// isAbsentJSON reports whether raw holds nothing usable: no bytes at all, or
// an explicit JSON null.
func isAbsentJSON(raw jsontext.Value) bool {
	k := raw.Kind()
	return k == jsontext.KindInvalid || k == jsontext.KindNull
}

var unicodePropertyEscapeRegex = regexp.MustCompile(`(^|[^\\])(\\\\)*\\[pP]\{`)

// HasUnicodePropertyEscape reports whether a regex pattern string uses Unicode property escapes like \p{...}.
func HasUnicodePropertyEscape(pattern string) bool {
	return unicodePropertyEscapeRegex.MatchString(pattern)
}

// StripCodexUnsupportedPatterns strips \p{...} / \P{...} patterns from JSON Schema parameters (parity with #3922).
func StripCodexUnsupportedPatterns(schema map[string]any) map[string]any {
	cleaned := stripCodexNode(schema, false)
	if m, ok := cleaned.(map[string]any); ok {
		return m
	}
	return schema
}

// Only an unescaped group opener outside a character class starts a lookaround.
func hasCodexLookaround(pattern string) bool {
	inClass := false
	for i := 0; i < len(pattern); i++ {
		switch pattern[i] {
		case '\\':
			i++
		case '[':
			inClass = true
		case ']':
			inClass = false
		case '(':
			if inClass {
				continue
			}
			if suffix, ok := strings.CutPrefix(pattern[i:], "(?"); ok {
				suffix = strings.TrimPrefix(suffix, "<")
				if len(suffix) > 0 && (suffix[0] == '=' || suffix[0] == '!') {
					return true
				}
			}
		}
	}
	return false
}

func stripCodexNode(node any, stripUniqueItems bool) any {
	schema, ok := node.(map[string]any)
	if !ok {
		return node
	}
	next := make(map[string]any, len(schema))
	for key, value := range schema {
		switch key {
		case "pattern":
			if pattern, ok := value.(string); ok && (HasUnicodePropertyEscape(pattern) || (stripUniqueItems && hasCodexLookaround(pattern))) {
				continue
			}
		case "uniqueItems":
			if stripUniqueItems {
				continue
			}
		case "properties", "patternProperties", "$defs", "definitions", "dependentSchemas", "dependencies":
			if entries, ok := value.(map[string]any); ok {
				children := make(map[string]any, len(entries))
				for name, child := range entries {
					children[name] = stripCodexNode(child, stripUniqueItems)
				}
				value = children
			}
		case "items", "prefixItems", "allOf", "anyOf", "oneOf":
			if items, ok := value.([]any); ok {
				children := make([]any, len(items))
				for i, child := range items {
					children[i] = stripCodexNode(child, stripUniqueItems)
				}
				value = children
			} else if key == "items" {
				value = stripCodexNode(value, stripUniqueItems)
			}
		case "additionalItems", "additionalProperties", "contains", "contentSchema",
			"if", "then", "else", "not", "propertyNames", "unevaluatedItems", "unevaluatedProperties":
			value = stripCodexNode(value, stripUniqueItems)
		}
		next[key] = value
	}
	return next
}
