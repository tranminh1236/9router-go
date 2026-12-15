package chat

import (
	"bytes"
	"context"
	json "encoding/json/v2"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"9router/proxy/internal/db"
	"9router/proxy/internal/translator"
)

const responsesRequestBody = `{"model":"%s","input":[{"type":"message","role":"user","content":[{"type":"input_text","text":"hi"}]}],"stream":true}`

// upstreamCapture records what a provider actually received so a test can
// assert the shape of the request, not just the shape of the reply.
type upstreamCapture struct {
	mu   sync.Mutex
	body string
}

func (c *upstreamCapture) got() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.body
}

func (c *upstreamCapture) record(b []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.body = string(b)
}

// TestHandleResponses_ChatUpstreamIsBridged is the end-to-end contract for a
// /v1/responses client talking to a Chat Completions provider.
func TestHandleResponses_ChatUpstreamIsBridged(t *testing.T) {
	capture := &upstreamCapture{}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		capture.record(raw)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: {\"id\":\"c1\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"pong\"},\"finish_reason\":\"stop\"}]}\n\n"))
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
	}))
	defer upstream.Close()

	database, cleanup := setupChatTestDB(t)
	defer cleanup()
	seedConnDB(t, database, "bn", "conn-responses-bridge", "sk-bridge", upstream.URL)
	handler := NewChatHandler(db.NewRepo(database))

	req := httptest.NewRequest("POST", "/v1/responses", bytes.NewReader([]byte(fmt.Sprintf(responsesRequestBody, "bn/claude-sonnet-4.5"))))
	rec := httptest.NewRecorder()
	handler.HandleResponses(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected HTTP 200, got %d: %s", rec.Code, rec.Body.String())
	}
	sent := capture.got()
	if !strings.Contains(sent, `"messages"`) {
		t.Errorf("upstream never received a Chat Completions body: %s", sent)
	}
	if strings.Contains(sent, `"input"`) {
		t.Errorf("Responses input[] leaked to a chat upstream: %s", sent)
	}
	out := rec.Body.String()
	if !strings.Contains(out, "event: response.output_text.delta") || !strings.Contains(out, "pong") {
		t.Errorf("client did not receive Responses text events:\n%s", out)
	}
	if !strings.Contains(out, "event: response.completed") {
		t.Errorf("stream was never closed with response.completed:\n%s", out)
	}
}

// TestHandleResponses_NativeUpstreamIsNotTranslated is the guard on the other
// side: a Responses-native endpoint must keep the request it was given, because
// converting it to Chat Completions silently drops previous_response_id and
// item ids, and codex loses its server-side conversation.
func TestHandleResponses_NativeUpstreamIsNotTranslated(t *testing.T) {
	capture := &upstreamCapture{}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		capture.record(raw)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("event: response.output_text.delta\ndata: {\"type\":\"response.output_text.delta\",\"delta\":\"pong\"}\n\n"))
		_, _ = w.Write([]byte("event: response.completed\ndata: {\"type\":\"response.completed\"}\n\n"))

	}))
	defer upstream.Close()

	database, cleanup := setupChatTestDB(t)
	defer cleanup()
	seedConnDB(t, database, "codex", "conn-responses-native", "sk-codex", upstream.URL+"/responses")
	handler := NewChatHandler(db.NewRepo(database))

	req := httptest.NewRequest("POST", "/v1/responses", bytes.NewReader([]byte(fmt.Sprintf(responsesRequestBody, "codex/gpt-5.1"))))
	rec := httptest.NewRecorder()
	handler.HandleResponses(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected HTTP 200, got %d: %s", rec.Code, rec.Body.String())
	}
	sent := capture.got()
	if !strings.Contains(sent, `"input"`) {
		t.Errorf("native upstream lost its input[] payload: %s", sent)
	}
	if strings.Contains(sent, `"messages"`) {
		t.Errorf("request was translated for a Responses-native upstream: %s", sent)
	}
	if !strings.Contains(rec.Body.String(), "response.output_text.delta") {
		t.Errorf("native events were not relayed:\n%s", rec.Body.String())
	}
}

