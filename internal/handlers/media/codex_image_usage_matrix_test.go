package media

import (
	json "encoding/json/v2"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"9router/proxy/internal/providers"
)

// The original six Reviewer cases exercise all three wire formats for a
// Responses image with and without usage. Native adds the same assertions
// with exact text/image breakdowns for native generation and edits.
func TestIndependentCodexImageUsageMatrix(t *testing.T) {
	const virtual = `{"input_tokens":25,"output_tokens":10,"total_tokens":35,"input_tokens_details":{"cached_tokens":15},"output_tokens_details":{"reasoning_tokens":8}}`
	const native = `{"input_tokens":15,"output_tokens":515,"total_tokens":530,"input_tokens_details":{"text_tokens":11,"image_tokens":4}}`
	const noTotal = `{"prompt_tokens":25,"completion_tokens":10}`
	const invalid = `{"input_tokens":"25","output_tokens":10,"total_tokens":35}`
	for _, fixture := range []struct {
		name, usage, nativePath string
		valid, total            bool
		prompt, completion      int
	}{
		{"responses_usage", virtual, "", true, true, 25, 10},
		{"responses_missing", "", "", false, false, 0, 0},
		{"native_edit_usage", native, codexNativeEdit, true, true, 15, 515},
		{"native_edit_missing", "", codexNativeEdit, false, false, 0, 0},
		{"responses_missing_total", noTotal, "", true, false, 25, 10},
		{"responses_invalid_usage", invalid, "", false, false, 0, 0},
		{"native_generation_usage", native, codexNativeGeneration, true, true, 15, 515},
		{"native_generation_missing", "", codexNativeGeneration, false, false, 0, 0},
		{"native_generation_missing_total", noTotal, codexNativeGeneration, true, false, 25, 10},
		{"native_generation_invalid_usage", invalid, codexNativeGeneration, false, false, 0, 0},
	} {
		for _, mode := range []string{"json", "sse", "binary"} {
			t.Run(fixture.name+"/"+mode, func(t *testing.T) {
				model, path, payload, contentType := "gpt-5.6-sol", "/v1/images/generations",
					`{"model":"codex/gpt-5.6-sol-image","prompt":"fixture","output_format":"webp"}`, "text/event-stream"
				events := codexImageStream("aW1hZ2U=", fixture.usage)
				if fixture.usage == "" {
					events = codexImageStream("aW1hZ2U=", "null")
				}
				isNative := fixture.nativePath != ""
				upstreamPath := "/backend-api/codex/responses"
				if isNative {
					model, contentType = "gpt-image-2.5", "application/json"
					path = "/v1" + fixture.nativePath
					upstreamPath = "/backend-api/codex" + fixture.nativePath
					payload = `{"model":"codex/gpt-image-2.5","prompt":"fixture"}`
					if fixture.nativePath == codexNativeEdit {
						payload = `{"model":"codex/gpt-image-2.5","prompt":"fixture","image":"data:image/png;base64,cmVm"}`
					}
					events = `{"created":123,"data":[{"b64_json":"aW1hZ2U="}]`
					if fixture.usage != "" {
						events += `,"usage":` + fixture.usage
					}
					events += "}"
				}
				up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.URL.Path != upstreamPath || r.Method != http.MethodPost {
						t.Errorf("upstream route = %s %s, want POST %s", r.Method, r.URL.Path, upstreamPath)
					}
					w.Header().Set("Content-Type", contentType)
					_, _ = w.Write([]byte(events))
				}))
				defer up.Close()
				overrideCodexProvider(t, providers.ProviderConfig{BaseURL: up.URL + "/backend-api/codex/responses", AuthHeader: "Authorization", AuthScheme: "bearer"})
				key := "fixture-codex-upstream"
				if mode == "json" {
					key = "short123"
				}
				h, repo := newCodexImageHandlerWithKey(t, key)
				endpoint := path
				if mode == "binary" {
					path += "?response_format=binary"
				}
				req := httptest.NewRequest("POST", path, strings.NewReader(payload))
				req.Header.Set("Content-Type", "application/json")
				if mode == "sse" {
					req.Header.Set("Accept", "text/event-stream")
				}
				rec := httptest.NewRecorder()
				if fixture.nativePath == codexNativeEdit {
					h.HandleImageEdits(rec, req)
				} else {
					h.HandleImages(rec, req)
				}
				if rec.Code != 200 {
					t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
				}

				if mode == "binary" {
					ext := "webp"
					if isNative {
						ext = "png"
					}
					if rec.Body.String() != "image" || rec.Header().Get("Content-Type") != "image/"+ext ||
						rec.Header().Get("Content-Disposition") != fmt.Sprintf(`inline; filename="image.%s"`, ext) {
						t.Fatalf("incorrect binary response: %v %q", rec.Header(), rec.Body.String())
					}
					want := make(http.Header)
					if fixture.valid {
						want.Set("X-Usage-Prompt-Tokens", strconv.Itoa(fixture.prompt))
						want.Set("X-Usage-Completion-Tokens", strconv.Itoa(fixture.completion))
						exposed := "X-Usage-Prompt-Tokens, X-Usage-Completion-Tokens"
						if fixture.total {
							want.Set("X-Usage-Total-Tokens", strconv.Itoa(fixture.prompt+fixture.completion))
							exposed += ", X-Usage-Total-Tokens"
						}
						want.Set("Access-Control-Expose-Headers", exposed)
					}
					for _, key := range []string{"X-Usage-Prompt-Tokens", "X-Usage-Completion-Tokens", "X-Usage-Total-Tokens", "Access-Control-Expose-Headers"} {
						if rec.Header().Get(key) != want.Get(key) {
							t.Errorf("%s = %q, want %q", key, rec.Header().Get(key), want.Get(key))
						}
					}
				} else {
					body := rec.Body.String()
					if mode == "sse" {
						const done = "event: done\ndata: "
						if rec.Header().Get("Content-Type") != "text/event-stream" || strings.Count(body, done) != 1 {
							t.Fatalf("missing terminal image event: %s", body)
						}
						if !isNative && !strings.Contains(body, "event: partial_image\n") {
							t.Fatalf("missing Responses partial image: %s", body)
						}
						_, body, _ = strings.Cut(body, done)
						body, _, _ = strings.Cut(body, "\n\n")
					} else if rec.Header().Get("Content-Type") != "application/json" {
						t.Fatalf("unexpected JSON content type: %v", rec.Header())
					}
					var result struct {
						Created int            `json:"created"`
						Usage   map[string]any `json:"usage"`
						Data    []struct {
							Image string `json:"b64_json"`
						} `json:"data"`
					}
					if err := json.Unmarshal([]byte(body), &result); err != nil || len(result.Data) != 1 ||
						result.Data[0].Image != "aW1hZ2U=" || result.Created == 0 || (isNative && result.Created != 123) {
						t.Fatalf("invalid image result: %q, %v", body, err)
					}
					if fixture.valid {
						var want map[string]any
						if err := json.Unmarshal([]byte(fixture.usage), &want); err != nil {
							t.Fatal(err)
						}
						gotJSON, _ := json.Marshal(result.Usage, json.Deterministic(true))
						wantJSON, _ := json.Marshal(want, json.Deterministic(true))
						if string(gotJSON) != string(wantJSON) {
							t.Errorf("usage = %s, want %s", gotJSON, wantJSON)
						}
					} else if strings.Contains(body, `"usage"`) {
						t.Errorf("usage field appeared without usable counters: %s", body)
					}
				}
				rows, err := repo.GetRecentUsageHistory(50)
				if err != nil {
					t.Fatal(err)
				}
				var count int
				for _, row := range rows {
					if row.Model != model {
						continue
					}
					count++
					if row.APIKey != "" || row.ConnectionID != "conn-codex-img" || row.Endpoint != endpoint || row.Status != "success" {
						t.Errorf("expected credential-free usage attribution on %s", endpoint)
					}
					wantTokens := "{}"
					if fixture.valid {
						wantTokens = fmt.Sprintf(`"total_tokens":%d`, fixture.prompt+fixture.completion)
					}
					if row.PromptTokens != fixture.prompt || row.CompletionTokens != fixture.completion || !strings.Contains(row.Tokens, wantTokens) {
						t.Errorf("unexpected usage row: %+v", row)
					}
				}
				if count != 1 {
					t.Errorf("got %d usage rows for a completed image, want one", count)
				}
			})
		}
	}
}

