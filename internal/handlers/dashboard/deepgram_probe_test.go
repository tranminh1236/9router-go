package dashboard

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"9router/proxy/internal/providers"
)

func TestDeepgramProbe(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		err    error
		valid  bool
	}{
		{"ok", 200, nil, true},
		{"not found", 404, nil, false},
		{"unauthorized", 401, nil, false},
		{"transport error", 0, errors.New("private connection detail"), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := withProbeStub(t, func(_ int, p capturedProbe) (int, []byte, error) {
				if p.method != http.MethodGet || p.url != "https://api.deepgram.com/v1/projects" || p.headers.Get("Authorization") != "Token fixture-key" {
					t.Errorf("wrong Deepgram probe: method=%s url=%s auth=%q", p.method, p.url, p.headers.Get("Authorization"))
				}
				return tc.status, nil, tc.err
			})
			out := validateProviderKey(context.Background(), "deepgram", providers.KnownProviders["deepgram"], "fixture-key", nil)
			if len(*calls) != 1 || !out.supported || out.valid != tc.valid {
				t.Fatalf("calls=%d supported=%t valid=%t", len(*calls), out.supported, out.valid)
			}
			if tc.err != nil && out.message == tc.err.Error() {
				t.Fatal("transport error leaked")
			}
		})
	}
}
