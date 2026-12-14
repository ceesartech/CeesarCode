package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf16"
	"unicode/utf8"
)

const (
	maxTemporaryAPIKeyLen           = 512
	maxTempKeySessions              = 1024
	maxAssistPerSession             = 2
	maxAssistantPromptBytes         = 32 * 1024
	maxCandidateAssistTokens        = 1024
	errCodeLLMCredentialUnavailable = "llm_credential_unavailable"
)

func temporaryKeysDisabled() bool {
	return os.Getenv("CQ_DISABLE_TEMPORARY_LLM_KEYS") == "1"
}

var tempKeyTTL = 8 * time.Hour
var tempKeyNowFn = time.Now
var errTemporaryKeyCapacity = errors.New("temporary credential capacity reached")

type llmSetupInput struct {
	Provider string `json:"provider"`
	Model    string `json:"model"`
	APIKey   string `json:"apiKey,omitempty"`
}

func validateLLMPair(providerID, modelID string) (*LLMProvider, error) {
	if strings.TrimSpace(providerID) == "" || strings.TrimSpace(modelID) == "" {
		return nil, errors.New("provider and model are required")
	}
	provider := findProvider(providerID)
	if provider == nil {
		return nil, fmt.Errorf("unknown provider %q", providerID)
	}
	if !provider.hasModel(modelID) {
		return nil, fmt.Errorf("model %q is not allowlisted for provider %s", modelID, provider.ID)
	}
	return provider, nil
}

func providerSupportsTemporaryKey(p *LLMProvider) bool {
	if p == nil {
		return false
	}
	if p.Kind == "cloudflare" {
		return os.Getenv("CLOUDFLARE_ACCOUNT_ID") != ""
	}
	return true
}

// validateTemporaryAPIKey checks that a submitted key is short, printable ASCII without
// whitespace or control characters. Errors never echo the key.
func validateTemporaryAPIKey(key string) error {
	if len(key) == 0 || len(key) > maxTemporaryAPIKeyLen {
		return errors.New("invalid temporary API key length")
	}
	for i := 0; i < len(key); i++ {
		b := key[i]
		if b < 0x21 || b > 0x7e {
			return errors.New("temporary API key contains invalid characters")
		}
	}
	return nil
}

func unhexByte(c byte) (byte, bool) {
	switch {
	case c >= '0' && c <= '9':
		return c - '0', true
	case c >= 'a' && c <= 'f':
		return c - 'a' + 10, true
	case c >= 'A' && c <= 'F':
		return c - 'A' + 10, true
	default:
		return 0, false
	}
}

