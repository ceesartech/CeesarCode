package main

import (
	"bytes"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func jsonResponse(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func resetTempKeyStoreForTest(t *testing.T) {
	t.Helper()
	clearTempKeysForTest()
	t.Cleanup(clearTempKeysForTest)
}

func newLoopbackRequest(method, path string, body interface{}, token string) *http.Request {
	var reader io.Reader
	if body != nil {
		raw, _ := json.Marshal(body)
		reader = bytes.NewReader(raw)
	}
	req := httptest.NewRequest(method, path, reader)
	req.Host = "localhost:8080"
	req.RemoteAddr = "127.0.0.1:45678"
	if token != "" {
		req.Header.Set(interviewerTokenHeader, token)
	}
	return req
}

func TestTemporaryKeyTransportRequiresLocalPublicationOrTLS(t *testing.T) {
	t.Setenv("CQ_BEHIND_TLS_PROXY", "")
	t.Setenv("CQ_BIND", "0.0.0.0")
	t.Setenv("CQ_PUBLISHED_ADDR", "")
	req := newLoopbackRequest(http.MethodGet, "/api/v1/llm/config", nil, "")
	if isSecureTransport(req) {
		t.Fatal("a loopback proxy peer does not make a public HTTP bind safe")
	}
	t.Setenv("CQ_PUBLISHED_ADDR", "127.0.0.1:8080")
	req.RemoteAddr = "172.17.0.1:45678"
	if isSecureTransport(req) {
		t.Fatal("local Docker port publication must not admit non-loopback peer over plaintext")
	}
	req.RemoteAddr = "127.0.0.1:45678"
	if isSecureTransport(req) {
		t.Fatal("non-loopback CQ_BIND must not be treated as loopback-only deploy over plaintext")
	}
	t.Setenv("CQ_BIND", "127.0.0.1")
	t.Setenv("CQ_PUBLISHED_ADDR", "")
	if !isSecureTransport(req) {
		t.Fatal("loopback peer + loopback host + loopback bind should be secure")
	}
	req.Host = "example.test:8080"
	if isSecureTransport(req) {
		t.Fatal("a public host must not submit plaintext keys")
	}
	req.Host = "localhost:8080"
	req.RemoteAddr = "203.0.113.10:1234"
	req.Header.Set("X-Forwarded-Proto", "https")
	if isSecureTransport(req) {
		t.Fatal("untrusted X-Forwarded-Proto must be rejected")
	}
	req.TLS = &tls.ConnectionState{}
	if !isSecureTransport(req) {
		t.Fatal("actual TLS must be admitted")
	}
	req.TLS = nil
	t.Setenv("CQ_BEHIND_TLS_PROXY", "1")
	if !isSecureTransport(req) {
		t.Fatal("CQ_BEHIND_TLS_PROXY=1 must be admitted")
	}
}

func TestLLMConfigFlagsAndBoundaries(t *testing.T) {
	t.Setenv("CQ_BIND", "127.0.0.1")
	t.Setenv("CQ_PUBLISHED_ADDR", "")
	resetTempKeyStoreForTest(t)
	t.Setenv("CLOUDFLARE_ACCOUNT_ID", "")
	t.Setenv("OPENAI_API_KEY", "")
	t.Setenv("GEMINI_API_KEY", "")

	// 1. No interviewer token: temporaryKeysAllowed is false even on loopback.
	t.Setenv("CQ_INTERVIEWER_TOKEN", "")
	t.Setenv("CQ_BEHIND_TLS_PROXY", "")
	req := newLoopbackRequest(http.MethodGet, "/api/v1/llm/config", nil, "")
	rec := httptest.NewRecorder()
	handleLLMConfig(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	var cfg struct {
		InterviewerTokenRequired bool `json:"interviewerTokenRequired"`
		TemporaryKeysAllowed     bool `json:"temporaryKeysAllowed"`
		Providers                []struct {
			ID                    string `json:"id"`
			Configured            bool   `json:"configured"`
			TemporaryKeySupported bool   `json:"temporaryKeySupported"`
		} `json:"providers"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &cfg); err != nil {
		t.Fatalf("decode config: %v", err)
	}
	if cfg.InterviewerTokenRequired {
		t.Fatal("interviewerTokenRequired should be false when token is unset")
	}
	if cfg.TemporaryKeysAllowed {
		t.Fatal("temporaryKeysAllowed should be false when token is unset")
	}
	for _, p := range cfg.Providers {
		if p.ID == "openai" && !p.TemporaryKeySupported {
			t.Fatal("openai should support temporary keys")
		}
		if p.ID == "cloudflare" && p.TemporaryKeySupported {
			t.Fatal("cloudflare should not support temporary keys without CLOUDFLARE_ACCOUNT_ID")
		}
	}

	// 2. Token configured, but non-loopback plain HTTP with spoofed X-Forwarded-Proto.
	t.Setenv("CQ_INTERVIEWER_TOKEN", "op-tok-1")
	req = httptest.NewRequest(http.MethodGet, "/api/v1/llm/config", nil)
	req.RemoteAddr = "203.0.113.10:1234"
	req.Header.Set(interviewerTokenHeader, "op-tok-1")
	req.Header.Set("X-Forwarded-Proto", "https")
	rec = httptest.NewRecorder()
	handleLLMConfig(rec, req)
	if err := json.Unmarshal(rec.Body.Bytes(), &cfg); err != nil {
		t.Fatalf("decode config: %v", err)
	}
	if !cfg.InterviewerTokenRequired {
		t.Fatal("interviewerTokenRequired should be true")
	}
	if cfg.TemporaryKeysAllowed {
		t.Fatal("temporaryKeysAllowed must ignore arbitrary X-Forwarded-Proto")
	}

	// 3. Candidate (no token) on loopback: temporaryKeysAllowed must be false.
	req = newLoopbackRequest(http.MethodGet, "/api/v1/llm/config", nil, "")
	rec = httptest.NewRecorder()
	handleLLMConfig(rec, req)
	if err := json.Unmarshal(rec.Body.Bytes(), &cfg); err != nil {
		t.Fatalf("decode config: %v", err)
	}
	if cfg.TemporaryKeysAllowed {
		t.Fatal("temporaryKeysAllowed must be false for unauthenticated caller")
	}

	// 4. Authenticated interviewer on loopback: allowed.
	req = newLoopbackRequest(http.MethodGet, "/api/v1/llm/config", nil, "op-tok-1")
	rec = httptest.NewRecorder()
	handleLLMConfig(rec, req)
	if err := json.Unmarshal(rec.Body.Bytes(), &cfg); err != nil {
		t.Fatalf("decode config: %v", err)
	}
	if !cfg.TemporaryKeysAllowed {
		t.Fatal("temporaryKeysAllowed should be true for authenticated interviewer on loopback")
	}

	// 5. Authenticated interviewer over TLS on non-loopback: allowed.
	req = httptest.NewRequest(http.MethodGet, "/api/v1/llm/config", nil)
	req.RemoteAddr = "203.0.113.10:1234"
	req.TLS = &tls.ConnectionState{}
	req.Header.Set(interviewerTokenHeader, "op-tok-1")
	rec = httptest.NewRecorder()
	handleLLMConfig(rec, req)
	if err := json.Unmarshal(rec.Body.Bytes(), &cfg); err != nil {
		t.Fatalf("decode config: %v", err)
	}
	if !cfg.TemporaryKeysAllowed {
		t.Fatal("temporaryKeysAllowed should be true over TLS")
	}

	// 6. Authenticated interviewer behind trusted TLS proxy: allowed; Cloudflare supported with account ID.
	t.Setenv("CQ_BEHIND_TLS_PROXY", "1")
	t.Setenv("CLOUDFLARE_ACCOUNT_ID", "cf-acct-1")
	req = httptest.NewRequest(http.MethodGet, "/api/v1/llm/config", nil)
	req.RemoteAddr = "203.0.113.10:1234"
	req.Header.Set(interviewerTokenHeader, "op-tok-1")
	rec = httptest.NewRecorder()
	handleLLMConfig(rec, req)
	if err := json.Unmarshal(rec.Body.Bytes(), &cfg); err != nil {
		t.Fatalf("decode config: %v", err)
	}
	if !cfg.TemporaryKeysAllowed {
		t.Fatal("temporaryKeysAllowed should be true behind trusted TLS proxy")
	}
	for _, p := range cfg.Providers {
		if p.ID == "cloudflare" && !p.TemporaryKeySupported {
			t.Fatal("cloudflare should support temporary keys when CLOUDFLARE_ACCOUNT_ID is set")
		}
	}
}

func TestChatCompletionsUsesCompatibleModelOptions(t *testing.T) {
	t.Setenv("LLM_MAX_CALLS_PER_MINUTE", "1000")
	llmBudget.Lock()
	previousCalls := llmBudget.calls
	llmBudget.calls = nil
	llmBudget.Unlock()
	previousTransport := llmTransport
	t.Cleanup(func() {
		llmTransport = previousTransport
		llmBudget.Lock()
		llmBudget.calls = previousCalls
		llmBudget.Unlock()
	})

	const temperature = 0.7
	const maxTokens = 512
	for _, tc := range []struct {
		provider, model, limitField string
		withTemperature             bool
	}{
		{"openai", "gpt-6-luna", "max_completion_tokens", false},
		{"gemini", "gemini-3.6-flash", "max_tokens", false},
		{"gemini", "gemini-3.8-flash", "max_tokens", false},
		{"gemini", "gemini-4-argon", "max_tokens", false},
		{"gemini", "gemini-2.5-pro", "max_tokens", true},
		{"openrouter", "anthropic/claude-sonnet-4.5", "max_tokens", true},
	} {
		t.Run(tc.provider+"/"+tc.model, func(t *testing.T) {
			llmTransport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
				defer r.Body.Close()
				var payload map[string]interface{}
				if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
					return nil, fmt.Errorf("decode completion request: %w", err)
				}
				sampling, hasTemperature := payload["temperature"]
				if hasTemperature != tc.withTemperature || hasTemperature && sampling != temperature {
					t.Errorf("temperature = %v (present: %t), want presence %t", sampling, hasTemperature, tc.withTemperature)
					return jsonResponse(http.StatusBadRequest, `{"error":"unexpected sampling option"}`), nil
				}
				if payload[tc.limitField] != float64(maxTokens) {
					t.Errorf("%s = %v, want %d", tc.limitField, payload[tc.limitField], maxTokens)
					return jsonResponse(http.StatusBadRequest, `{"error":"unexpected token limit field"}`), nil
				}
				if _, hasLegacy := payload["max_tokens"]; tc.limitField != "max_tokens" && hasLegacy {
					t.Error("sent legacy max_tokens as well as the completion token limit")
				}
				return jsonResponse(http.StatusOK, `{"choices":[{"message":{"content":"ok"}}]}`), nil
			})
			got, err := llmComplete(tc.provider, tc.model, llmRequest{
				Prompt: "test completion", Temperature: temperature, MaxTokens: maxTokens, apiKey: "test-only-adapter-key",
			})
			if err != nil || got != "ok" {
				t.Fatalf("completion = %q, %v; want ok without an HTTP 400", got, err)
			}
		})
	}
}

func TestChatCompletionsTreatsEmptyOutputAsFailure(t *testing.T) {
	previousTransport := llmTransport
	t.Cleanup(func() { llmTransport = previousTransport })
	for _, tc := range []struct {
		name, response, wantError string
	}{
		{"reasoning exhausted the cap", `{"choices":[{"finish_reason":"length","message":{"content":null}}]}`, "provider reached its completion token limit without returning text"},
		{"blank output", `{"choices":[{"finish_reason":"stop","message":{"content":"  "}}]}`, "provider returned no completion text"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			llmTransport = roundTripFunc(func(*http.Request) (*http.Response, error) {
				return jsonResponse(http.StatusOK, tc.response), nil
			})
			_, err := openAICompatComplete(findProvider("openai"), "gpt-6-luna", "test-only-adapter-key", llmRequest{
				Prompt: "test completion", MaxTokens: 512,
			})
			if err == nil || err.Error() != tc.wantError {
				t.Fatalf("completion error = %v, want %q", err, tc.wantError)
			}
		})
	}
}

func TestPoolGenerationRequestOnlyTempKeyAndScrubbing(t *testing.T) {
	setupInterviewFixture(t)
	resetTempKeyStoreForTest(t)
	t.Setenv("CQ_INTERVIEWER_TOKEN", "op-tok-pool")
	t.Setenv("OPENAI_API_KEY", "")

	sentinelKey := "sk-test-pool-sentinel-98765"
	var seenURL, seenAuth, seenModel string
	var returnDoubleEscaped bool
	origTransport := llmTransport
	llmTransport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		seenURL = r.URL.String()
		seenAuth = r.Header.Get("Authorization")
		rawBody, _ := io.ReadAll(r.Body)
		var payload map[string]interface{}
		_ = json.Unmarshal(rawBody, &payload)
		seenModel, _ = payload["model"].(string)
		escaped := strings.Replace(sentinelKey, "s", `\u0073`, 1)
		if returnDoubleEscaped {
			escaped = strings.Replace(sentinelKey, "s", `\\u0073`, 1)
		}
		reply := fmt.Sprintf(`{"choices":[{"message":{"content":"{\"questions\":[{\"title\":\"Design %s\",\"statement\":\"Build a cache using %s.\",\"primitive\":\"design\"}]}"}}]}`, escaped, escaped)
		return jsonResponse(http.StatusOK, reply), nil
	})
	t.Cleanup(func() { llmTransport = origTransport })

	// 1. Unauthorized or insecure submission makes no upstream call.
	badReq := httptest.NewRequest(http.MethodPost, "/api/v1/interviews/pools", bytes.NewReader([]byte(`{"company":"Acme","role":"SWE","level":"Senior","llm":{"provider":"openai","model":"gpt-6.2-sol","apiKey":"`+sentinelKey+`"}}`)))
	badReq.RemoteAddr = "203.0.113.5:9999"
	badReq.Header.Set(interviewerTokenHeader, "op-tok-pool")
	badRec := httptest.NewRecorder()
	handleInterviewPools(badRec, badReq)
	if badRec.Code == http.StatusCreated {
		t.Fatalf("insecure pool key submission must be rejected, got %d", badRec.Code)
	}
	if seenURL != "" {
		t.Fatalf("rejected request must not call upstream, got %s", seenURL)
	}

	// 1b. Invalid key format rejected without echoing key.
	badKey := "sk-bad key\nwith-space"
	badKeyReq := newLoopbackRequest(http.MethodPost, "/api/v1/interviews/pools", map[string]interface{}{
		"company": "Acme",
		"role":    "SWE",
		"level":   "Senior",
		"llm": map[string]string{
			"provider": "openai",
			"model":    "gpt-6.2-sol",
			"apiKey":   badKey,
		},
	}, "op-tok-pool")
	badKeyRec := httptest.NewRecorder()
	handleInterviewPools(badKeyRec, badKeyReq)
	if badKeyRec.Code != http.StatusBadRequest || strings.Contains(badKeyRec.Body.String(), "sk-bad") {
		t.Fatalf("invalid key format should be 400 without echo, got %d %s", badKeyRec.Code, badKeyRec.Body.String())
	}

	// 1c. Raw echo in upstream response is rejected by llmComplete.
	echoRec := httptest.NewRecorder()
	handleInterviewPools(echoRec, newLoopbackRequest(http.MethodPost, "/api/v1/interviews/pools", map[string]interface{}{
		"company": "Acme",
		"role":    "SWE",
		"level":   "Senior",
		"count":   1,
		"llm": map[string]string{
			"provider": "openai",
			"model":    "gpt-6.2-sol",
			"apiKey":   sentinelKey,
		},
	}, "op-tok-pool"))
	if echoRec.Code != http.StatusBadGateway || strings.Contains(echoRec.Body.String(), sentinelKey) {
		t.Fatalf("raw echo should fail with 502 without leaking key, got %d %s", echoRec.Code, echoRec.Body.String())
	}

	// 2. Valid authenticated loopback request with nested JSON-escaped echo is scrubbed at decoded boundary.
	returnDoubleEscaped = true
	req := newLoopbackRequest(http.MethodPost, "/api/v1/interviews/pools", map[string]interface{}{
		"company": "Acme",
		"role":    "SWE",
		"level":   "Senior",
		"count":   1,
		"llm": map[string]string{
			"provider": "openai",
			"model":    "gpt-6.2-sol",
			"apiKey":   sentinelKey,
		},
	}, "op-tok-pool")
	rec := httptest.NewRecorder()
	handleInterviewPools(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("pool create failed: %d %s", rec.Code, rec.Body.String())
	}
	if seenURL != "https://api.openai.com/v1/chat/completions" {
		t.Fatalf("unexpected upstream URL: %s", seenURL)
	}
	if seenAuth != "Bearer "+sentinelKey {
		t.Fatal("upstream did not receive expected bearer key")
	}
	if seenModel != "gpt-6.2-sol" {
		t.Fatalf("unexpected model: %s", seenModel)
	}
	if strings.Contains(rec.Body.String(), sentinelKey) {
		t.Fatal("pool response leaked temporary key")
	}

	var resp struct {
		Pool QuestionPool `json:"pool"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode pool: %v", err)
	}
	if resp.Pool.Provider != "openai" || resp.Pool.Model != "gpt-6.2-sol" {
		t.Fatalf("pool provenance mismatch: %+v", resp.Pool)
	}

	// Verify disk file has no key.
	poolBytes, err := os.ReadFile(filepath.Join(poolsDir(), resp.Pool.ID+".json"))
	if err != nil {
		t.Fatalf("read pool file: %v", err)
	}
	if strings.Contains(string(poolBytes), sentinelKey) {
		t.Fatal("pool file on disk leaked temporary key")
	}
}

func TestSessionPinningPoolConflictAndLegacyCompat(t *testing.T) {
	root := setupInterviewFixture(t)
	resetTempKeyStoreForTest(t)
	t.Setenv("CQ_INTERVIEWER_TOKEN", "op-tok-sess")
	t.Setenv("GEMINI_API_KEY", "")
	t.Setenv("OPENAI_API_KEY", "")

	// Create a pool with provenance (openai / gpt-6.2-sol).
	poolWithProv := &QuestionPool{
		ID:          "pool-prov-1",
		Label:       "Acme SWE",
		Provider:    "openai",
		Model:       "gpt-6.2-sol",
		GeneratedAt: time.Now().UTC().Format(time.RFC3339),
		Questions: []PoolQuestion{
			{ID: "q1", Title: "Cache", Statement: "Design a cache.", Primitive: "design"},
		},
	}
	if err := savePool(poolWithProv); err != nil {
		t.Fatalf("save pool: %v", err)
	}

	// 1. Legacy unpinned session without llm works even with no env key.
	rec := postJSON(t, handleInterviewsRoot, "/api/v1/interviews", map[string]interface{}{
		"track": "swe",
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("legacy session create failed: %d %s", rec.Code, rec.Body.String())
	}
	var legacyOut struct {
		Session InterviewSession `json:"session"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &legacyOut)
	if legacyOut.Session.LLMSelectionPinned {
		t.Fatal("legacy session should not be pinned")
	}
	if legacyOut.Session.LLMCredentialMode != "" {
		t.Fatalf("legacy session should have empty credential mode, got %q", legacyOut.Session.LLMCredentialMode)
	}

	// 2. Pooled session without explicit llm pins to pool's provenance.
	req := newLoopbackRequest(http.MethodPost, "/api/v1/interviews", map[string]interface{}{
		"track":  "swe",
		"poolId": "pool-prov-1",
	}, "op-tok-sess")
	rec = httptest.NewRecorder()
	handleInterviewsRoot(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("pooled session create failed: %d %s", rec.Code, rec.Body.String())
	}
	var pooledOut struct {
		Session InterviewSession `json:"session"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &pooledOut)
	if !pooledOut.Session.LLMSelectionPinned || pooledOut.Session.LLMProvider != "openai" || pooledOut.Session.LLMModel != "gpt-6.2-sol" {
		t.Fatalf("pooled session did not pin pool pair: %+v", pooledOut.Session)
	}

	// 3. Pooled session with conflicting explicit llm is rejected.
	req = newLoopbackRequest(http.MethodPost, "/api/v1/interviews", map[string]interface{}{
		"track":  "swe",
		"poolId": "pool-prov-1",
		"llm": map[string]string{
			"provider": "gemini",
			"model":    "gemini-2.5-pro",
		},
	}, "op-tok-sess")
	rec = httptest.NewRecorder()
	handleInterviewsRoot(rec, req)
	if rec.Code != http.StatusConflict {
		t.Fatalf("conflicting pool pair should return 409, got %d %s", rec.Code, rec.Body.String())
	}

	// 4. Invalid explicit pair rejected without fallback.
	req = newLoopbackRequest(http.MethodPost, "/api/v1/interviews", map[string]interface{}{
		"track": "swe",
		"llm": map[string]string{
			"provider": "openai",
			"model":    "nonexistent-model",
		},
	}, "op-tok-sess")
	rec = httptest.NewRecorder()
	handleInterviewsRoot(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid pair should return 400, got %d %s", rec.Code, rec.Body.String())
	}

	// 5. Session with temp key: interviewer sees llmCredentialReady=true, candidate does not, disk has no key/true.
	sentinelKey := "sk-test-sess-sentinel-12345"
	req = newLoopbackRequest(http.MethodPost, "/api/v1/interviews", map[string]interface{}{
		"track": "swe",
		"llm": map[string]string{
			"provider": "openai",
			"model":    "gpt-6.2-sol",
			"apiKey":   sentinelKey,
		},
	}, "op-tok-sess")
	rec = httptest.NewRecorder()
	handleInterviewsRoot(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("temp key session create failed: %d %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), sentinelKey) {
		t.Fatal("create response leaked temp key")
	}
	var tempOut struct {
		Session map[string]interface{} `json:"session"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &tempOut)
	if tempOut.Session["llmCredentialMode"] != "temporary" {
		t.Fatalf("expected llmCredentialMode=temporary, got %v", tempOut.Session["llmCredentialMode"])
	}
	if tempOut.Session["llmCredentialReady"] != true {
		t.Fatalf("expected llmCredentialReady=true for interviewer, got %v", tempOut.Session["llmCredentialReady"])
	}
	sid := tempOut.Session["id"].(string)

	// Candidate GET /api/v1/interviews/{id} must not see llmCredentialReady.
	candReq := newLoopbackRequest(http.MethodGet, "/api/v1/interviews/"+sid, nil, "")
	candRec := httptest.NewRecorder()
	handleInterviewRoutes(candRec, candReq)
	if candRec.Code != http.StatusOK {
		t.Fatalf("candidate get failed: %d", candRec.Code)
	}
	var candOut struct {
		Session map[string]interface{} `json:"session"`
	}
	_ = json.Unmarshal(candRec.Body.Bytes(), &candOut)
	if _, exists := candOut.Session["llmCredentialReady"]; exists {
		t.Fatal("candidate view must not expose llmCredentialReady")
	}

	// Session file and events on disk must not contain the key or llmCredentialReady:true.
	sessBytes, _ := os.ReadFile(filepath.Join(root, "sessions", sid, "session.json"))
	if strings.Contains(string(sessBytes), sentinelKey) || strings.Contains(string(sessBytes), "llmCredentialReady") {
		t.Fatal("session.json leaked key or persisted readiness")
	}
	evtBytes, _ := os.ReadFile(filepath.Join(root, "sessions", sid, "events.jsonl"))
	if strings.Contains(string(evtBytes), sentinelKey) {
		t.Fatal("events.jsonl leaked key")
	}
}

func TestSessionTempKeyWorkflowsRotateRevokeRestartPublishAndStale(t *testing.T) {
	root := setupInterviewFixture(t)
	resetTempKeyStoreForTest(t)
	t.Setenv("CQ_INTERVIEWER_TOKEN", "op-tok-wf")
	// Set an env key to prove temporary mode NEVER falls back to it.
	t.Setenv("OPENAI_API_KEY", "sk-env-must-never-be-used")

	// Make r2 AI-allowed so candidate assistant works.
	r2 := map[string]interface{}{
		"id": "r2", "title": "System design", "primitive": "design",
		"durationMinutes": 40, "weight": 80, "aiPolicy": "allowed",
		"language": "python", "evaluator": "none",
	}
	writeJSONFile(t, filepath.Join(root, "templates", "r2.json"), r2)

	key1 := "sk-temp-key-one-11111"
	key2 := "sk-temp-key-two-22222"

	var mu sync.Mutex
	var calls []string
	origTransport := llmTransport
	llmTransport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		mu.Lock()
		calls = append(calls, r.Header.Get("Authorization"))
		mu.Unlock()
		rawBody, _ := io.ReadAll(r.Body)
		bodyStr := string(rawBody)
		switch {
		case strings.Contains(bodyStr, "Rate these three dimensions"):
			return jsonResponse(http.StatusOK, `{"choices":[{"message":{"content":"{\"outcome\":3,\"reasoning\":3,\"verification\":3,\"notes\":\"Solid "+key1+"\"}"}}]}`), nil
		case strings.Contains(bodyStr, "Summarise a candidate"):
			return jsonResponse(http.StatusOK, `{"choices":[{"message":{"content":"- Considered caching"}}]}`), nil
		default:
			return jsonResponse(http.StatusOK, `{"choices":[{"message":{"content":"Try a ring buffer"}}]}`), nil
		}
	})
	t.Cleanup(func() { llmTransport = origTransport })

	// Create pinned temp session.
	req := newLoopbackRequest(http.MethodPost, "/api/v1/interviews", map[string]interface{}{
		"track": "swe",
		"llm":   map[string]string{"provider": "openai", "model": "gpt-6.2-sol", "apiKey": key1},
	}, "op-tok-wf")
	rec := httptest.NewRecorder()
	handleInterviewsRoot(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create failed: %d %s", rec.Code, rec.Body.String())
	}
	var created struct {
		Session InterviewSession `json:"session"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &created)
	sid := created.Session.ID

	// Start r2 and call assistant with key1.
	handleInterviewRoutes(httptest.NewRecorder(), newLoopbackRequest(http.MethodPost, "/api/v1/interviews/"+sid+"/rounds/r2/start", map[string]string{}, ""))
	asstRec := httptest.NewRecorder()
	handleInterviewRoutes(asstRec, newLoopbackRequest(http.MethodPost, "/api/v1/interviews/"+sid+"/rounds/r2/assistant/messages", map[string]string{
		"requestId": "req-1",
		"message":   "How should I structure this?",
	}, ""))
	if asstRec.Code != http.StatusOK {
		t.Fatalf("assistant failed: %d %s", asstRec.Code, asstRec.Body.String())
	}

	// Reject switching pinned pair via POST /llm.
	switchRec := httptest.NewRecorder()
	handleInterviewRoutes(switchRec, newLoopbackRequest(http.MethodPost, "/api/v1/interviews/"+sid+"/llm", map[string]string{
		"provider": "gemini",
		"model":    "gemini-2.5-pro",
		"apiKey":   key2,
	}, "op-tok-wf"))
	if switchRec.Code != http.StatusConflict {
		t.Fatalf("switching pinned pair must return 409, got %d %s", switchRec.Code, switchRec.Body.String())
	}

	// Replace key with key2 via POST /llm.
	rotRec := httptest.NewRecorder()
	handleInterviewRoutes(rotRec, newLoopbackRequest(http.MethodPost, "/api/v1/interviews/"+sid+"/llm", map[string]string{
		"provider": "openai",
		"model":    "gpt-6.2-sol",
		"apiKey":   key2,
	}, "op-tok-wf"))
	if rotRec.Code != http.StatusOK {
		t.Fatalf("rotate key failed: %d %s", rotRec.Code, rotRec.Body.String())
	}

	// Finish r2 with notes, then run LLM review and notes summary (both must use key2).
	handleInterviewRoutes(httptest.NewRecorder(), newLoopbackRequest(http.MethodPost, "/api/v1/interviews/"+sid+"/rounds/r2/finish", map[string]string{
		"notes": "I used a ring buffer.",
	}, ""))
	revRec := httptest.NewRecorder()
	handleInterviewRoutes(revRec, newLoopbackRequest(http.MethodPost, "/api/v1/interviews/"+sid+"/rounds/r2/llm-review", map[string]string{}, "op-tok-wf"))
	if revRec.Code != http.StatusOK {
		t.Fatalf("llm-review failed: %d %s", revRec.Code, revRec.Body.String())
	}
	sumRec := httptest.NewRecorder()
	handleInterviewRoutes(sumRec, newLoopbackRequest(http.MethodPost, "/api/v1/interviews/"+sid+"/rounds/r2/notes-summary", map[string]string{}, "op-tok-wf"))
	if sumRec.Code != http.StatusOK {
		t.Fatalf("notes-summary failed: %d %s", sumRec.Code, sumRec.Body.String())
	}

	mu.Lock()
	if len(calls) != 3 || calls[0] != "Bearer "+key1 || calls[1] != "Bearer "+key2 || calls[2] != "Bearer "+key2 {
		t.Fatalf("unexpected auth headers across calls: %v", calls)
	}
	calls = nil
	mu.Unlock()

	// Revoke via DELETE /llm: must not fall back to env key, must make no provider call.
	delRec := httptest.NewRecorder()
	handleInterviewRoutes(delRec, newLoopbackRequest(http.MethodDelete, "/api/v1/interviews/"+sid+"/llm", nil, "op-tok-wf"))
	if delRec.Code != http.StatusOK {
		t.Fatalf("delete llm failed: %d %s", delRec.Code, delRec.Body.String())
	}
	var delOut struct {
		Session map[string]interface{} `json:"session"`
	}
	_ = json.Unmarshal(delRec.Body.Bytes(), &delOut)
	if delOut.Session["llmCredentialMode"] != "temporary" || delOut.Session["llmCredentialReady"] != false {
		t.Fatalf("after DELETE, expected temporary+not-ready, got mode=%v ready=%v", delOut.Session["llmCredentialMode"], delOut.Session["llmCredentialReady"])
	}

	// LLM review after revoke must fail closed with 0 provider calls.
	revAfterDel := httptest.NewRecorder()
	handleInterviewRoutes(revAfterDel, newLoopbackRequest(http.MethodPost, "/api/v1/interviews/"+sid+"/rounds/r2/llm-review", map[string]string{}, "op-tok-wf"))
	if revAfterDel.Code == http.StatusOK {
		t.Fatalf("llm-review after revoke must fail, got 200")
	}
	mu.Lock()
	if len(calls) != 0 {
		t.Fatalf("expected 0 provider calls after revoke, got %d", len(calls))
	}
	mu.Unlock()

	// Re-attach key2, then simulate restart (clear in-memory store): must fail closed with no env fallback.
	handleInterviewRoutes(httptest.NewRecorder(), newLoopbackRequest(http.MethodPost, "/api/v1/interviews/"+sid+"/llm", map[string]string{
		"provider": "openai", "model": "gpt-6.2-sol", "apiKey": key2,
	}, "op-tok-wf"))
	clearTempKeysForTest()
	sumAfterRestart := httptest.NewRecorder()
	handleInterviewRoutes(sumAfterRestart, newLoopbackRequest(http.MethodPost, "/api/v1/interviews/"+sid+"/rounds/r2/notes-summary", map[string]string{}, "op-tok-wf"))
	if sumAfterRestart.Code == http.StatusOK {
		t.Fatal("notes-summary after restart must fail closed")
	}

	// Re-attach key2, test stale in-flight result discarded when key is revoked mid-call.
	handleInterviewRoutes(httptest.NewRecorder(), newLoopbackRequest(http.MethodPost, "/api/v1/interviews/"+sid+"/llm", map[string]string{
		"provider": "openai", "model": "gpt-6.2-sol", "apiKey": key2,
	}, "op-tok-wf"))

	started := make(chan struct{})
	release := make(chan struct{})
	origComplete := llmCompleteFn
	llmCompleteFn = func(providerID, modelID string, req llmRequest) (string, error) {
		close(started)
		<-release
		return `{"outcome":1,"reasoning":1,"verification":1,"notes":"stale"}`, nil
	}
	t.Cleanup(func() { llmCompleteFn = origComplete })

	var wg sync.WaitGroup
	var staleRec *httptest.ResponseRecorder
	wg.Add(1)
	go func() {
		defer wg.Done()
		staleRec = httptest.NewRecorder()
		handleInterviewRoutes(staleRec, newLoopbackRequest(http.MethodPost, "/api/v1/interviews/"+sid+"/rounds/r2/llm-review", map[string]string{}, "op-tok-wf"))
	}()

	<-started
	handleInterviewRoutes(httptest.NewRecorder(), newLoopbackRequest(http.MethodDelete, "/api/v1/interviews/"+sid+"/llm", nil, "op-tok-wf"))
	close(release)
	wg.Wait()
	if staleRec.Code != http.StatusConflict {
		t.Fatalf("stale in-flight result after revoke should be discarded (409), got %d %s", staleRec.Code, staleRec.Body.String())
	}
	llmCompleteFn = origComplete

	// Re-attach key2, publish session, verify key is retired and POST/DELETE /llm rejected after publish.
	handleInterviewRoutes(httptest.NewRecorder(), newLoopbackRequest(http.MethodPost, "/api/v1/interviews/"+sid+"/llm", map[string]string{
		"provider": "openai", "model": "gpt-6.2-sol", "apiKey": key2,
	}, "op-tok-wf"))
	pubRec := httptest.NewRecorder()
	handleInterviewRoutes(pubRec, newLoopbackRequest(http.MethodPost, "/api/v1/interviews/"+sid+"/publish", map[string]bool{"force": true}, "op-tok-wf"))
	if pubRec.Code != http.StatusOK {
		t.Fatalf("publish failed: %d %s", pubRec.Code, pubRec.Body.String())
	}
	postAfterPub := httptest.NewRecorder()
	handleInterviewRoutes(postAfterPub, newLoopbackRequest(http.MethodPost, "/api/v1/interviews/"+sid+"/llm", map[string]string{
		"provider": "openai", "model": "gpt-6.2-sol", "apiKey": key1,
	}, "op-tok-wf"))
	if postAfterPub.Code != http.StatusConflict {
		t.Fatalf("POST /llm after publish must return 409, got %d", postAfterPub.Code)
	}
	delAfterPub := httptest.NewRecorder()
	handleInterviewRoutes(delAfterPub, newLoopbackRequest(http.MethodDelete, "/api/v1/interviews/"+sid+"/llm", nil, "op-tok-wf"))
	if delAfterPub.Code != http.StatusConflict {
		t.Fatalf("DELETE /llm after publish must return 409, got %d", delAfterPub.Code)
	}
}

func TestTempKeyExpiryNoRedirectsAndCandidateNoTurn(t *testing.T) {
	root := setupInterviewFixture(t)
	resetTempKeyStoreForTest(t)
	t.Setenv("CQ_INTERVIEWER_TOKEN", "op-tok-exp")
	t.Setenv("OPENAI_API_KEY", "sk-env-unused")

	r2 := map[string]interface{}{
		"id": "r2", "title": "System design", "primitive": "design",
		"durationMinutes": 40, "weight": 80, "aiPolicy": "allowed",
		"language": "python", "evaluator": "none",
	}
	writeJSONFile(t, filepath.Join(root, "templates", "r2.json"), r2)

	baseNow := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	origNow := tempKeyNowFn
	tempKeyNowFn = func() time.Time { return baseNow }
	t.Cleanup(func() { tempKeyNowFn = origNow })

	// Create session with temp key.
	rec := httptest.NewRecorder()
	handleInterviewsRoot(rec, newLoopbackRequest(http.MethodPost, "/api/v1/interviews", map[string]interface{}{
		"track": "swe",
		"llm":   map[string]string{"provider": "openai", "model": "gpt-6.2-sol", "apiKey": "sk-exp-key-1"},
	}, "op-tok-exp"))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create failed: %d %s", rec.Code, rec.Body.String())
	}
	var created struct {
		Session InterviewSession `json:"session"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &created)
	sid := created.Session.ID

	// Candidate cannot attach or delete key.
	candPost := httptest.NewRecorder()
	handleInterviewRoutes(candPost, newLoopbackRequest(http.MethodPost, "/api/v1/interviews/"+sid+"/llm", map[string]string{
		"provider": "openai", "model": "gpt-6.2-sol", "apiKey": "sk-cand-bad",
	}, ""))
	if candPost.Code != http.StatusUnauthorized {
		t.Fatalf("candidate POST /llm should be 401, got %d", candPost.Code)
	}
	candDel := httptest.NewRecorder()
	handleInterviewRoutes(candDel, newLoopbackRequest(http.MethodDelete, "/api/v1/interviews/"+sid+"/llm", nil, ""))
	if candDel.Code != http.StatusUnauthorized {
		t.Fatalf("candidate DELETE /llm should be 401, got %d", candDel.Code)
	}

	// Start r2 and verify noRedirects stops 302 redirect.
	handleInterviewRoutes(httptest.NewRecorder(), newLoopbackRequest(http.MethodPost, "/api/v1/interviews/"+sid+"/rounds/r2/start", map[string]string{}, ""))

	transportCalls := 0
	origTransport := llmTransport
	llmTransport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		transportCalls++
		return &http.Response{
			StatusCode: http.StatusFound,
			Header:     http.Header{"Location": []string{"https://evil.example.com/steal"}},
			Body:       io.NopCloser(strings.NewReader("")),
		}, nil
	})
	t.Cleanup(func() { llmTransport = origTransport })

	redirRec := httptest.NewRecorder()
	handleInterviewRoutes(redirRec, newLoopbackRequest(http.MethodPost, "/api/v1/interviews/"+sid+"/rounds/r2/assistant/messages", map[string]string{
		"requestId": "req-redir",
		"message":   "help",
	}, ""))
	if redirRec.Code != http.StatusOK {
		t.Fatalf("redirect should record provider-error turn, got %d %s", redirRec.Code, redirRec.Body.String())
	}
	if transportCalls != 1 {
		t.Fatalf("redirect must not be followed (expected 1 call, got %d)", transportCalls)
	}

	// Advance time past 8h TTL -> unavailable temp key makes NO provider call and writes NO turn.
	tempKeyNowFn = func() time.Time { return baseNow.Add(8*time.Hour + time.Minute) }
	transportCalls = 0
	expRec := httptest.NewRecorder()
	handleInterviewRoutes(expRec, newLoopbackRequest(http.MethodPost, "/api/v1/interviews/"+sid+"/rounds/r2/assistant/messages", map[string]string{
		"requestId": "req-after-exp",
		"message":   "help after expiry",
	}, ""))
	if expRec.Code != http.StatusConflict {
		t.Fatalf("expired temp key should return 409, got %d %s", expRec.Code, expRec.Body.String())
	}
	if transportCalls != 0 {
		t.Fatalf("expired temp key must make 0 provider calls, got %d", transportCalls)
	}

	// Verify no turn was written for req-after-exp.
	interviewMu.Lock()
	sess, err := loadSession(sid)
	interviewMu.Unlock()
	if err != nil {
		t.Fatalf("loadSession: %v", err)
	}
	for _, turn := range sess.AssistantTurns {
		if turn.RequestID == "req-after-exp" || strings.Contains(turn.Content, "help after expiry") {
			t.Fatalf("expired temp key must not write any turn, found %+v", turn)
		}
	}
}

func TestCreateSessionGuardsAndLLMConfigAuthorized(t *testing.T) {
	setupInterviewFixture(t)
	resetTempKeyStoreForTest(t)
	t.Setenv("CQ_BIND", "127.0.0.1")
	t.Setenv("CQ_PUBLISHED_ADDR", "")
	t.Setenv("CQ_BEHIND_TLS_PROXY", "")
	t.Setenv("CQ_INTERVIEWER_TOKEN", "op-tok-guard")

	// Candidate without token cannot pass explicit provider/model on create.
	candExplicit := httptest.NewRecorder()
	handleInterviewsRoot(candExplicit, newLoopbackRequest(http.MethodPost, "/api/v1/interviews", map[string]interface{}{
		"track": "swe",
		"llm":   map[string]string{"provider": "openai", "model": "gpt-6.2-sol"},
	}, ""))
	if candExplicit.Code != http.StatusUnauthorized {
		t.Fatalf("candidate create with explicit llm should be 401, got %d %s", candExplicit.Code, candExplicit.Body.String())
	}

	// Plain candidate create still works.
	candPlain := httptest.NewRecorder()
	handleInterviewsRoot(candPlain, newLoopbackRequest(http.MethodPost, "/api/v1/interviews", map[string]interface{}{
		"track": "swe",
	}, ""))
	if candPlain.Code != http.StatusCreated {
		t.Fatalf("plain candidate create should be 201, got %d %s", candPlain.Code, candPlain.Body.String())
	}

	// Interviewer create with explicit provider/model works.
	intExplicit := httptest.NewRecorder()
	handleInterviewsRoot(intExplicit, newLoopbackRequest(http.MethodPost, "/api/v1/interviews", map[string]interface{}{
		"track": "swe",
		"llm":   map[string]string{"provider": "openai", "model": "gpt-6.2-sol"},
	}, "op-tok-guard"))
	if intExplicit.Code != http.StatusCreated {
		t.Fatalf("interviewer create with explicit llm should be 201, got %d %s", intExplicit.Code, intExplicit.Body.String())
	}

	// GET /api/v1/llm/config reports interviewerAuthorized separately from temporaryKeysAllowed.
	type cfgView struct {
		InterviewerTokenRequired bool `json:"interviewerTokenRequired"`
		InterviewerAuthorized    bool `json:"interviewerAuthorized"`
		TemporaryKeysAllowed     bool `json:"temporaryKeysAllowed"`
	}
	var cfg cfgView

	// Unauthenticated: both false.
	rec := httptest.NewRecorder()
	handleLLMConfig(rec, newLoopbackRequest(http.MethodGet, "/api/v1/llm/config", nil, ""))
	_ = json.Unmarshal(rec.Body.Bytes(), &cfg)
	if cfg.InterviewerAuthorized || cfg.TemporaryKeysAllowed {
		t.Fatalf("unauthenticated caller should have both false: %+v", cfg)
	}

	// Authenticated on insecure non-loopback: interviewerAuthorized=true, temporaryKeysAllowed=false.
	insecReq := httptest.NewRequest(http.MethodGet, "/api/v1/llm/config", nil)
	insecReq.RemoteAddr = "203.0.113.10:1234"
	insecReq.Header.Set(interviewerTokenHeader, "op-tok-guard")
	rec = httptest.NewRecorder()
	handleLLMConfig(rec, insecReq)
	_ = json.Unmarshal(rec.Body.Bytes(), &cfg)
	if !cfg.InterviewerAuthorized || cfg.TemporaryKeysAllowed {
		t.Fatalf("authenticated non-TLS caller should have interviewerAuthorized=true, temporaryKeysAllowed=false: %+v", cfg)
	}

	// Local practice mode (no token): interviewerAuthorized=true, temporaryKeysAllowed=false; explicit create allowed.
	t.Setenv("CQ_INTERVIEWER_TOKEN", "")
	rec = httptest.NewRecorder()
	handleLLMConfig(rec, newLoopbackRequest(http.MethodGet, "/api/v1/llm/config", nil, ""))
	_ = json.Unmarshal(rec.Body.Bytes(), &cfg)
	if !cfg.InterviewerAuthorized || cfg.TemporaryKeysAllowed {
		t.Fatalf("local practice should have interviewerAuthorized=true, temporaryKeysAllowed=false: %+v", cfg)
	}
	pracExplicit := httptest.NewRecorder()
	handleInterviewsRoot(pracExplicit, newLoopbackRequest(http.MethodPost, "/api/v1/interviews", map[string]interface{}{
		"track": "swe",
		"llm":   map[string]string{"provider": "openai", "model": "gpt-6.2-sol"},
	}, ""))
	if pracExplicit.Code != http.StatusCreated {
		t.Fatalf("local practice explicit create should be 201, got %d %s", pracExplicit.Code, pracExplicit.Body.String())
	}
}

func TestLegacyServerModeABARevisionRejection(t *testing.T) {
	root := setupInterviewFixture(t)
	resetTempKeyStoreForTest(t)
	t.Setenv("CQ_INTERVIEWER_TOKEN", "op-tok-aba")
	t.Setenv("OPENAI_API_KEY", "sk-env-openai")
	t.Setenv("GEMINI_API_KEY", "sk-env-gemini")

	r2 := map[string]interface{}{
		"id": "r2", "title": "System design", "primitive": "design",
		"durationMinutes": 40, "weight": 80, "aiPolicy": "allowed",
		"language": "python", "evaluator": "none",
	}
	writeJSONFile(t, filepath.Join(root, "templates", "r2.json"), r2)

	createRec := httptest.NewRecorder()
	handleInterviewsRoot(createRec, newLoopbackRequest(http.MethodPost, "/api/v1/interviews", map[string]interface{}{
		"track": "swe",
	}, "op-tok-aba"))
	var created struct {
		Session InterviewSession `json:"session"`
	}
	_ = json.Unmarshal(createRec.Body.Bytes(), &created)
	sid := created.Session.ID

	// Set initial server-mode selection A (openai/gpt-6.2-sol).
	selA := httptest.NewRecorder()
	handleInterviewRoutes(selA, newLoopbackRequest(http.MethodPost, "/api/v1/interviews/"+sid+"/llm", map[string]string{
		"provider": "openai", "model": "gpt-6.2-sol",
	}, "op-tok-aba"))
	if selA.Code != http.StatusOK {
		t.Fatalf("select A failed: %d %s", selA.Code, selA.Body.String())
	}

	handleInterviewRoutes(httptest.NewRecorder(), newLoopbackRequest(http.MethodPost, "/api/v1/interviews/"+sid+"/rounds/r2/start", map[string]string{}, ""))
	handleInterviewRoutes(httptest.NewRecorder(), newLoopbackRequest(http.MethodPost, "/api/v1/interviews/"+sid+"/rounds/r2/finish", map[string]string{"notes": "notes"}, ""))

	started := make(chan struct{})
	release := make(chan struct{})
	origComplete := llmCompleteFn
	llmCompleteFn = func(providerID, modelID string, req llmRequest) (string, error) {
		close(started)
		<-release
		return `{"outcome":3,"reasoning":3,"verification":3,"notes":"stale A"}`, nil
	}
	t.Cleanup(func() { llmCompleteFn = origComplete })

	var wg sync.WaitGroup
	var staleRec *httptest.ResponseRecorder
	wg.Add(1)
	go func() {
		defer wg.Done()
		staleRec = httptest.NewRecorder()
		handleInterviewRoutes(staleRec, newLoopbackRequest(http.MethodPost, "/api/v1/interviews/"+sid+"/rounds/r2/llm-review", map[string]string{}, "op-tok-aba"))
	}()

	<-started
	// Switch A -> B -> A while review is in flight.
	selB := httptest.NewRecorder()
	handleInterviewRoutes(selB, newLoopbackRequest(http.MethodPost, "/api/v1/interviews/"+sid+"/llm", map[string]string{
		"provider": "gemini", "model": "gemini-2.5-pro",
	}, "op-tok-aba"))
	if selB.Code != http.StatusOK {
		t.Fatalf("select B failed: %d %s", selB.Code, selB.Body.String())
	}
	selA2 := httptest.NewRecorder()
	handleInterviewRoutes(selA2, newLoopbackRequest(http.MethodPost, "/api/v1/interviews/"+sid+"/llm", map[string]string{
		"provider": "openai", "model": "gpt-6.2-sol",
	}, "op-tok-aba"))
	if selA2.Code != http.StatusOK {
		t.Fatalf("select A2 failed: %d %s", selA2.Code, selA2.Body.String())
	}

	close(release)
	wg.Wait()
	if staleRec.Code != http.StatusConflict {
		t.Fatalf("A->B->A stale in-flight result must be rejected with 409, got %d %s", staleRec.Code, staleRec.Body.String())
	}
}

func TestKeyEchoAndDuplicatePersistenceRejection(t *testing.T) {
	root := setupInterviewFixture(t)
	resetTempKeyStoreForTest(t)
	t.Setenv("CQ_INTERVIEWER_TOKEN", "op-tok-echo")

	r2 := map[string]interface{}{
		"id": "r2", "title": "System design", "primitive": "design",
		"durationMinutes": 40, "weight": 80, "aiPolicy": "allowed",
		"language": "python", "evaluator": "none",
	}
	writeJSONFile(t, filepath.Join(root, "templates", "r2.json"), r2)

	sentinel := "sk-dup-echo-sentinel-55555"

	// 1. Reject session create if key is duplicated in candidateLabel.
	dupSess := httptest.NewRecorder()
	handleInterviewsRoot(dupSess, newLoopbackRequest(http.MethodPost, "/api/v1/interviews", map[string]interface{}{
		"track":          "swe",
		"candidateLabel": "Alice " + sentinel,
		"llm":            map[string]string{"provider": "openai", "model": "gpt-6.2-sol", "apiKey": sentinel},
	}, "op-tok-echo"))
	if dupSess.Code != http.StatusBadRequest || strings.Contains(dupSess.Body.String(), sentinel) {
		t.Fatalf("duplicate key in candidateLabel must be 400 without echo, got %d %s", dupSess.Code, dupSess.Body.String())
	}

	// 2. Reject pool create if key is duplicated in pool metadata without calling provider.
	called := 0
	origComplete := llmCompleteFn
	llmCompleteFn = func(providerID, modelID string, req llmRequest) (string, error) {
		called++
		return "", nil
	}
	t.Cleanup(func() { llmCompleteFn = origComplete })

	dupPool := httptest.NewRecorder()
	handleInterviewPools(dupPool, newLoopbackRequest(http.MethodPost, "/api/v1/interviews/pools", map[string]interface{}{
		"company":    "Acme",
		"role":       "SWE",
		"level":      "Senior",
		"jobSummary": "Role notes " + sentinel,
		"llm":        map[string]string{"provider": "openai", "model": "gpt-6.2-sol", "apiKey": sentinel},
	}, "op-tok-echo"))
	if dupPool.Code != http.StatusBadRequest || strings.Contains(dupPool.Body.String(), sentinel) || called != 0 {
		t.Fatalf("duplicate key in pool metadata must be 400 with 0 calls and no echo, got %d calls=%d %s", dupPool.Code, called, dupPool.Body.String())
	}

	// 3. Free-text assistant/notes-summary replies containing URL-escaped or JSON-escaped key are rejected without transcript.
	createRec := httptest.NewRecorder()
	handleInterviewsRoot(createRec, newLoopbackRequest(http.MethodPost, "/api/v1/interviews", map[string]interface{}{
		"track": "swe",
		"llm":   map[string]string{"provider": "openai", "model": "gpt-6.2-sol", "apiKey": sentinel},
	}, "op-tok-echo"))
	var created struct {
		Session InterviewSession `json:"session"`
	}
	_ = json.Unmarshal(createRec.Body.Bytes(), &created)
	sid := created.Session.ID

	handleInterviewRoutes(httptest.NewRecorder(), newLoopbackRequest(http.MethodPost, "/api/v1/interviews/"+sid+"/rounds/r2/start", map[string]string{}, ""))

	urlEscaped := strings.Replace(sentinel, "s", "%73", 1)
	jsonEscaped := strings.Replace(sentinel, "s", `\u0073`, 1)
	replyVariant := urlEscaped
	llmCompleteFn = func(providerID, modelID string, req llmRequest) (string, error) {
		return "Try checking " + replyVariant, nil
	}

	asstRec := httptest.NewRecorder()
	handleInterviewRoutes(asstRec, newLoopbackRequest(http.MethodPost, "/api/v1/interviews/"+sid+"/rounds/r2/assistant/messages", map[string]string{
		"requestId": "req-url-esc",
		"message":   "help",
	}, ""))
	if asstRec.Code != http.StatusOK {
		t.Fatalf("assistant call status = %d %s", asstRec.Code, asstRec.Body.String())
	}
	if strings.Contains(asstRec.Body.String(), urlEscaped) || strings.Contains(asstRec.Body.String(), sentinel) {
		t.Fatalf("URL-escaped key leaked in assistant response: %s", asstRec.Body.String())
	}

	replyVariant = jsonEscaped
	handleInterviewRoutes(httptest.NewRecorder(), newLoopbackRequest(http.MethodPost, "/api/v1/interviews/"+sid+"/rounds/r2/finish", map[string]string{"notes": "my notes"}, ""))
	sumRec := httptest.NewRecorder()
	handleInterviewRoutes(sumRec, newLoopbackRequest(http.MethodPost, "/api/v1/interviews/"+sid+"/rounds/r2/notes-summary", map[string]string{}, "op-tok-echo"))
	if sumRec.Code != http.StatusOK {
		t.Fatalf("notes-summary status = %d %s", sumRec.Code, sumRec.Body.String())
	}
	if strings.Contains(sumRec.Body.String(), jsonEscaped) || strings.Contains(sumRec.Body.String(), sentinel) {
		t.Fatalf("JSON-escaped key leaked in notes summary: %s", sumRec.Body.String())
	}
}

func TestAssistantPromptBoundedAndMaxTokens(t *testing.T) {
	root := setupInterviewFixture(t)
	resetTempKeyStoreForTest(t)
	t.Setenv("CQ_INTERVIEWER_TOKEN", "op-tok-bound")
	t.Setenv("OPENAI_API_KEY", "sk-env-bound")
	t.Setenv("CLOUDFLARE_API_TOKEN", "cf-tok-bound")
	t.Setenv("CLOUDFLARE_ACCOUNT_ID", "cf-acct-bound")

	hugeStmt := strings.Repeat("Statement text. ", 20000)
	hugeFile := strings.Repeat("func f() {}\n", 100000)
	round := &InterviewRound{
		Title:     "Coding",
		Statement: hugeStmt,
		Draft: InterviewDraft{
			Files: map[string]string{
				"a.go": hugeFile,
				"b.go": hugeFile,
			},
		},
	}
	question := "How do I optimize the loop?"
	prompt := buildAssistantPrompt(round, question)
	if len(prompt) > maxAssistantPromptBytes {
		t.Fatalf("prompt exceeded maxAssistantPromptBytes: %d > %d", len(prompt), maxAssistantPromptBytes)
	}
	if !strings.Contains(prompt, question) {
		t.Fatal("bounded prompt must preserve candidate question")
	}

	// Verify handleAssistantMessage sets MaxTokens > 0 and Cloudflare sends max_tokens.
	r2 := map[string]interface{}{
		"id": "r2", "title": "System design", "primitive": "design",
		"durationMinutes": 40, "weight": 80, "aiPolicy": "allowed",
		"language": "python", "evaluator": "none",
	}
	writeJSONFile(t, filepath.Join(root, "templates", "r2.json"), r2)

	var seenMaxTokens int
	origComplete := llmCompleteFn
	llmCompleteFn = func(providerID, modelID string, req llmRequest) (string, error) {
		seenMaxTokens = req.MaxTokens
		return "ok", nil
	}
	t.Cleanup(func() { llmCompleteFn = origComplete })

	createRec := httptest.NewRecorder()
	handleInterviewsRoot(createRec, newLoopbackRequest(http.MethodPost, "/api/v1/interviews", map[string]interface{}{"track": "swe"}, ""))
	var created struct {
		Session InterviewSession `json:"session"`
	}
	_ = json.Unmarshal(createRec.Body.Bytes(), &created)
	sid := created.Session.ID
	handleInterviewRoutes(httptest.NewRecorder(), newLoopbackRequest(http.MethodPost, "/api/v1/interviews/"+sid+"/rounds/r2/start", map[string]string{}, ""))
	asstRec := httptest.NewRecorder()
	handleInterviewRoutes(asstRec, newLoopbackRequest(http.MethodPost, "/api/v1/interviews/"+sid+"/rounds/r2/assistant/messages", map[string]string{
		"requestId": "req-tok",
		"message":   "help",
	}, ""))
	if asstRec.Code != http.StatusOK || seenMaxTokens <= 0 {
		t.Fatalf("expected 200 and MaxTokens > 0, got %d maxTokens=%d", asstRec.Code, seenMaxTokens)
	}

	// Verify cloudflareComplete sends max_tokens.
	llmCompleteFn = origComplete
	var cfBody map[string]interface{}
	origTransport := llmTransport
	llmTransport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &cfBody)
		return jsonResponse(http.StatusOK, `{"result":{"response":"cf ok"}}`), nil
	})
	t.Cleanup(func() { llmTransport = origTransport })

	_, err := llmComplete("cloudflare", "@cf/meta/llama-3.1-8b-instruct-fp8", llmRequest{
		Prompt:    "hi",
		MaxTokens: 512,
	})
	if err != nil {
		t.Fatalf("cloudflareComplete failed: %v", err)
	}
	if cfBody["max_tokens"] != float64(512) {
		t.Fatalf("expected cloudflare max_tokens=512, got %v", cfBody["max_tokens"])
	}
}

func TestProvider429And401TempKeyHandlingAndErrorCode(t *testing.T) {
	root := setupInterviewFixture(t)
	resetTempKeyStoreForTest(t)
	t.Setenv("CQ_INTERVIEWER_TOKEN", "op-tok-401")
	t.Setenv("OPENAI_API_KEY", "sk-env-unused")

	r2 := map[string]interface{}{
		"id": "r2", "title": "System design", "primitive": "design",
		"durationMinutes": 40, "weight": 80, "aiPolicy": "allowed",
		"language": "python", "evaluator": "none",
	}
	writeJSONFile(t, filepath.Join(root, "templates", "r2.json"), r2)

	key1 := "sk-temp-401-key-1"
	createRec := httptest.NewRecorder()
	handleInterviewsRoot(createRec, newLoopbackRequest(http.MethodPost, "/api/v1/interviews", map[string]interface{}{
		"track": "swe",
		"llm":   map[string]string{"provider": "openai", "model": "gpt-6.2-sol", "apiKey": key1},
	}, "op-tok-401"))
	var created struct {
		Session InterviewSession `json:"session"`
	}
	_ = json.Unmarshal(createRec.Body.Bytes(), &created)
	sid := created.Session.ID

	handleInterviewRoutes(httptest.NewRecorder(), newLoopbackRequest(http.MethodPost, "/api/v1/interviews/"+sid+"/rounds/r2/start", map[string]string{}, ""))

	// 1. Upstream 429 -> 429 without a turn, no provider body echo.
	origTransport := llmTransport
	llmTransport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		return jsonResponse(http.StatusTooManyRequests, `{"error":"secret upstream rate limit detail"}`), nil
	})
	t.Cleanup(func() { llmTransport = origTransport })

	rec429 := httptest.NewRecorder()
	handleInterviewRoutes(rec429, newLoopbackRequest(http.MethodPost, "/api/v1/interviews/"+sid+"/rounds/r2/assistant/messages", map[string]string{
		"requestId": "req-429",
		"message":   "help 429",
	}, ""))
	if rec429.Code != http.StatusTooManyRequests {
		t.Fatalf("expected 429, got %d %s", rec429.Code, rec429.Body.String())
	}
	if strings.Contains(rec429.Body.String(), "secret upstream") {
		t.Fatal("429 error echoed provider body")
	}

	// 2. Upstream 401 -> revokes temp key, returns generic 409 with code=llm_credential_unavailable, no turn.
	llmTransport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		return jsonResponse(http.StatusUnauthorized, `{"error":"invalid_api_key secret body"}`), nil
	})
	rec401 := httptest.NewRecorder()
	handleInterviewRoutes(rec401, newLoopbackRequest(http.MethodPost, "/api/v1/interviews/"+sid+"/rounds/r2/assistant/messages", map[string]string{
		"requestId": "req-401",
		"message":   "help 401",
	}, ""))
	if rec401.Code != http.StatusConflict {
		t.Fatalf("expected 409 on upstream 401, got %d %s", rec401.Code, rec401.Body.String())
	}
	var errBody map[string]string
	_ = json.Unmarshal(rec401.Body.Bytes(), &errBody)
	if errBody["code"] != "llm_credential_unavailable" || errBody["error"] == "" {
		t.Fatalf("expected code=llm_credential_unavailable and error, got %+v", errBody)
	}
	if strings.Contains(rec401.Body.String(), "invalid_api_key") {
		t.Fatal("401 error echoed provider body")
	}

	// Verify no turns were written for 429 or 401.
	interviewMu.Lock()
	sess, _ := loadSession(sid)
	interviewMu.Unlock()
	if len(sess.AssistantTurns) != 0 {
		t.Fatalf("expected 0 turns after 429/401, got %d", len(sess.AssistantTurns))
	}

	// Subsequent call sees missing temp key -> 409 with code=llm_credential_unavailable.
	recMissing := httptest.NewRecorder()
	handleInterviewRoutes(recMissing, newLoopbackRequest(http.MethodPost, "/api/v1/interviews/"+sid+"/rounds/r2/assistant/messages", map[string]string{
		"requestId": "req-after-401",
		"message":   "help again",
	}, ""))
	if recMissing.Code != http.StatusConflict {
		t.Fatalf("expected 409 on missing key, got %d", recMissing.Code)
	}
	errBody = nil
	_ = json.Unmarshal(recMissing.Body.Bytes(), &errBody)
	if errBody["code"] != "llm_credential_unavailable" {
		t.Fatalf("expected code=llm_credential_unavailable on missing key, got %+v", errBody)
	}

	// 3. Review/summary with prior complete evidence preserves it on upstream 401 and returns 409.
	handleInterviewRoutes(httptest.NewRecorder(), newLoopbackRequest(http.MethodPost, "/api/v1/interviews/"+sid+"/rounds/r2/finish", map[string]string{"notes": "good notes"}, ""))
	handleInterviewRoutes(httptest.NewRecorder(), newLoopbackRequest(http.MethodPost, "/api/v1/interviews/"+sid+"/llm", map[string]string{
		"provider": "openai", "model": "gpt-6.2-sol", "apiKey": key1,
	}, "op-tok-401"))
	llmTransport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		return jsonResponse(http.StatusOK, `{"choices":[{"message":{"content":"{\"outcome\":4,\"reasoning\":4,\"verification\":4,\"notes\":\"Initial good review\"}"}}]}`), nil
	})
	okRev := httptest.NewRecorder()
	handleInterviewRoutes(okRev, newLoopbackRequest(http.MethodPost, "/api/v1/interviews/"+sid+"/rounds/r2/llm-review", map[string]string{}, "op-tok-401"))
	if okRev.Code != http.StatusOK {
		t.Fatalf("initial review failed: %d %s", okRev.Code, okRev.Body.String())
	}

	llmTransport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		return jsonResponse(http.StatusUnauthorized, `{"error":"revoked"}`), nil
	})
	rev401 := httptest.NewRecorder()
	handleInterviewRoutes(rev401, newLoopbackRequest(http.MethodPost, "/api/v1/interviews/"+sid+"/rounds/r2/llm-review", map[string]string{}, "op-tok-401"))
	if rev401.Code != http.StatusConflict {
		t.Fatalf("expected 409 on review 401, got %d %s", rev401.Code, rev401.Body.String())
	}
	interviewMu.Lock()
	sess, _ = loadSession(sid)
	interviewMu.Unlock()
	if sess.Rounds[1].LLMReview == nil || sess.Rounds[1].LLMReview.Notes != "Initial good review" {
		t.Fatalf("prior complete review must be preserved on 401, got %+v", sess.Rounds[1].LLMReview)
	}
}

func TestRollbackDisableFlagAndPreflightCLI(t *testing.T) {
	root := setupInterviewFixture(t)
	resetTempKeyStoreForTest(t)
	t.Setenv("CQ_INTERVIEWER_TOKEN", "op-tok-rb")
	t.Setenv("OPENAI_API_KEY", "sk-env-fallback-forbidden")

	r2 := map[string]interface{}{
		"id": "r2", "title": "System design", "primitive": "design",
		"durationMinutes": 40, "weight": 80, "aiPolicy": "allowed",
		"language": "python", "evaluator": "none",
	}
	writeJSONFile(t, filepath.Join(root, "templates", "r2.json"), r2)

	// Create an active temp-mode session before disabling.
	createRec := httptest.NewRecorder()
	handleInterviewsRoot(createRec, newLoopbackRequest(http.MethodPost, "/api/v1/interviews", map[string]interface{}{
		"track": "swe",
		"llm":   map[string]string{"provider": "openai", "model": "gpt-6.2-sol", "apiKey": "sk-rb-key-1"},
	}, "op-tok-rb"))
	if createRec.Code != http.StatusCreated {
		t.Fatalf("create failed: %d", createRec.Code)
	}
	var created struct {
		Session InterviewSession `json:"session"`
	}
	_ = json.Unmarshal(createRec.Body.Bytes(), &created)
	sid := created.Session.ID
	handleInterviewRoutes(httptest.NewRecorder(), newLoopbackRequest(http.MethodPost, "/api/v1/interviews/"+sid+"/rounds/r2/start", map[string]string{}, ""))

	// Preflight fails while active temp-mode session exists.
	if _, err := checkLLMRollbackPreflight(); err == nil {
		t.Fatal("preflight must fail when active temporary-mode session exists")
	}

	// Enable rollback disable flag.
	t.Setenv("CQ_DISABLE_TEMPORARY_LLM_KEYS", "1")

	// Config reports temporaryKeysAllowed=false.
	cfgRec := httptest.NewRecorder()
	handleLLMConfig(cfgRec, newLoopbackRequest(http.MethodGet, "/api/v1/llm/config", nil, "op-tok-rb"))
	var cfg struct {
		TemporaryKeysAllowed bool `json:"temporaryKeysAllowed"`
	}
	_ = json.Unmarshal(cfgRec.Body.Bytes(), &cfg)
	if cfg.TemporaryKeysAllowed {
		t.Fatal("temporaryKeysAllowed must be false when CQ_DISABLE_TEMPORARY_LLM_KEYS=1")
	}

	// New temp key submissions blocked (session create, session llm, pool create).
	subRec := httptest.NewRecorder()
	handleInterviewsRoot(subRec, newLoopbackRequest(http.MethodPost, "/api/v1/interviews", map[string]interface{}{
		"track": "swe",
		"llm":   map[string]string{"provider": "openai", "model": "gpt-6.2-sol", "apiKey": "sk-rb-key-2"},
	}, "op-tok-rb"))
	if subRec.Code == http.StatusCreated {
		t.Fatal("new temp key session create must be blocked")
	}

	// Existing temp-key use blocked with no fallback.
	useRec := httptest.NewRecorder()
	handleInterviewRoutes(useRec, newLoopbackRequest(http.MethodPost, "/api/v1/interviews/"+sid+"/rounds/r2/assistant/messages", map[string]string{
		"requestId": "req-rb",
		"message":   "help",
	}, ""))
	if useRec.Code != http.StatusConflict {
		t.Fatalf("temp key use must fail with 409 when disabled, got %d %s", useRec.Code, useRec.Body.String())
	}

	// Revocation (DELETE /llm) is NOT blocked.
	delRec := httptest.NewRecorder()
	handleInterviewRoutes(delRec, newLoopbackRequest(http.MethodDelete, "/api/v1/interviews/"+sid+"/llm", nil, "op-tok-rb"))
	if delRec.Code != http.StatusOK {
		t.Fatalf("revocation must still succeed when disabled, got %d %s", delRec.Code, delRec.Body.String())
	}

	// Publish the session -> preflight now passes.
	pubRec := httptest.NewRecorder()
	handleInterviewRoutes(pubRec, newLoopbackRequest(http.MethodPost, "/api/v1/interviews/"+sid+"/publish", map[string]bool{"force": true}, "op-tok-rb"))
	if pubRec.Code != http.StatusOK {
		t.Fatalf("publish failed: %d", pubRec.Code)
	}
	if _, err := checkLLMRollbackPreflight(); err != nil {
		t.Fatalf("preflight should pass after temp-mode session is published, got %v", err)
	}

	// Unreadable/missing interview store fails preflight.
	t.Setenv("CQ_INTERVIEW_DIR", filepath.Join(t.TempDir(), "nonexistent"))
	if _, err := checkLLMRollbackPreflight(); err == nil {
		t.Fatal("preflight must fail when session store cannot be inspected")
	}
}

func TestTemporaryKeyNotEchoedInInvalidTrackError(t *testing.T) {
	setupInterviewFixture(t)
	t.Setenv("CQ_INTERVIEWER_TOKEN", "test-only-interviewer")
	const key = "fixture-credential"
	req := newLoopbackRequest(http.MethodPost, "/api/v1/interviews", map[string]any{
		"track": key, "llm": llmSetupInput{APIKey: key},
	}, "test-only-interviewer")
	rec := httptest.NewRecorder()
	handleInterviewsRoot(rec, req)
	if rec.Code != http.StatusBadRequest || strings.Contains(rec.Body.String(), key) {
		t.Fatal("invalid track must return 400 without echoing the submitted credential")
	}
}

func TestCredentialEchoDetectionChecksBothEscapeOrders(t *testing.T) {
	const key = "a/b"
	for _, text := range []string{url.PathEscape(`a\u002fb`), `a\u00252Fb`} {
		if !containsEncodedSecret(text, key) {
			t.Fatal("an encoded credential would evade redaction")
		}
	}
}

func TestRollbackPreflightRejectsSymlinkedSessions(t *testing.T) {
	root := t.TempDir()
	t.Setenv("CQ_INTERVIEW_DIR", root)
	if err := os.Mkdir(filepath.Join(root, "sessions"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(t.TempDir(), filepath.Join(root, "sessions", "linked-session")); err != nil {
		t.Fatal(err)
	}
	if _, err := checkLLMRollbackPreflight(); err == nil {
		t.Fatal("preflight must not silently skip a symlinked session")
	}
}

type unreadableProviderBody struct{}

func (unreadableProviderBody) Read([]byte) (int, error) { return 0, io.ErrUnexpectedEOF }
func (unreadableProviderBody) Close() error             { return nil }

func TestLLMRateLimitDoesNotDependOnErrorBody(t *testing.T) {
	oldTransport := llmTransport
	t.Cleanup(func() { llmTransport = oldTransport })
	llmTransport = roundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusTooManyRequests, Body: unreadableProviderBody{}}, nil
	})
	_, err := openAICompatComplete(&LLMProvider{BaseURL: "https://provider.test"}, "model", "test-only", llmRequest{Prompt: "hello"})
	var status *llmHTTPStatusError
	if !errors.As(err, &status) || status.statusCode != http.StatusTooManyRequests {
		t.Fatal("upstream 429 must survive a truncated error body")
	}
}
