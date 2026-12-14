package chat

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	json "encoding/json/v2"

	"9router/proxy/internal/db"
)

func TestRelease062KimiResponsesCombo(t *testing.T) {
	const (
		chatURL       = "http://127.0.0.1:30001/v1/chat/completions"
		nativeURL     = "https://api.moonshot.ai/v1/responses"
		codeURL       = "https://api.kimi.com/coding/v1/responses"
		chatSecondURL = "http://127.0.0.1:30002/v1/chat/completions"
	)
	tests := []struct {
		name, endpoint, secondModel             string
		stream, hosted, rotate, stopAfterOutput bool
		wantStatus                              int
		wantCalls                               []string
	}{
		{name: "Chat 429 to K3 JSON", secondModel: "kimi/kimi-k3", wantStatus: 200, wantCalls: []string{chatURL, nativeURL}},
		{name: "Chat 429 to K3 SSE", secondModel: "kimi/kimi-k3", stream: true, wantStatus: 200, wantCalls: []string{chatURL, nativeURL}},
		{name: "hosted JSON skips Chat", secondModel: "kimi/kimi-k3", hosted: true, wantStatus: 200, wantCalls: []string{nativeURL}},
		{name: "hosted SSE rotates K3.1 accounts", secondModel: "kimi/kimi-k3.1-pro", stream: true, hosted: true, rotate: true, wantStatus: 200, wantCalls: []string{nativeURL, nativeURL}},
		{name: "hosted fields with no native member", hosted: true, wantStatus: 400},
		{name: "Chat 429 to Kimi Code", secondModel: "kimi-coding/kimi-k2.6", wantStatus: 200, wantCalls: []string{chatURL, codeURL}},
		{name: "Chat 429 to K2.6 bridge", secondModel: "kimi/kimi-k2.6", wantStatus: 200, wantCalls: []string{chatURL, "https://api.moonshot.ai/v1/chat/completions"}},
		{name: "ordinary Chat Combo", endpoint: "/v1/chat/completions", secondModel: "openai/gpt-4.1", wantStatus: 200, wantCalls: []string{chatURL, chatSecondURL}},
		{name: "output already committed", secondModel: "kimi/kimi-k3", stream: true, stopAfterOutput: true, wantStatus: 200, wantCalls: []string{chatURL}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			database, cleanup := setupChatTestDB(t)
			defer cleanup()
			seedConnDB(t, database, "openai", "chat-first", "fixture-chat", chatURL)
			if tt.secondModel != "" {
				provider, _, _ := strings.Cut(tt.secondModel, "/")
				switch provider {
				case "kimi":
					seedConnDB(t, database, "kimi", "kimi-primary", "fixture-platform", "")
					if tt.rotate {
						seedConnDB(t, database, "kimi", "kimi-secondary", "fixture-secondary", "https://api.moonshot.ai/v1/chat/completions")
						if _, err := database.Exec(`UPDATE providerConnections SET priority=2 WHERE id='kimi-secondary'`); err != nil {
							t.Fatal(err)
						}
					}
				case "kimi-coding":
					seedConnDB(t, database, provider, "kimi-code", "sk-kimi-fixture", "")
				case "openai":
					seedConnDB(t, database, provider, "chat-second", "fixture-second", chatSecondURL)
					if _, err := database.Exec(`UPDATE providerConnections SET priority=2 WHERE id='chat-second'`); err != nil {
						t.Fatal(err)
					}
				}
			}
			members := []string{"openai/gpt-4o"}
			if tt.secondModel != "" {
				members = append(members, tt.secondModel)
			}
			encoded, err := json.Marshal(members)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = database.Exec(`INSERT INTO combos (id,name,kind,models,createdAt,updatedAt) VALUES ('combo-fixture','combo-fixture','fallback',?,'2026-07-18T00:00:00Z','2026-07-18T00:00:00Z')`, string(encoded)); err != nil {
				t.Fatal(err)
			}

			h := NewChatHandler(db.NewRepo(database))
			var calls []string
			h.Client = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				calls = append(calls, r.URL.String())
				raw, err := io.ReadAll(r.Body)
				if err != nil {
					return nil, err
				}
				var body map[string]any
				if err = json.Unmarshal(raw, &body); err != nil {
					return nil, err
				}
				reply := httptest.NewRecorder()
				if r.URL.String() == nativeURL || r.URL.String() == codeURL {
					_, model, _ := strings.Cut(tt.secondModel, "/")
					if body["input"] != "original tiếng Việt" || body["messages"] != nil || body["stream_options"] != nil || body["model"] != model {
						t.Errorf("native payload lost original fields: %s", raw)
					}
					if tt.hosted && (!strings.Contains(string(raw), `"type":"web_search"`) || !strings.Contains(string(raw), `"ttl":"1h"`)) {
						t.Errorf("native payload lost hosted fields: %s", raw)
					}
					if tt.rotate && r.Header.Get("Authorization") == "Bearer fixture-platform" {
						writeComboFixtureQuota(reply)
					} else {
						if tt.rotate && r.Header.Get("Authorization") != "Bearer fixture-secondary" {
							t.Error("fallback did not select the second Platform credential")
						}
						writeComboFixtureResponses(reply, tt.stream || r.URL.String() == codeURL)
					}
				} else {
					if tt.hosted || body["input"] != nil || body["messages"] == nil ||
						!strings.Contains(string(raw), "original tiếng Việt") || strings.Contains(string(raw), "prompt_cache_options") {
						t.Errorf("unexpected Chat payload: %s", raw)
					}
					switch {
					case tt.stopAfterOutput:
						reply.Header().Set("Content-Type", "text/event-stream")
						fmt.Fprint(reply, "data: {\"id\":\"fixture\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"fixture output\"}}]}\n\n")
						fmt.Fprint(reply, "event: error\ndata: {\"error\":{\"message\":\"fixture after output\"}}\n\n")
					case r.URL.String() == chatURL:
						writeComboFixtureQuota(reply)
					default:
						reply.Header().Set("Content-Type", "application/json")
						fmt.Fprint(reply, `{"id":"fixture","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"fixture output"},"finish_reason":"stop"}]}`)
					}
				}
				return reply.Result(), nil
			})}
			endpoint := tt.endpoint
			input := `"input":"original tiếng Việt"`
			if endpoint == "" {
				endpoint = "/v1/responses"
			} else {
				input = `"messages":[{"role":"user","content":"original tiếng Việt"}]`
			}
			if tt.hosted {
				input += `,"tools":[{"type":"web_search"}],"prompt_cache_options":{"mode":"implicit","ttl":"1h"}`
			}
			req := httptest.NewRequest(http.MethodPost, endpoint, strings.NewReader(fmt.Sprintf(`{"model":"combo-fixture","stream":%t,%s}`, tt.stream, input)))
			rec := httptest.NewRecorder()
			if endpoint == "/v1/responses" {
				h.HandleResponses(rec, req)
			} else {
				h.HandleChatCompletions(rec, req)
			}
			out := rec.Body.String()
			if rec.Code != tt.wantStatus || !slices.Equal(calls, tt.wantCalls) {
				t.Fatalf("calls=%v, HTTP %d: %s", calls, rec.Code, out)
			}
			switch {
			case tt.wantStatus == 400:
				if !strings.Contains(out, "unsupported_model_endpoint") || !strings.Contains(out, "web_search") {
					t.Fatalf("want local hosted-tool refusal: %s", out)
				}
			case !strings.Contains(out, "fixture output"):
				t.Fatalf("missing output: %s", out)
			case endpoint == "/v1/chat/completions":
				if !strings.Contains(out, "chat.completion") {
					t.Fatalf("expected original Chat contract: %s", out)
				}
			case tt.stream && !tt.stopAfterOutput:
				if !strings.Contains(out, "event: response.completed") {
					t.Fatalf("missing Responses terminal: %s", out)
				}
			case !tt.stream:
				var response map[string]any
				if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil || response["object"] != "response" {
					t.Fatalf("expected Responses JSON: %s", out)
				}
			}
		})
	}
}

