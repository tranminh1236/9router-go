package media

import (
	"bytes"
	"context"
	json "encoding/json/v2"
	"io"
	"net/http"
	"strings"
	"time"

	"9router/proxy/internal/handlerutil"
	"9router/proxy/internal/providers"
)

func isConfiguredSpeech(provider, endpoint string) bool {
	return isSpeechEndpoint(endpoint) && providers.KnownProviders[provider].TTSFormat != ""
}

// Match the longest configured model ID before treating the suffix as a voice.
func configuredSpeechModel(model, bodyVoice string, known []string) (string, string) {
	match := ""
	for _, id := range known {
		if len(id) > len(match) && (model == id || strings.HasPrefix(model, id+"/")) {
			match = id
		}
	}
	if match != "" {
		if model == match {
			return match, bodyVoice
		}
		return match, model[len(match)+1:]
	}
	if id, voice, ok := strings.CutLast(model, "/"); ok && id != "" {
		return id, voice
	}
	defaultModel := model
	if len(known) > 0 {
		defaultModel = known[0]
	}
	if bodyVoice == "" {
		bodyVoice = model
	}
	return defaultModel, bodyVoice
}

func (h *MediaHandler) tryConfiguredTTS(w http.ResponseWriter, r *http.Request, client *http.Client, body []byte, model string, cfg *providers.ProviderConfig, key string) *mediaForwardAttemptErr {
	if cfg.TTSFormat != "fish-audio" || cfg.TTSURL == "" {
		return mediaFailure(http.StatusBadGateway, "speech endpoint unavailable")
	}
	if key == "" {
		failure := mediaFailure(http.StatusUnauthorized, "speech provider API key required")
		failure.retryable = true
		return failure
	}
	var input struct {
		Input          string `json:"input"`
		Voice          string `json:"voice"`
		ResponseFormat string `json:"response_format"`
	}
	if err := json.Unmarshal(body, &input); err != nil || strings.TrimSpace(input.Input) == "" {
		return mediaFailure(http.StatusBadRequest, "Missing required field: input")
	}
	model, voice := configuredSpeechModel(model, input.Voice, cfg.TTSModels)
	payload, _ := json.Marshal(struct {
		Text      string `json:"text"`
		Format    string `json:"format"`
		Reference string `json:"reference_id,omitempty"`
	}{input.Input, "mp3", voice})
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, cfg.TTSURL, bytes.NewReader(payload))
	if err != nil {
		return mediaFailure(http.StatusBadGateway, "speech endpoint unavailable")
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("model", model)
	resp, err := handlerutil.WithoutRedirects(client).Do(req)
	if err != nil {
		return mediaFailure(http.StatusBadGateway, "speech endpoint unavailable")
	}
	defer closeMediaResource(resp.Body, "configured TTS response body")
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		status := resp.StatusCode
		if status < 400 {
			status = http.StatusBadGateway
		}
		payload, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		return nativeMediaFailure(resp, status, "Fish Audio synthesis failed", payload, key)
	}
	const maxAudio = 32 << 20
	audio, err := io.ReadAll(io.LimitReader(resp.Body, maxAudio+1))
	if err != nil || len(audio) == 0 || len(audio) > maxAudio {
		return mediaFailure(http.StatusBadGateway, "invalid Fish Audio response")
	}
	if err := h.writeTTSResponse(w, r, input.ResponseFormat, audio, "audio/mpeg", "mp3"); err != nil {
		return &mediaForwardAttemptErr{committedError: err}
	}
	return nil
}