// TestHandleResponses_NonStreamingAnswersWithResponseObject is the same contract
// for a client that did not ask to stream: one Response object, not a Chat
// Completions body the client cannot read.
func TestHandleResponses_NonStreamingAnswersWithResponseObject(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"c1","model":"fake","choices":[{"index":0,"message":{"role":"assistant","content":"pong"},"finish_reason":"stop"}],"usage":{"prompt_tokens":11,"completion_tokens":4}}`))
	}))
	defer upstream.Close()

	database, cleanup := setupChatTestDB(t)
	defer cleanup()
	seedConnDB(t, database, "bn", "conn-responses-json", "sk-json", upstream.URL)
	handler := NewChatHandler(db.NewRepo(database))

	req := httptest.NewRequest("POST", "/v1/responses", bytes.NewReader([]byte(`{"model":"bn/fake-model","input":"ping"}`)))
	rec := httptest.NewRecorder()
	handler.HandleResponses(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected HTTP 200, got %d: %s", rec.Code, rec.Body.String())
	}
	out := rec.Body.String()
	if strings.Contains(out, "chat.completion") {
		t.Errorf("Chat Completions body reached a Responses client:\n%s", out)
	}
	for _, want := range []string{`"object":"response"`, `"status":"completed"`, "pong"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %s in the response body:\n%s", want, out)
		}
	}
}

// TestHandleResponsesCompact_MarksRequestAndKeepsWireFormat covers the whole
// compact chain: the endpoint marks the body, the codex executor turns that
// into a /compact URL and strips the marker, and the client still gets
// Responses — not a Chat Completions body, which is what routing the request
// through /v1/chat/completions used to produce.
func TestHandleResponsesCompact_MarksRequestAndKeepsWireFormat(t *testing.T) {
	capture := &upstreamCapture{}
	path := ""
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		capture.record(raw)
		path = r.URL.Path
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("event: response.completed\ndata: {\"type\":\"response.completed\"}\n\n"))
	}))
	defer upstream.Close()

	database, cleanup := setupChatTestDB(t)
	defer cleanup()
	seedConnDB(t, database, "codex", "conn-responses-compact", "sk-codex", upstream.URL+"/responses")
	handler := NewChatHandler(db.NewRepo(database))

	req := httptest.NewRequest("POST", "/v1/responses/compact", bytes.NewReader([]byte(`{"model":"codex/gpt-5.1","input":"compact me","stream":true}`)))
	rec := httptest.NewRecorder()
	handler.HandleResponsesCompact(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected HTTP 200, got %d: %s", rec.Code, rec.Body.String())
	}
	if path != "/responses/compact" {
		t.Errorf("compaction did not reach the /compact endpoint, path = %q", path)
	}
	if sent := capture.got(); strings.Contains(sent, "_compact") {
		t.Errorf("the compact marker leaked upstream: %s", sent)
	}
	if out := rec.Body.String(); strings.Contains(out, "chat.completion") {
		t.Errorf("compact request answered in Chat Completions format:\n%s", out)
	}
}

// TestHandleResponses_ConnectionProblemsAreReported covers the two setup
// mistakes a client can make, through the same endpoint. The status codes
// follow /v1/chat/completions. An unconfigured provider returns 404.
// A connection without a usable key returns an authentication error.
func TestHandleResponses_ConnectionProblemsAreReported(t *testing.T) {
	t.Run("provider has no connection at all", func(t *testing.T) {
		database, cleanup := setupChatTestDB(t)
		defer cleanup()
		handler := NewChatHandler(db.NewRepo(database))

		req := httptest.NewRequest("POST", "/v1/responses", bytes.NewReader([]byte(`{"model":"nonexistent/foo","input":"hi"}`)))
		rec := httptest.NewRecorder()
		handler.HandleResponses(rec, req)

		if rec.Code != http.StatusNotFound {
			t.Errorf("expected 404, got %d: %s", rec.Code, rec.Body.String())
		}
		if !strings.Contains(rec.Body.String(), "No active credentials for provider: nonexistent") {
			t.Errorf("error should name the missing connection: %s", rec.Body.String())
		}
	})

	t.Run("connection carries no usable key", func(t *testing.T) {
		// The upstream is local and counts its hits: a request that reached it
		// would mean the gateway dispatched a call it had no credentials for,
		// and pointing this at a real provider would make the unit test depend
		// on the network.
		var hits int
		upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits++
			w.WriteHeader(http.StatusOK)
		}))
		defer upstream.Close()

		database, cleanup := setupChatTestDB(t)
		defer cleanup()
		seedConnDB(t, database, "bn", "conn-responses-nokey", "", upstream.URL)
		handler := NewChatHandler(db.NewRepo(database))

		req := httptest.NewRequest("POST", "/v1/responses", bytes.NewReader([]byte(`{"model":"bn/fake-model","input":"hi"}`)))
		rec := httptest.NewRecorder()
		handler.HandleResponses(rec, req)

		// The connection is unusable, so the account fallback exhausts its
		// candidates and reports the provider as unavailable — the same thing
		// /v1/chat/completions does. What matters for a Responses client is
		// that it is refused and that nothing was billed upstream.
		if rec.Code == http.StatusOK {
			t.Errorf("a connection without credentials must not answer 200: %s", rec.Body.String())
		}
		if hits != 0 {
			t.Errorf("upstream was called %d times without credentials", hits)
		}
	})
}

// TestHandleResponses_ComboRotatesAndStaysInWireFormat proves the converted
// body survives account rotation: a combo whose first member is down must
// still answer the client in Responses, not in the Chat Completions shape the
// failing member would have produced.
func TestHandleResponses_ComboRotatesAndStaysInWireFormat(t *testing.T) {
	down := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer down.Close()
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"c1","model":"fake","choices":[{"index":0,"message":{"role":"assistant","content":"from second"},"finish_reason":"stop"}]}`))
	}))
	defer up.Close()

	database, cleanup := setupChatTestDB(t)
	defer cleanup()
	seedConnDB(t, database, "bn", "conn-combo-down", "sk-1", down.URL)
	seedConnDB(t, database, "bnalt", "conn-combo-up", "sk-2", up.URL)
	models, _ := json.Marshal([]string{"bn/first", "bnalt/second"})
	if _, err := database.Exec(`INSERT INTO combos (id, name, kind, models, createdAt, updatedAt)
		VALUES ('combo-resp', 'responses-combo', 'fallback', ?, '2026-07-18T00:00:00Z', '2026-07-18T00:00:00Z')`, string(models)); err != nil {
		t.Fatalf("seed combo: %v", err)
	}
	handler := NewChatHandler(db.NewRepo(database))

	req := httptest.NewRequest("POST", "/v1/responses", bytes.NewReader([]byte(`{"model":"responses-combo","input":"hi"}`)))
	rec := httptest.NewRecorder()
	handler.HandleResponses(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	out := rec.Body.String()
	if !strings.Contains(out, "from second") {
		t.Errorf("combo did not fall back to the healthy member: %s", out)
	}
	if strings.Contains(out, "chat.completion") {
		t.Errorf("combo answer left the Responses wire format: %s", out)
	}
}

