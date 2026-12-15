package chat

import (
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"9router/proxy/internal/db"
	"9router/proxy/internal/translator"
)

func TestRelease062OpenAIAstraUsageCost(t *testing.T) {
	tests := []struct {
		name, details    string
		input, reasoning int
		wantCost         float64
	}{
		{"at threshold", `,"completion_tokens_details":{"reasoning_tokens":80}`, 272000, 80, 2.104000},
		{"above threshold", `,"completion_tokens_details":{"reasoning_tokens":80}`, 272001, 80, 4.206016},
		{"legacy usage without reasoning details", "", 272000, 0, 2.104000},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				fmt.Fprintf(w, `{"id":"fixture","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"fixture"},"finish_reason":"stop"}],"usage":{"prompt_tokens":%d,"completion_tokens":100,"total_tokens":%d,"prompt_tokens_details":{"cached_tokens":10000}%s}}`, tt.input, tt.input+100, tt.details)
			}))
			defer upstream.Close()

			database, cleanup := setupChatTestDB(t)
			defer cleanup()
			seedConnDB(t, database, "openai", "astra-fixture", "fixture-openai", upstream.URL+"/v1/chat/completions")
			h := NewChatHandler(db.NewRepo(database))
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(
				`{"model":"openai/gpt-6.3-astra","messages":[{"role":"user","content":"chào"}]}`))
			h.HandleChatCompletions(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
			}
			rows, err := h.Repo.GetRecentUsageHistory(10)
			if err != nil || len(rows) != 1 {
				t.Fatalf("usage rows=%d err=%v", len(rows), err)
			}
			row := rows[0]
			if row.PromptTokens != tt.input || row.CompletionTokens != 100 ||
				!strings.Contains(row.Tokens, fmt.Sprintf(`"reasoning_tokens":%d`, tt.reasoning)) ||
				!strings.Contains(row.Tokens, `"cached_tokens":10000`) {
				t.Errorf("unexpected persisted token counts: %s", row.Tokens)
			}
			if math.Abs(row.Cost-tt.wantCost) > 1e-9 {
				t.Errorf("persisted cost = %.9f, want %.9f", row.Cost, tt.wantCost)
			}
		})
	}
}

func TestRelease062UsageKeepsSeparateReasoningCost(t *testing.T) {
	database, cleanup := setupChatTestDB(t)
	defer cleanup()
	h := NewChatHandler(db.NewRepo(database))
	usage := &translator.OpenAIUsage{
		PromptTokens: 20000, CachedTokens: 10000, CompletionTokens: 100,
		CompletionTokensDetails: &translator.CompletionTokensDetails{ReasoningTokens: 80},
	}
	h.LogUsage(t.Context(), &UsageLogInfo{Provider: "gemini", Model: "gemini-2.5-flash"}, usage, 10, nil, nil)
	rows, err := h.Repo.GetRecentUsageHistory(10)
	if err != nil || len(rows) != 1 {
		t.Fatalf("usage rows=%d err=%v", len(rows), err)
	}
	const wantCost = (10000*0.30 + 10000*0.03 + 100*2.50 + 80*3.75) / 1_000_000
	if got := rows[0].Cost; math.Abs(got-wantCost) > 1e-9 {
		t.Errorf("persisted cost = %.9f, want %.9f", got, wantCost)
	}
}
