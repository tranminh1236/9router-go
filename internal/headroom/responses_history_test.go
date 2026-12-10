package headroom

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestIndependentHeadroom2132(t *testing.T) {
	body := []byte(`{"input":[{"type":"message","role":"user","content":[{"type":"input_text","text":"investigate bug"}]},{"type":"function_call","call_id":"call_apply_patch_123","name":"apply_patch","arguments":"*** Begin Patch\n*** End Patch"},{"type":"function_call_output","call_id":"call_apply_patch_123","output":"ok"},{"type":"reasoning","summary":[{"type":"summary_text","text":"Need a plan"}]}],"tools":[{"type":"custom","name":"apply_patch","format":{"type":"grammar","syntax":"lark","definition":"start: /.+/"}}]}`)
	for _, engine := range []string{EngineExternal, EngineBuiltin} {
		t.Run(engine, func(t *testing.T) {
			var hits atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				hits.Add(1)
				if r.Method != "POST" || r.URL.Path != "/v1/compress" {
					t.Error("unexpected compressor endpoint")
				}
				w.Header().Set("Content-Type", "application/json")
				w.Write([]byte(`{"messages":[{"role":"user","content":"compressed tool history"}],"tokens_saved":10}`))
			}))
			defer srv.Close()
			got, changed, err := NewClientWithEngine(srv.URL, "", srv.Client(), engine).Compress(t.Context(), body, "gpt-5", 2000)
			if changed || err != nil || !bytes.Equal(got, body) {
				t.Errorf("history changed=%v err=%v same=%v", changed, err, bytes.Equal(got, body))
			}
			if hits.Load() != 0 {
				t.Errorf("compressor received %d POST; expected no POST", hits.Load())
			}
		})
	}
}
