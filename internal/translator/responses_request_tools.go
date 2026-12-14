package translator

import (
	"errors"
	"fmt"
	"strings"
)

// ErrInvalidCustomToolChoice reports a forced choice that cannot be matched
// unambiguously to a custom declaration converted to a Chat function.
var ErrInvalidCustomToolChoice = errors.New("custom tool_choice must name one unqualified declared custom tool that the Chat bridge can represent")

func (c *responsesRequestConv) applyCustomToolChoice(envelope map[string]any) error {
	choice, _ := envelope["tool_choice"].(map[string]any)
	if choice["type"] != responsesToolTypeCustom {
		return nil
	}
	name := strings.TrimPrefix(allowedEntryName(choice), "functions.")
	if hasNamespaceQualifier(choice) || !c.declaredCustomTools[name] {
		return ErrInvalidCustomToolChoice
	}
	tools, _ := envelope["tools"].([]any)
	matches := 0
	for _, raw := range tools {
		tool, _ := raw.(map[string]any)
		fn, _ := tool["function"].(map[string]any)
		if fn["name"] == name {
			matches++
		}
	}
	if matches != 1 {
		return ErrInvalidCustomToolChoice
	}

	envelope["tool_choice"] = map[string]any{
		"type":     openaiBlockFunction,
		"function": map[string]any{"name": name},
	}
	return nil
}

// applyTools rewrites the Responses tool declarations into Chat function
// declarations, plus any additional_tools the input carried.
func (c *responsesRequestConv) applyTools(envelope map[string]any, requireAll bool) error {
	declared, ok := envelope["tools"].([]any)
	if requireAll && !ok && envelope["tools"] != nil {
		return fmt.Errorf("tools must be an array for the Chat bridge")
	}
	all := make([]any, 0, len(declared)+len(c.additionalTools))
	all = append(all, declared...)
	for _, t := range c.additionalTools {
		all = append(all, t)
	}
	if len(all) == 0 {
		return nil
	}

	converted := make([]any, 0, len(all))
	for _, raw := range all {
		if err := c.unpackTool(raw, &converted, requireAll); err != nil {
			return err
		}
	}
	envelope["tools"] = converted
	return nil
}

func (c *responsesRequestConv) unpackTool(raw any, out *[]any, requireAll bool) error {
	tool, ok := raw.(map[string]any)
	if !ok {
		if requireAll {
			return fmt.Errorf("tool declaration must be an object for the Chat bridge")
		}
		return nil
	}
	toolType, _ := tool["type"].(string)
	if toolType == "namespace" {
		before := len(*out)
		for _, key := range []string{"tools", "functions", "items"} {
			children, ok := tool[key].([]any)
			if requireAll && !ok && tool[key] != nil {
				return fmt.Errorf("namespace %s must be an array for the Chat bridge", key)
			}
			for _, child := range children {
				if err := c.unpackTool(child, out, requireAll); err != nil {
					return err
				}
			}
		}
		if requireAll && len(*out) == before {
			return fmt.Errorf("namespace must contain a tool the Chat bridge can represent")
		}
		return nil
	}
	if requireAll && toolType != openaiBlockFunction && toolType != responsesToolTypeCustom {
		return fmt.Errorf("tool type %q requires a native Responses model", toolType)
	}
	decl := convertResponsesTool(tool, c)
	if requireAll {
		fn, _ := decl["function"].(map[string]any)
		name, _ := fn["name"].(string)
		if decl["type"] != openaiBlockFunction || strings.TrimSpace(name) == "" {
			return fmt.Errorf("tool type %q cannot be represented as a named Chat function", toolType)
		}
	}
	if decl != nil {
		*out = append(*out, decl)
	}
	return nil
}

