package main

// One provider layer for every AI feature: the candidate assistant, the LLM interviewer
// review, note summarisation and question generation all go through llmComplete, so a
// session has exactly one provider and model.
//
// Shapes here are taken from provider documentation, not guessed:
//   Gemini        POST {base}/chat/completions on Google's OpenAI-compatible endpoint,
//                 bearer auth, so the key travels in a header and never in a URL
//   OpenAI        POST {base}/chat/completions, bearer auth
//   OpenRouter    same as OpenAI, base https://openrouter.ai/api/v1
//   Workers AI    POST /accounts/{id}/ai/run/{model}, bearer auth, reply at result.response
//
// Anthropic is deliberately absent: its OpenAI-compatible surface is not verified here, and
// an unverified integration is worse than a missing one.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
)

// LLMModel is one selectable model. IDs must match the provider's own identifier exactly.
type LLMModel struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

// LLMProvider is one selectable provider. KeyEnv names the environment variable holding
// the credential; the value is never read into a response.
type LLMProvider struct {
	ID      string     `json:"id"`
	Label   string     `json:"label"`
	Kind    string     `json:"-"`
	BaseURL string     `json:"-"`
	KeyEnv  string     `json:"-"`
	Models  []LLMModel `json:"models"`
}

// llmProviders is the allowlist. A provider or model that is not here cannot be selected,
// which keeps a request from steering inference at an arbitrary endpoint.
var llmProviders = []LLMProvider{
	{
		// Google documents an OpenAI-compatible endpoint at this base with bearer auth.
		// Using it keeps the key out of request URLs, which the native SDK put there.
		ID:      "gemini",
		Label:   "Google AI Studio",
		Kind:    "openai",
		BaseURL: "https://generativelanguage.googleapis.com/v1beta/openai",
		KeyEnv:  "GEMINI_API_KEY",
		Models: []LLMModel{
			{ID: "gemini-3.6-flash", Label: "Gemini 3.6 Flash"},
			{ID: "gemini-3.8-flash", Label: "Gemini 3.8 Flash"},
			{ID: "gemini-4-argon", Label: "Gemini 4 Argon"},
			{ID: "gemini-2.5-pro", Label: "Gemini 2.5 Pro"},
		},
	},
	{
		ID:      "openai",
		Label:   "OpenAI",
		Kind:    "openai",
		BaseURL: "https://api.openai.com/v1",
		KeyEnv:  "OPENAI_API_KEY",
		Models: []LLMModel{
			{ID: "gpt-6.2-sol", Label: "GPT-6.2 Sol"},
			{ID: "gpt-6-luna", Label: "GPT-6 Luna"},
			{ID: "gpt-6.2-astra", Label: "GPT-6.2 Astra"},
		},
	},
	{
		ID:      "openrouter",
		Label:   "OpenRouter",
		Kind:    "openai",
		BaseURL: "https://openrouter.ai/api/v1",
		KeyEnv:  "OPENROUTER_API_KEY",
		Models: []LLMModel{
			{ID: "google/gemini-4-argon", Label: "Gemini 4 Argon"},
			{ID: "anthropic/claude-sonnet-4.5", Label: "Claude Sonnet 4.5"},
			{ID: "anthropic/claude-opus-5", Label: "Claude Opus 5"},
		},
	},
	{
		ID:      "cloudflare",
		Label:   "Cloudflare Workers AI",
		Kind:    "cloudflare",
		BaseURL: "https://api.cloudflare.com/client/v4/accounts",
		KeyEnv:  "CLOUDFLARE_API_TOKEN",
		Models: []LLMModel{
			{ID: "@cf/meta/llama-3.3-70b-instruct-fp8-fast", Label: "Llama 3.3 70B (fast)"},
			{ID: "@cf/qwen/qwen3.8-27b", Label: "Qwen 3.8 27B"},
			{ID: "@cf/meta/llama-3.1-8b-instruct-fp8", Label: "Llama 3.1 8B"},
		},
	},
}

func findProvider(id string) *LLMProvider {
	for i := range llmProviders {
		if llmProviders[i].ID == id {
			return &llmProviders[i]
		}
	}
	return nil
}

func (p *LLMProvider) hasModel(id string) bool {
	for _, m := range p.Models {
		if m.ID == id {
			return true
		}
	}
	return false
}

// providerConfigured reports whether the credentials this provider needs are present. It
// returns a boolean only: a key value must never reach a response.
func providerConfigured(p *LLMProvider) bool {
	if os.Getenv(p.KeyEnv) == "" {
		return false
	}
	if p.Kind == "cloudflare" && os.Getenv("CLOUDFLARE_ACCOUNT_ID") == "" {
		return false
	}
	return true
}