// TestHandleResponses_TokenSaverBypass verifies that the X-9Router-Token-Saver
// header opts a /v1/responses request out of every token saver, matching the
// /v1/chat/completions and /v1/messages paths. With the header set the body
// reaches the upstream untouched; without it RTK compresses repetitive output.
func TestHandleResponses_TokenSaverBypass(t *testing.T) {
	// Repetitive tool output that RTK compresses when saving is on.
	repeated := strings.Repeat("repeated log line\n", 300)
	payload := map[string]any{
		"model": "codex/gpt-5.1",
		"input": []any{
			map[string]any{"type": "function_call_output", "call_id": "call_1", "output": repeated},
		},
		"stream": true,
	}
	body, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal body: %v", err)
	}
	// The JSON-escaped form of the repetitive output as it appears in the wire body.
	outputJSON, _ := json.Marshal(repeated)

	newHandler := func(t *testing.T) (*ChatHandler, *httptest.Server, *[]byte) {
		var received []byte
		var mu sync.Mutex
		upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			raw, _ := io.ReadAll(r.Body)
			mu.Lock()
			received = append(received[:0], raw...)
			mu.Unlock()
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte("event: response.completed\ndata: {\"type\":\"response.completed\"}\n\n"))
		}))
		database, cleanup := setupChatTestDB(t)
		t.Cleanup(cleanup)
		seedConnDB(t, database, "codex", "conn-responses-bypass", "sk-codex", upstream.URL+"/responses")
		handler := NewChatHandler(db.NewRepo(database))
		handler.TokenSaver.SetRTK(true)
		return handler, upstream, &received
	}

	assertBodyUntouched := func(t *testing.T, header string) {
		t.Helper()
		handler, upstream, received := newHandler(t)
		defer upstream.Close()

		req := httptest.NewRequest("POST", "/v1/responses", bytes.NewReader(body))
		if header != "" {
			req.Header.Set("X-9Router-Token-Saver", header)
		}
		rec := httptest.NewRecorder()
		handler.HandleResponses(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
		}
		if !bytes.Contains(*received, outputJSON) {
			t.Errorf("expected body untouched (header=%q); RTK compressed the output:\n%s", header, string(*received))
		}
	}

	t.Run("bypass header leaves body untouched", func(t *testing.T) {
		assertBodyUntouched(t, "off")
	})

	t.Run("all bypass values opt out", func(t *testing.T) {
		bypassValues := []string{"off", "false", "0", "bypass", "OFF", "False", " 0 "}
		for _, val := range bypassValues {
			t.Run(val, func(t *testing.T) {
				assertBodyUntouched(t, val)
			})
		}
	})

	t.Run("without header RTK compresses", func(t *testing.T) {
		handler, upstream, received := newHandler(t)
		defer upstream.Close()

		req := httptest.NewRequest("POST", "/v1/responses", bytes.NewReader(body))
		rec := httptest.NewRecorder()
		handler.HandleResponses(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
		}
		if bytes.Contains(*received, outputJSON) {
			t.Errorf("without the bypass header RTK should compress the repetitive output:\n%s", string(*received))
		}
	})
}

