package executor

import (
	"9router/proxy/internal/providers"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestIndependentCodexSchemaLiterals(t *testing.T) {
	const input = `{"model":"gpt-5.6-terra","input":"hi","tools":[{"type":"function","name":"sample","parameters":{"type":"object","const":{"uniqueItems":true},"examples":[{"uniqueItems":true}],"patternProperties":{"uniqueItems":{"type":"array","uniqueItems":true}},"dependentSchemas":{"uniqueItems":{"type":"array","uniqueItems":true}}}}]}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var wire struct {
			Tools []struct{ Parameters map[string]json.RawMessage }
		}
		if err := json.NewDecoder(r.Body).Decode(&wire); err != nil || len(wire.Tools) != 1 {
			t.Errorf("bad fixture decode %v", err)
			w.WriteHeader(400)
			return
		}
		params := wire.Tools[0].Parameters
		for name, want := range map[string]string{"const": `{"uniqueItems":true}`, "examples": `[{"uniqueItems":true}]`, "patternProperties": `{"uniqueItems":{"type":"array"}}`, "dependentSchemas": `{"uniqueItems":{"type":"array"}}`} {
			if got := string(params[name]); got != want {
				t.Errorf("%s wire=%s want=%s", name, got, want)
			}
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: {\"type\":\"response.output_text.delta\",\"delta\":\"ok\"}\n\n"))
	}))
	defer srv.Close()
	err := ForwardCodex(httptest.NewRecorder(), &Request{Ctx: t.Context(), Provider: "codex", Client: srv.Client(), Config: &providers.ProviderConfig{BaseURL: srv.URL}, Body: []byte(input), IsStream: true})
	if err != nil {
		t.Fatal(err)
	}
}