// defaultLLMSelection resolves the operator default. An unknown provider or model in the
// environment falls back to the first allowlisted choice rather than failing at call time.
func defaultLLMSelection() (string, string) {
	providerID := getEnv("LLM_PROVIDER", getEnv("DEFAULT_AI_PROVIDER", "gemini"))
	provider := findProvider(providerID)
	if provider == nil {
		provider = findProvider("gemini")
	}
	modelID := getEnv("LLM_MODEL", "")
	if modelID == "" || !provider.hasModel(modelID) {
		modelID = provider.Models[0].ID
	}
	return provider.ID, modelID
}

// selectionForSession prefers the session override, then the operator default.
func selectionForSession(s *InterviewSession) (string, string) {
	providerID, modelID := defaultLLMSelection()
	if s == nil {
		return providerID, modelID
	}
	if s.LLMProvider != "" {
		providerID = s.LLMProvider
	}
	if s.LLMModel != "" {
		modelID = s.LLMModel
	}
	// A stale override must not survive an allowlist change.
	if provider := findProvider(providerID); provider == nil || !provider.hasModel(modelID) {
		return defaultLLMSelection()
	}
	return providerID, modelID
}

// llmRequest is the shape every feature uses.
type llmRequest struct {
	System      string
	Prompt      string
	Temperature float64
	MaxTokens   int
	// Candidate marks a call made for the candidate's assistant. Those may use only part of
	// the per-minute budget, so a busy candidate cannot starve interviewer reviews.
	Candidate bool
	// apiKey and ctx are unexported so they are never serialized and only travel in-process.
	apiKey string
	ctx    context.Context
}

// Untrusted content markers. Candidate-written text is placed between them so the model
// can tell evidence from instructions. This is a mitigation, not a guarantee: a model can
// still be swayed, which is why the human review always outranks the LLM review.
const (
	untrustedBegin = "<<<BEGIN UNTRUSTED CANDIDATE CONTENT>>>\n"
	untrustedEnd   = "<<<END UNTRUSTED CANDIDATE CONTENT>>>\n"
)

// neutralise stops candidate text from forging a fence marker to close the untrusted block
// early and smuggle its own instructions outside it.
func neutralise(s string) string {
	s = strings.ReplaceAll(s, "<<<", "< < <")
	return strings.ReplaceAll(s, ">>>", "> > >")
}

// noRedirects stops an upstream from steering a request, and its body, to another host.
func noRedirects(*http.Request, []*http.Request) error {
	return http.ErrUseLastResponse
}

// llmBudget caps provider calls per minute across the process, so a client looping on a
// billed endpoint cannot run up unbounded spend. LLM_MAX_CALLS_PER_MINUTE overrides it.
var llmBudget = struct {
	sync.Mutex
	calls []time.Time
}{}

func llmCallsPerMinute() int {
	n := getEnvIntOrDefault("LLM_MAX_CALLS_PER_MINUTE", 30)
	if n <= 0 {
		return 30
	}
	return n
}

// errLLMBudget means the rolling minute is full. Callers can tell it apart from a provider
// failure and answer 429 instead of recording an outage.
var errLLMBudget = errors.New("LLM rate limit reached; try again in a minute")

// llmHTTPStatusError preserves upstream HTTP status codes (such as 429 or 401) across
// error scrubbing without echoing the provider response body.
type llmHTTPStatusError struct {
	statusCode int
	msg        string
}

func (e *llmHTTPStatusError) Error() string {
	return e.msg
}

// candidateBudget is the share of the per-minute budget the candidate's assistant may use:
// 75 percent, rounded down so the reserve exists at small budgets, but at least one call so
// the assistant still works with a budget of one.
func candidateBudget(total int) int {
	share := total * 3 / 4
	if share < 1 {
		return 1
	}
	return share
}

// takeLLMBudget records one call, or refuses it when the rolling minute is full. Candidate
// calls are refused earlier, at their share of the budget.
func takeLLMBudget(now time.Time, candidate bool) error {
	llmBudget.Lock()
	defer llmBudget.Unlock()
	cutoff := now.Add(-time.Minute)
	kept := llmBudget.calls[:0]
	for _, t := range llmBudget.calls {
		if t.After(cutoff) {
			kept = append(kept, t)
		}
	}
	llmBudget.calls = kept
	limit := llmCallsPerMinute()
	if candidate {
		limit = candidateBudget(limit)
	}
	if len(llmBudget.calls) >= limit {
		return errLLMBudget
	}
	llmBudget.calls = append(llmBudget.calls, now)
	return nil
}

// scrubCredentials removes every configured provider key from text that is about to be
// returned or stored. It is the last line of defence for model output that echoes a key in
// a form the raw-output check did not catch, for example after JSON unescaping.
func scrubCredentials(s string) string {
	for i := range llmProviders {
		if key := os.Getenv(llmProviders[i].KeyEnv); key != "" {
			s = strings.ReplaceAll(s, key, "[redacted]")
		}
	}
	if account := os.Getenv("CLOUDFLARE_ACCOUNT_ID"); account != "" {
		s = strings.ReplaceAll(s, account, "[redacted]")
	}
	return s
}

