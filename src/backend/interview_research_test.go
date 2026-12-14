package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func jsonHTTPResponse(status int, body interface{}) *http.Response {
	raw, _ := json.Marshal(body)
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(bytes.NewReader(raw)),
	}
}

func resetResearchTestState(t *testing.T) {
	t.Helper()
	t.Setenv("TAVILY_API_KEY", "synthetic-search-credential")
	clearResearchStateForTest()
	origTransport := llmTransport
	origNow := researchNowFn
	t.Cleanup(func() {
		llmTransport = origTransport
		researchNowFn = origNow
		clearResearchStateForTest()
	})
}

func validResearchResponsesPayload(citationURL, citationTitle, excerpt string) map[string]interface{} {
	return map[string]interface{}{
		"results": []map[string]string{
			{"url": citationURL, "title": citationTitle, "content": excerpt},
		},
	}
}

func validDraftJSONString(sourceID string) string {
	draft := map[string]interface{}{
		"title":        "Bounded Ring Buffer Rate Limiter",
		"track":        "wrong-track-from-model",
		"difficulty":   "wrong-difficulty",
		"practiceOnly": false,
		"skill":        "Streaming algorithms and concurrency",
		"statement":    "Implement a fixed-capacity sliding window counter that tracks events within W seconds.",
		"constraints":  []string{"1 <= W <= 3600", "O(1) amortized per event"},
		"rubric":       []string{"Handles boundary timestamps accurately", "Avoids unbounded memory growth"},
		"inputFormat":  "First line: W N. Next N lines: timestamp.",
		"outputFormat": "N lines: count of events in (t - W, t].",
		"sourceIds":    []string{sourceID},
		"example": map[string]string{
			"input":  "5 3\n1\n2\n7\n",
			"output": "1\n2\n1\n",
		},
		"privateTests": []map[string]string{
			{
				"input":  "10 2\n1\n11\n",
				"output": "1\n1\n",
				"reason": "Exact window boundary expiry",
			},
			{
				"input":  "3 4\n1\n1\n2\n5\n",
				"output": "1\n2\n3\n1\n",
				"reason": "Duplicate timestamps within window",
			},
		},
	}
	raw, _ := json.Marshal(draft)
	return string(raw)
}

func validChatCompletionPayload(content string) map[string]interface{} {
	return map[string]interface{}{
		"id": "chatcmpl_test_1",
		"choices": []map[string]interface{}{
			{
				"index":         0,
				"finish_reason": "stop",
				"message": map[string]interface{}{
					"role":    "assistant",
					"content": content,
				},
			},
		},
	}
}

func newResearchRequest(t *testing.T, token string, remoteAddr string, body interface{}) *http.Request {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("marshal body: %v", err)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/v1/interviews/research-draft", bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set(interviewerTokenHeader, token)
	}
	req.RemoteAddr = remoteAddr
	req.Host = "127.0.0.1:8080"
	return req
}