// TestHandleGeminiStream_ResponsesClient covers the antigravity hop: Gemini
// events become OpenAI chunks and those become Responses events. Without the
// bridge this path wrote the intermediate Chat chunks straight to the client,
// which a /v1/responses client cannot read.
func TestHandleGeminiStream_ResponsesClient(t *testing.T) {
	upstream := strings.Join([]string{
		// antigravity wraps each streamed chunk in a {"response": ...} envelope.
		`data: {"response":{"candidates":[{"content":{"role":"model","parts":[{"text":"Hel"}]}}]}}`,
		`data: {"response":{"candidates":[{"content":{"role":"model","parts":[{"text":"lo"}]},"finishReason":"STOP"}]}}`,
		"",
	}, "\n\n")

	rec := httptest.NewRecorder()
	ctx := translator.WithResponsesBridge(translator.WithClientFormat(context.Background(), translator.ClientFormatResponses))
	metrics := &streamMetrics{}

	if err := (&ChatHandler{}).handleGeminiStream(ctx, rec, strings.NewReader(upstream), false, metrics, time.Now().Add(-30*time.Second)); err != nil {
		t.Fatalf("handleGeminiStream: %v", err)
	}

	out := rec.Body.String()
	if strings.Contains(out, "chat.completion.chunk") {
		t.Errorf("Chat chunks reached a Responses client:\n%s", out)
	}
	if !strings.Contains(out, "event: response.completed") {
		t.Errorf("gemini hop never closed with response.completed:\n%s", out)
	}
	if !strings.Contains(out, `"text":"Hello"`) {
		t.Errorf("answer text did not survive the two hops:\n%s", out)
	}
	// TTFT is measured from the request start this function is handed. The
	// upstream answers with headers long before its first event, so a handler
	// that stamped its own clock here reported single-digit milliseconds and
	// made the client's tokens/s an order of magnitude too low.
	if metrics.TTFT < int64(30*time.Second/time.Millisecond) {
		t.Errorf("TTFT = %dms, want it measured from the supplied start (~30s)", metrics.TTFT)
	}
}

// TestResponses_SanitizeNullUsage_TableDriven tests that SanitizeResponsesNullUsage
// converts null usage token count fields into integer 0 while preserving non-null usage numbers.
func TestResponses_SanitizeNullUsage_TableDriven(t *testing.T) {
	tests := []struct {
		name        string
		input       string
		wantTotal   *int
		wantInput   *int
		wantOutput  *int
		wantPrompt  *int
		wantComp    *int
		wantCached  *int
		wantNoNulls bool
		wantSame    bool
	}{
		{
			name:        "all token counts null on response.completed event",
			input:       `{"type":"response.completed","response":{"usage":{"total_tokens":null,"input_tokens":null,"output_tokens":null}}}`,
			wantTotal:   intPtr(0),
			wantInput:   intPtr(0),
			wantOutput:  intPtr(0),
			wantNoNulls: true,
		},
		{
			name:        "only total_tokens null",
			input:       `{"type":"response.completed","response":{"usage":{"total_tokens":null}}}`,
			wantTotal:   intPtr(0),
			wantNoNulls: true,
		},
		{
			name:        "normal non-null usage numbers preserved untouched",
			input:       `{"type":"response.completed","response":{"usage":{"total_tokens":154,"input_tokens":120,"output_tokens":34}}}`,
			wantTotal:   intPtr(154),
			wantInput:   intPtr(120),
			wantOutput:  intPtr(34),
			wantNoNulls: true,
			wantSame:    true,
		},
		{
			name:        "partial null usage numbers",
			input:       `{"type":"response.completed","response":{"usage":{"total_tokens":null,"input_tokens":100,"output_tokens":50}}}`,
			wantTotal:   intPtr(0),
			wantInput:   intPtr(100),
			wantOutput:  intPtr(50),
			wantNoNulls: true,
		},
		{
			name:        "prompt and completion tokens null",
			input:       `{"type":"response.completed","response":{"usage":{"prompt_tokens":null,"completion_tokens":null,"total_tokens":null}}}`,
			wantPrompt:  intPtr(0),
			wantComp:    intPtr(0),
			wantTotal:   intPtr(0),
			wantNoNulls: true,
		},
		{
			name:        "nested token details with null",
			input:       `{"type":"response.completed","response":{"usage":{"total_tokens":100,"input_tokens":100,"output_tokens":0,"input_tokens_details":{"cached_tokens":null}}}}`,
			wantTotal:   intPtr(100),
			wantInput:   intPtr(100),
			wantOutput:  intPtr(0),
			wantCached:  intPtr(0),
			wantNoNulls: true,
		},
		{
			name:        "top-level usage in non-streaming body",
			input:       `{"id":"resp_1","object":"response","status":"completed","usage":{"total_tokens":null,"input_tokens":null,"output_tokens":null}}`,
			wantTotal:   intPtr(0),
			wantInput:   intPtr(0),
			wantOutput:  intPtr(0),
			wantNoNulls: true,
		},
		{
			name:     "no usage field in event",
			input:    `{"type":"response.output_text.delta","delta":"hi"}`,
			wantSame: true,
		},
		{
			name:     "explicit null usage object",
			input:    `{"type":"response.completed","response":{"usage":null}}`,
			wantSame: true,
		},
		{
			name:        "SSE frame format with null usage",
			input:       "event: response.completed\ndata: {\"type\":\"response.completed\",\"response\":{\"usage\":{\"total_tokens\":null,\"input_tokens\":null,\"output_tokens\":null}}}\n\n",
			wantTotal:   intPtr(0),
			wantInput:   intPtr(0),
			wantOutput:  intPtr(0),
			wantNoNulls: true,
		},
		{
			name:        "SSE frame format with normal non-null usage",
			input:       "event: response.completed\ndata: {\"type\":\"response.completed\",\"response\":{\"usage\":{\"total_tokens\":42,\"input_tokens\":30,\"output_tokens\":12}}}\n\n",
			wantTotal:   intPtr(42),
			wantInput:   intPtr(30),
			wantOutput:  intPtr(12),
			wantNoNulls: true,
			wantSame:    true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := SanitizeResponsesNullUsage([]byte(tt.input))

			if tt.wantSame {
				if string(got) != tt.input {
					t.Errorf("expected untouched output %q, got %q", tt.input, string(got))
				}
				return
			}

			if tt.wantNoNulls && strings.Contains(string(got), "null") {
				t.Errorf("sanitized output must not contain null token counts, got: %s", string(got))
			}

			// Extract usage map either directly or from SSE data line
			dataJSON := extractJSONPayload(got)
			var parsed map[string]any
			if err := json.Unmarshal(dataJSON, &parsed); err != nil {
				t.Fatalf("failed to unmarshal sanitized JSON %q: %v", string(dataJSON), err)
			}

			var usage map[string]any
			if u, ok := parsed["usage"].(map[string]any); ok {
				usage = u
			} else if resp, ok := parsed["response"].(map[string]any); ok {
				if u, ok := resp["usage"].(map[string]any); ok {
					usage = u
				}
			}

			if usage == nil {
				t.Fatalf("expected usage map in parsed output: %v", parsed)
			}

			assertTokenField := func(field string, expected *int) {
				if expected == nil {
					return
				}
				v, exists := usage[field]
				if !exists {
					t.Errorf("expected field %q in usage map %v", field, usage)
					return
				}
				fVal, ok := v.(float64)
				if !ok {
					t.Errorf("field %q is %T (%v), expected integer/number", field, v, v)
					return
				}
				if int(fVal) != *expected {
					t.Errorf("field %q = %d, want %d", field, int(fVal), *expected)
				}
			}

			assertTokenField("total_tokens", tt.wantTotal)
			assertTokenField("input_tokens", tt.wantInput)
			assertTokenField("output_tokens", tt.wantOutput)
			assertTokenField("prompt_tokens", tt.wantPrompt)
			assertTokenField("completion_tokens", tt.wantComp)

			if tt.wantCached != nil {
				inDetails, _ := usage["input_tokens_details"].(map[string]any)
				if inDetails == nil {
					t.Errorf("expected input_tokens_details in usage: %v", usage)
				} else {
					fVal, ok := inDetails["cached_tokens"].(float64)
					if !ok || int(fVal) != *tt.wantCached {
						t.Errorf("cached_tokens = %v, want %d", inDetails["cached_tokens"], *tt.wantCached)
					}
				}
			}
		})
	}
}

