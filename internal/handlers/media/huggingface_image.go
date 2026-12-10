package media

import (
	"context"
	"encoding/base64"
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"9router/proxy/internal/handlerutil"
)

type huggingFaceImageRoute struct {
	path       string
	imageField string
}

// Each path is relative to the HuggingFace router, including its fal-ai lane.
var huggingFaceImageRoutes = map[string]huggingFaceImageRoute{
	"black-forest-labs/FLUX.1-schnell":              {"fal-ai/fal-ai/flux/schnell", ""},
	"black-forest-labs/FLUX.1-dev":                  {"fal-ai/fal-ai/flux/dev", ""},
	"black-forest-labs/FLUX.1-Krea-dev":             {"fal-ai/fal-ai/flux/krea", ""},
	"black-forest-labs/FLUX.1-Kontext-dev":          {"fal-ai/fal-ai/flux-kontext/dev", "image_url"},
	"black-forest-labs/FLUX.2-dev":                  {"fal-ai/fal-ai/flux-2/edit", "image_urls"},
	"black-forest-labs/FLUX.2-klein-9B":             {"fal-ai/fal-ai/flux-2/klein/9b/edit", "image_urls"},
	"black-forest-labs/FLUX.2-klein-4B":             {"fal-ai/fal-ai/flux-2/klein/4b/distilled/edit", "image_urls"},
	"black-forest-labs/FLUX.2-klein-base-9B":        {"fal-ai/fal-ai/flux-2/klein/9b/base/edit", "image_urls"},
	"black-forest-labs/FLUX.2-klein-base-4B":        {"fal-ai/fal-ai/flux-2/klein/4b/base/edit", "image_urls"},
	"stabilityai/stable-diffusion-xl-base-1.0":      {"fal-ai/fal-ai/fast-sdxl", ""},
	"stabilityai/stable-diffusion-3.5-large":        {"fal-ai/fal-ai/stable-diffusion-v35-large", ""},
	"stabilityai/stable-diffusion-3.5-large-turbo":  {"fal-ai/fal-ai/stable-diffusion-v35-large/turbo", ""},
	"Qwen/Qwen-Image":                               {"fal-ai/fal-ai/qwen-image", ""},
	"Qwen/Qwen-Image-2512":                          {"fal-ai/fal-ai/qwen-image-2512", ""},
	"Qwen/Qwen-Image-Edit":                          {"fal-ai/fal-ai/qwen-image-edit", "image_urls"},
	"Qwen/Qwen-Image-Edit-2509":                     {"fal-ai/fal-ai/qwen-image-edit-2509", "image_urls"},
	"Qwen/Qwen-Image-Edit-2511":                     {"fal-ai/fal-ai/qwen-image-edit-plus", "image_urls"},
	"ideogram-ai/ideogram-4-fp8":                    {"fal-ai/ideogram/v4", ""},
	"tencent/HunyuanImage-3.0":                      {"fal-ai/fal-ai/hunyuan-image/v3/text-to-image", ""},
	"Tongyi-MAI/Z-Image-Turbo":                      {"fal-ai/fal-ai/z-image/turbo", ""},
	"krea/Krea-2-Turbo":                             {"fal-ai/fal-ai/krea-2/turbo", ""},
	"HiDream-ai/HiDream-I1-Fast":                    {"fal-ai/fal-ai/hidream-i1-fast", ""},
	"playgroundai/playground-v2.5-1024px-aesthetic": {"fal-ai/fal-ai/playground-v25", ""},
}