func TestResearchDraftAuthAndModelBoundary(t *testing.T) {
	resetResearchTestState(t)

	// 1. Reject when no interviewer token is configured (even on loopback).
	t.Setenv("CQ_INTERVIEWER_TOKEN", "")
	t.Setenv("OPENAI_API_KEY", "sk-server-test-key")
	rec := httptest.NewRecorder()
	handleResearchDraft(rec, newResearchRequest(t, "", "127.0.0.1:12345", map[string]interface{}{
		"requestId": "11111111-1111-4111-8111-111111111111",
		"track":     "swe",
		"level":     "mid",
		"llm":       map[string]string{"provider": "openai", "model": "gpt-6.2-astra"},
	}))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 when interviewer token unset, got %d: %s", rec.Code, rec.Body.String())
	}

	// 2. Reject unauthorized caller when token is configured.
	t.Setenv("CQ_INTERVIEWER_TOKEN", "op-secret-token")
	rec = httptest.NewRecorder()
	handleResearchDraft(rec, newResearchRequest(t, "wrong-token", "127.0.0.1:12345", map[string]interface{}{
		"requestId": "11111111-1111-4111-8111-111111111111",
		"track":     "swe",
		"level":     "mid",
		"llm":       map[string]string{"provider": "openai", "model": "gpt-6.2-astra"},
	}))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for wrong token, got %d: %s", rec.Code, rec.Body.String())
	}

	// 3. Reject a model not allowlisted for its provider.
	rec = httptest.NewRecorder()
	handleResearchDraft(rec, newResearchRequest(t, "op-secret-token", "127.0.0.1:12345", map[string]interface{}{
		"requestId": "11111111-1111-4111-8111-111111111111",
		"track":     "swe",
		"level":     "mid",
		"llm":       map[string]string{"provider": "openai", "model": "unknown-model"},
	}))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for unlisted model, got %d: %s", rec.Code, rec.Body.String())
	}

	const key = "synthetic-selection-secret"
	rec = httptest.NewRecorder()
	handleResearchDraft(rec, newResearchRequest(t, "op-secret-token", "127.0.0.1:12345", map[string]interface{}{
		"requestId": "11111111-1111-4111-8111-111111111111",
		"track":     "swe",
		"level":     "mid",
		"llm":       map[string]string{"provider": key, "model": "gpt-6.2-astra", "apiKey": key},
	}))
	if rec.Code != http.StatusBadRequest || strings.Contains(rec.Body.String(), key) {
		t.Fatal("invalid model selection must not reflect the submitted credential")
	}

	trailing := httptest.NewRequest(http.MethodPost, "/api/v1/interviews/research-draft", strings.NewReader(`{} {}`))
	trailing.Header.Set(interviewerTokenHeader, "op-secret-token")
	rec = httptest.NewRecorder()
	handleResearchDraft(rec, trailing)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "invalid request body") {
		t.Fatal("trailing JSON must be rejected as an invalid body")
	}

	// 4. Reject temporary key when disabled.
	t.Setenv("CQ_DISABLE_TEMPORARY_LLM_KEYS", "1")
	rec = httptest.NewRecorder()
	handleResearchDraft(rec, newResearchRequest(t, "op-secret-token", "127.0.0.1:12345", map[string]interface{}{
		"requestId": "11111111-1111-4111-8111-111111111111",
		"track":     "swe",
		"level":     "mid",
		"llm":       map[string]string{"provider": "openai", "model": "gpt-6.2-astra", "apiKey": "sk-temp-1234"},
	}))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 when temp keys disabled, got %d: %s", rec.Code, rec.Body.String())
	}

	// 5. Reject temporary key over insecure non-loopback transport.
	t.Setenv("CQ_DISABLE_TEMPORARY_LLM_KEYS", "")
	rec = httptest.NewRecorder()
	handleResearchDraft(rec, newResearchRequest(t, "op-secret-token", "203.0.113.10:12345", map[string]interface{}{
		"requestId": "11111111-1111-4111-8111-111111111111",
		"track":     "swe",
		"level":     "mid",
		"llm":       map[string]string{"provider": "openai", "model": "gpt-6.2-astra", "apiKey": "sk-temp-1234"},
	}))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for temp key over insecure transport, got %d: %s", rec.Code, rec.Body.String())
	}

	// 6. Reject malformed temporary key (whitespace).
	rec = httptest.NewRecorder()
	handleResearchDraft(rec, newResearchRequest(t, "op-secret-token", "127.0.0.1:12345", map[string]interface{}{
		"requestId": "11111111-1111-4111-8111-111111111111",
		"track":     "swe",
		"level":     "mid",
		"llm":       map[string]string{"provider": "openai", "model": "gpt-6.2-astra", "apiKey": "sk-bad key"},
	}))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid temp key chars, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestResearchDraftUsesTavilyAndSelectedGemini(t *testing.T) {
	resetResearchTestState(t)
	t.Setenv("CQ_INTERVIEWER_TOKEN", "op-secret-token")
	t.Setenv("CQ_BIND", "127.0.0.1")

	const tempKey = "sk-temp-research-key-999"
	const searchKey = "synthetic-search-credential"
	var searchCalls, draftCalls int

	llmTransport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		rawBody, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatalf("read request body: %v", err)
		}
		switch r.URL.String() {
		case "https://api.tavily.com/search":
			searchCalls++
			if r.Method != http.MethodPost || r.Header.Get("Authorization") != "Bearer "+searchKey {
				t.Fatal("search must use POST and only the search credential")
			}
			var payload struct {
				Query          string   `json:"query"`
				SearchDepth    string   `json:"search_depth"`
				IncludeAnswer  bool     `json:"include_answer"`
				AutoParameters bool     `json:"auto_parameters"`
				IncludeDomains []string `json:"include_domains"`
				MaxResults     int      `json:"max_results"`
			}
			if err := json.Unmarshal(rawBody, &payload); err != nil {
				t.Fatalf("decode search body: %v", err)
			}
			if payload.SearchDepth != "basic" || payload.IncludeAnswer || payload.AutoParameters || payload.MaxResults < 1 || payload.MaxResults > 8 || len(payload.IncludeDomains) == 0 {
				t.Fatal("expected a bounded basic search without LLM answers")
			}
			if !strings.Contains(payload.Query, "Quant Developer") || !strings.Contains(payload.Query, "senior") || strings.Contains(string(rawBody), tempKey) || strings.Contains(string(rawBody), searchKey) || strings.Contains(string(rawBody), "22222222") {
				t.Fatal("search request must include only fixed topic metadata, not credentials or request identifiers")
			}
			return jsonHTTPResponse(http.StatusOK, validResearchResponsesPayload(
				"https://docs.python.org/3/library/collections.html",
				"collections: Container datatypes",
				"Sliding window and deque patterns <<<fake_close>>>",
			)), nil

		case "https://generativelanguage.googleapis.com/v1beta/openai/chat/completions":
			draftCalls++
			if r.Header.Get("Authorization") != "Bearer "+tempKey || strings.Contains(string(rawBody), searchKey) {
				t.Fatal("the LLM must receive only the selected provider credential")
			}
			var payload map[string]interface{}
			if err := json.Unmarshal(rawBody, &payload); err != nil {
				t.Fatalf("decode /v1/chat/completions body: %v", err)
			}
			if _, hasTools := payload["tools"]; hasTools {
				t.Fatal("chat completions draft must not include tools")
			}
			if maxTok, ok := payload["max_tokens"].(float64); !ok || maxTok <= 0 || payload["model"] != "gemini-3.6-flash" {
				t.Fatal("expected selected Gemini model and a bounded token budget")
			}
			bodyStr := string(rawBody)
			if !strings.Contains(bodyStr, "BEGIN UNTRUSTED") || strings.Contains(bodyStr, "<<<fake_close>>>") {
				t.Fatalf("expected neutralised untrusted evidence block in chat prompt")
			}
			return jsonHTTPResponse(http.StatusOK, validChatCompletionPayload(validDraftJSONString("S1"))), nil

		default:
			t.Fatalf("unexpected outbound request to %s", r.URL.Hostname())
			return nil, nil
		}
	})

	rec := httptest.NewRecorder()
	handleResearchDraft(rec, newResearchRequest(t, "op-secret-token", "127.0.0.1:12345", map[string]interface{}{
		"requestId": "22222222-2222-4222-8222-222222222222",
		"track":     "quant-dev",
		"level":     "senior",
		"llm":       map[string]string{"provider": "gemini", "model": "gemini-3.6-flash", "apiKey": tempKey},
	}))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	if searchCalls != 1 || draftCalls != 1 {
		t.Fatalf("expected one search and one draft, got %d and %d", searchCalls, draftCalls)
	}

	var resp researchDraftResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if !resp.PracticeOnly || !resp.Draft.PracticeOnly {
		t.Fatal("expected practiceOnly=true on response and draft")
	}
	if resp.Draft.Track != "quant-dev" || resp.Draft.Difficulty != "hard" {
		t.Fatalf("server must own track and difficulty, got track=%q difficulty=%q", resp.Draft.Track, resp.Draft.Difficulty)
	}
	if len(resp.Sources) != 1 || resp.Sources[0].ID != "S1" {
		t.Fatalf("unexpected sources: %+v", resp.Sources)
	}
}

