package media

// The Codex image payload builders: turning a /v1/images/generations request
// into the Responses-API body Codex expects, in both its plain and its native
// edit form.
//
// They live apart from the connection loop because they touch no handler, no
// client and no connection: given a request struct and a model name they return
// bytes. That makes a payload bug readable without the retry and usage-accounting
// code around it.

import (
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"fmt"
	"net/url"

	"9router/proxy/internal/handlerutil"
	"strings"

	"github.com/google/uuid"
	"github.com/samber/lo"
)

func codexImageModels(model string) (cleanModel, responsesModel, toolModel string) {
	model = strings.TrimSpace(model)
	if codexToolImageModels[model] {
		return model, codexImagesMainModel, model
	}
	stripped := strings.TrimSuffix(model, codexImageModelSuffix)
	return stripped, stripped, ""
}

// codexImageRefs normalizes the caller's reference images into data URLs or
// remote URLs the Responses content array accepts.
func codexImageRefs(req *codexImageRequest) []string {
	refs := make([]string, 0, len(req.Images)+1)
	for _, img := range req.Images {
		if url := codexImageDataURL(img); url != "" {
			refs = append(refs, url)
		}
	}
	if single := codexImageDataURL(req.Image); single != "" {
		refs = append(refs, single)
	}
	return refs
}

// codexImageDataURL passes an already-addressable input through untouched and
// wraps a bare base64 payload, which is what the dashboard and most clients
// post.
func codexImageDataURL(input string) string {
	input = strings.TrimSpace(input)
	if input == "" {
		return ""
	}
	if strings.HasPrefix(input, "data:image/") {
		return input
	}
	if strings.HasPrefix(input, "http://") || strings.HasPrefix(input, "https://") {
		return input
	}
	return "data:image/png;base64," + input
}

// codexImageContent builds the Responses message content: each reference is
// bracketed by a text marker so the model can tell the images apart, then the
// prompt.
func codexImageContent(prompt string, refs []string, detail string) []any {
	content := make([]any, 0, len(refs)*3+1)
	for i, ref := range refs {
		content = append(content,
			map[string]any{"type": "input_text", "text": fmt.Sprintf("<image name=image%d>", i+1)},
			map[string]any{"type": "input_image", "image_url": ref, "detail": detail},
			map[string]any{"type": "input_text", "text": "</image>"},
		)
	}
	return append(content, map[string]any{"type": "input_text", "text": prompt})
}

// codexImageBody assembles the Responses request upstream sends.
func codexImageBody(req *codexImageRequest, responsesModel, toolModel string) ([]byte, error) {
	detail := req.ImageDetail
	if detail == "" {
		detail = codexImageRefDetail
	}
	outputFormat := strings.ToLower(req.OutputFormat)
	if outputFormat == "" {
		outputFormat = "png"
	}

	imageTool := map[string]any{
		"type":          "image_generation",
		"output_format": outputFormat,
	}
	refs := codexImageRefs(req)
	toolChoice := any("auto")
	if toolModel != "" {
		action := "generate"
		if len(refs) > 0 {
			action = "edit"
		}
		imageTool["action"] = action
		imageTool["model"] = toolModel
		toolChoice = map[string]any{"type": "image_generation"}
	}
	for key, value := range map[string]string{"size": req.Size, "quality": req.Quality, "background": req.Background} {
		if value != "" {
			imageTool[key] = value
		}
	}

	payload := map[string]any{
		"model":               responsesModel,
		"instructions":        "",
		"input":               []any{map[string]any{"type": "message", "role": "user", "content": codexImageContent(req.Prompt, refs, detail)}},
		"tools":               []any{imageTool},
		"tool_choice":         toolChoice,
		"parallel_tool_calls": false,
		"prompt_cache_key":    uuid.New().String(),
		"stream":              true,
		"store":               false,
	}

	out, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("marshal codex image body: %w", err)
	}
	return out, nil
}

// codexImageScope carries the upstream model and an optional native route.
type codexImageScope struct {
	model      string
	nativePath string
}

const (
	codexDefaultResponsesBase = "https://chatgpt.com/backend-api/codex/responses"
	codexNativeGeneration     = "/images/generations"
	codexNativeEdit           = "/images/edits"
)

// codexNativeImageURL resolves the native sibling of the configured base.
func codexNativeImageURL(base, path string) string {
	base = strings.TrimRight(strings.TrimSpace(base), "/")
	if base == "" {
		base = codexDefaultResponsesBase
	}
	for _, suffix := range []string{"/responses", codexNativeGeneration, codexNativeEdit} {
		base = strings.TrimSuffix(base, suffix)
	}
	return base + path
}

