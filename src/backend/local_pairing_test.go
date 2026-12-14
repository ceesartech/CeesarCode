package main

import (
	"bytes"
	"crypto/tls"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func setupLocalPairingEnv(t *testing.T) {
	t.Helper()
	clearPairingStateForTest()
	t.Cleanup(clearPairingStateForTest)
	localPairingNowFn = time.Now
	t.Cleanup(func() { localPairingNowFn = time.Now })

	dir := t.TempDir()
	cert := filepath.Join(dir, "localhost.crt")
	key := filepath.Join(dir, "localhost.key")
	if err := os.WriteFile(cert, []byte("cert"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(key, []byte("key"), 0o600); err != nil {
		t.Fatal(err)
	}

	t.Setenv("CQ_LOCAL_PAIRING", "1")
	t.Setenv("CQ_LOCAL_PAIRING_ORIGIN", "https://127.0.0.1:8443")
	t.Setenv("CQ_PUBLISHED_ADDR", "127.0.0.1:8443")
	t.Setenv("CQ_INTERVIEWER_TOKEN", "")
	t.Setenv("CQ_BEHIND_TLS_PROXY", "")
	t.Setenv("CQ_SANDBOX_SCOPE", "")
	t.Setenv("CQ_TLS_CERT", cert)
	t.Setenv("CQ_TLS_KEY", key)
	t.Setenv("CQ_RUNTIME_DIR", filepath.Join(dir, "runtime"))
	t.Setenv("CQ_PAIRING_SOCKET", filepath.Join(dir, "run", "pairing.sock"))
}

func newTLSRequest(method, target string, body []byte) *http.Request {
	req := httptest.NewRequest(method, target, bytes.NewReader(body))
	req.TLS = &tls.ConnectionState{}
	req.Host = "127.0.0.1:8443"
	if method != http.MethodGet && method != http.MethodHead {
		req.Header.Set("Origin", "https://127.0.0.1:8443")
	}
	return req
}

func TestLocalPairingStartupFailClosed(t *testing.T) {
	setupLocalPairingEnv(t)

	if err := validateStartupSecurity("0.0.0.0"); err != nil {
		t.Fatalf("valid local pairing config should pass: %v", err)
	}

	// Rejects mixing with static token.
	t.Setenv("CQ_INTERVIEWER_TOKEN", "legacy-token")
	if err := validateStartupSecurity("0.0.0.0"); err == nil {
		t.Fatal("must reject CQ_LOCAL_PAIRING=1 with CQ_INTERVIEWER_TOKEN")
	}
	t.Setenv("CQ_INTERVIEWER_TOKEN", "")

	// Rejects trusted-proxy relaxation.
	t.Setenv("CQ_BEHIND_TLS_PROXY", "1")
	if err := validateStartupSecurity("0.0.0.0"); err == nil {
		t.Fatal("must reject CQ_LOCAL_PAIRING=1 with CQ_BEHIND_TLS_PROXY=1")
	}
	t.Setenv("CQ_BEHIND_TLS_PROXY", "")

	// Rejects non-loopback publish/bind.
	t.Setenv("CQ_PUBLISHED_ADDR", "0.0.0.0:8443")
	if err := validateStartupSecurity("0.0.0.0"); err == nil {
		t.Fatal("must reject CQ_LOCAL_PAIRING=1 on non-loopback publish")
	}
	t.Setenv("CQ_PUBLISHED_ADDR", "127.0.0.1:8443")

	// Rejects missing TLS cert/key.
	t.Setenv("CQ_TLS_CERT", "")
	t.Setenv("CQ_TLS_KEY", "")
	if err := validateStartupSecurity("0.0.0.0"); err == nil {
		t.Fatal("must reject CQ_LOCAL_PAIRING=1 without TLS cert/key")
	}
	setupLocalPairingEnv(t)

	// Rejects CQ_SANDBOX_SCOPE=volume.
	t.Setenv("CQ_SANDBOX_SCOPE", "volume")
	if err := validateStartupSecurity("0.0.0.0"); err == nil {
		t.Fatal("must reject CQ_SANDBOX_SCOPE=volume in local pairing mode")
	}
	t.Setenv("CQ_SANDBOX_SCOPE", "")

	// Rejects socket inside CQ_RUNTIME_DIR.
	t.Setenv("CQ_PAIRING_SOCKET", filepath.Join(os.Getenv("CQ_RUNTIME_DIR"), "pairing.sock"))
	if err := validateStartupSecurity("0.0.0.0"); err == nil {
		t.Fatal("must reject CQ_PAIRING_SOCKET inside CQ_RUNTIME_DIR")
	}
	setupLocalPairingEnv(t)

	// Rejects non-https or non-loopback origin.
	t.Setenv("CQ_LOCAL_PAIRING_ORIGIN", "http://127.0.0.1:8443")
	if err := validateStartupSecurity("0.0.0.0"); err == nil {
		t.Fatal("must reject http:// pairing origin")
	}
	t.Setenv("CQ_LOCAL_PAIRING_ORIGIN", "https://example.com:8443")
	if err := validateStartupSecurity("0.0.0.0"); err == nil {
		t.Fatal("must reject non-loopback pairing origin")
	}
}

func TestLocalPairingUnauthorizedFirstVisitorAndPlainHTTP(t *testing.T) {
	setupLocalPairingEnv(t)

	// First visitor over HTTPS without cookie: unauthorized.
	req := newTLSRequest(http.MethodGet, "/api/v1/llm/config", nil)
	rec := httptest.NewRecorder()
	handleLLMConfig(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	var cfg struct {
		InterviewerTokenRequired bool   `json:"interviewerTokenRequired"`
		InterviewerAccessMode    string `json:"interviewerAccessMode"`
		InterviewerAuthorized    bool   `json:"interviewerAuthorized"`
		TemporaryKeysAllowed     bool   `json:"temporaryKeysAllowed"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &cfg); err != nil {
		t.Fatal(err)
	}
	if !cfg.InterviewerTokenRequired || cfg.InterviewerAccessMode != "local-pairing" || cfg.InterviewerAuthorized || cfg.TemporaryKeysAllowed {
		t.Fatalf("unexpected first-visitor config: %+v", cfg)
	}

	// Unpaired visitor cannot pass requireInterviewer or requireTemporaryKeyAccess.
	recAuth := httptest.NewRecorder()
	if requireInterviewer(recAuth, newTLSRequest(http.MethodPost, "/api/v1/interviews/pools", nil)) {
		t.Fatal("unpaired visitor must be rejected")
	}
	if recAuth.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", recAuth.Code)
	}

	// The ordinary candidate assistant must not spend credit before local pairing.
	recAssistant := httptest.NewRecorder()
	handleAssistantMessage(recAssistant, newTLSRequest(http.MethodPost, "/api/v1/interviews/example/rounds/example/assistant/messages", []byte(`{"message":"Help me"}`)), "example", "example")
	if recAssistant.Code != http.StatusUnauthorized {
		t.Fatalf("unpaired assistant request must return 401, got %d", recAssistant.Code)
	}

	// Plain HTTP pairing attempt is rejected even on loopback.
	code, err := globalPairingStore.issueSetupCode()
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(map[string]string{"code": code})
	plainReq := httptest.NewRequest(http.MethodPost, "/api/v1/interviewer/pair", bytes.NewReader(body))
	plainReq.RemoteAddr = "127.0.0.1:12345"
	plainReq.Host = "127.0.0.1:8443"
	plainReq.Header.Set("Origin", "https://127.0.0.1:8443")
	plainRec := httptest.NewRecorder()
	handleInterviewerPair(plainRec, plainReq)
	if plainRec.Code != http.StatusForbidden {
		t.Fatalf("plain HTTP pairing must return 403, got %d", plainRec.Code)
	}
}

func TestLocalPairingCodeReplayExpiryAttemptsReplacementAndRace(t *testing.T) {
	setupLocalPairingEnv(t)

	now := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)
	localPairingNowFn = func() time.Time { return now }

	// 1. Replacement invalidates old code.
	oldCode, err := globalPairingStore.issueSetupCode()
	if err != nil {
		t.Fatal(err)
	}
	newCode, err := globalPairingStore.issueSetupCode()
	if err != nil {
		t.Fatal(err)
	}
	if oldCode == newCode {
		t.Fatal("replacement code must differ")
	}
	if _, ok := globalPairingStore.redeemSetupCode(oldCode); ok {
		t.Fatal("old code must be invalidated by replacement")
	}

	// 2. Expiry after 5 minutes.
	now = now.Add(5*time.Minute + time.Second)
	if _, ok := globalPairingStore.redeemSetupCode(newCode); ok {
		t.Fatal("expired code must be rejected")
	}

	// 3. Bounded attempts invalidate active code.
	code3, err := globalPairingStore.issueSetupCode()
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < maxPairingAttempts; i++ {
		if _, ok := globalPairingStore.redeemSetupCode("wrong-code"); ok {
			t.Fatal("wrong code must fail")
		}
	}
	if _, ok := globalPairingStore.redeemSetupCode(code3); ok {
		t.Fatal("code must be invalidated after max failed attempts")
	}

	// 4. Concurrent race: only 1 goroutine can redeem the code.
	raceCode, err := globalPairingStore.issueSetupCode()
	if err != nil {
		t.Fatal(err)
	}
	var wins atomic.Int32
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			if _, ok := globalPairingStore.redeemSetupCode(raceCode); ok {
				wins.Add(1)
			}
		}()
	}
	close(start)
	wg.Wait()
	if wins.Load() != 1 {
		t.Fatalf("expected exactly 1 winning redemption in race, got %d", wins.Load())
	}
	// Replay after win fails.
	if _, ok := globalPairingStore.redeemSetupCode(raceCode); ok {
		t.Fatal("replayed code must fail")
	}
}

func TestLocalPairingCookieFlagsOriginSignOutAndTempKeyFlow(t *testing.T) {
	setupLocalPairingEnv(t)
	setupInterviewFixture(t)

	code, err := globalPairingStore.issueSetupCode()
	if err != nil {
		t.Fatal(err)
	}

	// Wrong origin rejected.
	body, _ := json.Marshal(map[string]string{"code": code})
	badOriginReq := newTLSRequest(http.MethodPost, "/api/v1/interviewer/pair", body)
	badOriginReq.Header.Set("Origin", "https://evil.example")
	badOriginRec := httptest.NewRecorder()
	handleInterviewerPair(badOriginRec, badOriginReq)
	if badOriginRec.Code != http.StatusForbidden {
		t.Fatalf("wrong origin must be 403, got %d", badOriginRec.Code)
	}

	// Valid pairing over TLS at canonical origin.
	pairReq := newTLSRequest(http.MethodPost, "/api/v1/interviewer/pair", body)
	pairRec := httptest.NewRecorder()
	handleInterviewerPair(pairRec, pairReq)
	if pairRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on valid pair, got %d: %s", pairRec.Code, pairRec.Body.String())
	}

	cookies := pairRec.Result().Cookies()
	var sessionCookie *http.Cookie
	for _, c := range cookies {
		if c.Name == pairingCookieName {
			sessionCookie = c
			break
		}
	}
	if sessionCookie == nil {
		t.Fatalf("expected %s cookie to be set", pairingCookieName)
	}
	if !sessionCookie.HttpOnly || !sessionCookie.Secure || sessionCookie.SameSite != http.SameSiteStrictMode || sessionCookie.Domain != "" || sessionCookie.Path != "/" {
		t.Fatalf("unexpected cookie flags: %+v", sessionCookie)
	}

	// Paired request passes temporary key access over TLS + exact Origin.
	authReq := newTLSRequest(http.MethodPost, "/api/v1/interviews", nil)
	authReq.AddCookie(sessionCookie)
	authRec := httptest.NewRecorder()
	if !requireTemporaryKeyAccess(authRec, authReq) {
		t.Fatalf("paired TLS request should pass requireTemporaryKeyAccess, got %d", authRec.Code)
	}

	// Wrong Origin on write request with valid cookie is rejected.
	badWrite := newTLSRequest(http.MethodPost, "/api/v1/interviews", nil)
	badWrite.AddCookie(sessionCookie)
	badWrite.Header.Set("Origin", "https://127.0.0.1:9999")
	badWriteRec := httptest.NewRecorder()
	if requireInterviewer(badWriteRec, badWrite) {
		t.Fatal("write request with wrong Origin must be rejected")
	}

	// Temp-key session creation and snapshot guard work in local-pairing mode.
	openai := findProvider("openai")
	if openai == nil || len(openai.Models) == 0 {
		t.Fatal("expected openai provider with at least one allowlisted model")
	}
	sessBody, _ := json.Marshal(map[string]interface{}{
		"track": "swe",
		"llm": map[string]string{
			"provider": openai.ID,
			"model":    openai.Models[0].ID,
			"apiKey":   "sk-test-local-pairing-key",
		},
	})
	createReq := newTLSRequest(http.MethodPost, "/api/v1/interviews", sessBody)
	createReq.AddCookie(sessionCookie)
	createRec := httptest.NewRecorder()
	handleInterviewsRoot(createRec, createReq)
	if createRec.Code != http.StatusCreated {
		t.Fatalf("expected 201 creating temp-key session, got %d: %s", createRec.Code, createRec.Body.String())
	}
	var created struct {
		Session InterviewSession `json:"session"`
	}
	if err := json.Unmarshal(createRec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	snap := resolveSessionLLMSnapshot(&created.Session)
	if snap.err != nil || snap.apiKey != "sk-test-local-pairing-key" {
		t.Fatalf("expected valid temp-key snapshot, got err=%v", snap.err)
	}
	if !isSessionLLMSnapshotCurrent(&created.Session, snap) {
		t.Fatal("expected temp-key snapshot to be current")
	}

	// Sign-out revokes session and clears cookie.
	signOutReq := newTLSRequest(http.MethodPost, "/api/v1/interviewer/sign-out", []byte("{}"))
	signOutReq.AddCookie(sessionCookie)
	signOutRec := httptest.NewRecorder()
	handleInterviewerSignOut(signOutRec, signOutReq)
	if signOutRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on sign-out, got %d", signOutRec.Code)
	}

	afterSignOut := newTLSRequest(http.MethodPost, "/api/v1/interviews/pools", nil)
	afterSignOut.AddCookie(sessionCookie)
	afterRec := httptest.NewRecorder()
	if requireInterviewer(afterRec, afterSignOut) {
		t.Fatal("cookie must be rejected after sign-out")
	}
}

func TestLocalPairingSocketDoesNotReplaceFiles(t *testing.T) {
	setupLocalPairingEnv(t)
	path := pairingSocketPath()
	if err := os.Mkdir(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("existing data"), 0o600); err != nil {
		t.Fatal(err)
	}
	if ln, err := startPairingControlSocket(path); err == nil {
		ln.Close()
		t.Fatal("refusing to replace a regular file is required")
	}
	got, err := os.ReadFile(path)
	if err != nil || string(got) != "existing data" {
		t.Fatal("socket startup must preserve the existing file")
	}
}

func TestLocalPairingControlSocket(t *testing.T) {
	setupLocalPairingEnv(t)

	// Test the control channel protocol over net.Pipe (works even in sandboxed environments
	// that forbid AF_UNIX bind).
	serverConn, clientConn := net.Pipe()
	go servePairingControlConn(serverConn)
	code, err := readSetupCodeFromConn(clientConn)
	_ = clientConn.Close()
	if err != nil {
		t.Fatalf("readSetupCodeFromConn failed: %v", err)
	}
	if len(code) < 22 || strings.ContainsAny(code, " \t\r\n") {
		t.Fatalf("unexpected setup code format/length: %d", len(code))
	}
	if _, ok := globalPairingStore.redeemSetupCode(code); !ok {
		t.Fatal("code issued over control channel should be redeemable")
	}

	// Also exercise real AF_UNIX socket permissions & round-trip when permitted.
	sockPath := pairingSocketPath()
	ln, err := startPairingControlSocket(sockPath)
	if err != nil {
		if strings.Contains(err.Error(), "operation not permitted") {
			t.Logf("AF_UNIX bind blocked by sandbox, skipping live socket check: %v", err)
			return
		}
		t.Fatalf("startPairingControlSocket failed: %v", err)
	}
	defer ln.Close()

	info, err := os.Stat(sockPath)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("expected socket perm 0600, got %o", info.Mode().Perm())
	}

	sockCode, err := requestSetupCodeFromSocket(sockPath)
	if err != nil {
		t.Fatalf("requestSetupCodeFromSocket failed: %v", err)
	}
	if _, ok := globalPairingStore.redeemSetupCode(sockCode); !ok {
		t.Fatal("code issued over UNIX socket should be redeemable")
	}
}