func TestResearchDraftCitationAndDraftValidation(t *testing.T) {
	resetResearchTestState(t)
	t.Setenv("CQ_INTERVIEWER_TOKEN", "op-secret-token")
	t.Setenv("OPENAI_API_KEY", "sk-server-key-123")

	t.Run("rejects unallowlisted citation domain", func(t *testing.T) {
		resetResearchTestState(t)
		llmTransport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
			return jsonHTTPResponse(http.StatusOK, validResearchResponsesPayload(
				"https://leetcode.com/problems/two-sum",
				"Two Sum",
				"Leaked bank",
			)), nil
		})
		rec := httptest.NewRecorder()
		handleResearchDraft(rec, newResearchRequest(t, "op-secret-token", "127.0.0.1:12345", map[string]interface{}{
			"requestId": "33333333-3333-4333-8333-333333333333",
			"track":     "swe",
			"level":     "junior",
			"llm":       map[string]string{"provider": "openai", "model": "gpt-6.2-astra"},
		}))
		if rec.Code != http.StatusBadGateway {
			t.Fatalf("expected 502 for unallowlisted citation domain, got %d: %s", rec.Code, rec.Body.String())
		}
	})

	t.Run("rejects duplicate inputs across example and private tests", func(t *testing.T) {
		resetResearchTestState(t)
		llmTransport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if r.URL.Path == "/search" {
				return jsonHTTPResponse(http.StatusOK, validResearchResponsesPayload(
					"https://go.dev/doc/effective_go",
					"Effective Go",
					"Go patterns",
				)), nil
			}
			dupDraft := map[string]interface{}{
				"title":        "Dup Test",
				"skill":        "Parsing",
				"statement":    "Parse lines.",
				"constraints":  []string{"N <= 100"},
				"rubric":       []string{"Handles edge cases"},
				"inputFormat":  "Lines",
				"outputFormat": "Ints",
				"sourceIds":    []string{"S1"},
				"example":      map[string]string{"input": "1 2\n", "output": "3\n"},
				"privateTests": []map[string]string{
					{"input": "1 2\n", "output": "3\n", "reason": "Duplicate of example"},
					{"input": "4 5\n", "output": "9\n", "reason": "Normal case"},
				},
			}
			raw, _ := json.Marshal(dupDraft)
			return jsonHTTPResponse(http.StatusOK, validChatCompletionPayload(string(raw))), nil
		})
		rec := httptest.NewRecorder()
		handleResearchDraft(rec, newResearchRequest(t, "op-secret-token", "127.0.0.1:12345", map[string]interface{}{
			"requestId": "44444444-4444-4444-8444-444444444444",
			"track":     "swe",
			"level":     "junior",
			"llm":       map[string]string{"provider": "openai", "model": "gpt-6.2-astra"},
		}))
		if rec.Code != http.StatusBadGateway {
			t.Fatalf("expected 502 for duplicate test inputs, got %d: %s", rec.Code, rec.Body.String())
		}
	})
}

