package media

import (
	"bytes"
	"context"
	"encoding/base64"
	json "encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"9router/proxy/internal/handlers/chat"
	"9router/proxy/internal/handlerutil"
	"9router/proxy/internal/log"

	"github.com/gorilla/websocket"
)

// Gemini Live file transcription uses the bidirectional WebSocket service.
const (
	geminiLiveSetupTimeout = 10 * time.Second
	geminiLiveTurnTimeout  = 60 * time.Second
	geminiLiveMaxTimeout   = 300 * time.Second
	geminiLiveChunkBytes   = 16 * 1024
	geminiLiveSampleRate   = 16000
	geminiLivePCM          = "audio/pcm;rate=16000"
	geminiLiveWSPath       = "/ws/google.ai.generativelanguage.v1beta.GenerativeService.BidiGenerateContent"
)

// liveSTTError carries the HTTP status so the caller shapes the same error
// envelope the other STT transports produce.
type liveSTTError struct {
	message string
	status  int
}

func (e *liveSTTError) Error() string { return e.message }

func liveErrf(status int, format string, args ...any) *liveSTTError {
	return &liveSTTError{message: fmt.Sprintf(format, args...), status: status}
}

// liveSTTResult is the transcript plus the raw per-frame deltas, so verbose_json
// segments can be shaped without fabricating timestamps the frames never carry.
type liveSTTResult struct {
	text   string
	chunks []string
}

// liveServerContent is the part of a server frame this transport reads.
type liveServerContent struct {
	TurnComplete       bool `json:"turnComplete"`
	InputTranscription *struct {
		Text string `json:"text"`
	} `json:"inputTranscription"`
}

type liveFrame struct {
	Error *struct {
		Message string `json:"message"`
	} `json:"error"`
	SetupComplete *struct{}          `json:"setupComplete"`
	ServerContent *liveServerContent `json:"serverContent"`
}

