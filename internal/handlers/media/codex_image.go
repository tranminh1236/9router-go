package media

import (
	"bytes"
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"9router/proxy/internal/codexplan"
	"9router/proxy/internal/handlers/chat"
	"9router/proxy/internal/handlerutil"
	"9router/proxy/internal/log"
	"9router/proxy/internal/middleware"
	"9router/proxy/internal/models"
	"9router/proxy/internal/providers"
	"9router/proxy/internal/usagetracker"
)

// Codex uses native Images endpoints for eligible GPT Image requests and
// Responses for virtual image models or requests with other output controls.
const (
	codexImageModelSuffix = "-image"
	codexImageRefDetail   = "high"
	// The gpt-image-* ids name the tool's own model, so the Responses call is
	// answered by the main model and the id travels in the tool definition.
	codexImagesMainModel     = providers.CodexImagesMainModel
	codexImagesFallbackModel = providers.CodexImagesFallbackModel
)

var codexToolImageModels = map[string]bool{
	"gpt-image-1.5":          true,
	"gpt-image-2":            true,
	"gpt-image-2.5":          true,
	"gpt-image-2.5-flare":    true,
	"gpt-image-2.5-sunburst": true,
	"gpt-image-2.6-flare":    true,
	"gpt-image-2.6-sunburst": true,
}

// codexImageRequest is the OpenAI image shape a caller posts, plus the
// reference images the Responses content array carries.
type codexImageRequest struct {
	Prompt       string   `json:"prompt"`
	Model        string   `json:"model"`
	Image        string   `json:"image"`
	Images       []string `json:"images"`
	ImageDetail  string   `json:"image_detail"`
	Size         string   `json:"size"`
	Quality      string   `json:"quality"`
	Background   string   `json:"background"`
	OutputFormat string   `json:"output_format"`
	// Only an omitted count or one image qualifies for native Images.
	N *int `json:"n"`
	// OutputCompression is the native PNG/WebP compression level the caller
	// asked for. Any explicit value selects the Responses route.
	OutputCompression *int `json:"output_compression"`
}

// codexImageUsage is the recorded shape. Cached and reasoning tokens are
// carried only when the upstream sent usable integers, mirroring
// normalizeResponsesUsage.
type codexImageUsage struct {
	PromptTokens     int            `json:"prompt_tokens"`
	CompletionTokens int            `json:"completion_tokens"`
	TotalTokens      int            `json:"total_tokens"`
	CachedTokens     *int           `json:"cached_tokens,omitempty"`
	ReasoningTokens  *int           `json:"reasoning_tokens,omitempty"`
	Reported         jsontext.Value `json:"-"`
	ReportedTotal    *int           `json:"-"`
}