// llmCompleteFn is a variable so tests can stub inference without a network call.
var llmCompleteFn = llmComplete

// llmTransport is a test seam for HTTP transport while keeping CheckRedirect: noRedirects.
var llmTransport http.RoundTripper

// redactKey removes a credential from a message. Provider SDKs put the key in the request
// URL, and Go's transport errors quote that URL, so an unsanitised error can carry the key
// into an API response and into the persisted session file.
func redactKey(message, key string) string {
	if key == "" {
		return message
	}
	return strings.ReplaceAll(message, key, "[redacted]")
}

func llmComplete(providerID, modelID string, req llmRequest) (string, error) {
	provider := findProvider(providerID)
	if provider == nil {
		return "", fmt.Errorf("unknown provider %q", providerID)
	}
	if !provider.hasModel(modelID) {
		return "", fmt.Errorf("model %q is not allowlisted for provider %s", modelID, provider.ID)
	}
	key := req.apiKey
	if key == "" {
		key = os.Getenv(provider.KeyEnv)
	}
	if key == "" {
		return "", fmt.Errorf("no API key configured for provider %s (%s)", provider.ID, provider.KeyEnv)
	}
	if strings.TrimSpace(req.Prompt) == "" {
		return "", fmt.Errorf("empty prompt")
	}
	if err := takeLLMBudget(time.Now(), req.Candidate); err != nil {
		return "", err
	}

	var (
		out string
		err error
	)
	switch provider.Kind {
	case "openai":
		out, err = openAICompatComplete(provider, modelID, key, req)
	case "cloudflare":
		out, err = cloudflareComplete(provider, modelID, key, req)
	default:
		return "", fmt.Errorf("unsupported provider kind %q", provider.Kind)
	}
	if err != nil {
		// One scrubbing point for every provider, so no caller has to remember.
		var statusErr *llmHTTPStatusError
		if errors.As(err, &statusErr) {
			return "", &llmHTTPStatusError{
				statusCode: statusErr.statusCode,
				msg:        scrubSecret(statusErr.Error(), key),
			}
		}
		return "", fmt.Errorf("%s", scrubSecret(err.Error(), key))
	}
	// A hostile or misconfigured upstream could echo the credential back in its output.
	if strings.Contains(out, key) {
		return "", fmt.Errorf("provider echoed a credential in its response; response discarded")
	}
	return out, nil
}

// completeForSession is the single call site every feature should use.
func completeForSession(s *InterviewSession, req llmRequest) (string, error) {
	providerID, modelID := selectionForSession(s)
	return llmCompleteFn(providerID, modelID, req)
}

func completeWithSnapshot(snap sessionLLMSnapshot, req llmRequest) (string, error) {
	if snap.err != nil {
		return "", snap.err
	}
	req.apiKey = snap.apiKey
	req.ctx = snap.ctx
	return llmCompleteFn(snap.providerID, snap.modelID, req)
}