func transcribeGeminiLive(ctx context.Context, baseURL, model, token string, audio []byte, mimeType string, form map[string]string) (*liveSTTResult, error) {
	if ctx.Err() != nil {
		return nil, liveErrf(http.StatusGatewayTimeout, "Transcription cancelled")
	}
	if len(audio) == 0 {
		return nil, liveErrf(http.StatusBadRequest, "Empty audio file")
	}
	wsURL, err := toLiveWSURL(baseURL, model, token)
	if err != nil {
		return nil, err
	}
	if strings.EqualFold(strings.ReplaceAll(mimeType, " ", ""), geminiLivePCM) {
		if len(audio)%2 != 0 || len(audio) > codexMaxAudioSeconds*geminiLiveSampleRate*2 {
			return nil, liveErrf(http.StatusBadRequest, "Invalid PCM audio length")
		}
	} else {
		if len(audio) > codexMaxAudioBytes {
			return nil, liveErrf(http.StatusRequestEntityTooLarge, "Audio exceeds upload limit")
		}
		audio, err = decodeSTTPCM(ctx, audio, geminiLiveSampleRate)
		if err != nil {
			var conversion *codexSTTError
			if errors.As(err, &conversion) {
				return nil, liveErrf(conversion.status, "%s", conversion.message)
			}
			return nil, err
		}
	}

	setupDeadline := time.Now().Add(liveTimeoutField(form, "setup_timeout_ms", geminiLiveSetupTimeout))
	dialCtx, cancel := context.WithDeadline(ctx, setupDeadline)
	socket, response, err := websocket.DefaultDialer.DialContext(dialCtx, wsURL, nil)
	cancel()
	if err != nil {
		if response != nil {
			if closeErr := response.Body.Close(); closeErr != nil {
				log.Debug("media", "could not close Gemini Live handshake body", "error", closeErr)
			}
		}
		if ctx.Err() != nil || errors.Is(err, context.DeadlineExceeded) || isLiveTimeout(err) {
			return nil, liveTimeoutError(ctx, false)
		}
		return nil, liveErrf(http.StatusBadGateway, "Gemini Live websocket connection failed")
	}
	stop := context.AfterFunc(ctx, func() {
		closeMediaResource(socket, "Gemini Live WebSocket")
	})
	defer func() {
		if stop() {
			closeMediaResource(socket, "Gemini Live WebSocket")
		}
	}()
	socket.SetReadLimit(1 << 20)
	_ = socket.SetReadDeadline(setupDeadline)
	_ = socket.SetWriteDeadline(setupDeadline)

	modalities := []string{"AUDIO"}
	setup := map[string]any{
		"model": "models/" + model, "inputAudioTranscription": map[string]any{},
	}
	if strings.HasPrefix(model, "gemini-3.5-transcribe-live") {
		modalities[0] = "TEXT"
	} else {
		setup["systemInstruction"] = map[string]any{"parts": []any{map[string]any{"text": liveSystemInstruction(form)}}}
	}
	setup["generationConfig"] = map[string]any{"responseModalities": modalities}
	if err := socket.WriteJSON(map[string]any{"setup": setup}); err != nil {
		if ctx.Err() != nil || isLiveTimeout(err) {
			return nil, liveTimeoutError(ctx, false)
		}
		return nil, liveErrf(http.StatusBadGateway, "Gemini Live setup could not be sent")
	}

	var text strings.Builder
	result := &liveSTTResult{}
	ready := false
	for {
		_, data, err := socket.ReadMessage()
		if err != nil {
			if ctx.Err() != nil || isLiveTimeout(err) {
				return nil, liveTimeoutError(ctx, ready)
			}
			if websocket.IsCloseError(err, websocket.CloseNormalClosure) && text.Len() != 0 {
				result.text = text.String()
				return result, nil
			}
			return nil, liveErrf(http.StatusBadGateway, "Gemini Live socket closed before completion")
		}
		var frame liveFrame
		if json.Unmarshal(data, &frame, handlerutil.UpstreamBody) != nil {
			continue
		}
		if frame.Error != nil {
			return nil, liveErrf(http.StatusBadGateway, "Gemini Live error: %s", strings.ReplaceAll(frame.Error.Message, token, "[redacted]"))
		}
		if !ready && frame.SetupComplete != nil {
			ready = true
			deadline := time.Now().Add(liveTimeoutField(form, "turn_timeout_ms", geminiLiveTurnTimeout))
			_ = socket.SetReadDeadline(deadline)
			_ = socket.SetWriteDeadline(deadline)
			if err := sendLivePCM(socket, audio); err != nil {
				if ctx.Err() != nil || isLiveTimeout(err) {
					return nil, liveTimeoutError(ctx, true)
				}
				return nil, liveErrf(http.StatusBadGateway, "Gemini Live socket closed while streaming audio")
			}
		}
		if !ready || frame.ServerContent == nil {
			continue
		}
		if delta := liveTranscriptionDelta(frame); delta != "" {
			text.WriteString(delta)
			result.chunks = append(result.chunks, delta)
		}
		if frame.ServerContent.TurnComplete {
			result.text = text.String()
			_ = socket.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""), time.Now().Add(time.Second))
			return result, nil
		}
	}
}

func isLiveTimeout(err error) bool {
	var networkError net.Error
	return errors.As(err, &networkError) && networkError.Timeout()
}

func liveTimeoutError(ctx context.Context, ready bool) *liveSTTError {
	if ctx.Err() != nil {
		return liveErrf(http.StatusGatewayTimeout, "Transcription cancelled")
	}
	if ready {
		return liveErrf(http.StatusGatewayTimeout, "Gemini Live transcription timed out")
	}
	return liveErrf(http.StatusGatewayTimeout, "Gemini Live timed out waiting for setupComplete")
}

func sendLivePCM(socket *websocket.Conn, audio []byte) error {
	for offset := 0; offset < len(audio); offset += geminiLiveChunkBytes {
		end := min(offset+geminiLiveChunkBytes, len(audio))
		frame := map[string]any{"realtimeInput": map[string]any{"audio": map[string]string{
			"mimeType": geminiLivePCM, "data": base64.StdEncoding.EncodeToString(audio[offset:end]),
		}}}
		if err := socket.WriteJSON(frame); err != nil {
			return err
		}
	}
	return socket.WriteJSON(map[string]any{"realtimeInput": map[string]any{"audioStreamEnd": true}})
}

// liveTranscriptionDelta returns the non-blank transcription delta. A
// padding-only frame carries no transcript and must not make an empty run look
// like a partial success on close.
func liveTranscriptionDelta(frame liveFrame) string {
	if frame.ServerContent == nil || frame.ServerContent.InputTranscription == nil {
		return ""
	}
	delta := frame.ServerContent.InputTranscription.Text
	if strings.TrimSpace(delta) == "" {
		return ""
	}
	return delta
}

