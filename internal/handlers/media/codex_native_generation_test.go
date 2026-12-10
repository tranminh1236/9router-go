package media

import (
	"bytes"
	json "encoding/json/v2"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"9router/proxy/internal/providers"
)

func TestReview2NativeCodexGenerationUsesImagesEndpoint(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path != "/backend-api/codex/images/generations" {
			t.Errorf("generation reached %s", r.URL.Path)
			w.WriteHeader(400)
			w.Write([]byte(`{"error":{"message":"fixture only supports native generation"}}`))
			return
		}
		var wire struct {
			Model        string `json:"model"`
			Prompt       string `json:"prompt"`
			OutputFormat string `json:"output_format"`
			N            int    `json:"n"`
		}
		if err := json.UnmarshalRead(r.Body, &wire); err != nil || wire.Model != "gpt-image-2.5" ||
			wire.Prompt != "fixture" || wire.OutputFormat != "png" || wire.N != 1 {
			t.Errorf("unexpected native request: %+v, %v", wire, err)
		}
		w.Write([]byte(`{"created":123,"data":[{"b64_json":"aW1hZ2U="}],"usage":{"input_tokens":15,"output_tokens":515,"total_tokens":530}}`))
	}))
	defer upstream.Close()
	overrideCodexProvider(t, providers.ProviderConfig{BaseURL: upstream.URL + "/backend-api/codex/responses", AuthHeader: "Authorization", AuthScheme: "bearer"})
	handler, _ := newCodexImageHandler(t)
	req := httptest.NewRequest("POST", "/v1/images/generations", strings.NewReader(`{"model":"codex/gpt-image-2.5","prompt":"fixture"}`))
	rec := httptest.NewRecorder()
	handler.HandleImages(rec, req)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"total_tokens":530`) {
		t.Errorf("status %d, reported usage absent", rec.Code)
	}
}

func TestCodexNativeGenerationRejectsFailedImagesWithoutAccounting(t *testing.T) {
	for _, reply := range []string{
		`{"data":[],"usage":{"input_tokens":15,"output_tokens":515}}`,
		`{"error":{"message":"failed"},"data":[{"b64_json":"aW1hZ2U="}],"usage":{"input_tokens":15,"output_tokens":515}}`,
		`{"data":[}`,
	} {
		upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/backend-api/codex/images/generations" {
				t.Errorf("wrong upstream path: %s", r.URL.Path)
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(reply))
		}))
		overrideCodexProvider(t, providers.ProviderConfig{BaseURL: upstream.URL + "/backend-api/codex/responses", AuthHeader: "Authorization", AuthScheme: "bearer"})
		h, repo := newCodexImageHandler(t)
		req := httptest.NewRequest(http.MethodPost, "/v1/images/generations", strings.NewReader(`{"model":"codex/gpt-image-2.5","prompt":"fixture"}`))
		req.Header.Set("Accept", "text/event-stream")
		rec := httptest.NewRecorder()
		h.HandleImages(rec, req)
		upstream.Close()
		if rec.Code != http.StatusBadGateway || strings.Contains(rec.Body.String(), "event: done") || codexUsageRowOrNil(repo, "gpt-image-2.5") != nil {
			t.Errorf("invalid native image resulted in success: %d %s", rec.Code, rec.Body.String())
		}
	}
}

func TestCodexNativeGenerationScopeKeepsExplicitOutputControls(t *testing.T) {
	for _, test := range []struct{ controls, route string }{
		{`{}`, codexNativeGeneration},
		{`{"n":1,"size":"auto","quality":"high","output_format":"PNG"}`, codexNativeGeneration},
		{`{"n":0}`, ""},
		{`{"n":2}`, ""},
		{`{"output_compression":0}`, ""},
		{`{"output_format":"jpeg"}`, ""},
		{`{"size":"1024x1024"}`, ""},
		{`{"image":"cmVm"}`, codexNativeEdit},
	} {
		var request codexImageRequest
		if err := json.Unmarshal([]byte(test.controls), &request); err != nil {
			t.Fatal(err)
		}
		if got := codexImageScopeFor("gpt-image-2.5", &request).nativePath; got != test.route {
			t.Errorf("controls %s resolved %q, want %q", test.controls, got, test.route)
		}
	}
}

func TestCodexNativeEditUploadPreservesReference(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Images []struct {
				URL string `json:"image_url"`
			} `json:"images"`
		}
		if err := json.UnmarshalRead(r.Body, &request); err != nil || len(request.Images) != 1 ||
			request.Images[0].URL != "data:image/png;base64,cmVm" || r.URL.Path != "/backend-api/codex/images/edits" {
			t.Errorf("uploaded reference did not reach native edit: %s %+v %v", r.URL.Path, request, err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"b64_json":"aW1hZ2U="}]}`))
	}))
	defer upstream.Close()
	overrideCodexProvider(t, providers.ProviderConfig{BaseURL: upstream.URL + "/backend-api/codex/responses", AuthHeader: "Authorization", AuthScheme: "bearer"})
	h, _ := newCodexImageHandler(t)
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	if err := writer.WriteField("model", "codex/gpt-image-2.5"); err != nil {
		t.Fatal(err)
	}
	if err := writer.WriteField("prompt", "edit fixture"); err != nil {
		t.Fatal(err)
	}
	file, err := writer.CreateFormFile("image", "fixture.png")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.Write([]byte("ref")); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/v1/images/edits", &body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	rec := httptest.NewRecorder()
	h.HandleImageEdits(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "aW1hZ2U=") {
		t.Fatalf("upload result %d %s", rec.Code, rec.Body.String())
	}
}
