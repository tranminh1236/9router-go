package media

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"9router/proxy/internal/db"
	"9router/proxy/internal/handlers/chat"
	"9router/proxy/internal/providers"
	"9router/proxy/internal/proxy"
)

func TestHuggingFaceImageWire(t *testing.T) {
	for _, lane := range []string{"direct", "combo"} {
		t.Run(lane, func(t *testing.T) {
			testHuggingFaceImageWire(t, lane == "combo")
		})
	}
}

func testHuggingFaceImageWire(t *testing.T, combo bool) {
	const falImage = `{"images":[{"url":"data:image/png;base64,AAAB"}]}`
	for _, tc := range []struct {
		name, model, endpoint, fields, path, wantPayload, reply, mime, wantError string
		selfHosted                                                               bool
		status, wantImages                                                       int
	}{
		{name: "batch", model: "black-forest-labs/FLUX.1-schnell", fields: `,"size":"1024x768","n":2`,
			path: "/fal-ai/fal-ai/flux/schnell", wantPayload: `{"prompt":"fixture","sync_mode":true,"num_images":2,"image_size":{"width":1024,"height":768}}`,
			reply: `{"images":[{"url":"data:image/png;base64,AAAB"},"data:image/jpeg;base64,AAAB"]}`, status: 200, wantImages: 2},
		{name: "batch-decimal", model: "Qwen/Qwen-Image", fields: `,"n":2.0`,
			path: "/fal-ai/fal-ai/qwen-image", wantPayload: `{"prompt":"fixture","sync_mode":true,"num_images":2}`,
			reply: falImage, status: 200, wantImages: 1},
		{name: "batch-string", model: "Qwen/Qwen-Image", fields: `,"n":"2"`,
			path: "/fal-ai/fal-ai/qwen-image", wantPayload: `{"prompt":"fixture","sync_mode":true,"num_images":2}`,
			reply: falImage, status: 200, wantImages: 1},
		{name: "batch-max", model: "Qwen/Qwen-Image", fields: `,"n":8`,
			path: "/fal-ai/fal-ai/qwen-image", wantPayload: `{"prompt":"fixture","sync_mode":true,"num_images":8}`,
			reply: falImage, status: 200, wantImages: 1},
		{name: "batch-over-max", model: "Qwen/Qwen-Image", fields: `,"n":9`,
			status: 400, wantError: "n must be between 1 and 8"},
		{name: "batch-fractional", model: "Qwen/Qwen-Image", fields: `,"n":2.5`,
			status: 400, wantError: "n must be an integer"},
		{name: "batch-invalid-string", model: "Qwen/Qwen-Image", fields: `,"n":"two"`,
			status: 400, wantError: "n must be an integer"},
		{name: "batch-invalid-type", model: "Qwen/Qwen-Image", fields: `,"n":true`,
			status: 400, wantError: "n must be an integer"},
		{name: "array-edit", model: "Qwen/Qwen-Image-Edit", endpoint: "edits", fields: `,"images":["AAAB","https://images.example.test/source.png"]`,
			path: "/fal-ai/fal-ai/qwen-image-edit", wantPayload: `{"prompt":"fixture","sync_mode":true,"image_urls":["data:image/png;base64,AAAB","https://images.example.test/source.png"]}`,
			reply: falImage, status: 200, wantImages: 1},
		{name: "kontext", model: "black-forest-labs/FLUX.1-Kontext-dev", fields: `,"image":["AAAB"]`,
			path: "/fal-ai/fal-ai/flux-kontext/dev", wantPayload: `{"prompt":"fixture","sync_mode":true,"image_url":"data:image/png;base64,AAAB"}`,
			reply: falImage, status: 200, wantImages: 1},
		{name: "self-hosted-generation", model: "my-org/my-model", path: "/custom/my-org/my-model",
			wantPayload: `{"inputs":"fixture"}`, selfHosted: true, reply: "\x00\x00\x01", mime: "image/png", status: 200, wantImages: 1},
		{name: "self-hosted-edit", model: "Qwen/Qwen-Image-Edit", endpoint: "edits", fields: `,"image":"data:image/png;base64,AAAB"`,
			path: "/custom/Qwen/Qwen-Image-Edit", wantPayload: `{"inputs":"AAAB","parameters":{"prompt":"fixture"}}`,
			selfHosted: true, reply: "\x00\x00\x01", mime: "application/octet-stream", status: 200, wantImages: 1},
		{name: "missing-source", model: "Qwen/Qwen-Image-Edit", status: 400},
		{name: "unmapped", model: "my-org/my-model", status: 400},
		{name: "no-images", model: "Qwen/Qwen-Image", path: "/fal-ai/fal-ai/qwen-image",
			wantPayload: `{"prompt":"fixture","sync_mode":true}`, reply: `{"images":[]}`, status: 502},
		{name: "unrecognized-output-origin", model: "Qwen/Qwen-Image", path: "/fal-ai/fal-ai/qwen-image",
			wantPayload: `{"prompt":"fixture","sync_mode":true}`, reply: `{"images":[{"url":"https://images.example.test/img.png"}]}`, status: 502},
		{name: "upstream-quota", model: "Qwen/Qwen-Image", path: "/fal-ai/fal-ai/qwen-image",
			wantPayload: `{"prompt":"fixture","sync_mode":true}`, reply: `{"error":"fixture quota"}`, status: 402},
		{name: "redirect", model: "Qwen/Qwen-Image", path: "/fal-ai/fal-ai/qwen-image",
			wantPayload: `{"prompt":"fixture","sync_mode":true}`, status: 502},
	} {
		t.Run(tc.name, func(t *testing.T) {
			database, err := db.OpenDatabase(filepath.Join(t.TempDir(), "fixture.sqlite"))
			if err != nil {
				t.Fatal(err)
			}
			defer database.Close()
			if err := db.EnsureCoreSchema(database); err != nil {
				t.Fatal(err)
			}
			repo := db.NewRepo(database)
			var hits atomic.Int32
			type wire struct {
				path, method, auth, cookie, mime string
				body                             []byte
			}
			seen := make(chan wire, 1)
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if hits.Add(1) > 1 {
					t.Error("unexpected replay")
					return
				}
				body, _ := io.ReadAll(r.Body)
				seen <- wire{r.URL.Path, r.Method, r.Header.Get("Authorization"), r.Header.Get("Cookie"), r.Header.Get("Content-Type"), body}
				if tc.name == "redirect" {
					http.Redirect(w, r, "/elsewhere", http.StatusTemporaryRedirect)
					return
				}
				mime := tc.mime
				if mime == "" {
					mime = "application/json"
				}
				w.Header().Set("Content-Type", mime)
				if tc.status == 402 {
					w.WriteHeader(tc.status)
				}
				_, _ = io.WriteString(w, tc.reply)
			}))
			defer upstream.Close()
			old := providers.KnownProviders["huggingface"]
			cfg := old
			cfg.BaseURL, cfg.ImageURL = upstream.URL, upstream.URL
			providers.KnownProviders["huggingface"] = cfg
			defer func() { providers.KnownProviders["huggingface"] = old }()

			conn := map[string]any{"apiKey": "fixture-hf"}
			if tc.selfHosted {
				conn["providerSpecificData"] = map[string]string{"baseUrl": upstream.URL + "/custom/"}
			}
			data, _ := json.Marshal(conn)
			if err := repo.CreateProviderConnectionFull(t.Context(), "fixture-hf", "huggingface", "apikey", "Fixture", nil, string(data)); err != nil {
				t.Fatal(err)
			}
			endpoint := tc.endpoint
			if endpoint == "" {
				endpoint = "generations"
			}
			model := "hf/" + tc.model
			if combo {
				members, err := json.Marshal([]string{model})
				if err != nil {
					t.Fatal(err)
				}
				if err := repo.CreateCombo("fixture-image", "fixture-image", "image", string(members), "fallback", ""); err != nil {
					t.Fatal(err)
				}
				model = "fixture-image"
			}
			req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/images/"+endpoint,
				strings.NewReader(`{"model":"`+model+`","prompt":"fixture"`+tc.fields+`}`))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Cookie", "fixture_gateway_cookie=local")
			rec := httptest.NewRecorder()
			h := newTestMediaHandler(repo)
			if endpoint == "edits" {
				h.HandleImageEdits(rec, req)
			} else {
				h.HandleImages(rec, req)
			}
			if rec.Code != tc.status {
				t.Fatalf("got HTTP %d, want %d: %s", rec.Code, tc.status, rec.Body)
			}
			if tc.wantError != "" && !strings.Contains(rec.Body.String(), tc.wantError) {
				t.Fatalf("go did not identify the batch error: %s", rec.Body)
			}
			if tc.path == "" {
				if hits.Load() != 0 {
					t.Fatal("invalid request reached upstream")
				}
			} else {
				if hits.Load() != 1 {
					t.Fatalf("upstream got %d requests, want one", hits.Load())
				}
				got := <-seen
				if got.path != tc.path || got.method != http.MethodPost || got.auth != "Bearer fixture-hf" ||
					got.cookie != "" || got.mime != "application/json" {
					t.Fatalf("unexpected wire: %+v", got)
				}
				var actual, expected map[string]any
				if json.Unmarshal(got.body, &actual) != nil || json.Unmarshal([]byte(tc.wantPayload), &expected) != nil ||
					!reflect.DeepEqual(actual, expected) {
					t.Fatalf("got %s, want %s", got.body, tc.wantPayload)
				}
			}
			if tc.wantImages > 0 {
				var result struct{ Data []map[string]string }
				if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil || len(result.Data) != tc.wantImages {
					t.Fatalf("bad normalized response: %s", rec.Body)
				}
				for _, image := range result.Data {
					if image["b64_json"] != "AAAB" {
						t.Fatalf("image bytes changed: %v", image)
					}
				}
			}
			if !chat.FlushUsageWrites(time.Second) {
				t.Fatal("usage writes did not settle")
			}
			var used int
			if err := database.QueryRow("SELECT COUNT(*) FROM usageHistory WHERE status = 'success'").Scan(&used); err != nil {
				t.Fatal(err)
			}
			wantUsed := 0
			if tc.wantImages > 0 {
				wantUsed = 1
			}
			if used != wantUsed {
				t.Fatalf("usage success = %d, want %d", used, wantUsed)
			}
		})
	}
}
func TestHuggingFaceFalImageDownload(t *testing.T) {
	for _, tc := range []struct {
		name, url, replyType string
		status, wantCalls    int
		wantOK               bool
	}{
		{"allowed", "https://v3.fal.media/files/fixture.png?signature=fixture", "image/png", 200, 1, true},
		{"redirect", "https://v3.fal.media/files/fixture.png", "", 302, 1, false},
		{"not-image", "https://v3.fal.media/files/fixture.png", "text/html", 200, 1, false},
		{"other-origin", "https://fal.media.example.test/file.png", "image/png", 200, 0, false},
		{"cleartext", "http://v3.fal.media/file.png", "image/png", 200, 0, false},
		{"embedded-credential", "https://fixture@v3.fal.media/file.png", "image/png", 200, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			client := &http.Client{Transport: huggingFaceImageRoundTrip(func(req *http.Request) (*http.Response, error) {
				calls++
				if req.URL.String() != tc.url || req.Method != http.MethodGet ||
					len(req.Header) != 0 {
					t.Fatalf("unexpected image fetch: %s %s %v", req.Method, req.URL, req.Header)
				}
				return &http.Response{StatusCode: tc.status,
					Header: http.Header{"Content-Type": {tc.replyType}, "Location": {"https://elsewhere.example.test/file.png"}},
					Body:   io.NopCloser(strings.NewReader("\x00\x00\x01"))}, nil
			})}
			raw, _ := json.Marshal(map[string]any{"images": []map[string]string{{"url": tc.url}}})
			resp := &http.Response{Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(string(raw)))}
			data, err := normalizeHuggingFaceImage(t.Context(), client, resp, false)
			if (err == nil) != tc.wantOK || calls != tc.wantCalls || (tc.wantOK && !strings.Contains(string(data), `"b64_json":"AAAB"`)) {
				t.Fatalf("downloads %d, err %v, data %s", calls, err, data)
			}
		})
	}
}

