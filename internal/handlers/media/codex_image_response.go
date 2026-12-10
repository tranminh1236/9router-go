package media

import (
	"encoding/base64"
	json "encoding/json/v2"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

func writeCodexImageResult(w http.ResponseWriter, r *http.Request, format string, image codexImageOutput, created int64, usage *codexImageUsage, onSuccess func()) error {
	if strings.Contains(r.Header.Get("Accept"), "text/event-stream") {
		onSuccess()
		writeCodexImageEvent(w, "done", codexImageResponse(image, created, usage))
		return nil
	}
	if r.URL.Query().Get("response_format") == "binary" {
		if image.b64 == "" {
			return fmt.Errorf("codex binary output requires image bytes")
		}
		imageBytes, err := base64.StdEncoding.DecodeString(image.b64)
		if err != nil {
			return fmt.Errorf("decode codex image: %w", err)
		}
		mime, ext := "image/png", "png"
		switch strings.ToLower(format) {
		case "jpeg", "jpg":
			mime, ext = "image/jpeg", "jpg"
		case "webp":
			mime, ext = "image/webp", "webp"
		}
		headers := w.Header()
		headers.Set("Content-Type", mime)
		headers.Set("Content-Disposition", `inline; filename="image.`+ext+`"`)
		headers.Set("Access-Control-Allow-Origin", "*")
		if usage != nil {
			const prompt = "X-Usage-Prompt-Tokens"
			const completion = "X-Usage-Completion-Tokens"
			const total = "X-Usage-Total-Tokens"
			headers.Set(prompt, strconv.Itoa(usage.PromptTokens))
			headers.Set(completion, strconv.Itoa(usage.CompletionTokens))
			exposed := []string{prompt, completion}
			if usage.ReportedTotal != nil {
				headers.Set(total, strconv.Itoa(*usage.ReportedTotal))
				exposed = append(exposed, total)
			}
			headers.Add("Access-Control-Expose-Headers", strings.Join(exposed, ", "))
		}
		onSuccess()
		_, _ = w.Write(imageBytes)
		return nil
	}
	payload, err := json.Marshal(codexImageResponse(image, created, usage))
	if err != nil {
		return fmt.Errorf("marshal codex image response: %w", err)
	}
	onSuccess()
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(payload)
	return nil
}

func codexImageResponse(image codexImageOutput, created int64, usage *codexImageUsage) map[string]any {
	item := map[string]string{"b64_json": image.b64}
	if image.b64 == "" {
		item = map[string]string{"url": image.url}
	}
	payload := map[string]any{
		"created": created,
		"data":    []map[string]string{item},
	}
	if usage != nil {
		payload["usage"] = usage.Reported
	}
	return payload
}

func codexImageEvents(w http.ResponseWriter) func(string, string, int) {
	var lastProgress time.Time
	return func(event, payload string, bytesReceived int) {
		if time.Since(lastProgress) >= 200*time.Millisecond {
			lastProgress = time.Now()
			writeCodexImageEvent(w, "progress", map[string]any{"stage": event, "bytesReceived": bytesReceived})
		}
		if event == "response.image_generation_call.partial_image" {
			var partial struct {
				B64   string `json:"partial_image_b64"`
				Index *int   `json:"partial_image_index"`
			}
			if json.Unmarshal([]byte(payload), &partial) == nil && partial.B64 != "" {
				data := map[string]any{"b64_json": partial.B64}
				if partial.Index != nil {
					data["index"] = *partial.Index
				}
				writeCodexImageEvent(w, "partial_image", data)
			}
		}
	}
}

func writeCodexImageEvent(w http.ResponseWriter, event string, data any) {
	payload, err := json.Marshal(data)
	if err != nil {
		return
	}
	headers := w.Header()
	headers.Set("Content-Type", "text/event-stream")
	headers.Set("Cache-Control", "no-cache, no-transform")
	headers.Set("Access-Control-Allow-Origin", "*")
	headers.Set("X-Accel-Buffering", "no")
	_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, payload)
	_ = http.NewResponseController(w).Flush()
}
