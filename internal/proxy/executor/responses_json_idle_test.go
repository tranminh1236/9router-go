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

func TestRelease061ResponsesJSONIdleAndTerminal(t *testing.T) {
	t.Setenv("RESPONSES_JSON_IDLE_TIMEOUT_MS", "300")
	for _, tc := range []struct {
		name          string
		native, stall bool
	}{
		{"native idle", true, true}, {"chat idle", false, true}, {"native completed", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprint(w, "data: {\"type\":\"response.created\",\"response\":{\"id\":\"fixture\"}}\n\n")
				w.(http.Flusher).Flush()
				if tc.stall {
					<-r.Context().Done()
					return
				}
				fmt.Fprint(w, "data: {\"type\":\"response.completed\",\"response\":{\"id\":\"fixture\",\"object\":\"response\",\"output\":[{\"type\":\"message\",\"role\":\"assistant\",\"content\":[{\"type\":\"output_text\",\"text\":\"ok\"}]}]}}\n\n")
			}))
			defer upstream.Close()
			ctx := t.Context()
			if tc.native {
				ctx = translator.WithClientFormat(ctx, translator.ClientFormatResponses)
			}
			w := httptest.NewRecorder()
			err := ForwardCompatibleResponses(w, &Request{Ctx: ctx, Config: &providers.ProviderConfig{BaseURL: upstream.URL}, Client: upstream.Client(), Body: []byte(`{"model":"fixture","input":"hello"}`)})
			if tc.stall {
				var failure *proxy.UpstreamError
				if !errors.As(err, &failure) || failure.StatusCode != http.StatusGatewayTimeout || w.Body.Len() != 0 {
					t.Fatalf("stall wrote %q with error %v", w.Body.String(), err)
				}
				return
			}
			if err != nil || w.Header().Get("Content-Type") != "application/json" || !strings.Contains(w.Body.String(), `"id":"fixture"`) || strings.Contains(w.Body.String(), "data:") {
				t.Fatalf("terminal JSON: %s, %v", w.Body.String(), err)
			}
		})
	}
}