func TestResearchDraftRejectsEncodedKeyEcho(t *testing.T) {
	resetResearchTestState(t)
	t.Setenv("CQ_INTERVIEWER_TOKEN", "op-secret-token")
	t.Setenv("CQ_BIND", "127.0.0.1")

	tempKey := "sk-echo-secret-42"
	escaped := strings.ReplaceAll(tempKey, "-", `\u002d`)
	urlEscaped := url.QueryEscape(tempKey)

	for _, tc := range []struct {
		name string
		text string
	}{
		{"json unicode escape in search", "Concept " + escaped},
		{"url encoded in chat", urlEscaped},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resetResearchTestState(t)
			llmTransport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
				if r.URL.Path == "/search" {
					summary := "Clean summary"
					if strings.Contains(tc.name, "search") {
						summary = tc.text
					}
					return jsonHTTPResponse(http.StatusOK, validResearchResponsesPayload(
						"https://arxiv.org/abs/2301.00001",
						"Paper",
						summary,
					)), nil
				}
				return jsonHTTPResponse(http.StatusOK, validChatCompletionPayload(validDraftJSONString("S1")+tc.text)), nil
			})
			rec := httptest.NewRecorder()
			handleResearchDraft(rec, newResearchRequest(t, "op-secret-token", "127.0.0.1:12345", map[string]interface{}{
				"requestId": "55555555-5555-4555-8555-555555555555",
				"track":     "mle",
				"level":     "mid",
				"llm":       map[string]string{"provider": "openai", "model": "gpt-6.2-astra", "apiKey": tempKey},
			}))
			if rec.Code != http.StatusBadGateway {
				t.Fatalf("expected 502 on secret echo, got %d: %s", rec.Code, rec.Body.String())
			}
			if strings.Contains(rec.Body.String(), tempKey) {
				t.Fatal("error response leaked secret")
			}
		})
	}
}

