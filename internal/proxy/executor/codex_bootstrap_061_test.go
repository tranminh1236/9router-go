package executor

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"9router/proxy/internal/providers"
	"9router/proxy/internal/proxy"
	"9router/proxy/internal/translator"
)

func TestRelease061CodexBootstrap(t *testing.T) {
	for _, native := range []bool{true, false} {
		for _, healthy := range []bool{true, false} {
			t.Run(fmt.Sprintf("native=%t/healthy=%t", native, healthy), func(t *testing.T) {
				upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("Content-Type", "text/event-stream")
					fmt.Fprint(w, "data: {\"type\":\"response.created\",\"response\":{\"id\":\"fixture\"}}\n\n")
					fmt.Fprint(w, "data: {\"type\":\"response.metadata\",\"response_id\":\"fixture\"}\n\n")
					// Queue data heartbeats and SSE comments carry no completion.
					for range 20 {
						fmt.Fprint(w, ": keep-alive\n\ndata: {\"type\":\"keepalive\"}\n\n")
					}
					w.(http.Flusher).Flush()
					if !healthy {
						fmt.Fprint(w, "event: error\ndata: {\"type\":\"error\",\"error\":{\"code\":\"server_is_overloaded\",\"message\":\"busy\"}}\n\n")
					} else {
						fmt.Fprint(w, "data: {\"type\":\"response.output_text.delta\",\"delta\":\"ready\"}\n\n")
						fmt.Fprint(w, "data: {\"type\":\"response.completed\",\"response\":{}}\n\n")
					}
				}))
				defer upstream.Close()
				ctx := t.Context()
				if native {
					ctx = translator.WithClientFormat(ctx, translator.ClientFormatResponses)
				}
				w := httptest.NewRecorder()
				err := ForwardCodex(w, &Request{Ctx: ctx, Provider: "codex", Config: &providers.ProviderConfig{BaseURL: upstream.URL},
					Client: upstream.Client(), Body: []byte(`{"model":"fixture","input":"hello","stream":true}`), IsStream: true})
				if !healthy {
					var failure *proxy.UpstreamError
					if !errors.As(err, &failure) || failure.StatusCode != 503 || w.Flushed || w.Body.Len() != 0 {
						t.Fatalf("overload committed: %t %q %v", w.Flushed, w.Body.String(), err)
					}
				} else if err != nil || !strings.Contains(w.Body.String(), "ready") ||
					(native && !strings.Contains(w.Body.String(), "response.metadata")) {
					t.Fatalf("successful stream lost bytes: %q %v", w.Body.String(), err)
				}
			})
		}
	}
}