var (
	huggingFaceModelID    = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]*(/[A-Za-z0-9_][A-Za-z0-9_.-]*)*$`)
	huggingFaceImageSize  = regexp.MustCompile(`^(\d{2,5})x(\d{2,5})$`)
	huggingFaceImageCount = regexp.MustCompile(`^([0-9]+)(?:\.0+)?$`)
)

func huggingFaceImageRequest(ctx context.Context, model, router, override, endpoint string, body []byte) (string, []byte, error) {
	var input struct {
		Prompt string
		Size   string
		N      jsontext.Value
		Image  any
		Images []any
	}
	if err := json.Unmarshal(body, &input, json.MatchCaseInsensitiveNames(true)); err != nil || strings.TrimSpace(input.Prompt) == "" {
		return "", nil, errors.New("HuggingFace requires an image prompt")
	}
	route, mapped := huggingFaceImageRoutes[model]
	var target string
	if override != "" {
		base, err := url.Parse(override)
		if err != nil || !validImageHTTPURL(base) || base.RawQuery != "" || base.ForceQuery ||
			!huggingFaceModelID.MatchString(model) || strings.Contains(model, "..") {
			return "", nil, errors.New("invalid HuggingFace self-hosted base URL or model ID")
		}
		target = strings.TrimRight(override, "/") + "/" + model
	} else {
		if !mapped {
			return "", nil, errors.New("no HuggingFace router mapping for model")
		}
		target = strings.TrimRight(router, "/") + "/" + route.path
	}

	var refs []string
	addRefs := func(values []any) {
		for _, v := range values {
			if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
				refs = append(refs, strings.TrimSpace(s))
			}
		}
	}
	if list, ok := input.Image.([]any); ok {
		addRefs(list)
	} else {
		addRefs([]any{input.Image})
	}
	addRefs(input.Images)

	var payload map[string]any
	if override != "" {
		if len(input.N) != 0 {
			var count int
			if err := json.Unmarshal(input.N, &count); err != nil {
				return "", nil, errors.New("HuggingFace requires an image prompt")
			}
		}
		payload = map[string]any{"inputs": input.Prompt}
		if route.imageField != "" || strings.HasSuffix(endpoint, "/edits") {
			if len(refs) == 0 {
				return "", nil, errors.New("HuggingFace edit requires a source image")
			}
			b64, err := huggingFaceImageBase64(ctx, visionImageDownloadClient(), refs[0], false, maxHuggingFaceImageBytes)
			if err != nil {
				return "", nil, errors.New("invalid HuggingFace source image")
			}
			payload["inputs"] = b64
			payload["parameters"] = map[string]string{"prompt": input.Prompt}
		}
	} else {
		payload = map[string]any{"prompt": input.Prompt, "sync_mode": true}
		count, err := parseHuggingFaceImageCount(input.N)
		if err != nil {
			return "", nil, err
		}
		if count > 1 {
			payload["num_images"] = count
		}
		if size := huggingFaceImageSize.FindStringSubmatch(strings.TrimSpace(input.Size)); size != nil {
			width, _ := strconv.Atoi(size[1])
			height, _ := strconv.Atoi(size[2])
			payload["image_size"] = map[string]int{"width": width, "height": height}
		}
		if route.imageField != "" {
			if len(refs) == 0 {
				return "", nil, errors.New("HuggingFace edit requires a source image")
			}
			for i, ref := range refs {
				scheme := strings.ToLower(ref)
				if !strings.HasPrefix(scheme, "https://") && !strings.HasPrefix(scheme, "http://") && !strings.HasPrefix(scheme, "data:") {
					refs[i] = "data:image/png;base64," + ref
				}
			}
			if route.imageField == "image_url" {
				payload[route.imageField] = refs[0]
			} else {
				payload[route.imageField] = refs
			}
		}
	}
	wire, err := json.Marshal(payload)
	return target, wire, err
}

func parseHuggingFaceImageCount(raw jsontext.Value) (int, error) {
	if len(raw) == 0 {
		return 1, nil
	}
	text := string(raw)
	if raw.Kind() == jsontext.KindString {
		if err := json.Unmarshal(raw, &text); err != nil {
			return 0, errors.New("HuggingFace n must be an integer")
		}
		text = strings.TrimSpace(text)
		if strings.Contains(text, ".") {
			return 0, errors.New("HuggingFace n must be an integer")
		}
	}
	whole := huggingFaceImageCount.FindStringSubmatch(text)
	if whole == nil {
		return 0, errors.New("HuggingFace n must be an integer")
	}
	count, err := strconv.Atoi(whole[1])
	if err != nil || count < 1 || count > MediaMaxItems {
		return 0, fmt.Errorf("HuggingFace n must be between 1 and %d", MediaMaxItems)
	}
	return count, nil
}

const maxHuggingFaceImageBytes = 32 << 20

func validImageHTTPURL(u *url.URL) bool {
	return u != nil && (u.Scheme == "https" || u.Scheme == "http") && u.Hostname() != "" &&
		u.User == nil && u.Fragment == "" && u.Opaque == ""
}

// Inline data needs no network access. Remote images use the strict vision
// transport with a bounded body, no credential forwarding and no redirects.
func huggingFaceImageBase64(ctx context.Context, client *http.Client, ref string, falOutput bool, budget int) (string, error) {
	if len(ref) <= budget && !falOutput {
		if _, err := base64.StdEncoding.DecodeString(ref); err == nil && ref != "" {
			return ref, nil
		}
	}
	if header, data, ok := strings.Cut(ref, ","); ok {
		header = strings.ToLower(header)
		if strings.HasPrefix(header, "data:image/") && strings.HasSuffix(header, ";base64") && len(data) <= budget {
			if _, err := base64.StdEncoding.DecodeString(data); err == nil && data != "" {
				return data, nil
			}
		}
	}
	u, err := url.Parse(ref)
	if err != nil || !validImageHTTPURL(u) {
		return "", errors.New("invalid image reference")
	}
	if falOutput {
		host := strings.ToLower(u.Hostname())
		if u.Scheme != "https" || (u.Port() != "" && u.Port() != "443") ||
			(host != "fal.media" && !strings.HasSuffix(host, ".fal.media")) {
			return "", errors.New("unrecognized fal image origin")
		}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return "", err
	}
	resp, err := handlerutil.WithoutRedirects(client).Do(req)
	if err != nil {
		return "", err
	}
	defer closeMediaResource(resp.Body, "Hugging Face image response body")
	if resp.StatusCode != http.StatusOK || !strings.HasPrefix(resp.Header.Get("Content-Type"), "image/") {
		return "", errors.New("image download failed")
	}
	maxBytes := int64(budget / 4 * 3)
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil || len(raw) == 0 || int64(len(raw)) > maxBytes {
		return "", errors.New("invalid image download")
	}
	return base64.StdEncoding.EncodeToString(raw), nil
}

func normalizeHuggingFaceImage(ctx context.Context, downloadClient *http.Client, resp *http.Response, selfHosted bool) ([]byte, error) {
	const maxBytes = maxHuggingFaceImageBytes
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil || len(raw) == 0 || len(raw) > maxBytes {
		return nil, errors.New("invalid HuggingFace image response")
	}
	contentType, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if selfHosted && (strings.HasPrefix(contentType, "image/") || contentType == "application/octet-stream") {
		return openAIImageFromBinary(raw)
	}
	if contentType != "application/json" {
		return nil, errors.New("expected HuggingFace image JSON")
	}
	var reply struct {
		Images []any `json:"images"`
		Image  any   `json:"image"`
	}
	if err := json.Unmarshal(raw, &reply); err != nil {
		return nil, err
	}
	images := reply.Images
	if images == nil && reply.Image != nil {
		images = []any{reply.Image}
	}
	data := make([]map[string]string, 0, len(images))
	budget := maxBytes
	for _, image := range images {
		ref, _ := image.(string)
		if item, ok := image.(map[string]any); ok {
			ref, _ = item["url"].(string)
		}
		encoded, err := huggingFaceImageBase64(ctx, downloadClient, ref, true, budget)
		if err != nil {
			continue
		}
		budget -= len(encoded)
		data = append(data, map[string]string{"b64_json": encoded})
	}
	if len(data) == 0 {
		return nil, errors.New("HuggingFace returned no usable image")
	}
	return json.Marshal(map[string]any{"created": time.Now().Unix(), "data": data})
}