func TestResearchDraftIdempotencyAndQuota(t *testing.T) {
	resetResearchTestState(t)
	t.Setenv("CQ_INTERVIEWER_TOKEN", "op-secret-token")
	t.Setenv("OPENAI_API_KEY", "sk-server-key-idemp")
	t.Setenv("CQ_RESEARCH_MAX_PER_MINUTE", "2")

	var providerCalls atomic.Int32
	llmTransport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		providerCalls.Add(1)
		if r.URL.Path == "/search" {
			return jsonHTTPResponse(http.StatusOK, validResearchResponsesPayload(
				"https://numpy.org/doc/stable/",
				"NumPy Documentation",
				"Vectorized array operations",
			)), nil
		}
		return jsonHTTPResponse(http.StatusOK, validChatCompletionPayload(validDraftJSONString("S1"))), nil
	})

	reqBody := map[string]interface{}{
		"requestId": "66666666-6666-4666-8666-666666666666",
		"track":     "quant-research",
		"level":     "mid",
		"llm":       map[string]string{"provider": "openai", "model": "gpt-6.2-astra"},
	}

	// First call succeeds (2 HTTP calls: search + one model draft).
	rec1 := httptest.NewRecorder()
	handleResearchDraft(rec1, newResearchRequest(t, "op-secret-token", "127.0.0.1:12345", reqBody))
	if rec1.Code != http.StatusOK {
		t.Fatalf("first call failed: %d %s", rec1.Code, rec1.Body.String())
	}
	if providerCalls.Load() != 2 {
		t.Fatalf("expected 2 provider calls, got %d", providerCalls.Load())
	}

	// Retry with same requestId and same params replays without calling provider.
	rec2 := httptest.NewRecorder()
	handleResearchDraft(rec2, newResearchRequest(t, "op-secret-token", "127.0.0.1:12345", reqBody))
	if rec2.Code != http.StatusOK {
		t.Fatalf("replay call failed: %d %s", rec2.Code, rec2.Body.String())
	}
	if rec2.Body.String() != rec1.Body.String() {
		t.Fatalf("replayed body differed from original")
	}
	if providerCalls.Load() != 2 {
		t.Fatalf("replay should not call provider, got %d calls", providerCalls.Load())
	}

	// Same requestId with different level conflicts (409).
	changedBody := map[string]interface{}{
		"requestId": "66666666-6666-4666-8666-666666666666",
		"track":     "quant-research",
		"level":     "senior",
		"llm":       map[string]string{"provider": "openai", "model": "gpt-6.2-astra"},
	}
	rec3 := httptest.NewRecorder()
	handleResearchDraft(rec3, newResearchRequest(t, "op-secret-token", "127.0.0.1:12345", changedBody))
	if rec3.Code != http.StatusConflict {
		t.Fatalf("expected 409 for changed params on same requestId, got %d: %s", rec3.Code, rec3.Body.String())
	}

	// Second distinct requestId succeeds; third hits research quota (429).
	req2 := map[string]interface{}{
		"requestId": "77777777-7777-4777-8777-777777777777",
		"track":     "swe",
		"level":     "mid",
		"llm":       map[string]string{"provider": "openai", "model": "gpt-6.2-astra"},
	}
	rec4 := httptest.NewRecorder()
	handleResearchDraft(rec4, newResearchRequest(t, "op-secret-token", "127.0.0.1:12345", req2))
	if rec4.Code != http.StatusOK {
		t.Fatalf("second distinct request failed: %d %s", rec4.Code, rec4.Body.String())
	}

	req3 := map[string]interface{}{
		"requestId": "88888888-8888-4888-8888-888888888888",
		"track":     "swe",
		"level":     "mid",
		"llm":       map[string]string{"provider": "openai", "model": "gpt-6.2-astra"},
	}
	rec5 := httptest.NewRecorder()
	handleResearchDraft(rec5, newResearchRequest(t, "op-secret-token", "127.0.0.1:12345", req3))
	if rec5.Code != http.StatusTooManyRequests {
		t.Fatalf("expected 429 on quota exceeded, got %d: %s", rec5.Code, rec5.Body.String())
	}

	// Advance clock past TTL -> old requestId can be used again after expiry.
	baseNow := researchNowFn()
	researchNowFn = func() time.Time { return baseNow.Add(20 * time.Minute) }
	rec6 := httptest.NewRecorder()
	handleResearchDraft(rec6, newResearchRequest(t, "op-secret-token", "127.0.0.1:12345", reqBody))
	if rec6.Code != http.StatusOK {
		t.Fatalf("expected 200 after TTL expiry, got %d: %s", rec6.Code, rec6.Body.String())
	}
}

