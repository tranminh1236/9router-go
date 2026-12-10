package media

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"9router/proxy/internal/providers"
)

func TestCodexNativeURLSerialization(t *testing.T) {
	const safe = "https://fixture-cdn.invalid/image.png?signature=image-fixture"
	for _, tc := range []struct {
		name, link, accept, query string
		status                    int
	}{
		{"json", safe, "", "", 200},
		{"sse", safe, "text/event-stream", "", 200},
		{"binary-needs-bytes", safe, "", "?response_format=binary", 502},
		{"private-host", "https://localhost/image.png", "", "", 502},
		{"userinfo", "https://synthetic@fixture-cdn.invalid/image.png", "text/event-stream", "", 502},
		{"cleartext", "http://fixture-cdn.invalid/image.png", "", "", 502},
		{"credential-echo", "https://fixture-cdn.invalid/image.png?value=sk%2Dcodex%2DTEST", "", "", 502},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var attempts atomic.Int32
			mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				attempts.Add(1)
				if r.Method != "POST" || r.URL.Path != "/backend-api/codex/images/generations" {
					t.Errorf("unexpected method or route: %s %s", r.Method, r.URL.Path)
				}
				w.Header().Set("Content-Type", "application/json")
				fmt.Fprintf(w, `{"created":123,"data":[{"url":%q}],"usage":{"input_tokens":7,"output_tokens":13,"total_tokens":20}}`, tc.link)
			}))
			defer mock.Close()
			overrideCodexProvider(t, providers.ProviderConfig{BaseURL: mock.URL + "/backend-api/codex/responses", AuthHeader: "Authorization", AuthScheme: "bearer"})
			h, repo := newCodexImageHandler(t)
			req := httptest.NewRequest("POST", "/v1/images/generations"+tc.query, strings.NewReader(`{"model":"codex/gpt-image-2.5","prompt":"fixture"}`))
			req.Header.Set("Accept", tc.accept)
			out := httptest.NewRecorder()
			h.HandleImages(out, req)
			result := out.Body.String()
			if out.Code != tc.status || attempts.Load() != 1 {
				t.Fatalf("status=%d, attempts=%d, body=%s", out.Code, attempts.Load(), result)
			}
			if tc.status == 200 {
				if !strings.Contains(result, safe) || !strings.Contains(result, `"total_tokens":20`) ||
					(tc.accept != "" && !strings.Contains(result, "event: done")) {
					t.Fatalf("missing image URL, usage or SSE event: %s", result)
				}
				row := codexUsageRowOrNil(repo, "gpt-image-2.5")
				if row == nil {
					t.Error("successful URL serialization did not record usage")
				}
			} else if strings.Contains(result, tc.link) || strings.Contains(result, "event: done") || codexUsageRowOrNil(repo, "gpt-image-2.5") != nil {
				t.Error("failed response exposed its URL or recorded success")
			}
		})
	}
}

func TestCodexNativeURLRejectsCredentialEcho(t *testing.T) {
	for _, raw := range []string{
		"https://fixture-cdn.invalid/opaque-fixture-key",
		"https://fixture-cdn.invalid/image?value=opaque%2Dfixture%2Dkey",
	} {
		if validCodexImageURL(raw, []string{"opaque-fixture-key"}) {
			t.Error("accepted URL carrying the upstream credential")
		}
	}
}
