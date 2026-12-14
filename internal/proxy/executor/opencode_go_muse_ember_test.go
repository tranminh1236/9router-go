package executor

import (
	json "encoding/json/v2"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"9router/proxy/internal/providers"
)

func TestRelease061GoMuseEmberUsesConsoleAPI(t *testing.T) {
	for _, model := range []string{"muse-ember-1.1-free", "ocg/muse-ember-1.1-free(high)"} {
		t.Run(model, func(t *testing.T) {
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/openai/v1/responses" || r.Header.Get("Authorization") != "Bearer sample" ||
					r.Header.Get("x-opencode-client") != "" || r.Header.Get("x-opencode-session") != "" {
					t.Error("request did not use the Console Go API")
				}
				var body map[string]any
				if err := json.UnmarshalRead(r.Body, &body); err != nil {
					t.Error(err)
				}
				if _, ok := body["stop"]; ok || body["model"] != "muse-ember-1.1-free" {
					t.Errorf("unexpected request payload: %v", body)
				}
				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprint(w, "data: {\"type\":\"response.output_text.delta\",\"delta\":\"ok\"}\n\n")
				fmt.Fprint(w, "data: {\"type\":\"response.completed\",\"response\":{}}\n\n")
			}))
			defer upstream.Close()
			cfg := &providers.ProviderConfig{BaseURL: upstream.URL + "/openai/v1/chat/completions"}
			req := &Request{Ctx: t.Context(), APIKey: "sample", Config: cfg, Client: upstream.Client(),
				Body: []byte(fmt.Sprintf(`{"model":%q,"messages":[{"role":"user","content":"hi"}],"stop":["end"]}`, model))}
			if err := ForwardOpencodeGo(httptest.NewRecorder(), req); err != nil {
				t.Fatal(err)
			}
		})
	}
}
