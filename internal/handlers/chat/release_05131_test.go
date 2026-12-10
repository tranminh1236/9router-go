package chat

import (
	json "encoding/json/v2"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"9router/proxy/internal/db"
	"9router/proxy/internal/providers"
)

func TestRelease05131ComboQuotaWording(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
		parked bool
	}{
		{"groq code", 413, `{"error":{"code":"rate_limit_exceeded","message":"Limit hit"}}`, true},
		{"per minute wording", 413, `{"error":{"message":"Request too large on tokens per minute"}}`, true},
		{"quota wrapped in 503", 503, `{"error":{"message":"You exceeded your current quota"}}`, true},
		{"normal payload limit", 413, `{"error":{"message":"Payload too large"}}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			refused := newCounter()
			limited := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				refused.inc()
				w.Header().Set("Content-Type", "application/json")
				w.Header().Set("Retry-After", "60")
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer limited.Close()
			healthy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"healthy answer\"}}]}\n\ndata: [DONE]\n\n"))
			}))
			defer healthy.Close()
			repo := seedComboWithTwoUpstreams(t, "release-quota", limited.URL, healthy.URL, "release-quota")
			h := NewChatHandler(repo)
			for range 2 {
				rec := httptest.NewRecorder()
				h.HandleChatCompletions(rec, httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(
					`{"model":"release-quota","messages":[{"role":"user","content":"hi"}],"stream":true}`)))
				if rec.Code != 200 || !strings.Contains(rec.Body.String(), "healthy answer") || strings.Count(rec.Body.String(), "[DONE]") != 1 {
					t.Fatalf("fallback status %d: %s", rec.Code, rec.Body.String())
				}
			}
			want := 2
			if tc.parked {
				want = 1
			}
			if refused.get() != want {
				t.Fatalf("limited upstream requests = %d, want %d", refused.get(), want)
			}
		})
	}
}

func TestRelease05131QuotaScopeAndRetryAfter(t *testing.T) {
	header := make(http.Header)
	header.Set("Retry-After", "60")
	body := []byte(`{"error":{"scope":"account","message":"requests per minute"}}`)
	ue := &upstreamError{StatusCode: http.StatusRequestEntityTooLarge, Body: body, Header: header}
	status := cooldownStatus(ue)
	if status != http.StatusTooManyRequests || isScopedCooldown(ue, extractErrorText(body), "test", true) {
		t.Fatalf("quota must take the account path with its original upstream status: %+v", ue)
	}
	if got := retryableCooldownSec(status, 2*time.Second, ue, "groq"); got != 60 {
		t.Fatalf("cooldown = %d, want Retry-After 60", got)
	}
	classification := providers.ClassifyErrorForProvider(status, extractErrorText(body), 1, "groq", body)
	if classification.NewBackoffLevel != 2 || classification.CooldownMs != 4000 {
		t.Fatalf("unexpected backoff: %+v", classification)
	}
}

func TestRelease05131SmartJev(t *testing.T) {
	target := "/v1/systemone"
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/models") {
			_, _ = w.Write([]byte(`{"data":[{"id":"jev-1.14"},{"id":"deepseek-v4-pro"}]}`))
			return
		}
		if r.URL.Path != target || r.Method != http.MethodPost || r.Header.Get("Authorization") != "Bearer fixture" ||
			r.Header.Get("x-opencode-session") != "" {
			t.Errorf("unexpected Jev dispatch: %s %s %v", r.Method, r.URL.Path, r.Header)
		}
		var request struct {
			Model     string                    `json:"model"`
			State     string                    `json:"state"`
			Questions map[string]map[string]any `json:"questions"`
		}
		if err := json.UnmarshalRead(r.Body, &request); err != nil || request.Model != "jev-1.14" ||
			request.State != "route this" || request.Questions["route"]["type"] != "choice" {
			t.Errorf("unexpected decision payload: %+v, %v", request, err)
		}
		_, _ = w.Write([]byte(`{"answers":{"route":{"choice":"p/b","confidence":0.98}},"usage":{"input_tokens":23,"output_tokens":4}}`))
	}))
	defer upstream.Close()
	database, cleanup := setupChatTestDB(t)
	defer cleanup()
	repo := db.NewRepo(database)
	data, err := json.Marshal(map[string]string{"apiKey": "fixture", "baseUrl": upstream.URL + target})
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.CreateProviderConnectionFull(t.Context(), "fixture-ocg", "opencode-go", "apikey", "OpenCode Go mock", nil, string(data)); err != nil {
		t.Fatal(err)
	}
	handler := NewChatHandler(repo)
	if got := providers.GetProviderModelKind("ocg", "jev-1.14"); got != "systemone" {
		t.Fatalf("Jev kind = %q, want systemone", got)
	}
	if slices.Contains(modelsIDs(t, handler), "ocg/jev-1.14") {
		t.Fatal("Jev leaked into /v1/models")
	}
	typedRequest := httptest.NewRequest(http.MethodGet, "/v1/models/systemone", nil)
	typedRequest.SetPathValue("kind", "systemone")
	typed := httptest.NewRecorder()
	handler.HandleModelsByKind(typed, typedRequest)
	var catalog struct {
		Data []struct {
			ID       string `json:"id"`
			Endpoint string `json:"endpoint"`
		} `json:"data"`
	}
	if err := json.Unmarshal(typed.Body.Bytes(), &catalog); err != nil || typed.Code != http.StatusOK {
		t.Fatalf("System One catalog status %d, error %v: %s", typed.Code, err, typed.Body.String())
	}
	found := make(map[string]string)
	for _, model := range catalog.Data {
		found[model.ID] = model.Endpoint
	}
	if found["ocg/jev-1.14"] != "/v1/systemone" || found["oc/jev-1.13-free"] != "/v1/systemone" ||
		found["opencode-go"] != "" || found["ocg/deepseek-v4-pro"] != "" {
		t.Fatalf("unexpected System One entries: %v", found)
	}

	choice := handler.resolveSmartChoice(t.Context(), []byte(`{"messages":[{"role":"user","content":"route this"}]}`),
		[]string{"p/a", "p/b"}, "ocg/jev-1.14")
	if choice == nil || choice.Choice != "p/b" {
		t.Fatalf("unexpected Smart Router choice: %+v", choice)
	}
}
