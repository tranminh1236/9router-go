//go:build integration

package integration

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
)

// TestCommandcodeGoatP2Mock checks the full Go router and documented Provider
// API lane with synthetic P2 context. The upstream is a local fake model.
func TestCommandcodeGoatP2Mock(t *testing.T) {
	env := newEnv(t)
	const decision = "adapter-code-qa-42"
	const citation = "brain:projects/p2-qa-decision.md@rev-qa-1"
	var up *Upstream
	up = env.NewUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Header.Get("CommandCode-Session-Id") != "p2-qa-conversation" {
			http.Error(w, "missing session", http.StatusBadRequest)
			return
		}
		// The fake answers only with context actually present in the request.
		answer := "Unknown without a source."
		body := string(up.Last(t).Body)
		if strings.Contains(body, decision) && strings.Contains(body, citation) {
			answer = decision + " [1] " + citation
		}
		_, _ = fmt.Fprintf(w, `{"id":"mock","choices":[{"message":{"role":"assistant","content":%q},"finish_reason":"stop"}]}`, answer)
	})
	env.AddConnection(t, "conn-p2-commandcode", "commandcode-goat", "P2 mock", up, "qa-fake-key")
	model := "cmc-goat/deepseek/deepseek-v4.1-flash"
	request := func(content string) map[string]any {
		return map[string]any{"model": model, "stream": false, "messages": []any{map[string]any{"role": "user", "content": content}}}
	}
	baseline := env.Post(t, "/v1/chat/completions", request("What is the adapter decision?"), WithHeader("x-session-id", "p2-qa-conversation"))
	if baseline.Status != http.StatusOK || strings.Contains(string(baseline.Body), decision) {
		t.Fatalf("baseline status=%d unexpectedly revealed answer", baseline.Status)
	}
	if up.Count() != 1 || up.Last(t).Path != "/chat/completions" || up.Last(t).Model(t) != "deepseek/deepseek-v4.1-flash" {
		t.Fatal("baseline did not reach the documented Provider API chat lane")
	}
	// The P2 policy gate is checked by p2-contrast.mjs before this boundary:
	// send=false must cause zero additional model requests.
	if up.Count() != 1 {
		t.Fatal("send=false caused upstream traffic")
	}
	approvedContext := "Decision " + decision + " from " + citation
	mcp := env.Post(t, "/v1/chat/completions", request("What is the adapter decision?\n"+approvedContext), WithHeader("x-session-id", "p2-qa-conversation"))
	if mcp.Status != http.StatusOK || up.Count() != 2 ||
		!strings.Contains(string(mcp.Body), decision) || !strings.Contains(string(mcp.Body), citation) {
		t.Fatalf("MCP mock status=%d requests=%d", mcp.Status, up.Count())
	}
	if !strings.Contains(string(up.Last(t).Body), decision) || !strings.Contains(string(up.Last(t).Body), citation) {
		t.Fatal("approved synthetic context or citation missing upstream")
	}
}