// handleCodexImage serves a Codex image request with account rotation.
func (h *MediaHandler) handleCodexImage(w http.ResponseWriter, r *http.Request, body []byte, modelInfo *chat.ModelInfo) error {
	if handlerutil.GetServiceKind(r.Context()) == "" {
		r = r.WithContext(handlerutil.WithServiceKind(r.Context(), "image"))
	}
	var req codexImageRequest
	if err := json.Unmarshal(body, &req); err != nil {
		return fmt.Errorf("parse codex image request: %w", err)
	}
	if strings.TrimSpace(req.Prompt) == "" {
		return fmt.Errorf("missing required field: prompt")
	}

	// The router already resolved the model id for this request, so that is the
	// authoritative spelling; the raw body field only fills in for a direct
	// call, where it may still carry the provider prefix a client typed.
	model := modelInfo.Model
	if model == "" {
		model = strings.TrimSpace(req.Model)
		model = strings.TrimPrefix(model, modelInfo.Provider+"/")
		model = strings.TrimPrefix(model, "cx/")
	}
	cleanModel, _, _ := codexImageModels(model)
	scope := codexImageScopeFor(model, &req)

	pinned := modelInfo.ConnectionID
	if pinned == "" {
		pinned = imagePinnedConnectionID(r)
	}
	usePinned := pinned != ""
	var excludeIDs []string
	var lastErr error
	planSkipped := false
	for {
		conn, connData, err := h.ChatH.GetBestConnectionWithContext(r.Context(), "codex", pinned, excludeIDs, cleanModel)
		if err != nil || conn == nil {
			if lastErr != nil {
				return lastErr
			}
			if planSkipped {
				return fmt.Errorf("no ChatGPT account entitled to image generation (paid ChatGPT plan required)")
			}
			return fmt.Errorf("no active connection for codex: %w", err)
		}
		// ChatGPT Free accounts have the image_generation tool stripped
		// server-side (upstream answers 400 "Tool choice 'image_generation'
		// must be specified with 'tools' parameter"), and a 400 is not
		// fallback-eligible, so the request would die on the first Free
		// account even with a paid one available. Skip them without locking:
		// they stay usable for chat. Unknown plan is allowed so accounts
		// without plan claims keep working (upstream b08f12d5).
		if !usePinned && codexplan.Type(chat.ExtractAPIKey(connData), connData.ProviderSpecificData) == "free" {
			planSkipped = true
			excludeIDs = append(excludeIDs, conn.ID)
			continue
		}
		attemptErr := h.tryCodexImageConn(w, r, &req, scope, cleanModel, conn, connData)
		if attemptErr == nil {
			return nil
		}
		lastErr = attemptErr
		if usePinned || r.Context().Err() != nil {
			return lastErr
		}
		excludeIDs = append(excludeIDs, conn.ID)
	}
}

// tryCodexImageConn dispatches a native Images or Responses attempt for one account.
func (h *MediaHandler) tryCodexImageConn(w http.ResponseWriter, r *http.Request, req *codexImageRequest, scope codexImageScope, cleanModel string, conn *models.ProviderConnection, connData *chat.ConnectionData) error {
	apiKey := chat.ExtractAPIKey(connData)
	if apiKey == "" {
		return fmt.Errorf("no API key found for codex connection %s", conn.ID)
	}
	refreshed, _, err := h.ChatH.RefreshOAuthTokenIfExpired(conn.ID, apiKey)
	if err == nil && refreshed != "" {
		apiKey = refreshed
	}

	providerCfg, err := h.ChatH.GetProviderConfig("codex", connData)
	if err != nil {
		return fmt.Errorf("get codex config: %w", err)
	}
	targetURL := strings.TrimRight(providerCfg.BaseURL, "/")
	if connData != nil && strings.TrimSpace(connData.BaseURL) != "" {
		targetURL = strings.TrimRight(strings.TrimSpace(connData.BaseURL), "/")
	}
	if targetURL == "" {
		return fmt.Errorf("no Codex responses endpoint configured")
	}

	client, clientErr := h.ChatH.GetClientForConnection(connData)
	if clientErr != nil {
		return clientErr
	}
	// The client is the chat handler's shared one; guard its redirects so a
	// 302 on this image call cannot walk into a private address.
	client = guardMediaRedirects(client)

	if scope.nativePath != "" {
		targetURL = codexNativeImageURL(targetURL, scope.nativePath)
		return h.tryCodexNativeImageConn(w, r, req, scope, targetURL, providerCfg, apiKey, client, cleanModel, conn, connData)
	}

	currentResponsesModel := scope.model
	for {
		payload, err := codexImageBody(req, currentResponsesModel, codexImageToolModel(scope.model))
		if err != nil {
			return err
		}

		httpReq, err := http.NewRequestWithContext(r.Context(), http.MethodPost, targetURL, bytes.NewReader(payload))
		if err != nil {
			return fmt.Errorf("create codex image request: %w", err)
		}
		httpReq.Header.Set("Content-Type", "application/json")
		httpReq.Header.Set("Accept", "text/event-stream, application/json")
		for k, v := range providerCfg.StaticHeaders {
			httpReq.Header.Set(k, v)
		}
		handlerutil.SetAuthHeader(httpReq, apiKey, providerCfg.AuthHeader, providerCfg.AuthScheme)

		resp, err := client.Do(httpReq)
		if err != nil {
			return fmt.Errorf("codex image request failed: %w", err)
		}

		if resp.StatusCode != http.StatusOK {
			respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusBadRequest && strings.HasPrefix(currentResponsesModel, "gpt-6-sol") && isCodexGpt6SolUnsupported(respBody) {
				log.Warn("media", "codex image gpt-6-sol unsupported, falling back to gpt-5.6-terra", "conn", conn.ID)
				currentResponsesModel = codexImagesFallbackModel
				continue
			}
			return h.codexImageUpstreamError(r, resp.StatusCode, respBody, conn, cleanModel)
		}

		sse := strings.Contains(r.Header.Get("Accept"), "text/event-stream")
		var onEvent func(string, string, int)
		if sse {
			onEvent = codexImageEvents(w)
		}
		image, usage, streamErr := parseCodexImageStream(resp.Body, onEvent)
		_ = resp.Body.Close()
		if err := r.Context().Err(); err != nil {
			return err
		}
		if image == "" || streamErr != "" {
			if streamErr == "" {
				streamErr = "codex did not return an image: the account may not be entitled (paid ChatGPT plan required)"
			}
			if sse {
				writeCodexImageEvent(w, "error", map[string]string{"message": streamErr})
				return nil
			}
			return fmt.Errorf("codex image generation failed: %s", streamErr)
		}

		return h.finishCodexImageResponse(w, r, req, codexImageOutput{b64: image}, time.Now().Unix(), usage, cleanModel, conn, connData)
	}
}

