package chat

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"slices"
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

type miniMaxSources struct {
	openAI, claude []LiveModel
}

func miniMaxBaseURL(data *ConnectionData) string {
	if data.BaseURL != "" {
		return strings.TrimSpace(data.BaseURL)
	}
	base, _ := data.ProviderSpecificData["baseUrl"].(string)
	return strings.TrimSpace(base)
}

// MiniMaxDiscoveryChanged reports whether a connection edit changes the
// credential or effective URL used to fetch either catalog source.
func MiniMaxDiscoveryChanged(before, after string) bool {
	oldData, oldOK := parseConnectionData(before)
	newData, newOK := parseConnectionData(after)
	return oldOK != newOK || oldData.APIKey != newData.APIKey || miniMaxBaseURL(&oldData) != miniMaxBaseURL(&newData)
}

func miniMaxAccountKey(cacheKey string) string {
	return cacheKey[:strings.LastIndexByte(cacheKey, '|')]
}

// InvalidateMiniMaxConnection fences both cold and stale refreshes for one
// account while retaining the independent snapshots of sibling accounts.
func InvalidateMiniMaxConnection(connectionID string) {
	account := "minimax|" + connectionID
	liveCatalogStore.mu.Lock()
	defer liveCatalogStore.mu.Unlock()
	liveCatalogStore.miniMaxVersions[account]++
	for key := range liveCatalogStore.entries {
		if strings.HasPrefix(key, "minimax|") && miniMaxAccountKey(key) == account {
			delete(liveCatalogStore.entries, key)
		}
	}
	for key := range liveCatalogStore.refreshing {
		if strings.HasPrefix(key, "minimax|") && miniMaxAccountKey(key) == account {
			delete(liveCatalogStore.refreshing, key)
		}
	}
}

func (h *ChatHandler) resolveMiniMaxCatalog(ctx context.Context, key string, data *ConnectionData) []LiveModel {
	if data.APIKey == "" {
		return nil
	}
	liveCatalogStore.mu.Lock()
	account := miniMaxAccountKey(key)
	previous, present := liveCatalogStore.entries[key]
	generation := liveCatalogStore.miniMaxGeneration
	version := liveCatalogStore.miniMaxVersions[account]
	if (present && time.Now().Before(previous.expiresAt)) || liveCatalogStore.refreshing[key] {
		liveCatalogStore.mu.Unlock()
		return previous.models
	}
	stale := len(previous.models) != 0
	if stale {
		liveCatalogStore.refreshing[key] = true
	}
	liveCatalogStore.mu.Unlock()
	base, keyValue := miniMaxBaseURL(data), data.APIKey
	flightKey := fmt.Sprintf("%s|%d|%d", key, generation, version)
	current := func() bool {
		return generation == liveCatalogStore.miniMaxGeneration && version == liveCatalogStore.miniMaxVersions[account]
	}
	result := liveCatalogFlight.DoChan(flightKey, func() (any, error) {
		if stale {
			defer func() {
				liveCatalogStore.mu.Lock()
				defer liveCatalogStore.mu.Unlock()
				if current() {
					delete(liveCatalogStore.refreshing, key)
				}
			}()
		}
		liveCatalogStore.mu.RLock()
		cached := liveCatalogStore.entries[key]
		valid := current()
		liveCatalogStore.mu.RUnlock()
		if !valid {
			return []LiveModel(nil), nil
		}
		if time.Now().Before(cached.expiresAt) {
			return cached.models, nil
		}
		sources := h.fetchMiniMaxLiveCatalog(context.WithoutCancel(ctx), base, keyValue)
		ttl := 10 * time.Minute
		if len(sources.openAI) == 0 || len(sources.claude) == 0 {
			ttl = 30 * time.Second
		}
		if len(sources.openAI) == 0 {
			sources.openAI = previous.miniMax.openAI
		}
		if len(sources.claude) == 0 {
			sources.claude = previous.miniMax.claude
		}
		models := mergeMiniMaxModels(sources)
		liveCatalogStore.mu.Lock()
		defer liveCatalogStore.mu.Unlock()
		if !current() {
			return []LiveModel(nil), nil
		}
		if _, exists := liveCatalogStore.entries[key]; !exists && !makeRoomForMiniMaxCatalog() {
			return models, nil
		}
		liveCatalogStore.entries[key] = liveCatalogEntry{expiresAt: time.Now().Add(ttl), models: models, miniMax: sources}
		return models, nil
	})
	if stale {
		return previous.models
	}
	select {
	case <-ctx.Done():
		return nil
	case fetched := <-result:
		models, _ := fetched.Val.([]LiveModel)
		return models
	}
}

// makeRoomForMiniMaxCatalog runs under the shared cache mutex.
func makeRoomForMiniMaxCatalog() bool {
	const maxEntries = 128
	count := 0
	oldestKey := ""
	var oldest time.Time
	for key, value := range liveCatalogStore.entries {
		if !strings.HasPrefix(key, "minimax|") {
			continue
		}
		count++
		if liveCatalogStore.refreshing[key] {
			continue
		}
		if oldestKey == "" || value.expiresAt.Before(oldest) {
			oldestKey, oldest = key, value.expiresAt
		}
	}
	if count < maxEntries {
		return true
	}
	if oldestKey == "" {
		return false
	}
	delete(liveCatalogStore.entries, oldestKey)
	return true
}

func (h *ChatHandler) fetchMiniMaxLiveCatalog(ctx context.Context, configured, apiKey string) miniMaxSources {
	openAIURL := "https://api.minimax.io/v1/models"
	claudeURL := "https://api.minimax.io/anthropic/v1/models"
	if configured != "" {
		// Respect the operator's endpoint without sending the key to the
		// registry host. Derive both documented lanes from the override.
		base := strings.TrimRight(configured, "/")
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
		openAI <- readMiniMaxModels(ctx, client, openAIURL, "Authorization", "Bearer "+apiKey)
	}()
	claude := readMiniMaxModels(ctx, client, claudeURL, "x-api-key", apiKey)
	return miniMaxSources{openAI: <-openAI, claude: claude}
}

func mergeMiniMaxModels(sources miniMaxSources) []LiveModel {
	if len(sources.openAI)+len(sources.claude) == 0 {
		return nil
	}
	var result []LiveModel
	index := make(map[string]int)
	for _, id := range providers.GetProviderModels("minimax") {
		index[id] = len(result)
		result = append(result, LiveModel{ID: id})
	}
	for _, model := range slices.Concat(sources.openAI, sources.claude) {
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