// TestHandleResponses_SanitizesNullUsageOnResponseCompleted verifies end-to-end
// that when upstream Codex emits response.completed with null usage token counts,
// the /v1/responses client receives valid integer 0 fields instead of nulls.
func TestHandleResponses_SanitizesNullUsageOnResponseCompleted(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("event: response.output_text.delta\ndata: {\"type\":\"response.output_text.delta\",\"delta\":\"pong\"}\n\n"))
		_, _ = w.Write([]byte("event: response.completed\ndata: {\"type\":\"response.completed\",\"response\":{\"usage\":{\"total_tokens\":null,\"input_tokens\":null,\"output_tokens\":null}}}\n\n"))
	}))
	defer upstream.Close()

	database, cleanup := setupChatTestDB(t)
	defer cleanup()
	seedConnDB(t, database, "codex", "conn-responses-null-usage", "sk-codex", upstream.URL+"/responses")
	handler := NewChatHandler(db.NewRepo(database))

	req := httptest.NewRequest("POST", "/v1/responses", bytes.NewReader([]byte(fmt.Sprintf(responsesRequestBody, "codex/gpt-5.1"))))
	rec := httptest.NewRecorder()
	handler.HandleResponses(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected HTTP 200, got %d: %s", rec.Code, rec.Body.String())
	}
	out := rec.Body.String()
	if !strings.Contains(out, "event: response.completed") {
		t.Fatalf("response.completed event missing:\n%s", out)
	}
	if strings.Contains(out, `"total_tokens":null`) || strings.Contains(out, `"total_tokens": null`) {
		t.Errorf("total_tokens was emitted as null in response.completed:\n%s", out)
	}
	if !strings.Contains(out, `"total_tokens":0`) && !strings.Contains(out, `"total_tokens": 0`) {
		t.Errorf("total_tokens was not sanitized to 0:\n%s", out)
	}
	if !strings.Contains(out, `"input_tokens":0`) && !strings.Contains(out, `"input_tokens": 0`) {
		t.Errorf("input_tokens was not sanitized to 0:\n%s", out)
	}
	if !strings.Contains(out, `"output_tokens":0`) && !strings.Contains(out, `"output_tokens": 0`) {
		t.Errorf("output_tokens was not sanitized to 0:\n%s", out)
	}
}

