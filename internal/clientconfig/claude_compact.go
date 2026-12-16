package clientconfig

import (
	"encoding/json"
	"errors"
	"io/fs"
	"strings"

	"9router/proxy/internal/handlerutil"
)

const (
	compactRestoreKey   = "_9routerCompactRestore"
	claudeHeadersKey    = "ANTHROPIC_CUSTOM_HEADERS"
	claudeHintsKey      = "CLAUDE_CODE_GATEWAY_HINT_HEADERS"
	claudePrecomputeKey = "precomputeCompactionEnabled"
)

func splitClaudeCompactHeader(headers string) (model, other string) {
	var lines []string
	for _, line := range strings.Split(strings.ReplaceAll(headers, "\r\n", "\n"), "\n") {
		name, value, ok := strings.Cut(line, ":")
		if ok && strings.EqualFold(strings.TrimSpace(name), handlerutil.CompactModelHeader) {
			model = strings.TrimSpace(value)
			continue
		}
		lines = append(lines, line)
	}
	return model, strings.Join(lines, "\n")
}

func claudeCompactEdits(file TargetFile, model string) ([]Edit, error) {
	var parser *jsonParser
	var root *jsonNode
	guard, err := resolveGuard(file.Dir, relFromDir(file.Dir, file.Path))
	if err == nil {
		body, err := readThroughGuard(guard)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
		if len(body) > 0 {
			parser, root, err = parseJSONC(body)
			if err != nil {
				return nil, err
			}
		}
	} else if !errors.Is(err, ErrBaseMissing) {
		return nil, err
	}

	env := jsonChild(root, "env")
	restore := jsonChild(root, compactRestoreKey)
	hints := jsonScalar[string](parser, env, claudeHintsKey)
	precompute := jsonScalar[bool](parser, root, claudePrecomputeKey)
	current, headers := splitClaudeCompactHeader(jsonScalar[string](parser, env, claudeHeadersKey))
	headerPath := []string{"env", claudeHeadersKey}
	hintsPath := []string{"env", claudeHintsKey}
	precomputePath := []string{claudePrecomputeKey}
	restorePath := []string{compactRestoreKey}
	if model != "" {
		if headers != "" {
			headers += "\n"
		}
		edits := []Edit{
			{KeyPath: headerPath, Value: headers + strings.ToLower(handlerutil.CompactModelHeader) + ": " + model, CreateIfMissing: true},
			{KeyPath: hintsPath, Value: "1", CreateIfMissing: true},
			{KeyPath: precomputePath, ValueJSON: "false", CreateIfMissing: true},
		}
		if restore == nil {
			previous := map[string]json.RawMessage{}
			if raw := jsonScalarBytes(parser, env, claudeHintsKey); len(raw) > 0 {
				previous["hints"] = raw
			}
			if raw := jsonScalarBytes(parser, root, claudePrecomputeKey); len(raw) > 0 {
				previous["precompute"] = raw
			}
			b, err := json.Marshal(previous)
			if err != nil {
				return nil, err
			}
			edits = append(edits, Edit{KeyPath: restorePath, ValueJSON: string(b), CreateIfMissing: true})
		}
		return edits, nil
	}
	if current == "" && restore == nil {
		return nil, nil
	}
	edits := []Edit{{KeyPath: headerPath, Value: headers, Delete: headers == "", CreateIfMissing: headers != ""}}
	if restore != nil {
		if hints == "1" {
			raw := jsonScalarBytes(parser, restore, "hints")
			edits = append(edits, Edit{KeyPath: hintsPath, ValueJSON: string(raw), Delete: len(raw) == 0})
		}
		if !precompute && string(jsonScalarBytes(parser, root, claudePrecomputeKey)) == "false" {
			raw := jsonScalarBytes(parser, restore, "precompute")
			edits = append(edits, Edit{KeyPath: precomputePath, ValueJSON: string(raw), Delete: len(raw) == 0})
		}
		edits = append(edits, Edit{KeyPath: restorePath, Delete: true})
	}
	return edits, nil
}

func jsonChild(parent *jsonNode, name string) *jsonNode {
	if parent == nil {
		return nil
	}
	if member := findJSONMember(parent, name); member != nil {
		return member.val
	}
	return nil
}

func jsonScalarBytes(parser *jsonParser, parent *jsonNode, name string) []byte {
	node := jsonChild(parent, name)
	if node == nil || node.isContainer() {
		return nil
	}
	token := parser.toks[node.tok]
	return parser.src[token.off : token.off+token.len]
}

func jsonScalar[T any](parser *jsonParser, parent *jsonNode, name string) T {
	var value T
	if raw := jsonScalarBytes(parser, parent, name); len(raw) > 0 {
		_ = json.Unmarshal(raw, &value)
	}
	return value
}
