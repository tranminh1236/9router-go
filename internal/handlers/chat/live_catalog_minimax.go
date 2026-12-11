package chat

import (
	"context"
	"io"
	"net/http"
	"strings"
	"time"

	"9router/proxy/internal/handlerutil"
	"9router/proxy/internal/models"
	"9router/proxy/internal/providers"
)

// MiniMaxConnectionModels shares the per-connection discovery with /v1/models.
func (h *ChatHandler) MiniMaxConnectionModels(ctx context.Context, conn *models.ProviderConnection) []LiveModel {
	if conn == nil || conn.Provider != "minimax" {
		return nil
	}
	data, ok := parseConnectionData(conn.Data)
	if !ok {
		return nil
	}
	return h.resolveLiveCatalog(ctx, conn, &data, conn.Provider)
}

func (h *ChatHandler) fetchMiniMaxLiveCatalog(ctx context.Context, data *ConnectionData) []LiveModel {
	if data.APIKey == "" {
		return nil
	}
	openAIURL := "https://api.minimax.io/v1/models"
	claudeURL := "https://api.minimax.io/anthropic/v1/models"
	if data.BaseURL != "" {
		// Respect the operator's endpoint without sending the key to the
		// registry host. Derive both documented lanes from the override.
		base := strings.TrimRight(data.BaseURL, "/")
		for _, suffix := range []string{"/v1/chat/completions", "/anthropic/v1/messages", "/v1"} {
			if root, ok := strings.CutSuffix(base, suffix); ok {
				base = root
				break
			}
		}
		openAIURL, claudeURL = base+"/v1/models", base+"/anthropic/v1/models"
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	client := handlerutil.WithoutRedirects(h.Client)
	openAI := make(chan []LiveModel, 1)
	go func() {
		openAI <- readMiniMaxModels(ctx, client, openAIURL, "Authorization", "Bearer "+data.APIKey)
	}()
	claude := readMiniMaxModels(ctx, client, claudeURL, "x-api-key", data.APIKey)
	open := <-openAI
	if len(open)+len(claude) == 0 {
		return nil
	}
	var result []LiveModel
	index := make(map[string]int)
	for _, id := range providers.GetProviderModels("minimax") {
		index[id] = len(result)
		result = append(result, LiveModel{ID: id})
	}
	for _, model := range append(open, claude...) {
		if i, ok := index[model.ID]; ok {
			previous := result[i]
			if model.Name == "" {
				model.Name = previous.Name
			}
			if model.ContextLength == 0 {
				model.ContextLength = previous.ContextLength
			}
			if model.MaxOutput == 0 {
				model.MaxOutput = previous.MaxOutput
			}
			model.LimitsAuthoritative = model.ContextLength > 0 || model.MaxOutput > 0
			result[i] = model
		} else {
			index[model.ID] = len(result)
			result = append(result, model)
		}
	}
	return result
}

func readMiniMaxModels(ctx context.Context, client *http.Client, target, keyHeader, key string) []LiveModel {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil
	}
	req.Header.Set(keyHeader, key)
	if keyHeader == "x-api-key" {
		req.Header.Set("anthropic-version", providers.AnthropicAPIVersion)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil
	}
	const limit = 4 << 20
	body, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil || len(body) > limit {
		return nil
	}
	return parseModelsFeedLiveModels(body)
}