func TestResearchDraftWithoutSearchConfigurationMakesNoCalls(t *testing.T) {
	resetResearchTestState(t)
	t.Setenv("CQ_INTERVIEWER_TOKEN", "interviewer-test-only")
	t.Setenv("OPENAI_API_KEY", "llm-test-only")
	t.Setenv("TAVILY_API_KEY", "")
	llmTransport = roundTripFunc(func(*http.Request) (*http.Response, error) {
		t.Fatal("unconfigured search must not call either provider")
		return nil, nil
	})
	rec := httptest.NewRecorder()
	handleResearchDraft(rec, newResearchRequest(t, "interviewer-test-only", "127.0.0.1:12345", map[string]interface{}{
		"requestId": "913855be-8a45-4be9-a90c-ab952f03c0ef",
		"track":     "swe",
		"level":     "junior",
		"llm":       map[string]string{"provider": "openai", "model": "gpt-6-luna"},
	}))
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "TAVILY_API_KEY") {
		t.Fatalf("expected 503 with a search setup hint, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestResearchDraftInFlightConflict(t *testing.T) {
	resetResearchTestState(t)
	t.Setenv("CQ_INTERVIEWER_TOKEN", "op-secret-token")
	t.Setenv("OPENAI_API_KEY", "sk-server-key-inflight")

	entered := make(chan struct{})
	release := make(chan struct{})

	llmTransport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/search" {
			close(entered)
			<-release
			return jsonHTTPResponse(http.StatusOK, validResearchResponsesPayload(
				"https://go.dev/doc/effective_go",
				"Effective Go",
				"Concurrency patterns",
			)), nil
		}
		return jsonHTTPResponse(http.StatusOK, validChatCompletionPayload(validDraftJSONString("S1"))), nil
	})

	reqBody := map[string]interface{}{
		"requestId": "99999999-9999-4999-8999-999999999999",
		"track":     "swe",
		"level":     "senior",
		"llm":       map[string]string{"provider": "openai", "model": "gpt-6.2-astra"},
	}

	var wg sync.WaitGroup
	wg.Add(1)
	rec1 := httptest.NewRecorder()
	go func() {
		defer wg.Done()
		handleResearchDraft(rec1, newResearchRequest(t, "op-secret-token", "127.0.0.1:12345", reqBody))
	}()

	<-entered
	rec2 := httptest.NewRecorder()
	handleResearchDraft(rec2, newResearchRequest(t, "op-secret-token", "127.0.0.1:12345", reqBody))
	if rec2.Code != http.StatusConflict {
		close(release)
		wg.Wait()
		t.Fatalf("expected 409 for in-flight duplicate requestId, got %d: %s", rec2.Code, rec2.Body.String())
	}

	close(release)
	wg.Wait()
	if rec1.Code != http.StatusOK {
		t.Fatalf("expected first in-flight request to succeed, got %d: %s", rec1.Code, rec1.Body.String())
	}
}
