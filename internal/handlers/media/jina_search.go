package media

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"9router/proxy/internal/guardrails"
	"9router/proxy/internal/handlerutil"
	"9router/proxy/internal/proxy"

	"github.com/samber/lo"
)

const jinaSearchProvider = "jina-reader"

func isJinaSearch(provider, endpoint string) bool {
	return provider == jinaSearchProvider && endpoint == "/v1/search"
}

type jinaSearchInput struct {
	Query      string   `json:"query"`
	MaxResults int      `json:"max_results"`
	Domain     []string `json:"domain_filter"`
	Type       string   `json:"search_type"`
	Country    string   `json:"country"`
	Language   string   `json:"language"`
}

func (input jinaSearchInput) limit() int {
	if input.MaxResults <= 0 {
		return defaultSearchMaxResults
	}
	return min(input.MaxResults, 20)
}

func (input jinaSearchInput) target(base string) (string, error) {
	target, err := url.Parse(base)
	if err != nil {
		return "", fmt.Errorf("parse Jina Search URL: %w", err)
	}
	target.RawPath = strings.TrimRight(target.EscapedPath(), "/") + "/" + url.PathEscape(input.Query)
	target.Path = strings.TrimRight(target.Path, "/") + "/" + input.Query
	params := target.Query()
	params.Set("num", strconv.Itoa(input.limit()))
	for _, site := range input.Domain {
		if !strings.HasPrefix(site, "-") {
			params.Add("site", site)
		}
	}
	if input.Type == "news" {
		params.Set("type", "news")
	}
	if input.Country != "" {
		params.Set("gl", strings.ToLower(input.Country))
	}
	if input.Language != "" {
		params.Set("hl", input.Language)
	}
	target.RawQuery = params.Encode()
	return target.String(), nil
}

func tryJinaSearch(w http.ResponseWriter, r *http.Request, client *http.Client, body []byte, base, key string) *mediaForwardAttemptErr {
	var input jinaSearchInput
	if err := json.Unmarshal(body, &input); err != nil {
		return mediaFailure(http.StatusBadRequest, "invalid Jina Search request")
	}
	input.Query = sanitizeSearchQuery(input.Query)
	if input.Query == "" {
		return mediaFailure(http.StatusBadRequest, "missing query in search request")
	}
	target, err := input.target(base)
	if err != nil {
		return mediaFailure(http.StatusBadGateway, "Jina Search endpoint unavailable")
	}
	start := time.Now()
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return mediaFailure(http.StatusBadGateway, "Jina Search endpoint unavailable")
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("X-Respond-With", "no-content")
	handlerutil.SetAuthHeader(req, key, "Authorization", "bearer")
	resp, err := proxy.SendPreparedOnce(client, req)
	if errors.Is(err, context.DeadlineExceeded) {
		return mediaFailure(http.StatusGatewayTimeout, "Jina Search request timed out")
	}
	if err != nil {
		return mediaFailure(http.StatusBadGateway, "Jina Search request failed")
	}
	defer closeMediaResource(resp.Body, "Jina Search response body")
	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		return mediaFailure(http.StatusBadGateway, "Jina Search redirect refused")
	}
	if resp.StatusCode >= 400 {
		detail, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		message := fmt.Sprintf("Jina Search returned %d", resp.StatusCode)
		if diagnostic := jinaSearchDiagnostic(detail, key); diagnostic != "" {
			message += ": " + diagnostic
		}
		return nativeMediaFailure(resp, resp.StatusCode, message, detail, key)
	}
	return writeJinaSearchResults(w, resp.Body, input, start)
}

var jinaDiagnosticRedactor = guardrails.NewEngine([]string{"secrets", "pii"}, guardrails.ActionMask)

func jinaSearchDiagnostic(body []byte, key string) string {
	body = bytes.TrimSpace(body)
	if len(body) == 0 || !utf8.Valid(body) {
		return ""
	}
	detail := string(body)
	switch body[0] {
	case '{':
		var diagnostic struct {
			Message string `json:"message"`
			Detail  string `json:"detail"`
		}
		if json.Unmarshal(body, &diagnostic) != nil {
			return ""
		}
		detail = lo.CoalesceOrEmpty(diagnostic.Message, diagnostic.Detail)
	case '[', '<', '"':
		return ""
	}
	if key != "" {
		detail = strings.ReplaceAll(detail, key, "[redacted]")
	}
	detail = strings.Join(strings.FieldsFunc(detail, func(r rune) bool {
		return unicode.IsControl(r) || unicode.IsSpace(r) || unicode.Is(unicode.Cf, r)
	}), " ")
	if decision := jinaDiagnosticRedactor.Scan(detail); decision.Mutated != "" {
		detail = decision.Mutated
	}
	return handlerutil.RunePrefix(detail, 200)
}

type jinaSearchItem struct {
	Title       string `json:"title"`
	URL         string `json:"url"`
	Description string `json:"description"`
	Date        string `json:"date"`
}

func writeJinaSearchResults(w http.ResponseWriter, body io.Reader, input jinaSearchInput, start time.Time) *mediaForwardAttemptErr {
	const maxResponse = 4 << 20
	payload, err := io.ReadAll(io.LimitReader(body, maxResponse+1))
	var envelope struct {
		Data jsontext.Value `json:"data"`
	}
	if err != nil || len(payload) > maxResponse || json.Unmarshal(payload, &envelope) != nil {
		return mediaFailure(http.StatusBadGateway, "invalid Jina Search response")
	}
	var items []jinaSearchItem
	if envelope.Data.Kind() == '[' && json.Unmarshal(envelope.Data, &items) != nil {
		return mediaFailure(http.StatusBadGateway, "invalid Jina Search response")
	}
	now := time.Now().UTC().Format("2006-01-02T15:04:05.000Z")
	results := lo.Map(items[:min(input.limit(), len(items))], func(item jinaSearchItem, i int) map[string]any {
		result := map[string]any{
			"title": item.Title, "url": item.URL, "snippet": item.Description, "position": i + 1,
			"score": nil, "published_at": nil, "favicon_url": nil, "content": nil, "provider_raw": nil,
			"metadata": map[string]any{"author": nil, "language": nil, "source_type": nil, "image_url": nil},
			"citation": SearchCitation{Provider: jinaSearchProvider, RetrievedAt: now, Rank: i + 1},
		}
		if item.Date != "" {
			result["published_at"] = item.Date
		}
		if item.URL != "" {
			display := strings.TrimPrefix(strings.TrimPrefix(item.URL, "https://"), "http://")
			result["display_url"], _, _ = strings.Cut(strings.TrimPrefix(display, "www."), "?")
		}
		return result
	})
	elapsed := time.Since(start).Milliseconds()
	metrics := SearchMetrics{ResponseTimeMS: elapsed, UpstreamLatencyMS: elapsed}
	if envelope.Data.Kind() == '[' {
		metrics.TotalResultsAvailable = len(items)
	}
	handlerutil.WriteJSON(w, http.StatusOK, map[string]any{
		"provider": jinaSearchProvider, "query": input.Query, "results": results, "answer": nil, "errors": []any{},
		"usage": map[string]any{"queries_used": 1, "search_cost_usd": nil}, "metrics": metrics,
	})
	return nil
}