func writeComboFixtureQuota(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusTooManyRequests)
	fmt.Fprint(w, `{"error":{"code":"insufficient_quota","message":"fixture account quota exhausted"}}`)
}

func writeComboFixtureResponses(w http.ResponseWriter, stream bool) {
	const reply = `{"id":"fixture","object":"response","status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"fixture output"}]}]}`
	if !stream {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, reply)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	fmt.Fprint(w, "event: response.output_text.delta\ndata: {\"type\":\"response.output_text.delta\",\"delta\":\"fixture output\"}\n\n")
	fmt.Fprintf(w, "event: response.completed\ndata: {\"type\":\"response.completed\",\"response\":%s}\n\n", reply)
}

func TestRelease062ResponsesNamespaceBridge(t *testing.T) {
	const (
		function = `{"type":"function","name":"forecast","parameters":{"type":"object","properties":{}}}`
		custom   = `{"type":"custom","name":"annotate","description":"Record a fixture label"}`
		hosted   = `{"type":"web_search"}`
	)
	tests := []struct {
		name, args, model, refusal string
		wantTools                  []string
		native                     bool
	}{
		{name: "namespace function", args: `"input":"fixture","tools":[{"type":"namespace","name":"weather","tools":[` + function + `]}]`, wantTools: []string{"forecast"}},
		{name: "namespace function and custom", args: `"input":"fixture","tools":[{"type":"namespace","name":"weather","tools":[` + function + `,` + custom + `]}]`, wantTools: []string{"forecast", "annotate"}},
		{name: "alternate child containers and nested groups", args: `"input":"fixture","tools":[{"type":"namespace","name":"weather","functions":[` + function + `],"items":[{"type":"namespace","name":"notes","tools":[` + custom + `]}]}]`, wantTools: []string{"forecast", "annotate"}},
		{name: "direct K2.6 uses same bridge", model: "kimi/kimi-k2.6", args: `"input":"fixture","tools":[{"type":"namespace","name":"notes","tools":[` + custom + `]}]`, wantTools: []string{"annotate"}},
		{name: "hosted child refuses whole namespace", args: `"input":"fixture","tools":[{"type":"namespace","name":"weather","tools":[` + function + `,` + hosted + `]}]`, refusal: "web_search"},
		{name: "named hosted child remains unsupported", args: `"input":"fixture","tools":[{"type":"namespace","name":"weather","tools":[{"type":"mcp","name":"fixture"}]}]`, refusal: "mcp"},
		{name: "nameless child refuses whole namespace", args: `"input":"fixture","tools":[{"type":"namespace","name":"weather","tools":[` + function + `,{"type":"function"}]}]`, refusal: "named Chat function"},
		{name: "additional tools use same validation", args: `"input":[{"type":"message","role":"user","content":"fixture"},{"type":"additional_tools","tools":[{"type":"namespace","name":"weather","tools":[` + function + `,` + hosted + `]}]}]`, refusal: "web_search"},
		{name: "mixed top-level tools fall back intact", args: `"input":"fixture","tools":[{"type":"namespace","name":"weather","tools":[` + function + `]},` + hosted + `]`, native: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			database, cleanup := setupChatTestDB(t)
			defer cleanup()
			const chatURL = "http://127.0.0.1:30110/v1/chat/completions"
			const nativeURL = "https://api.moonshot.ai/v1/responses"
			seedConnDB(t, database, "openai", "namespace-chat", "fixture-chat", chatURL)
			seedConnDB(t, database, "kimi", "namespace-platform", "fixture-platform", "")
			members := `["openai/gpt-4o","openai/gpt-4.1"]`
			if tt.native {
				members = `["openai/gpt-4o","kimi/kimi-k3"]`
			}
			if _, err := database.Exec(`INSERT INTO combos (id,name,kind,models,createdAt,updatedAt) VALUES ('combo-ns','combo-ns','fallback',?,'2026-07-18T00:00:00Z','2026-07-18T00:00:00Z')`, members); err != nil {
				t.Fatal(err)
			}
			h := NewChatHandler(db.NewRepo(database))
			model := tt.model
			wantURL := chatURL
			if model == "" {
				model = "combo-ns"
			} else {
				wantURL = "https://api.moonshot.ai/v1/chat/completions"
			}
			if tt.native {
				wantURL = nativeURL
			}
			calls := 0
			h.Client = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				calls++
				raw, err := io.ReadAll(r.Body)
				if err != nil {
					return nil, err
				}
				if r.Method != http.MethodPost || r.URL.String() != wantURL {
					t.Errorf("unexpected outbound: %s %s", r.Method, r.URL)
				}
				var body struct {
					Input    any   `json:"input"`
					Messages []any `json:"messages"`
					Tools    []struct {
						Type     string `json:"type"`
						Function struct {
							Name       string         `json:"name"`
							Parameters map[string]any `json:"parameters"`
						} `json:"function"`
					} `json:"tools"`
				}
				if err = json.Unmarshal(raw, &body); err != nil {
					return nil, err
				}
				reply := httptest.NewRecorder()
				if tt.native {
					if body.Input != "fixture" || body.Messages != nil || len(body.Tools) != 2 || body.Tools[0].Type != "namespace" || body.Tools[1].Type != "web_search" || !strings.Contains(string(raw), `"name":"forecast"`) {
						t.Errorf("native tools or input changed: %s", raw)
					}
					writeComboFixtureResponses(reply, false)
					return reply.Result(), nil
				}
				var names []string
				for _, tool := range body.Tools {
					if tool.Type != "function" {
						t.Errorf("unexpected Chat tool type %q", tool.Type)
					}
					names = append(names, tool.Function.Name)
					if tool.Function.Name == "annotate" {
						props, _ := tool.Function.Parameters["properties"].(map[string]any)
						if props["input"] == nil {
							t.Errorf("custom tool lost raw input schema: %s", raw)
						}
					}
				}
				if body.Input != nil || body.Messages == nil || !slices.Equal(names, tt.wantTools) {
					t.Errorf("unexpected bridged payload: %s", raw)
				}
				reply.Header().Set("Content-Type", "application/json")
				fmt.Fprint(reply, `{"id":"fixture","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"fixture output"},"finish_reason":"stop"}]}`)
				return reply.Result(), nil
			})}
			rec := httptest.NewRecorder()
			h.HandleResponses(rec, httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(
				fmt.Sprintf(`{"model":%q,%s}`, model, tt.args))))
			if tt.refusal != "" {
				if calls != 0 || rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "unsupported_model_endpoint") || !strings.Contains(rec.Body.String(), tt.refusal) {
					t.Fatalf("want local refusal %q, calls=%d HTTP %d: %s", tt.refusal, calls, rec.Code, rec.Body.String())
				}
				return
			}
			var response map[string]any
			if err := json.Unmarshal(rec.Body.Bytes(), &response); calls != 1 || rec.Code != http.StatusOK || err != nil ||
				response["object"] != "response" || !strings.Contains(rec.Body.String(), "fixture output") {
				t.Fatalf("want one outbound and Responses JSON, calls=%d HTTP %d: %s", calls, rec.Code, rec.Body.String())
			}
		})
	}
}