// TestHandleResponses_PreservesNonNullUsage verifies that normal non-null usage
// numbers from a native Responses upstream are passed through untouched.
func TestHandleResponses_PreservesNonNullUsage(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("event: response.output_text.delta\ndata: {\"type\":\"response.output_text.delta\",\"delta\":\"pong\"}\n\n"))
		_, _ = w.Write([]byte("event: response.completed\ndata: {\"type\":\"response.completed\",\"response\":{\"usage\":{\"total_tokens\":154,\"input_tokens\":120,\"output_tokens\":34}}}\n\n"))
	}))
	defer upstream.Close()

	database, cleanup := setupChatTestDB(t)
	defer cleanup()
	seedConnDB(t, database, "codex", "conn-responses-non-null-usage", "sk-codex", upstream.URL+"/responses")
	handler := NewChatHandler(db.NewRepo(database))

	req := httptest.NewRequest("POST", "/v1/responses", bytes.NewReader([]byte(fmt.Sprintf(responsesRequestBody, "codex/gpt-5.1"))))
	rec := httptest.NewRecorder()
	handler.HandleResponses(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected HTTP 200, got %d: %s", rec.Code, rec.Body.String())
	}
	out := rec.Body.String()
	if !strings.Contains(out, "event: response.completed") {
		t.Fatalf("response.completed event missing:\n%s", out)
	}
	for _, want := range []string{`"total_tokens":154`, `"input_tokens":120`, `"output_tokens":34`} {
		if !strings.Contains(out, want) {
			t.Errorf("expected %s in output:\n%s", want, out)
		}
	}
}

func intPtr(i int) *int {
	return &i
}

func extractJSONPayload(b []byte) []byte {
	lines := bytes.Split(b, []byte("\n"))
	for _, l := range lines {
		trimmed := bytes.TrimLeft(l, " \t")
		if bytes.HasPrefix(trimmed, []byte("data:")) {
			return bytes.TrimSpace(trimmed[len("data:"):])
		}
	}
	return bytes.TrimSpace(b)
}

// TestHandleResponsesCompact_NonObjectBodyIsABadRequest pins that a compact
// request whose body is valid JSON but not an object is answered 400, not a
// recovered panic. `null`, `4`, `"x"` and `[]` all unmarshal into a nil map
// with a nil error, so the `_compact` marker write used to panic with
// "assignment to entry in nil map" and chi's Recoverer answered a bare 500
// with no payload (AGENTS.md §4.E). Nothing else on this endpoint validates
// the body first, so the handler is the boundary.
func TestHandleResponsesCompact_NonObjectBodyIsABadRequest(t *testing.T) {
	database, cleanup := setupChatTestDB(t)
	defer cleanup()
	handler := NewChatHandler(db.NewRepo(database))

	tests := []struct {
		name string
		body string
	}{
		{name: "json null", body: `null`},
		{name: "bare number", body: `4`},
		{name: "bare string", body: `"x"`},
		{name: "bare array", body: `[]`},
		{name: "empty object is accepted and marked", body: `{}`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest("POST", "/v1/responses/compact", bytes.NewReader([]byte(tt.body)))
			rec := httptest.NewRecorder()

			// No Recoverer here: a panic must fail the test outright, which is
			// what used to happen for every non-object body.
			handler.HandleResponsesCompact(rec, req)

			if tt.body == `{}` {
				// The control case: an object body passes the marking and is
				// rejected downstream for its missing model — proof the object
				// path is unchanged by the nil guard. A non-object body never
				// gets that far.
				if rec.Code != http.StatusBadRequest {
					t.Fatalf("expected HTTP 400 for a model-less object body, got %d: %s", rec.Code, rec.Body.String())
				}
				if !strings.Contains(rec.Body.String(), "missing model") {
					t.Errorf("object body should fail downstream on the missing model, got: %s", rec.Body.String())
				}
				return
			}
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("expected HTTP 400 for a non-object body, got %d: %s", rec.Code, rec.Body.String())
			}
			if !strings.Contains(rec.Body.String(), "invalid JSON body") {
				t.Errorf("error body should carry the invalid-JSON message: %s", rec.Body.String())
			}
		})
	}
}

// TestHandleResponses_AllowedToolsFailClosed is the end-to-end contract for a
// Responses allowed_tools choice that admits no declared tool: the gateway
// answers 4xx locally and never contacts the provider.
func TestHandleResponses_AllowedToolsFailClosed(t *testing.T) {
	capture := &upstreamCapture{}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		capture.record(raw)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
	}))
	defer upstream.Close()

	database, cleanup := setupChatTestDB(t)
	defer cleanup()
	seedConnDB(t, database, "bn", "conn-allowed-tools", "sk-at", upstream.URL)
	handler := NewChatHandler(db.NewRepo(database))

	body := `{"model":"bn/claude-sonnet-4.5","input":[{"type":"message","role":"user","content":[{"type":"input_text","text":"hi"}]}],"tools":[{"type":"function","name":"get_weather","parameters":{"type":"object"}}],"tool_choice":{"type":"allowed_tools","mode":"auto","tools":[]}}`
	req := httptest.NewRequest("POST", "/v1/responses", bytes.NewReader([]byte(body)))
	rec := httptest.NewRecorder()
	handler.HandleResponses(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected HTTP 400, got %d: %s", rec.Code, rec.Body.String())
	}
	if capture.got() != "" {
		t.Errorf("provider was contacted despite fail-closed filter: %s", capture.got())
	}
}

