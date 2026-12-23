package media

import (
	"bytes"
	"context"
	json "encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"strings"
	"time"

	"9router/proxy/internal/handlerutil"
	"9router/proxy/internal/log"
	"9router/proxy/internal/providers"
)

const xaiSTTModel = "grok-voice-transcribe-2.0"
const xaiTTSModel = "grok-tts"

var xaiAudioMIMEs = map[string]string{
	"mp3": "audio/mpeg", "wav": "audio/wav", "pcm": "audio/pcm",
	"mulaw": "audio/basic", "ulaw": "audio/basic", "alaw": "audio/alaw",
}

func isXAINativeAudio(provider, endpoint string) bool {
	return provider == "xai" && (endpoint == "/v1/audio/speech" || endpoint == "/v1/audio/transcriptions" || endpoint == "/v1/audio/translations")
}

func (h *MediaHandler) tryXAIAudio(w http.ResponseWriter, r *http.Request, client *http.Client, body []byte, model, endpoint, key string) (hasOutput bool, failure *mediaForwardAttemptErr) {
	cfg := providers.KnownProviders["xai"]
	target, mimeType := cfg.TTSURL, "application/json"
	var format, codec string
	var timestamps bool
	var err error
	switch endpoint {
	case "/v1/audio/speech":
		body, format, codec, timestamps, err = buildXAITTS(body, model)
	case "/v1/audio/transcriptions":
		target = cfg.STTURL
		body, mimeType, format, err = buildXAISTT(body, r.Header.Get("Content-Type"), model)
	default:
		return false, mediaFailure(http.StatusBadRequest, "xAI supports audio transcription")
	}
	if err != nil {
		return false, mediaFailure(http.StatusBadRequest, err.Error())
	}
	if key == "" {
		failure := mediaFailure(http.StatusUnauthorized, "A Grok API key is required for audio")
		failure.retryable = true
		return false, failure
	}

	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()
	upstream, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(body))
	if err != nil {
		return false, mediaFailure(http.StatusBadGateway, "xAI audio endpoint unavailable")
	}
	upstream.Header.Set("Authorization", "Bearer "+key)
	upstream.Header.Set("Content-Type", mimeType)
	resp, err := handlerutil.WithoutRedirects(client).Do(upstream)
	if err != nil {
		return false, mediaFailure(http.StatusBadGateway, "xAI audio endpoint unavailable")
	}
	defer closeMediaResource(resp.Body, "Grok audio response body")
	if err := r.Context().Err(); err != nil {
		return false, mediaFailure(http.StatusBadGateway, err.Error())
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		status := resp.StatusCode
		if status < 400 {
			status = http.StatusBadGateway
		}
		payload, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		if endpoint == "/v1/audio/transcriptions" {
			return false, nativeMediaFailure(resp, status, "xAI transcription request failed", payload, key)
		}
		var failure struct {
			Message string `json:"message"`
			Error   struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		_ = json.Unmarshal(payload, &failure)
		message := firstAudioMessage(failure.Error.Message, failure.Message, "Grok speech synthesis failed")
		return false, nativeMediaFailure(resp, status, strings.ReplaceAll(message, key, "[redacted]"), payload, key)
	}

	if endpoint == "/v1/audio/transcriptions" {
		return true, writeXAISTT(w, resp.Body, format)
	}
	w.Header().Set("Access-Control-Allow-Origin", "*")
	if format == "json" && !timestamps {
		audio, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20+1))
		if err != nil || len(audio) > 32<<20 {
			return false, mediaFailure(http.StatusBadGateway, "invalid xAI audio response")
		}
		if err := h.writeTTSResponse(w, r, format, audio, xaiAudioMIMEs[codec], codec); err != nil {
			return false, &mediaForwardAttemptErr{committedError: err}
		}
		return len(audio) > 0, nil
	}
	if timestamps {
		w.Header().Set("Content-Type", "application/json")
	} else {
		w.Header().Set("Content-Type", xaiAudioMIMEs[codec])
	}
	w.WriteHeader(http.StatusOK)
	written, err := io.Copy(w, resp.Body)
	if err != nil {
		return false, &mediaForwardAttemptErr{committedError: err}
	}
	return written > 0, nil
}