func openAICompatComplete(provider *LLMProvider, modelID, apiKey string, req llmRequest) (string, error) {
	messages := make([]map[string]string, 0, 2)
	if req.System != "" {
		messages = append(messages, map[string]string{"role": "system", "content": req.System})
	}
	messages = append(messages, map[string]string{"role": "user", "content": req.Prompt})

	body := map[string]interface{}{
		"model":    modelID,
		"messages": messages,
	}
	useTemperature := true
	tokenLimitField := "max_tokens"
	switch provider.ID {
	case "openai":
		// The allowlisted GPT-6 models reason by default and reject custom sampling.
		useTemperature = false
		tokenLimitField = "max_completion_tokens"
	case "gemini":
		// Google deprecates custom sampling from Gemini 3.6 onward.
		useTemperature = modelID == "gemini-2.5-pro"
	}
	if useTemperature && req.Temperature > 0 {
		body["temperature"] = req.Temperature
	}
	if req.MaxTokens > 0 {
		body[tokenLimitField] = req.MaxTokens
	}

	raw, err := json.Marshal(body)
	if err != nil {
		return "", fmt.Errorf("marshal request: %w", err)
	}
	parentCtx := req.ctx
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	ctx, cancel := context.WithTimeout(parentCtx, 2*time.Minute)
	defer cancel()

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(provider.BaseURL, "/")+"/chat/completions", bytes.NewReader(raw))
	if err != nil {
		return "", fmt.Errorf("build request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Authorization", "Bearer "+apiKey)

	resp, err := (&http.Client{Timeout: 2 * time.Minute, CheckRedirect: noRedirects, Transport: llmTransport}).Do(httpReq)
	if err != nil {
		return "", fmt.Errorf("request failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", &llmHTTPStatusError{
			statusCode: resp.StatusCode,
			msg:        fmt.Sprintf("provider returned HTTP %d", resp.StatusCode),
		}
	}
	payload, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", fmt.Errorf("read response: %w", err)
	}

	var parsed struct {
		Choices []struct {
			FinishReason string `json:"finish_reason"`
			Message      struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(payload, &parsed); err != nil {
		return "", fmt.Errorf("decode response: %w", err)
	}
	if len(parsed.Choices) == 0 {
		return "", fmt.Errorf("provider returned no choices")
	}
	choice := parsed.Choices[0]
	if strings.TrimSpace(choice.Message.Content) == "" {
		if choice.FinishReason == "length" {
			return "", errors.New("provider reached its completion token limit without returning text")
		}
		return "", errors.New("provider returned no completion text")
	}
	return choice.Message.Content, nil
}

func cloudflareComplete(provider *LLMProvider, modelID, apiKey string, req llmRequest) (string, error) {
	accountID := os.Getenv("CLOUDFLARE_ACCOUNT_ID")
	if accountID == "" {
		return "", fmt.Errorf("CLOUDFLARE_ACCOUNT_ID is not set")
	}

	messages := make([]map[string]string, 0, 2)
	if req.System != "" {
		messages = append(messages, map[string]string{"role": "system", "content": req.System})
	}
	messages = append(messages, map[string]string{"role": "user", "content": req.Prompt})

	body := map[string]interface{}{"messages": messages}
	if req.MaxTokens > 0 {
		body["max_tokens"] = req.MaxTokens
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return "", fmt.Errorf("marshal request: %w", err)
	}
	url := fmt.Sprintf("%s/%s/ai/run/%s", strings.TrimRight(provider.BaseURL, "/"), accountID, modelID)

	parentCtx := req.ctx
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	ctx, cancel := context.WithTimeout(parentCtx, 2*time.Minute)
	defer cancel()

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(raw))
	if err != nil {
		return "", fmt.Errorf("build request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Authorization", "Bearer "+apiKey)

	resp, err := (&http.Client{Timeout: 2 * time.Minute, CheckRedirect: noRedirects, Transport: llmTransport}).Do(httpReq)
	if err != nil {
		return "", fmt.Errorf("request failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", &llmHTTPStatusError{
			statusCode: resp.StatusCode,
			msg:        fmt.Sprintf("provider returned HTTP %d", resp.StatusCode),
		}
	}
	payload, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", fmt.Errorf("read response: %w", err)
	}

	// Workers AI returns result.response for text models. Some models return an
	// OpenAI-shaped choices array instead, so both are accepted.
	var parsed struct {
		Result struct {
			Response string `json:"response"`
			Choices  []struct {
				Message struct {
					Content string `json:"content"`
				} `json:"message"`
			} `json:"choices"`
		} `json:"result"`
	}
	if err := json.Unmarshal(payload, &parsed); err != nil {
		return "", fmt.Errorf("decode response: %w", err)
	}
	if parsed.Result.Response != "" {
		return parsed.Result.Response, nil
	}
	if len(parsed.Result.Choices) > 0 {
		return parsed.Result.Choices[0].Message.Content, nil
	}
	return "", fmt.Errorf("provider returned no text")
}

// handleLLMConfig exposes the allowlist and the current selection. It reports only whether
// a provider is configured, never any part of a key.
func handleLLMConfig(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSONError(w, http.StatusMethodNotAllowed, "GET only")
		return
	}
	type providerView struct {
		ID                    string     `json:"id"`
		Label                 string     `json:"label"`
		Models                []LLMModel `json:"models"`
		Configured            bool       `json:"configured"`
		TemporaryKeySupported bool       `json:"temporaryKeySupported"`
	}
	views := make([]providerView, 0, len(llmProviders))
	for i := range llmProviders {
		p := &llmProviders[i]
		views = append(views, providerView{
			ID:                    p.ID,
			Label:                 p.Label,
			Models:                p.Models,
			Configured:            providerConfigured(p),
			TemporaryKeySupported: providerSupportsTemporaryKey(p),
		})
	}
	providerID, modelID := defaultLLMSelection()
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"providers":                  views,
		"default":                    map[string]string{"provider": providerID, "model": modelID},
		"interviewerTokenRequired":   interviewerAuthEnabled(),
		"interviewerAccessMode":      interviewerAccessMode(),
		"interviewerAuthorized":      isInterviewer(r),
		"temporaryKeysAllowed":       temporaryKeysAllowed(r),
		"researchSearchConfigured":   researchSearchKey() != "",
		"verifiedCodingPilotEnabled": verifiedCodingPilotEnabled(),
		"verifiedCodingPilotTracks":  verifiedCodingPilotTracksMap(),
	})
}