// convertResponsesTool maps one Responses tool declaration to a Chat function
// declaration, returning nil for hosted tools that carry no name and so cannot
// be expressed as a function. Sending those through reaches providers such as
// Gemini, which validate function names strictly.
func convertResponsesTool(tool map[string]any, c *responsesRequestConv) map[string]any {
	// Already in Chat Completions form: { type:"function", function:{...} }.
	if _, ok := tool["function"]; ok {
		return tool
	}

	name, _ := tool["name"].(string)
	name = strings.TrimPrefix(name, "functions.")
	if strings.TrimSpace(name) == "" {
		return nil
	}

	// Chat Completions has no freeform custom-tool declaration, so a custom tool
	// is exposed as a function taking one raw `input` string. Its name is kept in
	// translator-only metadata so the response conversion can recognise it again.
	if toolType, _ := tool["type"].(string); toolType == responsesToolTypeCustom {
		c.markCustomTool(name)
		if c.declaredCustomTools == nil {
			c.declaredCustomTools = make(map[string]bool)
		}
		c.declaredCustomTools[name] = true
		format, _ := tool["format"].(map[string]any)
		syntax, _ := format["syntax"].(string)
		definition, _ := format["definition"].(string)
		formatHint := strings.Join(nonEmpty(syntax, definition), "\n")
		description, _ := tool["description"].(string)

		return functionDeclaration(name, strings.Join(nonEmpty(description, formatHint), "\n\n"), map[string]any{
			"type": "object",
			"properties": map[string]any{
				"input": map[string]any{
					"type":        "string",
					"description": "Raw freeform input for this custom tool",
				},
			},
			"required":             []any{"input"},
			"additionalProperties": false,
		}, nil)
	}

	description, _ := tool["description"].(string)
	return functionDeclaration(name, description, normalizeToolParameters(tool["parameters"]), tool["strict"])
}

func functionDeclaration(name, description string, parameters map[string]any, strict any) map[string]any {
	fn := map[string]any{
		"name":       name,
		"parameters": parameters,
	}
	if description != "" {
		fn["description"] = description
	}
	if strict != nil {
		fn["strict"] = strict
	}
	return map[string]any{"type": openaiBlockFunction, "function": fn}
}

// normalizeToolParameters guarantees an object schema always carries a
// properties field, which the Codex Responses API requires.
func normalizeToolParameters(raw any) map[string]any {
	params, ok := raw.(map[string]any)
	if !ok || params == nil {
		return map[string]any{"type": "object", "properties": map[string]any{}}
	}
	if schemaType, _ := params["type"].(string); schemaType == "object" {
		if _, has := params["properties"]; !has {
			params["properties"] = map[string]any{}
		}
	}
	return params
}

// hostedToolChoiceTypes are the hosted (server-side) tool kinds a Responses
// tool_choice may pin. Chat Completions has no hosted tools, so a choice
// pinning one cannot be expressed there and must relax to "auto" — the same
// drop convertResponsesTool applies to the nameless hosted declarations.
var hostedToolChoiceTypes = map[string]bool{
	"web_search": true, "web_search_preview": true,
	"web_search_2025_08_26": true, "web_search_preview_2025_03_11": true,
	"file_search": true, "code_interpreter": true, "image_generation": true,
	"computer_use_preview": true, "mcp": true,
}

// relaxHostedToolChoice rewrites a tool_choice that pins a hosted tool to
// "auto". A hosted declaration was already dropped by applyTools, so the pin
// references no declared tool; forwarding it verbatim reaches upstreams that
// validate the choice against their own tool set and answer with a hard
// failure (a Responses-lane model on the Chat wire rejects {"type":"web_search"}
// on sight). "auto" keeps the turn's declared function tools usable.
func relaxHostedToolChoice(envelope map[string]any) {
	choice, ok := envelope["tool_choice"].(map[string]any)
	if !ok {
		return
	}
	if typ, _ := choice["type"].(string); hostedToolChoiceTypes[strings.TrimSpace(typ)] {
		envelope["tool_choice"] = "auto"
	}
}