func TestRelease062KimiPlatformBridgesK26Responses(t *testing.T) {
	database, cleanup := setupChatTestDB(t)
	defer cleanup()
	seedConnDB(t, database, "kimi", "kimi-platform-fixture", "fixture-platform", "")
	h := NewChatHandler(db.NewRepo(database))
	h.Client = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.String() != "https://api.moonshot.ai/v1/chat/completions" || r.Method != http.MethodPost {
			return nil, fmt.Errorf("unexpected upstream request %s %s", r.Method, r.URL)
		}
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			return nil, err
		}
		var payload map[string]any
		if err := json.Unmarshal(raw, &payload); err != nil {
			return nil, err
		}
		if payload["model"] != "kimi-k2.6" || payload["messages"] == nil || payload["input"] != nil {
			return nil, fmt.Errorf("expected K2.6 Chat Completions request, got %s", raw)
		}
		rec := httptest.NewRecorder()
		rec.Header().Set("Content-Type", "application/json")
		fmt.Fprint(rec, `{"id":"fixture","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"bridged fixture"},"finish_reason":"stop"}]}`)
		return rec.Result(), nil
	})}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(
		`{"model":"kimi/kimi-k2.6","input":"fixture","stream":false}`))
	h.HandleResponses(rec, req)
	var result map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil ||
		rec.Code != http.StatusOK || result["object"] != "response" || !strings.Contains(rec.Body.String(), "bridged fixture") {
		t.Fatalf("want converted Responses JSON, got %d %s", rec.Code, rec.Body.String())
	}
}

func TestRelease062KimiPlatformNativeResponses(t *testing.T) {
	for _, tt := range []struct {
		model  string
		stream bool
		retry  bool
	}{
		{"kimi-k3", false, false},
		{"kimi-k3.1-pro", true, true},
	} {
		t.Run(tt.model, func(t *testing.T) {
			database, cleanup := setupChatTestDB(t)
			defer cleanup()
			seedConnDB(t, database, "kimi", "kimi-native", "fixture-platform", "")
			if tt.retry {
				seedConnDB(t, database, "kimi", "kimi-secondary", "fixture-secondary", "")
				if _, err := database.Exec(`UPDATE providerConnections SET priority = 2 WHERE id = 'kimi-secondary'`); err != nil {
					t.Fatal(err)
				}
			}
			h := NewChatHandler(db.NewRepo(database))
			calls := 0
			h.Client = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				calls++
				expectedAuth := "Bearer fixture-platform"
				if calls == 2 {
					expectedAuth = "Bearer fixture-secondary"
				}
				if r.Method != http.MethodPost || r.URL.String() != "https://api.moonshot.ai/v1/responses" ||
					r.Header.Get("Authorization") != expectedAuth {
					t.Errorf("unexpected upstream route %s %s", r.Method, r.URL)
				}
				var body struct {
					Model  string `json:"model"`
					Stream bool   `json:"stream"`
					Input  []struct {
						Type string `json:"type"`
						Role string `json:"role"`
					} `json:"input"`
					Tools []struct {
						Type string `json:"type"`
					} `json:"tools"`
					Cache struct {
						TTL string `json:"ttl"`
					} `json:"prompt_cache_options"`
					Messages      []any          `json:"messages"`
					StreamOptions map[string]any `json:"stream_options"`
				}
				raw, err := io.ReadAll(r.Body)
				if err != nil {
					return nil, err
				}
				if err = json.Unmarshal(raw, &body); err != nil {
					return nil, err
				}
				if body.Model != tt.model || body.Stream != tt.stream ||
					len(body.Input) != 1 || body.Input[0].Type != "message" || body.Input[0].Role != "user" ||
					!bytes.Contains(raw, []byte(`"text":"fixture input"`)) ||
					len(body.Tools) != 1 || body.Tools[0].Type != "web_search" || body.Cache.TTL != "1h" ||
					body.Messages != nil || body.StreamOptions != nil {
					t.Errorf("unexpected native body: %s", raw)
				}
				const response = `{"id":"resp_fixture","object":"response","status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"native fixture"}]}],"usage":{"input_tokens":10,"output_tokens":2,"total_tokens":12}}`
				rec := httptest.NewRecorder()
				if tt.retry && calls == 1 {
					rec.WriteHeader(http.StatusTooManyRequests)
					fmt.Fprint(rec, `{"error":{"code":"insufficient_quota","message":"fixture account quota exhausted"}}`)
					return rec.Result(), nil
				}
				if tt.stream {
					rec.Header().Set("Content-Type", "text/event-stream")
					fmt.Fprint(rec, "event: response.output_text.delta\ndata: {\"type\":\"response.output_text.delta\",\"delta\":\"native fixture\"}\n\n")
					fmt.Fprintf(rec, "event: response.completed\ndata: {\"type\":\"response.completed\",\"response\":%s}\n\n", response)
				} else {
					rec.Header().Set("Content-Type", "application/json")
					fmt.Fprint(rec, response)
				}
				return rec.Result(), nil
			})}
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(fmt.Sprintf(
				`{"model":"kimi/%s","stream":%t,"input":[{"type":"message","role":"user","content":[{"type":"input_text","text":"fixture input"}]}],"tools":[{"type":"web_search"}],"prompt_cache_options":{"mode":"implicit","ttl":"1h"}}`, tt.model, tt.stream)))
			h.HandleResponses(rec, req)
			wantType := "application/json"
			want := `"object":"response"`
			if tt.stream {
				wantType = "text/event-stream"
				want = "event: response.completed"
			}
			wantCalls := 1
			if tt.retry {
				wantCalls = 2
			}
			if calls != wantCalls || rec.Code != http.StatusOK || !strings.HasPrefix(rec.Header().Get("Content-Type"), wantType) ||
				!strings.Contains(rec.Body.String(), want) || !strings.Contains(rec.Body.String(), "native fixture") {
				t.Fatalf("calls=%d HTTP %d %s: %s", calls, rec.Code, rec.Header().Get("Content-Type"), rec.Body.String())
			}
		})
	}
}