func firstAudioMessage(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

func buildXAITTS(body []byte, model string) ([]byte, string, string, bool, error) {
	base, voice, _ := strings.Cut(model, "/")
	if base != xaiTTSModel {
		return nil, "", "", false, errors.New("unsupported Grok speech model")
	}
	var raw map[string]any
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, "", "", false, errors.New("invalid speech request")
	}
	input, _ := raw["input"].(string)
	if strings.TrimSpace(input) == "" {
		return nil, "", "", false, errors.New("missing required field: input")
	}
	if voice == "" {
		voice = "eve"
	}
	if v, ok := raw["voice_id"].(string); ok {
		voice = v
	} else if v, ok := raw["voice"].(string); ok {
		voice = v
	}
	language, _ := raw["language"].(string)
	format, _ := raw["response_format"].(string)
	format = firstAudioMessage(format, "mp3")
	out, _ := raw["output_format"].(map[string]any)
	if out == nil {
		out = make(map[string]any)
	}
	codec, _ := out["codec"].(string)
	if codec == "" {
		codec = format
		if format == "json" {
			codec = "mp3"
		}
	}
	if xaiAudioMIMEs[codec] == "" {
		return nil, "", "", false, errors.New("unsupported Grok speech output format")
	}
	out["codec"] = codec
	payload := map[string]any{"text": input, "voice_id": voice, "language": firstAudioMessage(language, "auto"), "output_format": out}
	for _, option := range []string{"speed", "optimize_streaming_latency", "text_normalization", "with_timestamps", "replace"} {
		if v, ok := raw[option]; ok {
			payload[option] = v
		}
	}
	timestamps, _ := raw["with_timestamps"].(bool)
	encoded, err := json.Marshal(payload)
	return encoded, format, codec, timestamps, err
}

var xaiSTTOptions = []string{"language", "format", "multichannel", "channels", "diarize", "filler_words",
	"vad_threshold", "show_redacted_text", "keyterm", "redact"}

func buildXAISTT(body []byte, contentType, model string) ([]byte, string, string, error) {
	if model != xaiSTTModel {
		return nil, "", "", errors.New("unsupported Grok transcription model")
	}
	kind, params, err := mime.ParseMediaType(contentType)
	if err != nil || kind != "multipart/form-data" || params["boundary"] == "" {
		return nil, "", "", errors.New("expected multipart/form-data for audio transcription")
	}
	reader := multipart.NewReader(bytes.NewReader(body), params["boundary"])
	form, err := reader.ReadForm(8 << 20)
	if err != nil {
		return nil, "", "", errors.New("invalid audio transcription form")
	}
	defer func() {
		if err := form.RemoveAll(); err != nil {
			log.Warn("media", "could not remove Grok transcription temporary files", "error", err)
		}
	}()
	if len(form.File["file"]) != 1 || form.File["file"][0].Size == 0 {
		return nil, "", "", errors.New("expected a non-empty audio file")
	}
	format := strings.ToLower(strings.TrimSpace(firstAudioMessage(form.Value["response_format"]...)))
	format = firstAudioMessage(format, "json")
	if (format != "json" && format != "text" && format != "verbose_json") || firstAudioMessage(form.Value["stream"]...) == "true" {
		return nil, "", "", errors.New("xAI file transcription supports json, text, and verbose_json without streaming")
	}
	for _, name := range []string{"timestamp_granularities", "timestamp_granularities[]"} {
		for _, value := range form.Value[name] {
			if value != "word" {
				return nil, "", "", errors.New("xAI file transcription supports word timestamps")
			}
		}
	}
	var out bytes.Buffer
	writer := multipart.NewWriter(&out)
	_ = writer.WriteField("model", model)
	for _, name := range xaiSTTOptions {
		values := form.Value[name]
		if len(form.File[name]) != 0 || (len(values) > 1 && name != "redact" && name != "keyterm") {
			return nil, "", "", fmt.Errorf("invalid xAI transcription parameter: %s", name)
		}
		for _, value := range values {
			if strings.TrimSpace(value) == "" {
				return nil, "", "", fmt.Errorf("invalid xAI transcription parameter: %s", name)
			}
			_ = writer.WriteField(name, value)
		}
	}
	original := form.File["file"][0]
	file, err := original.Open()
	if err != nil {
		return nil, "", "", err
	}
	defer closeMediaResource(file, "Grok transcription upload")
	part, err := writer.CreatePart(original.Header)
	if err != nil {
		return nil, "", "", err
	}
	if _, err := io.Copy(part, file); err != nil {
		return nil, "", "", err
	}
	if err := writer.Close(); err != nil {
		return nil, "", "", err
	}
	return out.Bytes(), writer.FormDataContentType(), format, nil
}

func writeXAISTT(w http.ResponseWriter, body io.Reader, format string) *mediaForwardAttemptErr {
	payload, err := io.ReadAll(io.LimitReader(body, 8<<20+1))
	var data map[string]any
	if err != nil || len(payload) > 8<<20 || json.Unmarshal(payload, &data) != nil {
		return mediaFailure(http.StatusBadGateway, "xAI did not return a transcript")
	}
	text, ok := data["text"].(string)
	if !ok {
		return mediaFailure(http.StatusBadGateway, "xAI did not return a transcript")
	}
	if format == "text" {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = io.WriteString(w, text)
		return nil
	}
	if format == "verbose_json" {
		words, _ := data["words"].([]any)
		for _, word := range words {
			if entry, ok := word.(map[string]any); ok {
				if text, ok := entry["text"].(string); ok {
					entry["word"] = text
				}
			}
		}
	}
	handlerutil.WriteJSON(w, http.StatusOK, data)
	return nil
}
