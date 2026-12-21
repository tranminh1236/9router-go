package media

import (
	"bytes"
	json "encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"

	"9router/proxy/internal/handlers/chat"
	"9router/proxy/internal/handlerutil"
	"9router/proxy/internal/models"
)

// Deepgram accepts raw audio at /v1/listen, not the OpenAI multipart body.
type deepgramForm struct {
	audio  []byte
	mime   string
	fields map[string]string
}

func parseDeepgramForm(body []byte, contentType string) (*deepgramForm, error) {
	mediaType, params, err := mime.ParseMediaType(contentType)
	if err != nil || mediaType != "multipart/form-data" || params["boundary"] == "" {
		return nil, errors.New("invalid audio multipart request")
	}
	f := &deepgramForm{fields: make(map[string]string)}
	mr := multipart.NewReader(bytes.NewReader(body), params["boundary"])
	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, errors.New("malformed audio multipart request")
		}
		if part.FormName() == "file" {
			f.audio, err = io.ReadAll(part)
			if err != nil {
				return nil, errors.New("invalid audio file")
			}
			f.mime = deepgramAudioMIME(part.Header.Get("Content-Type"), part.FileName())
		} else if part.FormName() != "" {
			value, err := io.ReadAll(io.LimitReader(part, 4097))
			if err != nil || len(value) > 4096 {
				return nil, errors.New("invalid audio option")
			}
			f.fields[part.FormName()] = strings.TrimSpace(string(value))
		}
	}
	if len(f.audio) == 0 {
		return nil, errors.New("missing audio file")
	}
	return f, nil
}

func deepgramAudioMIME(contentType, filename string) string {
	if mediaType, _, err := mime.ParseMediaType(contentType); err == nil && strings.HasPrefix(mediaType, "audio/") {
		return mediaType
	}
	switch strings.ToLower(filepath.Ext(filename)) {
	case ".mp3":
		return "audio/mpeg"
	case ".mp4", ".m4a":
		return "audio/mp4"
	case ".wav":
		return "audio/wav"
	case ".ogg":
		return "audio/ogg"
	case ".flac":
		return "audio/flac"
	case ".webm":
		return "audio/webm"
	case ".aac":
		return "audio/aac"
	case ".opus":
		return "audio/opus"
	default:
		return "application/octet-stream"
	}
}

func (h *MediaHandler) handleDeepgramSTT(w http.ResponseWriter, r *http.Request, body []byte, modelInfo *chat.ModelInfo) error {
	f, err := parseDeepgramForm(body, r.Header.Get("Content-Type"))
	if err != nil {
		return err
	}
	pinned := preferredMediaConnID(r, modelInfo)
	conn, connData, err := h.ChatH.GetBestConnectionWithContext(r.Context(), "deepgram", pinned, nil, modelInfo.Model)
	if err != nil || conn == nil || connData == nil {
		return errors.New("no active Deepgram connection")
	}
	return h.tryDeepgramSTTConn(w, r, f, modelInfo.Model, conn, connData)
}

func (h *MediaHandler) tryDeepgramSTTConn(w http.ResponseWriter, r *http.Request, f *deepgramForm, model string, conn *models.ProviderConnection, connData *chat.ConnectionData) error {
	key := chat.ExtractAPIKey(connData)
	if key == "" {
		return errors.New("Deepgram connection has no API key")
	}
	cfg, err := h.ChatH.GetProviderConfig("deepgram", connData)
	if err != nil {
		return errors.New("Deepgram configuration unavailable")
	}
	endpoint := cfg.STTURL
	if connData.BaseURL != "" {
		endpoint = strings.TrimRight(connData.BaseURL, "/")
	}
	u, err := url.Parse(endpoint)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return errors.New("invalid Deepgram endpoint")
	}
	q := u.Query()
	q.Set("model", model)
	q.Set("smart_format", "true")
	q.Set("punctuate", "true")
	if lang := strings.TrimSpace(f.fields["language"]); lang != "" {
		q.Set("language", lang)
	} else {
		q.Set("detect_language", "true")
	}
	u.RawQuery = q.Encode()
	req, err := http.NewRequestWithContext(r.Context(), http.MethodPost, u.String(), bytes.NewReader(f.audio))
	if err != nil {
		return errors.New("Deepgram request unavailable")
	}
	req.Header.Set("Authorization", "Token "+key)
	req.Header.Set("Content-Type", f.mime)
	client, err := h.ChatH.GetClientForConnection(connData)
	if err != nil {
		return errors.New("Deepgram connection unavailable")
	}
	resp, err := client.Do(req)
	if err != nil {
		return errors.New("Deepgram request failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("Deepgram returned HTTP %d", resp.StatusCode)
	}
	var result struct {
		Results struct {
			Channels []struct {
				Alternatives []struct {
					Transcript string `json:"transcript"`
				} `json:"alternatives"`
			} `json:"channels"`
		} `json:"results"`
	}
	if err := json.UnmarshalRead(io.LimitReader(resp.Body, 4<<20), &result); err != nil {
		return errors.New("invalid Deepgram response")
	}
	if len(result.Results.Channels) == 0 || len(result.Results.Channels[0].Alternatives) == 0 {
		return errors.New("empty Deepgram response")
	}
	handlerutil.WriteJSON(w, http.StatusOK, map[string]string{"text": result.Results.Channels[0].Alternatives[0].Transcript})
	if h.Repo != nil && !handlerutil.IsProbeContext(r.Context()) {
		h.Repo.UpdateConnectionLastUsed(conn.ID)
	}
	return nil
}