func TestRelease062KimiResponsesChoosesWirePerAccount(t *testing.T) {
	database, cleanup := setupChatTestDB(t)
	defer cleanup()
	seedConnDB(t, database, "kimi", "platform-first", "fixture-platform", "")
	seedConnDB(t, database, "kimi", "code-second", "sk-kimi-fixture", "")
	if _, err := database.Exec(`UPDATE providerConnections SET priority = 2 WHERE id = 'code-second'`); err != nil {
		t.Fatal(err)
	}
	h := NewChatHandler(db.NewRepo(database))
	var attempts []string
	h.Client = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		attempts = append(attempts, r.URL.String())
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			return nil, err
		}
		rec := httptest.NewRecorder()
		switch r.URL.String() {
		case "https://api.moonshot.ai/v1/chat/completions":
			if !bytes.Contains(raw, []byte(`"messages"`)) || bytes.Contains(raw, []byte(`"input"`)) {
				t.Errorf("Platform K2.6 should get Chat: %s", raw)
			}
			rec.WriteHeader(http.StatusTooManyRequests)
			fmt.Fprint(rec, `{"error":{"code":"insufficient_quota","message":"fixture account quota exhausted"}}`)
		case "https://api.kimi.com/coding/v1/responses":
			if !bytes.Contains(raw, []byte(`"input":"keep original"`)) || bytes.Contains(raw, []byte(`"messages"`)) {
				t.Errorf("Kimi Code should get original Responses input after failover: %s", raw)
			}
			rec.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(rec, "event: response.output_text.delta\ndata: {\"type\":\"response.output_text.delta\",\"delta\":\"fallback fixture\"}\n\n")
			fmt.Fprint(rec, "event: response.completed\ndata: {\"type\":\"response.completed\",\"response\":{\"id\":\"fixture\",\"object\":\"response\",\"output\":[{\"type\":\"message\",\"content\":[{\"type\":\"output_text\",\"text\":\"fallback fixture\"}]}]}}\n\n")
		default:
			t.Errorf("unexpected route: %s", r.URL)
			rec.WriteHeader(http.StatusBadRequest)
		}
		return rec.Result(), nil
	})}
	rec := httptest.NewRecorder()
	h.HandleResponses(rec, httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(
		`{"model":"kimi/kimi-k2.6","input":"keep original","stream":true}`)))
	if len(attempts) != 2 || attempts[0] != "https://api.moonshot.ai/v1/chat/completions" ||
		attempts[1] != "https://api.kimi.com/coding/v1/responses" ||
		rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "fallback fixture") {
		t.Fatalf("attempts=%v, HTTP %d: %s", attempts, rec.Code, rec.Body.String())
	}
}

func TestRelease062KimiPlatformRejectsUnbridgeableFields(t *testing.T) {
	for _, tt := range []struct{ name, fields, message string }{
		{"hosted tool", `"input":"fixture","tools":[{"type":"web_search"}]`, "web_search"},
		{"cache options", `"input":"fixture","prompt_cache_options":{"ttl":"1h"}`, "prompt_cache_options"},
		{"previous response", `"input":"fixture","previous_response_id":"fixture"`, "previous_response_id"},
		{"hosted tool history", `"input":[{"type":"web_search_call","id":"fixture"}]`, "web_search_call"},
		{"wrong wire", `"messages":[{"role":"user","content":"fixture"}]`, "cannot be converted"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			database, cleanup := setupChatTestDB(t)
			defer cleanup()
			seedConnDB(t, database, "kimi", "kimi-bridge", "fixture-platform", "")
			h := NewChatHandler(db.NewRepo(database))
			h.Client = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				t.Errorf("local rejection should not call %s", r.URL)
				return nil, fmt.Errorf("unexpected upstream request")
			})}
			rec := httptest.NewRecorder()
			h.HandleResponses(rec, httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(
				`{"model":"kimi/kimi-k2.6",`+tt.fields+`}`)))
			if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "unsupported_model_endpoint") ||
				!strings.Contains(rec.Body.String(), tt.message) {
				t.Fatalf("expected local model endpoint error, got HTTP %d: %s", rec.Code, rec.Body.String())
			}
		})
	}
}