func decodeURLEscapes(s string) string {
	if !strings.ContainsRune(s, '%') {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		if s[i] == '%' && i+2 < len(s) {
			if hi, ok1 := unhexByte(s[i+1]); ok1 {
				if lo, ok2 := unhexByte(s[i+2]); ok2 {
					b.WriteByte((hi << 4) | lo)
					i += 2
					continue
				}
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func decodeJSONEscapes(s string) string {
	if !strings.ContainsRune(s, '\\') {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' || i+1 >= len(s) {
			b.WriteByte(s[i])
			continue
		}
		switch s[i+1] {
		case '"', '\\', '/':
			b.WriteByte(s[i+1])
			i++
		case 'b':
			b.WriteByte('\b')
			i++
		case 'f':
			b.WriteByte('\f')
			i++
		case 'n':
			b.WriteByte('\n')
			i++
		case 'r':
			b.WriteByte('\r')
			i++
		case 't':
			b.WriteByte('\t')
			i++
		case 'u':
			if i+6 <= len(s) {
				if v, err := strconv.ParseUint(s[i+2:i+6], 16, 16); err == nil {
					r := rune(v)
					if utf16.IsSurrogate(r) && i+12 <= len(s) && s[i+6] == '\\' && s[i+7] == 'u' {
						if v2, err2 := strconv.ParseUint(s[i+8:i+12], 16, 16); err2 == nil {
							b.WriteRune(utf16.DecodeRune(r, rune(v2)))
							i += 11
							continue
						}
					}
					b.WriteRune(r)
					i += 5
					continue
				}
			}
			b.WriteByte(s[i])
		default:
			b.WriteByte(s[i])
		}
	}
	return b.String()
}

// containsEncodedSecret checks whether text contains secret literally or under reversible
// JSON backslash/unicode or URL percent-encoding. Checked on the actual key only.
func containsEncodedSecret(text, secret string) bool {
	if secret == "" || text == "" {
		return false
	}
	return containsSecretAtDepth(text, secret, 3)
}

func containsSecretAtDepth(text, secret string, remaining int) bool {
	if strings.Contains(text, secret) {
		return true
	}
	if remaining == 0 {
		return false
	}
	// URL encoding can wrap JSON escapes or the other way around. Inspect both paths
	// without repeatedly decoding the same branch or allowing unbounded work.
	for _, decode := range []func(string) string{decodeURLEscapes, decodeJSONEscapes} {
		if decoded := decode(text); decoded != text && containsSecretAtDepth(decoded, secret, remaining-1) {
			return true
		}
	}
	return false
}

func scrubSecret(s, secret string) string {
	s = scrubCredentials(s)
	if secret != "" {
		s = strings.ReplaceAll(s, secret, "[redacted]")
		if containsEncodedSecret(s, secret) {
			return "[redacted]"
		}
	}
	return s
}

type tempKeyEntry struct {
	provider  string
	model     string
	apiKey    string
	expiresAt time.Time
	gen       uint64
	ctx       context.Context
	cancel    context.CancelFunc
	timer     *time.Timer
}

var tempKeyStore = struct {
	mu      sync.Mutex
	entries map[string]*tempKeyEntry
	nextGen uint64
}{entries: make(map[string]*tempKeyEntry)}

func dropTempKeyLocked(sessionID string) {
	if e := tempKeyStore.entries[sessionID]; e != nil {
		e.timer.Stop()
		e.cancel()
		e.apiKey = ""
		delete(tempKeyStore.entries, sessionID)
	}
}

func pruneExpiredTempKeysLocked(now time.Time) {
	for sid, e := range tempKeyStore.entries {
		if !now.Before(e.expiresAt) {
			dropTempKeyLocked(sid)
		}
	}
}

// Capacity and persistence must succeed before a new key replaces the previous one.
// Callers already hold interviewMu, so no command can observe a partial update.
func saveSessionWithTempKey(s *InterviewSession, apiKey string) error {
	if apiKey == "" {
		return saveSession(s)
	}
	tempKeyStore.mu.Lock()
	defer tempKeyStore.mu.Unlock()
	pruneExpiredTempKeysLocked(tempKeyNowFn())
	if tempKeyStore.entries[s.ID] == nil && len(tempKeyStore.entries) >= maxTempKeySessions {
		return errTemporaryKeyCapacity
	}
	if err := saveSession(s); err != nil {
		return err
	}

	sessionID := s.ID
	dropTempKeyLocked(sessionID)
	tempKeyStore.nextGen++
	gen := tempKeyStore.nextGen
	ctx, cancel := context.WithCancel(context.Background())
	entry := &tempKeyEntry{
		provider:  s.LLMProvider,
		model:     s.LLMModel,
		apiKey:    apiKey,
		expiresAt: tempKeyNowFn().Add(tempKeyTTL),
		gen:       gen,
		ctx:       ctx,
		cancel:    cancel,
	}
	entry.timer = time.AfterFunc(tempKeyTTL, func() {
		tempKeyStore.mu.Lock()
		defer tempKeyStore.mu.Unlock()
		// A timer belonging to an old generation must not revoke a replacement.
		if current := tempKeyStore.entries[sessionID]; current != nil && current.gen == gen {
			dropTempKeyLocked(sessionID)
		}
	})
	tempKeyStore.entries[sessionID] = entry
	return nil
}

func retireTempKey(sessionID string) {
	tempKeyStore.mu.Lock()
	defer tempKeyStore.mu.Unlock()
	dropTempKeyLocked(sessionID)
}

func retireTempKeyIfGen(sessionID string, gen uint64) {
	tempKeyStore.mu.Lock()
	defer tempKeyStore.mu.Unlock()
	if current := tempKeyStore.entries[sessionID]; current != nil && current.gen == gen {
		dropTempKeyLocked(sessionID)
	}
}

func clearTempKeysForTest() {
	tempKeyStore.mu.Lock()
	defer tempKeyStore.mu.Unlock()

	for sid := range tempKeyStore.entries {
		dropTempKeyLocked(sid)
	}
}

type sessionLLMSnapshot struct {
	sessionID      string
	providerID     string
	modelID        string
	apiKey         string
	tempMode       bool
	credentialMode string
	selectionRev   int
	gen            uint64
	ctx            context.Context
	err            error
}

func resolveSessionLLMSnapshot(s *InterviewSession) sessionLLMSnapshot {
	if s == nil {
		p, m := defaultLLMSelection()
		return sessionLLMSnapshot{providerID: p, modelID: m, ctx: context.Background()}
	}

	var providerID, modelID string
	if s.LLMSelectionPinned {
		p, err := validateLLMPair(s.LLMProvider, s.LLMModel)
		if err != nil {
			return sessionLLMSnapshot{sessionID: s.ID, err: errors.New("pinned LLM selection is unavailable")}
		}
		providerID, modelID = p.ID, s.LLMModel
	} else {
		providerID, modelID = selectionForSession(s)
	}

	if s.LLMCredentialMode != "temporary" {
		return sessionLLMSnapshot{
			sessionID:      s.ID,
			providerID:     providerID,
			modelID:        modelID,
			credentialMode: s.LLMCredentialMode,
			selectionRev:   s.LLMSelectionRev,
			ctx:            context.Background(),
		}
	}

	if temporaryKeysDisabled() {
		return sessionLLMSnapshot{
			sessionID:      s.ID,
			providerID:     providerID,
			modelID:        modelID,
			tempMode:       true,
			credentialMode: s.LLMCredentialMode,
			selectionRev:   s.LLMSelectionRev,
			err:            errors.New("temporary LLM credentials are disabled"),
		}
	}
	if !interviewerAuthEnabled() {
		return sessionLLMSnapshot{
			sessionID:      s.ID,
			providerID:     providerID,
			modelID:        modelID,
			tempMode:       true,
			credentialMode: s.LLMCredentialMode,
			selectionRev:   s.LLMSelectionRev,
			err:            errors.New("temporary LLM credential is unavailable: interviewer authentication is not configured"),
		}
	}
	p := findProvider(providerID)
	if !providerSupportsTemporaryKey(p) {
		return sessionLLMSnapshot{
			sessionID:      s.ID,
			providerID:     providerID,
			modelID:        modelID,
			tempMode:       true,
			credentialMode: s.LLMCredentialMode,
			selectionRev:   s.LLMSelectionRev,
			err:            errors.New("provider does not support temporary credentials"),
		}
	}

	now := tempKeyNowFn()
	tempKeyStore.mu.Lock()
	defer tempKeyStore.mu.Unlock()
	pruneExpiredTempKeysLocked(now)

	entry, ok := tempKeyStore.entries[s.ID]
	if !ok {
		return sessionLLMSnapshot{
			sessionID:      s.ID,
			providerID:     providerID,
			modelID:        modelID,
			tempMode:       true,
			credentialMode: s.LLMCredentialMode,
			selectionRev:   s.LLMSelectionRev,
			err:            errors.New("temporary LLM credential is missing or has expired"),
		}
	}
	if entry.provider != providerID || entry.model != modelID {
		return sessionLLMSnapshot{
			sessionID:      s.ID,
			providerID:     providerID,
			modelID:        modelID,
			tempMode:       true,
			credentialMode: s.LLMCredentialMode,
			selectionRev:   s.LLMSelectionRev,
			err:            errors.New("temporary LLM credential does not match session provider and model"),
		}
	}
	return sessionLLMSnapshot{
		sessionID:      s.ID,
		providerID:     providerID,
		modelID:        modelID,
		apiKey:         entry.apiKey,
		tempMode:       true,
		credentialMode: s.LLMCredentialMode,
		selectionRev:   s.LLMSelectionRev,
		gen:            entry.gen,
		ctx:            entry.ctx,
	}
}

func isSessionLLMSnapshotCurrent(s *InterviewSession, snap sessionLLMSnapshot) bool {
	if s == nil {
		return false
	}
	if s.LLMSelectionRev != snap.selectionRev {
		return false
	}
	if !snap.tempMode {
		if s.LLMCredentialMode == "temporary" {
			return false
		}
		var curProvider, curModel string
		if s.LLMSelectionPinned {
			p, err := validateLLMPair(s.LLMProvider, s.LLMModel)
			if err != nil {
				return false
			}
			curProvider, curModel = p.ID, s.LLMModel
		} else {
			curProvider, curModel = selectionForSession(s)
		}
		return curProvider == snap.providerID && curModel == snap.modelID
	}
	if s.LLMCredentialMode != "temporary" || temporaryKeysDisabled() || !interviewerAuthEnabled() {
		return false
	}
	now := tempKeyNowFn()
	tempKeyStore.mu.Lock()
	defer tempKeyStore.mu.Unlock()
	pruneExpiredTempKeysLocked(now)

	entry, ok := tempKeyStore.entries[s.ID]
	if !ok {
		return false
	}
	return entry.gen == snap.gen && entry.provider == snap.providerID && entry.model == snap.modelID
}

// truncateUTF8Bytes returns a prefix of s whose UTF-8 byte length is at most maxBytes
// without splitting a multi-byte rune.
func truncateUTF8Bytes(s string, maxBytes int) string {
	if maxBytes <= 0 {
		return ""
	}
	if len(s) <= maxBytes {
		return s
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}

// checkLLMRollbackPreflight inspects the persisted session store without printing session
// contents. It returns a non-nil error if active temporary-mode sessions exist or if the
// store cannot be inspected.
func checkLLMRollbackPreflight() (int, error) {
	root := interviewRoot()
	info, err := os.Stat(root)
	if err != nil || !info.IsDir() {
		return 0, errors.New("cannot inspect session store")
	}
	sessionsRoot := filepath.Join(root, "sessions")
	entries, err := os.ReadDir(sessionsRoot)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, nil
		}
		return 0, errors.New("cannot inspect session store")
	}
	activeTempCount := 0
	for _, e := range entries {
		if e.Type()&os.ModeSymlink != 0 {
			return 0, errors.New("cannot verify a symlinked session store entry")
		}
		if !e.IsDir() {
			continue
		}
		sessionPath := filepath.Join(sessionsRoot, e.Name(), "session.json")
		if info, err := os.Lstat(sessionPath); err != nil || !info.Mode().IsRegular() {
			return 0, errors.New("cannot inspect session store")
		}
		raw, readErr := os.ReadFile(sessionPath)
		if readErr != nil {
			return 0, errors.New("cannot inspect session store")
		}
		var sess struct {
			Status            string `json:"status"`
			LLMCredentialMode string `json:"llmCredentialMode"`
		}
		if jsonErr := json.Unmarshal(raw, &sess); jsonErr != nil {
			return 0, errors.New("cannot inspect session store")
		}
		if sess.Status != "published" && sess.LLMCredentialMode == "temporary" {
			activeTempCount++
		}
	}
	if activeTempCount > 0 {
		return activeTempCount, fmt.Errorf("found %d active temporary-mode session(s)", activeTempCount)
	}
	return 0, nil
}

func computeLLMCredentialReady(s *InterviewSession) bool {
	if s == nil || s.Status == "published" {
		return false
	}
	if s.LLMCredentialMode == "temporary" {
		snap := resolveSessionLLMSnapshot(s)
		return snap.err == nil && snap.apiKey != ""
	}
	var providerID, modelID string
	if s.LLMSelectionPinned {
		p, err := validateLLMPair(s.LLMProvider, s.LLMModel)
		if err != nil {
			return false
		}
		providerID, modelID = p.ID, s.LLMModel
	} else {
		providerID, modelID = selectionForSession(s)
	}
	p := findProvider(providerID)
	return p != nil && p.hasModel(modelID) && providerConfigured(p)
}

var candidateAssistConcurrency = struct {
	mu     sync.Mutex
	active map[string]int
}{
	active: make(map[string]int),
}

func acquireCandidateAssistSlot(sessionID string) (func(), bool) {
	candidateAssistConcurrency.mu.Lock()
	defer candidateAssistConcurrency.mu.Unlock()
	if candidateAssistConcurrency.active[sessionID] >= maxAssistPerSession {
		return nil, false
	}
	candidateAssistConcurrency.active[sessionID]++
	return func() {
		candidateAssistConcurrency.mu.Lock()
		defer candidateAssistConcurrency.mu.Unlock()
		if candidateAssistConcurrency.active[sessionID] <= 1 {
			delete(candidateAssistConcurrency.active, sessionID)
		} else {
			candidateAssistConcurrency.active[sessionID]--
		}
	}, true
}
