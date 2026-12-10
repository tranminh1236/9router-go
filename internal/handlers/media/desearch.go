package media

import (
	"context"
	json "encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"

	"9router/proxy/internal/handlerutil"
	"9router/proxy/internal/providers"
	"9router/proxy/internal/proxy"

	"golang.org/x/text/unicode/norm"
)

type desearchInput struct {
	Query      string   `json:"query"`
	Offset     *float64 `json:"offset"`
	MaxResults int      `json:"max_results"`
}

func parseDesearchInput(body []byte) (*desearchInput, *mediaForwardAttemptErr) {
	var input desearchInput
	if err := json.Unmarshal(body, &input); err != nil {
		return nil, mediaFailure(http.StatusBadRequest, "invalid Desearch request")
	}
	query := sanitizeDesearchQuery(input.Query)
	if query == "" {
		return nil, mediaFailure(http.StatusBadRequest, "missing query in search request")
	}
	if input.Offset != nil && (*input.Offset < 0 || *input.Offset > 100 || math.Trunc(*input.Offset) != *input.Offset) {
		return nil, mediaFailure(http.StatusBadRequest, "Desearch search offset must be an integer between 0 and 100")
	}
	input.Query = query
	return &input, nil
}

func tryDesearch(w http.ResponseWriter, r *http.Request, client *http.Client, input *desearchInput, key string) *mediaForwardAttemptErr {
	query := input.Query
	limit := min(input.MaxResults, 20)
	if limit <= 0 {
		limit = 5
	}
	target, err := url.Parse(providers.KnownProviders["desearch"].SearchURL)
	if err != nil {
		return mediaFailure(http.StatusBadGateway, "Desearch endpoint unavailable")
	}
	params := target.Query()
	params.Set("query", query)
	if input.Offset != nil {
		params.Set("start", strconv.Itoa(int(*input.Offset)))
	}
	target.RawQuery = params.Encode()

	start := time.Now()
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return mediaFailure(http.StatusBadGateway, "Desearch endpoint unavailable")
	}
	req.Header.Set("Authorization", key)
	req.Header.Set("Accept", "application/json")
	resp, err := proxy.SendPreparedOnce(client, req)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return mediaFailure(http.StatusGatewayTimeout, "Desearch request timed out")
		}
		return mediaFailure(http.StatusBadGateway, "Desearch request failed")
	}
	defer closeMediaResource(resp.Body, "Desearch response body")
	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		return mediaFailure(http.StatusBadGateway, "Desearch redirect refused")
	}
	if resp.StatusCode >= 400 {
		detail, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		redacted := strings.ReplaceAll(string(detail), key, "[redacted]")
		message := fmt.Sprintf("desearch returned %d: %.200s", resp.StatusCode, redacted)
		return nativeMediaFailure(resp, resp.StatusCode, message, detail, key)
	}
	const maxSearchResponse = 4 << 20
	payload, err := io.ReadAll(io.LimitReader(resp.Body, maxSearchResponse+1))
	var envelope struct {
		Data []struct {
			Title   string `json:"title"`
			Link    string `json:"link"`
			Snippet string `json:"snippet"`
		} `json:"data"`
	}
	if err != nil || len(payload) > maxSearchResponse || json.Unmarshal(payload, &envelope) != nil {
		return mediaFailure(http.StatusBadGateway, "invalid Desearch response")
	}

	now := time.Now().UTC().Format("2006-01-02T15:04:05.000Z")
	results := make([]map[string]any, 0, min(limit, len(envelope.Data)))
	for i, item := range envelope.Data[:min(limit, len(envelope.Data))] {
		result := map[string]any{
			"title": item.Title, "url": item.Link, "snippet": item.Snippet, "position": i + 1,
			"score": nil, "content": nil, "provider_raw": nil, "published_at": nil, "favicon_url": nil,
			"metadata": map[string]any{"author": nil, "language": nil, "source_type": nil, "image_url": nil},
			"citation": map[string]any{"provider": "desearch", "retrieved_at": now, "rank": i + 1},
		}
		if item.Link != "" {
			display := strings.TrimPrefix(strings.TrimPrefix(item.Link, "https://"), "http://")
			display, _, _ = strings.Cut(strings.TrimPrefix(display, "www."), "?")
			result["display_url"] = display
		}
		results = append(results, result)
	}
	elapsed := time.Since(start).Milliseconds()
	handlerutil.WriteJSON(w, http.StatusOK, map[string]any{
		"provider": "desearch", "query": query, "results": results, "answer": nil, "errors": []any{},
		"usage":   map[string]any{"queries_used": 1, "search_cost_usd": nil},
		"metrics": map[string]any{"response_time_ms": elapsed, "upstream_latency_ms": elapsed, "total_results_available": nil},
	})
	return nil
}

// sanitizeDesearchQuery matches Node's NFKC and JavaScript whitespace rules.
func sanitizeDesearchQuery(query string) string {
	for _, r := range query {
		if (r < 0x20 && r != '\t' && r != '\n' && r != '\r') || r == 0x7f {
			return ""
		}
	}
	return strings.Join(strings.FieldsFunc(norm.NFKC.String(query), func(r rune) bool {
		return r == '\ufeff' || (unicode.IsSpace(r) && r != '\u0085')
	}), " ")
}