// liveSystemInstruction picks the text the recogniser is primed with.
// `system_instruction` (a registry param) replaces the built-in directive
// wholesale; `prompt` and `language` only shape the default.
func liveSystemInstruction(form map[string]string) string {
	if override := strings.TrimSpace(form["system_instruction"]); override != "" {
		return override
	}
	instruction := strings.TrimSpace(form["prompt"])
	if instruction == "" {
		instruction = "Transcribe the spoken audio verbatim."
	}
	if language := strings.TrimSpace(form["language"]); language != "" {
		return instruction + " Language: " + language + "."
	}
	return instruction
}

func liveTimeoutField(form map[string]string, key string, fallback time.Duration) time.Duration {
	raw := strings.TrimSpace(form[key])
	if raw == "" {
		return fallback
	}
	ms, err := strconv.Atoi(raw)
	if err != nil || ms <= 0 {
		return fallback
	}
	if ms > int(geminiLiveMaxTimeout/time.Millisecond) {
		return geminiLiveMaxTimeout
	}
	return time.Duration(ms) * time.Millisecond
}

// toLiveWSURL selects the service method and sets only the API-key query.
func toLiveWSURL(baseURL, model, token string) (string, error) {
	if token == "" || strings.ContainsAny(token, " \t\r\n") {
		return "", liveErrf(http.StatusUnauthorized, "Invalid Gemini Live API key")
	}
	if model == "" || strings.ContainsAny(model, "/?# \t\r\n") {
		return "", liveErrf(http.StatusBadRequest, "Invalid Gemini Live model")
	}
	u, err := url.Parse(baseURL)
	if err != nil || u.Hostname() == "" || u.User != nil || u.Fragment != "" {
		return "", liveErrf(http.StatusBadGateway, "Invalid Gemini Live base URL")
	}
	switch u.Scheme {
	case "http", "ws":
		if ip := net.ParseIP(u.Hostname()); ip == nil || !ip.IsLoopback() {
			return "", liveErrf(http.StatusBadGateway, "Gemini Live requires an HTTPS origin")
		}
		u.Scheme = "ws"
	case "https", "wss":
		u.Scheme = "wss"
	default:
		return "", liveErrf(http.StatusBadGateway, "Invalid Gemini Live base URL scheme")
	}
	u.Path, u.RawPath = geminiLiveWSPath, ""
	u.RawQuery = url.Values{"key": {token}}.Encode()
	return u.String(), nil
}

// parseLiveSTTForm pulls the multipart fields this transport reads out of a
// transcription request, plus the declared audio content type. The form
// pass-through every transport already gets carries the registry params, so no
// engine change is needed to reach this leaf.
func parseLiveSTTForm(body []byte, contentType string) (audio []byte, contentTypeOfAudio, model string, form map[string]string, err error) {
	form = map[string]string{}
	_, params, err := mime.ParseMediaType(contentType)
	if err != nil || params["boundary"] == "" {
		return nil, "", "", nil, fmt.Errorf("invalid multipart form data")
	}
	mr := multipart.NewReader(bytes.NewReader(body), params["boundary"])
	for {
		p, perr := mr.NextPart()
		if perr != nil {
			if perr == io.EOF {
				break
			}
			return nil, "", "", nil, fmt.Errorf("invalid multipart form data")
		}
		value, err := io.ReadAll(p)
		if err != nil {
			return nil, "", "", nil, fmt.Errorf("invalid multipart form data")
		}
		switch p.FormName() {
		case "file":
			audio = value
			contentTypeOfAudio = p.Header.Get("Content-Type")
		case "model":
			model = strings.TrimSpace(string(value))
		default:
			form[p.FormName()] = strings.TrimSpace(string(value))
		}
	}
	return audio, contentTypeOfAudio, model, form, nil
}

// logLiveSTTTraffic keeps the operator able to tell a transport failure from a
// model failure: both arrive as one error string otherwise.
func logLiveSTTTraffic(provider, model string, err error) {
	log.Warn("media", "gemini live stt failed", "provider", provider, "model", model, "error", err)
}

