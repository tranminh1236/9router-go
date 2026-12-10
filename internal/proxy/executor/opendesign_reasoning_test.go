package executor

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"9router/proxy/internal/providers"
	"9router/proxy/internal/translator"
)

func TestOpenDesignReasoningLanes(t *testing.T) {
	for _, tc := range []struct {
		name, fixture, model, path string
		client                     translator.ClientFormat
		bridge                     bool
	}{
		{"chat", "chat", "deepseek-v4.1-flash", "/v1/chat/completions", translator.ClientFormatChat, false},
		{"chat-to-responses", "chat", "deepseek-v4.1-flash", "/v1/chat/completions", translator.ClientFormatResponses, true},
		{"native-responses", "responses", "deepseek-v4-pro", "/v1/responses", translator.ClientFormatResponses, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fixture, err := os.ReadFile("../../../docs/parity/harness/fixtures/v0.5.131/opendesign-" + tc.fixture + ".sse")
			if err != nil {
				t.Fatal(err)
			}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != tc.path || r.Method != "POST" || r.Header.Get("Authorization") != "Bearer sk-amr-test" {
					t.Errorf("unexpected upstream request: %s %s", r.Method, r.URL.Path)
				}
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = w.Write(fixture)
			}))
			defer server.Close()
			ctx := translator.WithUsageCapture(translator.WithClientFormat(context.Background(), tc.client))
			if tc.bridge {
				ctx = translator.WithResponsesBridge(ctx)
			}
			var logged bytes.Buffer
			rec := httptest.NewRecorder()
			err = Get("opendesign")(rec, &Request{
				Ctx: ctx, Client: server.Client(), APIKey: "sk-amr-test", IsStream: true,
				Config: &providers.ProviderConfig{BaseURL: server.URL + "/v1/chat/completions"},
				Body:   fmt.Appendf(nil, `{"model":%q,"stream":true}`, tc.model), ResponseBuf: &logged,
			})
			if err != nil || rec.Code != http.StatusOK {
				t.Fatalf("status %d, error %v, body %s", rec.Code, err, rec.Body)
			}
			usage := translator.GetAndClearUsage(ctx)
			if usage == nil || usage.PromptTokens != 19 || usage.CompletionTokens != 7 || usage.ReasoningTokens() != 4 {
				t.Fatalf("unexpected stream usage: %+v", usage)
			}
			out := rec.Body.String()
			switch tc.name {
			case "chat":
				for _, want := range []string{`"reasoning":"thinking one"`, `"reasoning_content":"thinking one"`, `"reasoning_content":" thinking two"`, "synthetic answer", "data: [DONE]"} {
					if !strings.Contains(out, want) {
						t.Errorf("missing %s in %s", want, out)
					}
				}
				if strings.Count(out, `"reasoning_content":`) != 2 || strings.Contains(out, `"reasoning_content":"legacy alias"`) {
					t.Fatalf("reasoning duplicated or replaced: %s", out)
				}
			case "chat-to-responses":
				for _, want := range []string{"event: response.reasoning_summary_text.delta", "thinking one", " thinking two", "event: response.completed", `"input_tokens":19`, `"output_tokens":7`} {
					if !strings.Contains(out, want) {
						t.Errorf("missing %s in %s", want, out)
					}
				}
				if strings.Contains(out, "legacy alias") || strings.Contains(out, "chat.completion.chunk") {
					t.Fatalf("unexpected alias or chat frame: %s", out)
				}
			case "native-responses":
				if !bytes.Equal(rec.Body.Bytes(), fixture) {
					t.Fatalf("native SSE changed: %s", out)
				}
			}
		})
	}
}