func TestCodexImageFailedStreamDoesNotReportUsage(t *testing.T) {
	events := codexImageStream("aW1hZ2U=", `{"input_tokens":25,"output_tokens":10}`) +
		"event: response.failed\ndata: {\"error\":{\"message\":\"fixture error\"}}\n\n"
	up := newCodexImageUpstream(t, events, http.StatusOK)
	overrideCodexProvider(t, providers.ProviderConfig{BaseURL: up.server.URL + "/backend-api/codex/responses", AuthHeader: "Authorization", AuthScheme: "bearer"})
	h, repo := newCodexImageHandler(t)
	req := httptest.NewRequest("POST", "/v1/images/generations", strings.NewReader(`{"model":"codex/gpt-5.6-sol-image","prompt":"fixture"}`))
	req.Header.Set("Accept", "text/event-stream")
	rec := httptest.NewRecorder()
	h.HandleImages(rec, req)
	body := rec.Body.String()
	if strings.Count(body, "event: error\n") != 1 || !strings.Contains(body, "fixture error") || strings.Contains(body, "event: done\n") {
		t.Fatalf("wrong SSE terminal: %s", body)
	}
	if codexUsageRowOrNil(repo, "gpt-5.6-sol") != nil {
		t.Fatal("failed image stream recorded success usage")
	}
}
