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
	"9router/proxy/internal/proxy"
)

func TestRelease062ResponsesCustomToolBridge(t *testing.T) {
	const (
		custom   = `{"type":"custom","name":"annotate","description":"Record a fixture note"}`
		function = `{"type":"function","name":"forecast","parameters":{"type":"object","properties":{}}}`
		group    = `{"type":"namespace","name":"weather","tools":[` + function + `,` + custom + `]}`
		pin      = `{"type":"custom","name":"annotate"}`
	)
	tests := []struct {
		name, model, tools, choice, wantChoice string
		stream                                 bool
		wantTools, replyTools                  []string
	}{
		{name: "direct OpenAI forced custom JSON", model: "openai/gpt-4o", tools: custom, choice: pin, wantChoice: "annotate", wantTools: []string{"annotate"}, replyTools: []string{"annotate"}},
		{name: "direct Kimi bridge forced namespace custom JSON", model: "kimi/kimi-k2.6", tools: group, choice: pin, wantChoice: "annotate", wantTools: []string{"forecast", "annotate"}, replyTools: []string{"annotate"}},
		{name: "Combo namespace forced custom SSE", model: "combo-custom", tools: group, choice: pin, wantChoice: "annotate", stream: true, wantTools: []string{"forecast", "annotate"}, replyTools: []string{"annotate"}},
		{name: "Combo required mixed calls JSON", model: "combo-custom", tools: group, choice: `"required"`, wantChoice: "required", wantTools: []string{"forecast", "annotate"}, replyTools: []string{"forecast", "annotate"}},
		{name: "Combo allowed custom SSE", model: "combo-custom", tools: group, choice: `{"type":"allowed_tools","mode":"required","tools":[{"type":"custom","name":"annotate"}]}`, wantChoice: "required", stream: true, wantTools: []string{"annotate"}, replyTools: []string{"annotate"}},
		{name: "direct allowed regular function JSON", model: "openai/gpt-4o", tools: group, choice: `{"type":"allowed_tools","mode":"required","tools":[{"type":"function","name":"forecast"}]}`, wantChoice: "required", wantTools: []string{"forecast"}, replyTools: []string{"forecast"}},
		{name: "custom choice cannot select ordinary function", model: "openai/gpt-4o", tools: function, choice: `{"type":"custom","name":"forecast"}`},
		{name: "custom choice with namespace qualifier stays local", model: "combo-custom", tools: group, choice: `{"type":"custom","name":"annotate","namespace":"weather"}`},
		{name: "ambiguous flattened custom name stays local", model: "combo-custom", tools: custom + `,{"type":"function","name":"annotate"}`, choice: pin},
		{name: "missing custom declaration stays local", model: "combo-custom", tools: group, choice: `{"type":"custom","name":"missing"}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			database, cleanup := setupChatTestDB(t)
			defer cleanup()
			const chatURL = "http://127.0.0.1:30115/v1/chat/completions"
			seedConnDB(t, database, "openai", "custom-chat", "fixture-chat", chatURL)
			seedConnDB(t, database, "kimi", "custom-kimi", "fixture-platform", "")
			if _, err := database.Exec(`INSERT INTO combos (id,name,kind,models,createdAt,updatedAt) VALUES ('combo-custom','combo-custom','fallback','["openai/gpt-4o","openai/gpt-4.1"]','2026-07-18T00:00:00Z','2026-07-18T00:00:00Z')`); err != nil {
				t.Fatal(err)
			}
			h := NewChatHandler(db.NewRepo(database))
			calls := 0
			h.Client = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				calls++
				wantURL := chatURL
				if tt.model == "kimi/kimi-k2.6" {
					wantURL = "https://api.moonshot.ai/v1/chat/completions"
				}
				if r.Method != http.MethodPost || r.URL.String() != wantURL {
					t.Errorf("unexpected outbound: %s %s", r.Method, r.URL)
				}
				raw, err := io.ReadAll(r.Body)
				if err != nil {
					return nil, err
				}
				var body struct {
					Choice any `json:"tool_choice"`
					Tools  []struct {
						Type     string `json:"type"`
						Function struct {
							Name string `json:"name"`
						} `json:"function"`
					} `json:"tools"`
				}
				if err = json.Unmarshal(raw, &body); err != nil {
					return nil, err
				}
				var names []string
				for _, tool := range body.Tools {
					if tool.Type != "function" {
						t.Errorf("unexpected Chat declaration: %s", raw)
					}
					names = append(names, tool.Function.Name)
				}
				if !slices.Equal(names, tt.wantTools) {
					t.Errorf("tools = %v, want %v", names, tt.wantTools)
				}
				if tt.wantChoice == "required" {
					if body.Choice != "required" {
						t.Errorf("unexpected required choice: %v", body.Choice)
					}
				} else {
					pin, _ := body.Choice.(map[string]any)
					fn, _ := pin["function"].(map[string]any)
					if pin["type"] != "function" || fn["name"] != tt.wantChoice {
						t.Errorf("unexpected forced choice: %v", body.Choice)
					}
				}
				return responseForCustomBridgeFixture(t, tt.stream, tt.replyTools), nil
			})}
			req := httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(fmt.Sprintf(
				`{"model":%q,"input":"fixture","stream":%t,"tools":[%s],"tool_choice":%s}`, tt.model, tt.stream, tt.tools, tt.choice)))
			rec := httptest.NewRecorder()
			h.HandleResponses(rec, req)
			if tt.wantChoice == "" {
				if calls != 0 || rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "custom tool_choice") {
					t.Fatalf("want local custom choice refusal, calls=%d HTTP %d: %s", calls, rec.Code, rec.Body.String())
				}
				return
			}
			if calls != 1 || rec.Code != http.StatusOK {
				t.Fatalf("calls=%d HTTP %d: %s", calls, rec.Code, rec.Body.String())
			}
			var response struct {
				Output []struct {
					ID        string  `json:"id"`
					Type      string  `json:"type"`
					Name      string  `json:"name"`
					CallID    string  `json:"call_id"`
					Input     *string `json:"input"`
					Arguments *string `json:"arguments"`
				} `json:"output"`
			}
			raw := rec.Body.Bytes()
			if tt.stream {
				foundCustomInput := false
				err := proxy.ScanStreamEvents(rec.Body, func(event proxy.SSEEvent) bool {
					if event.Event == "response.custom_tool_call_input.done" && strings.Contains(string(event.Data), `"item_id":"ctc_call_annotate"`) &&
						strings.Contains(string(event.Data), `"input":"fixture note"`) {
						foundCustomInput = true
					}
					if event.Event == "response.completed" {
						var frame struct {
							Response map[string]any `json:"response"`
						}
						if err := json.Unmarshal(event.Data, &frame); err != nil {
							t.Error(err)
						}
						raw, _ = json.Marshal(frame.Response)
					}
					return true
				})
				if err != nil || !foundCustomInput {
					t.Fatalf("missing matching SSE custom input event: %v", err)
				}
			}
			if err := json.Unmarshal(raw, &response); err != nil || len(response.Output) != len(tt.replyTools) {
				t.Fatalf("unexpected response JSON: %s (%v)", raw, err)
			}
			for i, item := range response.Output {
				name := tt.replyTools[i]
				if item.Name != name || item.CallID != "call_"+name {
					t.Errorf("tool call lost identity: %+v", item)
				}
				if name == "annotate" {
					if item.Type != "custom_tool_call" || item.ID != "ctc_"+item.CallID || item.Input == nil || *item.Input != "fixture note" || item.Arguments != nil {
						t.Errorf("unexpected custom item: %+v", item)
					}
				} else if item.Type != "function_call" || item.ID != "fc_"+item.CallID || item.Arguments == nil || *item.Arguments != `{"city":"fixture"}` || item.Input != nil {
					t.Errorf("ordinary function misclassified: %+v", item)
				}
			}
		})
	}
}

func responseForCustomBridgeFixture(t *testing.T, stream bool, names []string) *http.Response {
	t.Helper()
	calls := make([]map[string]any, 0, len(names))
	for i, name := range names {
		args := `{"city":"fixture"}`
		if name == "annotate" {
			args = `{"input":"fixture note"}`
		}
		call := map[string]any{"id": "call_" + name, "type": "function", "function": map[string]any{"name": name, "arguments": args}}
		if stream {
			call["index"] = i
		}
		calls = append(calls, call)
	}
	reply := httptest.NewRecorder()
	object, field := "chat.completion", "message"
	if stream {
		object, field = "chat.completion.chunk", "delta"
	}
	body, err := json.Marshal(map[string]any{
		"id": "fixture", "object": object, "choices": []map[string]any{{
			"index": 0, "finish_reason": "tool_calls", field: map[string]any{"role": "assistant", "tool_calls": calls},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if stream {
		reply.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintf(reply, "data: %s\n\ndata: [DONE]\n\n", body)
	} else {
		reply.Header().Set("Content-Type", "application/json")
		reply.Write(body)
	}
	return reply.Result()
}