// codexImageToolModel returns the image-generation tool id a Responses call
// carries for the given request model, or "" when the model answers the
// Responses call directly (a *-image virtual model).
func codexImageToolModel(model string) string {
	_, _, toolModel := codexImageModels(model)
	return toolModel
}

// tryCodexNativeImageConn uses the common final response and usage writer
// for native generation and edits.
func (h *MediaHandler) tryCodexNativeImageConn(w http.ResponseWriter, r *http.Request, req *codexImageRequest, scope codexImageScope, targetURL string, providerCfg *providers.ProviderConfig, apiKey string, client *http.Client, cleanModel string, conn *models.ProviderConnection, connData *chat.ConnectionData) error {
	payload, err := codexNativeImageBody(scope, req)
	if err != nil {
		return err
	}

	httpReq, err := http.NewRequestWithContext(r.Context(), http.MethodPost, targetURL, bytes.NewReader(payload))
	if err != nil {
		return fmt.Errorf("create codex image request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "application/json")
	for k, v := range providerCfg.StaticHeaders {
		httpReq.Header.Set(k, v)
	}
	handlerutil.SetAuthHeader(httpReq, apiKey, providerCfg.AuthHeader, providerCfg.AuthScheme)

	resp, err := client.Do(httpReq)
	if err != nil {
		return fmt.Errorf("codex image request failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	respBody, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return fmt.Errorf("read codex images response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return h.codexImageUpstreamError(r, resp.StatusCode, respBody, conn, cleanModel)
	}

	image, created, usage, err := parseCodexNativeImage(respBody, apiKey, connData.APIKey, connData.AccessToken)
	if err != nil {
		return err
	}
	if created == 0 {
		created = time.Now().Unix()
	}
	return h.finishCodexImageResponse(w, r, req, image, created, usage, cleanModel, conn, connData)
}

// codexImageUpstreamError classifies a failed upstream response and locks the
// account so the rotation moves on instead of hammering it. A probe reads
// production state to decide what to display and must never clear or extend it.
func (h *MediaHandler) codexImageUpstreamError(r *http.Request, status int, body []byte, conn *models.ProviderConnection, cleanModel string) error {
	text := string(body)
	if len(text) > 300 {
		text = text[:300]
	}
	log.Warn("media", "codex image error", "status", status, "body", text)
	if h.Repo != nil && conn != nil && !handlerutil.IsProbeContext(r.Context()) {
		if classification := providers.ClassifyError(status, text, 0, body); classification.ShouldFallback {
			cooldownSec := max(classification.CooldownMs/1000, 1)
			_ = h.Repo.LockConnectionModel(r.Context(), conn.ID, cleanModel, cooldownSec, classification.NewBackoffLevel)
		}
	}
	return fmt.Errorf("codex image failed with status %d: %s", status, text)
}

// finishCodexImageConn marks the account used and records the recent request
// the dashboard shows.
func (h *MediaHandler) finishCodexImageConn(conn *models.ProviderConnection, cleanModel string) {
	if h.Repo != nil && conn != nil {
		h.Repo.UpdateConnectionLastUsed(conn.ID)
	}
	usagetracker.GetTracker().PushRecent(usagetracker.RecentRequest{
		Timestamp: time.Now().UTC().Format(time.RFC3339),
		Model:     cleanModel,
		Provider:  "codex",
		Status:    "ok",
	}, h.Repo)
}

// recordCodexImageUsage writes the token row the upstream reported. An image
// turn with no usage is recorded as nothing at all rather than as zeros: a zero
// row is indistinguishable from a turn that was never billed.
func (h *MediaHandler) recordCodexImageUsage(r *http.Request, usage *codexImageUsage, cleanModel string, conn *models.ProviderConnection, connData *chat.ConnectionData) {
	if usage == nil || h.Repo == nil {
		return
	}
	connID := ""
	if conn != nil {
		connID = conn.ID
	}
	connKey := ""
	if connData != nil {
		connKey = chat.ExtractAPIKey(connData)
	}
	cached := 0
	if usage.CachedTokens != nil {
		cached = *usage.CachedTokens
	}
	reasoning := 0
	if usage.ReasoningTokens != nil {
		reasoning = *usage.ReasoningTokens
	}
	meta := fmt.Sprintf(`{"provider":"codex","model":"%s","connectionId":"%s"}`, cleanModel, connID)
	tokens := fmt.Sprintf(`{"prompt_tokens":%d,"completion_tokens":%d,"total_tokens":%d,"cached_tokens":%d,"reasoning_tokens":%d}`,
		usage.PromptTokens, usage.CompletionTokens, usage.TotalTokens, cached, reasoning)
	clientKey, clientKeyID := "", ""
	if key := middleware.GetAuthenticatedApiKey(r); key != nil {
		clientKey, clientKeyID = handlerutil.MaskAPIKey(key.Key), key.ID
	}
	if err := h.Repo.InsertUsageHistory("codex", cleanModel, connID, maskMediaAPIKey(connKey), "/v1/images/generations",
		usage.PromptTokens, usage.CompletionTokens, 0, "success", usage.TotalTokens, meta, tokens, clientKey, clientKeyID); err != nil {
		log.Error("media", "codex image usage insert failed", "error", err)
	}
}

// maskMediaAPIKey hides everything but the tail of a key before it reaches the
// usage table.
func maskMediaAPIKey(key string) string {
	if len(key) <= 8 {
		return key
	}
	return strings.Repeat("*", len(key)-4) + key[len(key)-4:]
}

func (h *MediaHandler) finishCodexImageResponse(w http.ResponseWriter, r *http.Request, req *codexImageRequest, image codexImageOutput, created int64, usage *codexImageUsage, model string, conn *models.ProviderConnection, connData *chat.ConnectionData) error {
	if err := r.Context().Err(); err != nil {
		return err
	}
	return writeCodexImageResult(w, r, req.OutputFormat, image, created, usage, func() {
		h.recordCodexImageUsage(r, usage, model, conn, connData)
		h.finishCodexImageConn(conn, model)
	})
}