// codexHasNativeOutputControls reports whether the request's output controls
// stay inside the scope the native endpoint honours. Native Codex has been
// observed returning one auto-sized PNG even when n, size, or output_format
// requests something else, so a request outside this scope keeps the Responses
// path where those controls are honoured (upstream hasNativeOutputControls).
func codexHasNativeOutputControls(model string, req *codexImageRequest) bool {
	return codexToolImageModels[model] &&
		(req.N == nil || *req.N == 1) &&
		(req.Size == "" || req.Size == "auto") &&
		(req.OutputFormat == "" || strings.EqualFold(req.OutputFormat, "png")) &&
		(req.Background == "" || req.Background == "auto" || req.Background == "opaque") &&
		(req.Quality == "" || req.Quality == "auto" || req.Quality == "low" || req.Quality == "medium" || req.Quality == "high") &&
		req.OutputCompression == nil
}

// codexNativeImageBody assembles the native Images JSON envelope.
func codexNativeImageBody(scope codexImageScope, req *codexImageRequest) ([]byte, error) {
	payload := map[string]any{
		"model":      scope.model,
		"prompt":     req.Prompt,
		"n":          1,
		"size":       "auto",
		"quality":    lo.Ternary(req.Quality != "", req.Quality, "auto"),
		"background": lo.Ternary(req.Background != "", req.Background, "auto"),
	}
	if scope.nativePath == codexNativeEdit {
		refs := codexImageRefs(req)
		images := make([]map[string]string, len(refs))
		for i, ref := range refs {
			images[i] = map[string]string{"image_url": ref}
		}
		payload["images"] = images
	} else {
		payload["output_format"] = "png"
	}
	out, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("marshal codex native image body: %w", err)
	}
	return out, nil
}

func codexImageScopeFor(model string, req *codexImageRequest) codexImageScope {
	if codexHasNativeOutputControls(model, req) {
		path := codexNativeGeneration
		if len(codexImageRefs(req)) > 0 {
			path = codexNativeEdit
		}
		return codexImageScope{model: model, nativePath: path}
	}
	_, responsesModel, _ := codexImageModels(model)
	return codexImageScope{model: responsesModel}
}

type codexImageOutput struct {
	b64 string
	url string
}

// parseCodexNativeImage collects the native image and its reported usage together.
func parseCodexNativeImage(payload []byte, credentials ...string) (codexImageOutput, int64, *codexImageUsage, error) {
	var body struct {
		Created int64          `json:"created"`
		Usage   jsontext.Value `json:"usage"`
		Data    []struct {
			B64 string `json:"b64_json"`
			URL string `json:"url"`
		} `json:"data"`
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(payload, &body); err != nil {
		return codexImageOutput{}, 0, nil, fmt.Errorf("codex images API returned invalid JSON: %w", err)
	}
	if body.Error != nil {
		return codexImageOutput{}, 0, nil, fmt.Errorf("codex images API error: %s", body.Error.Message)
	}
	for _, item := range body.Data {
		if item.B64 != "" {
			return codexImageOutput{b64: item.B64}, body.Created, normalizeCodexImageUsage(body.Usage), nil
		}
	}
	for _, item := range body.Data {
		if validCodexImageURL(item.URL, credentials) {
			return codexImageOutput{url: item.URL}, body.Created, normalizeCodexImageUsage(body.Usage), nil
		}
	}
	return codexImageOutput{}, 0, nil, fmt.Errorf("codex images API returned no image")
}

// validCodexImageURL validates a returned link for serialization only. The
// gateway does not resolve it, download it, or attach credentials to it.
func validCodexImageURL(raw string, credentials []string) bool {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Scheme != "https" || parsed.User != nil || parsed.Fragment != "" ||
		handlerutil.IsBlockedURLHostname(parsed.Hostname()) || !strings.ContainsAny(parsed.Hostname(), ".:") {
		return false
	}
	decodedQuery, err := url.QueryUnescape(parsed.RawQuery)
	if err != nil {
		return false
	}
	for _, credential := range credentials {
		if credential != "" && (strings.Contains(raw, credential) || strings.Contains(parsed.Path, credential) ||
			strings.Contains(decodedQuery, credential)) {
			return false
		}
	}
	return true
}

// isCodexGpt6SolUnsupported reports whether an upstream 400 response indicates
// that the ChatGPT account rejects gpt-6-sol. Upstream PR #5546.
func isCodexGpt6SolUnsupported(body []byte) bool {
	text := strings.ToLower(string(body))
	return strings.Contains(text, "gpt-6-sol") && (strings.Contains(text, "not supported") || strings.Contains(text, "unsupported"))
}

// tryCodexImageConn performs one Codex image attempt and writes the response.
// A native edit (scope.native) dials the Images edits endpoint with a plain
// JSON body and reads a plain JSON answer; every other request keeps the
// Responses SSE path, including the gpt-6-sol unsupported fallback.
