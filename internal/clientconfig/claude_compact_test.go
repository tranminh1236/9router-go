package clientconfig

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestClaudeCompactModelApplyAndClear(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, ".claude")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "settings.json")
	before := `{"env":{"ANTHROPIC_CUSTOM_HEADERS":"Example: synthetic","CLAUDE_CODE_GATEWAY_HINT_HEADERS":"0"},"precomputeCompactionEnabled":true}`
	if err := os.WriteFile(path, []byte(before), 0600); err != nil {
		t.Fatal(err)
	}
	a := newClaudeAdapter()
	model := "openai/compact"
	opts := Options{Home: home, BaseURL: "http://127.0.0.1:20130", CompactModel: &model}
	for range 2 {
		if _, err := a.Apply(opts); err != nil {
			t.Fatal(err)
		}
	}
	current, err := a.(CurrentConfigReader).Current(opts)
	if err != nil || current["compactModel"] != model {
		t.Fatalf("current compact model = %v, err = %v", current["compactModel"], err)
	}
	model = ""
	if _, err := a.Apply(opts); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	parser, root, err := parseJSONC(raw)
	if err != nil {
		t.Fatal(err)
	}
	env := jsonChild(root, "env")
	if jsonScalar[string](parser, env, claudeHeadersKey) != "Example: synthetic" ||
		jsonScalar[string](parser, env, claudeHintsKey) != "0" ||
		!jsonScalar[bool](parser, root, claudePrecomputeKey) ||
		strings.Contains(string(raw), compactRestoreKey) {
		t.Fatalf("settings were not restored: %s", raw)
	}
}
