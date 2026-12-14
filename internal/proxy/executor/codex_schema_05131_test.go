package executor

import (
	json "encoding/json/v2"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"9router/proxy/internal/providers"
)

func TestForwardCodex_Release05131ToolSchema(t *testing.T) {
	const schema = `{"type":"object","properties":{"uniqueItems":{"type":"array","uniqueItems":true,"items":{"type":"string","pattern":"^ok"}}},"$defs":{"uniqueItems":{"type":"array","uniqueItems":false}},"definitions":{"uniqueItems":{"type":"array","uniqueItems":true},"ahead":{"pattern":"x(?=y)"},"behind":{"pattern":"(?<!a)b"},"escaped":{"pattern":"\\(?=x"},"class":{"pattern":"[(?=]"} },"default":{"uniqueItems":true,"pattern":"\\p{L}"},"enum":[{"uniqueItems":true}]}`
	for _, tc := range []struct {
		name, provider, body string
		strip                bool
	}{
		{"chat function", "codex", `{"model":"gpt-5.6-terra","messages":[{"role":"user","content":"hi"}],"tools":[{"type":"function","function":{"name":"demo","parameters":` + schema + `}}]}`, true},
		{"responses namespace", "codex", `{"model":"gpt-5.6-terra","input":"hi","tools":[{"type":"namespace","name":"group","tools":[{"type":"function","name":"demo","parameters":` + schema + ` }]}]}`, true},
		{"perplexity", "perplexity-agent", `{"model":"test","input":"hi","tools":[{"type":"function","name":"demo","parameters":` + schema + `}]}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var req struct {
					Tools []struct {
						Parameters map[string]any `json:"parameters"`
						Tools      []struct {
							Parameters map[string]any `json:"parameters"`
						} `json:"tools"`
					} `json:"tools"`
				}
				if err := json.UnmarshalRead(r.Body, &req); err != nil || len(req.Tools) != 1 {
					t.Errorf("unexpected upstream body: %+v, %v", req, err)
					w.WriteHeader(400)
					return
				}
				params := req.Tools[0].Parameters
				if len(req.Tools[0].Tools) == 1 {
					params = req.Tools[0].Tools[0].Parameters
				}
				for _, key := range []string{"properties", "$defs", "definitions"} {
					named, _ := params[key].(map[string]any)
					schema, ok := named["uniqueItems"].(map[string]any)
					_, present := schema["uniqueItems"]
					if !ok || present == tc.strip {
						t.Errorf("%s: uniqueItems constraint present = %v, map entry present = %v", key, present, ok)
					}
				}
				definitions := params["definitions"].(map[string]any)
				for _, name := range []string{"ahead", "behind", "escaped", "class"} {
					_, present := definitions[name].(map[string]any)["pattern"]
					want := !tc.strip || name == "escaped" || name == "class"
					if present != want {
						t.Errorf("%s pattern present = %v, want %v", name, present, want)
					}
				}
				literal, _ := params["default"].(map[string]any)
				enum, _ := json.Marshal(params["enum"])
				if literal["uniqueItems"] != true || literal["pattern"] != `\p{L}` || !strings.Contains(string(enum), `"uniqueItems":true`) {
					t.Errorf("literal data changed: %v %s", literal, enum)
				}
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = w.Write([]byte("data: {\"type\":\"response.output_text.delta\",\"delta\":\"ok\"}\n\n"))
			}))
			defer server.Close()
			err := ForwardCodex(httptest.NewRecorder(), &Request{Ctx: t.Context(), Provider: tc.provider,
				Client: server.Client(), Config: &providers.ProviderConfig{BaseURL: server.URL}, Body: []byte(tc.body), IsStream: true})
			if err != nil {
				t.Fatal(err)
			}
		})
	}
}