// geminiLiveRESTBase is the native Gemini REST base the Live WebSocket URL is
// derived from. It is deliberately not the provider's OpenAI-compatible
// BaseURL: toLiveWSURL prefixes the path with /ws/api, so an
// /v1beta/openai/chat/completions base would produce a wrong socket URL.
// (open-sse/providers/registry/gemini.js sttConfig.baseUrl.)
const geminiLiveRESTBase = "https://generativelanguage.googleapis.com/v1beta/models"

// handleGeminiLiveSTT transcribes one audio file over the Gemini Live
// bidirectional socket. Dispatch reaches it on the model's transport marker, not
// on a hardcoded id, so a new realtime provider extends the engine through data.
func (h *MediaHandler) handleGeminiLiveSTT(w http.ResponseWriter, r *http.Request, body []byte, modelInfo *chat.ModelInfo) error {
	audio, audioContentType, _, form, err := parseLiveSTTForm(body, r.Header.Get("Content-Type"))
	if err != nil {
		return err
	}
	if len(audio) == 0 {
		return liveErrf(http.StatusBadRequest, "missing required field: file")
	}
	model := modelInfo.Model
	mimeType := audioContentType
	if mimeType == "" {
		mimeType = "audio/wav"
	}

	pinned := modelInfo.ConnectionID
	if pinned == "" {
		pinned = imagePinnedConnectionID(r)
	}
	usePinned := pinned != ""
	excludeIDs := []string{}
	var lastErr error
	for {
		if r.Context().Err() != nil {
			return liveTimeoutError(r.Context(), false)
		}
		conn, connData, err := h.ChatH.GetBestConnectionWithContext(r.Context(), modelInfo.Provider, pinned, excludeIDs, model)
		if err != nil || conn == nil {
			if lastErr != nil {
				return lastErr
			}
			return fmt.Errorf("no active connection for %s: %w", modelInfo.Provider, err)
		}
		apiKey := connData.APIKey
		if apiKey == "" || (conn.AuthType != "apikey" && conn.AuthType != "api_key") {
			lastErr = liveErrf(http.StatusUnauthorized, "Gemini Live requires an API-key connection")
			if usePinned {
				return lastErr
			}
			excludeIDs = append(excludeIDs, conn.ID)
			continue
		}

		result, transcribeErr := transcribeGeminiLive(r.Context(), geminiLiveRESTBase, model, apiKey, audio, mimeType, form)
		if transcribeErr == nil {
			return writeLiveSTTResult(w, result, form["response_format"])
		}
		lastErr = transcribeErr
		logLiveSTTTraffic(modelInfo.Provider, model, transcribeErr)
		var liveErr *liveSTTError
		if usePinned || r.Context().Err() != nil || (errors.As(transcribeErr, &liveErr) && liveErr.status < 500) {
			return lastErr
		}
		excludeIDs = append(excludeIDs, conn.ID)
	}
}

// writeLiveSTTResult shapes the response with the same envelope the
// OpenAI-compatible transport uses: {text} by default, and for verbose_json a
// segments list built from the Live API's incremental deltas. Those frames carry
// no timestamps, so segments expose {id,text} only — start/end/duration are
// deliberately absent rather than fabricated as zeros.
func writeLiveSTTResult(w http.ResponseWriter, result *liveSTTResult, responseFormat string) error {
	payload := map[string]any{"text": result.text}
	if strings.EqualFold(strings.TrimSpace(responseFormat), "verbose_json") {
		segments := make([]map[string]any, 0, len(result.chunks))
		for id, segText := range result.chunks {
			segments = append(segments, map[string]any{"id": id, "text": segText})
		}
		payload["segments"] = segments
	}
	respJSON, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("encode live stt response: %w", err)
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(respJSON)
	return nil
}

// isTranscriptionEndpoint reports whether an endpoint is one of the two
// spellings the STT handlers are mounted on.
func isTranscriptionEndpoint(endpoint string) bool {
	return endpoint == "/v1/audio/transcriptions" || endpoint == "/audio/transcriptions"
}

// writeLiveSTTError renders a transport failure with the status the Live
// transport chose (502 upstream trouble, 504 a lifecycle timeout, 400 a bad
// request) instead of flattening everything to 502.
func writeLiveSTTError(w http.ResponseWriter, err error) {
	var liveErr *liveSTTError
	if errors.As(err, &liveErr) {
		handlerutil.WriteJSONError(w, liveErr.status, liveErr.message)
		return
	}
	handlerutil.WriteJSONError(w, http.StatusBadGateway, err.Error())
}