type huggingFaceImageRoundTrip func(*http.Request) (*http.Response, error)

func (f huggingFaceImageRoundTrip) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func TestHuggingFaceComboFallback(t *testing.T) {
	const model = "Qwen/Qwen-Image"
	for _, tc := range []struct {
		name, pin, quotaScope                        string
		noAccount, egress, disconnect, deliveryError bool
		upstreamStatus, status, hfHits, fallbackHits int
	}{
		{name: "missing account", noAccount: true, status: 200, fallbackHits: 1},
		{name: "wrong provider pin", pin: "image-fallback", status: 404},
		{name: "missing proxy pool", egress: true, status: 502},
		{name: "egress response", upstreamStatus: 403, status: 403, hfHits: 1},
		{name: "lost response", disconnect: true, status: 502, hfHits: 1},
		{name: "ambiguous upstream 503", upstreamStatus: 503, status: 503, hfHits: 1},
		{name: "model quota", quotaScope: "model", upstreamStatus: 429, status: 200, hfHits: 1, fallbackHits: 1},
		{name: "request quota", quotaScope: "request", upstreamStatus: 429, status: 429, hfHits: 1},
		{name: "pinned model quota", pin: "fixture-hf", quotaScope: "model", upstreamStatus: 429, status: 429, hfHits: 1},
		{name: "committed response", deliveryError: true, status: 200, hfHits: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			database, err := db.OpenDatabase(filepath.Join(t.TempDir(), "fixture.sqlite"))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = database.Close() })
			if err := db.EnsureCoreSchema(database); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { chat.FlushUsageWrites(time.Second) })
			repo := db.NewRepo(database)
			if err := repo.CreateCombo("fixture-image", "fixture-image", "image",
				`["hf/Qwen/Qwen-Image","openai/gpt-image-1"]`, "fallback", ""); err != nil {
				t.Fatal(err)
			}
			var hfHits, fallbackHits atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/fal-ai/fal-ai/qwen-image":
					hfHits.Add(1)
					if r.Method != http.MethodPost || r.Header.Get("Idempotency-Key") != "" {
						t.Error("expected a POST without a replay key")
					}
					_, _ = io.Copy(io.Discard, r.Body)
					if tc.disconnect {
						conn, _, err := w.(http.Hijacker).Hijack()
						if err != nil {
							t.Error(err)
							return
						}
						_ = conn.Close()
						return
					}
					if tc.upstreamStatus == http.StatusForbidden {
						w.Header().Set("X-Proxy-Error", "fixture refusal")
					}
					if tc.upstreamStatus != 0 {
						if tc.quotaScope != "" {
							w.Header().Set("Retry-After", "60")
						}
						w.WriteHeader(tc.upstreamStatus)
						_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{
							"message": "fixture", "scope": tc.quotaScope,
						}})
						return
					}
					w.Header().Set("Content-Type", "application/json")
					_, _ = io.WriteString(w, `{"images":[{"url":"data:image/png;base64,AAAB"}]}`)
				case "/v1/images/generations":
					fallbackHits.Add(1)
					_, _ = io.WriteString(w, `{"data":[{"b64_json":"AAAC"}]}`)
				default:
					t.Errorf("unexpected fixture route %s", r.URL.Path)
					w.WriteHeader(404)
				}
			}))
			t.Cleanup(server.Close)
			old := providers.KnownProviders["huggingface"]
			cfg := old
			cfg.BaseURL, cfg.ImageURL = server.URL, server.URL
			providers.KnownProviders["huggingface"] = cfg
			t.Cleanup(func() { providers.KnownProviders["huggingface"] = old })
			openAI := providers.KnownProviders["openai"]
			fallback := openAI
			fallback.BaseURL = server.URL
			providers.KnownProviders["openai"] = fallback
			t.Cleanup(func() { providers.KnownProviders["openai"] = openAI })
			seedJSONMediaConn(t, database, "image-fallback", "openai", "fixture-openai", "", 1)
			if !tc.noAccount {
				data := `{"apiKey":"fixture-hf"}`
				if tc.egress {
					data = `{"apiKey":"fixture-hf","proxyPoolId":"missing-fixture-pool"}`
				}
				if err := repo.CreateProviderConnectionFull(t.Context(), "fixture-hf", "huggingface", "apikey", "Fixture", nil, data); err != nil {
					t.Fatal(err)
				}
			}
			req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/images/generations",
				strings.NewReader(`{"model":"fixture-image","prompt":"fixture"}`))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("x-connection-id", tc.pin)
			req.Header.Set("Idempotency-Key", "fixture-replay-key")
			out := httptest.NewRecorder()
			var writer http.ResponseWriter = out
			if tc.deliveryError {
				writer = huggingFaceFixtureDeliveryError{out}
			}
			h := newTestMediaHandler(repo)
			transport := http.DefaultTransport.(*http.Transport).Clone()
			transport.Proxy = nil
			t.Cleanup(transport.CloseIdleConnections)
			h.ChatH.Client = &http.Client{Transport: &proxy.FallbackTransport{Base: transport, Direct: transport}}
			h.HandleImages(writer, req)
			if out.Code != tc.status || int(hfHits.Load()) != tc.hfHits || int(fallbackHits.Load()) != tc.fallbackHits {
				t.Fatalf("HTTP %d, HF hits %d, fallback hits %d: %s", out.Code, hfHits.Load(), fallbackHits.Load(), out.Body)
			}
			if tc.fallbackHits > 0 && !strings.Contains(out.Body.String(), "AAAC") {
				t.Fatal("missing fallback image")
			}
			if tc.status == http.StatusTooManyRequests && out.Header().Get("Retry-After") != "60" {
				t.Fatalf("unexpected Retry-After %q", out.Header().Get("Retry-After"))
			}
			if tc.quotaScope != "" {
				_, _, err := h.ChatH.GetBestConnectionWithContext(t.Context(), "huggingface", "", nil, model)
				if (err != nil) != (tc.quotaScope == "model") {
					t.Fatalf("wrong account availability after %s quota: %v", tc.quotaScope, err)
				}
			}
		})
	}
}

type huggingFaceFixtureDeliveryError struct{ *httptest.ResponseRecorder }

func (huggingFaceFixtureDeliveryError) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }
