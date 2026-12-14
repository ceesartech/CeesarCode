package main

import (
	"bufio"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	pairingCookieName    = "__Host-cq_interviewer"
	pairingCodeTTL       = 5 * time.Minute
	pairingSessionTTL    = 8 * time.Hour
	maxPairingAttempts   = 5
	maxPairingSessions   = 64
	defaultPairingSocket = "/run/ceesarcode/pairing.sock"
)

var localPairingNowFn = time.Now

func localPairingEnabled() bool {
	return os.Getenv("CQ_LOCAL_PAIRING") == "1"
}

func pairingSocketPath() string {
	return getEnvOrDefault("CQ_PAIRING_SOCKET", defaultPairingSocket)
}

func canonicalPairingOrigin() (string, string, error) {
	raw := strings.TrimSpace(os.Getenv("CQ_LOCAL_PAIRING_ORIGIN"))
	if raw == "" {
		return "", "", errors.New("CQ_LOCAL_PAIRING_ORIGIN must be set")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", "", fmt.Errorf("parse CQ_LOCAL_PAIRING_ORIGIN: %w", err)
	}
	if u.Scheme != "https" || u.Host == "" || u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
		return "", "", errors.New("CQ_LOCAL_PAIRING_ORIGIN must be an https:// origin with no path, query, or fragment")
	}
	if !isLocalEndpoint(u.Host) {
		return "", "", fmt.Errorf("CQ_LOCAL_PAIRING_ORIGIN host %q must be loopback", u.Host)
	}
	return "https://" + u.Host, u.Host, nil
}

func validatePairingSocketPath(sockPath string) error {
	sockPath = strings.TrimSpace(sockPath)
	if sockPath == "" {
		return errors.New("CQ_PAIRING_SOCKET must not be empty")
	}
	absSock, err := filepath.Abs(sockPath)
	if err != nil {
		return fmt.Errorf("resolve CQ_PAIRING_SOCKET: %w", err)
	}
	absRuntime, err := filepath.Abs(runtimeDir())
	if err == nil {
		if realRuntime, rErr := filepath.EvalSymlinks(absRuntime); rErr == nil {
			absRuntime = realRuntime
		}
		if realSock, sErr := filepath.EvalSymlinks(filepath.Dir(absSock)); sErr == nil {
			if withinDir(absRuntime, realSock) {
				return errors.New("CQ_PAIRING_SOCKET must not be inside CQ_RUNTIME_DIR")
			}
		}
		if withinDir(absRuntime, absSock) {
			return errors.New("CQ_PAIRING_SOCKET must not be inside CQ_RUNTIME_DIR")
		}
	}
	return nil
}

type pairingStore struct {
	mu            sync.Mutex
	activeCode    string
	codeExpiresAt time.Time
	attempts      int
	sessions      map[string]time.Time
}

var globalPairingStore = &pairingStore{
	sessions: make(map[string]time.Time),
}

func clearPairingStateForTest() {
	globalPairingStore.mu.Lock()
	defer globalPairingStore.mu.Unlock()
	globalPairingStore.activeCode = ""
	globalPairingStore.codeExpiresAt = time.Time{}
	globalPairingStore.attempts = 0
	globalPairingStore.sessions = make(map[string]time.Time)
}

func randomPairingToken(numBytes int) (string, error) {
	buf := make([]byte, numBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

func (s *pairingStore) issueSetupCode() (string, error) {
	code, err := randomPairingToken(16) // 128 bits
	if err != nil {
		return "", err
	}
	now := localPairingNowFn()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.activeCode = code
	s.codeExpiresAt = now.Add(pairingCodeTTL)
	s.attempts = 0
	log.Printf("local pairing: issued new setup code")
	return code, nil
}

func (s *pairingStore) pruneExpiredSessionsLocked(now time.Time) {
	for id, exp := range s.sessions {
		if !now.Before(exp) {
			delete(s.sessions, id)
		}
	}
}

func (s *pairingStore) evictOldestSessionLocked() {
	var oldestID string
	var oldestExp time.Time
	for id, exp := range s.sessions {
		if oldestID == "" || exp.Before(oldestExp) {
			oldestID = id
			oldestExp = exp
		}
	}
	if oldestID != "" {
		delete(s.sessions, oldestID)
	}
}

func (s *pairingStore) redeemSetupCode(submitted string) (string, bool) {
	if submitted == "" {
		return "", false
	}
	now := localPairingNowFn()

	s.mu.Lock()
	defer s.mu.Unlock()

	if s.activeCode == "" || !now.Before(s.codeExpiresAt) || s.attempts >= maxPairingAttempts {
		s.activeCode = ""
		s.codeExpiresAt = time.Time{}
		s.attempts = 0
		return "", false
	}

	if subtle.ConstantTimeCompare([]byte(submitted), []byte(s.activeCode)) != 1 {
		s.attempts++
		if s.attempts >= maxPairingAttempts {
			s.activeCode = ""
			s.codeExpiresAt = time.Time{}
			s.attempts = 0
		}
		return "", false
	}

	// Atomic single-use consumption.
	s.activeCode = ""
	s.codeExpiresAt = time.Time{}
	s.attempts = 0

	sid, err := randomPairingToken(32) // 256 bits
	if err != nil {
		return "", false
	}
	s.pruneExpiredSessionsLocked(now)
	for len(s.sessions) >= maxPairingSessions {
		s.evictOldestSessionLocked()
	}
	s.sessions[sid] = now.Add(pairingSessionTTL)
	return sid, true
}

func (s *pairingStore) validateSession(sid string) bool {
	if sid == "" {
		return false
	}
	now := localPairingNowFn()
	s.mu.Lock()
	defer s.mu.Unlock()
	exp, ok := s.sessions[sid]
	if !ok {
		return false
	}
	if !now.Before(exp) {
		delete(s.sessions, sid)
		return false
	}
	return true
}

func (s *pairingStore) revokeSession(sid string) {
	if sid == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.sessions, sid)
}

func isValidPairingHostAndTransport(r *http.Request, requireOrigin bool) bool {
	if r == nil || r.TLS == nil {
		return false
	}
	origin, host, err := canonicalPairingOrigin()
	if err != nil {
		return false
	}
	if r.Host != host {
		return false
	}
	if requireOrigin && r.Header.Get("Origin") != origin {
		return false
	}
	return true
}

func isPairedInterviewer(r *http.Request) bool {
	if !localPairingEnabled() {
		return false
	}
	requireOrigin := r.Method != http.MethodGet && r.Method != http.MethodHead
	if !isValidPairingHostAndTransport(r, requireOrigin) {
		return false
	}
	c, err := r.Cookie(pairingCookieName)
	if err != nil {
		return false
	}
	return globalPairingStore.validateSession(c.Value)
}

func handleInterviewerPair(w http.ResponseWriter, r *http.Request) {
	if !localPairingEnabled() {
		writeJSONError(w, http.StatusNotFound, "not found")
		return
	}
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "POST only")
		return
	}
	if !isValidPairingHostAndTransport(r, true) {
		writeJSONError(w, http.StatusForbidden, "pairing requires trusted HTTPS at the canonical local origin")
		return
	}
	var req struct {
		Code string `json:"code"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil || dec.Decode(new(json.RawMessage)) != io.EOF {
		writeJSONError(w, http.StatusBadRequest, "invalid request body")
		return
	}

	sid, ok := globalPairingStore.redeemSetupCode(strings.TrimSpace(req.Code))
	if !ok {
		writeJSONError(w, http.StatusUnauthorized, "invalid or expired setup code")
		return
	}

	http.SetCookie(w, &http.Cookie{
		Name:     pairingCookieName,
		Value:    sid,
		Path:     "/",
		HttpOnly: true,
		Secure:   true,
		SameSite: http.SameSiteStrictMode,
		MaxAge:   int(pairingSessionTTL.Seconds()),
	})
	log.Printf("local pairing: browser paired")
	writeJSON(w, http.StatusOK, map[string]interface{}{"paired": true})
}

func handleInterviewerSignOut(w http.ResponseWriter, r *http.Request) {
	if !localPairingEnabled() {
		writeJSONError(w, http.StatusNotFound, "not found")
		return
	}
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "POST only")
		return
	}
	if !isValidPairingHostAndTransport(r, true) {
		writeJSONError(w, http.StatusForbidden, "sign-out requires trusted HTTPS at the canonical local origin")
		return
	}
	if c, err := r.Cookie(pairingCookieName); err == nil {
		globalPairingStore.revokeSession(c.Value)
	}
	http.SetCookie(w, &http.Cookie{
		Name:     pairingCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		Secure:   true,
		SameSite: http.SameSiteStrictMode,
		MaxAge:   -1,
	})
	log.Printf("local pairing: browser signed out")
	writeJSON(w, http.StatusOK, map[string]interface{}{"status": "signed_out"})
}

func startPairingControlSocket(sockPath string) (net.Listener, error) {
	if err := validatePairingSocketPath(sockPath); err != nil {
		return nil, err
	}
	dir := filepath.Dir(sockPath)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("create pairing socket dir: %w", err)
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return nil, fmt.Errorf("inspect pairing socket dir: %w", err)
	}
	if !info.IsDir() || info.Mode().Perm() != 0o700 {
		return nil, errors.New("pairing socket requires a real 0700 directory")
	}
	// Once the parent exists, recheck symlinks before touching the socket path.
	if err := validatePairingSocketPath(sockPath); err != nil {
		return nil, err
	}
	info, err = os.Lstat(sockPath)
	if err == nil {
		if info.Mode()&os.ModeSocket == 0 {
			return nil, errors.New("refusing to replace a non-socket file at the pairing socket path")
		}
		if err := os.Remove(sockPath); err != nil {
			return nil, fmt.Errorf("remove stale pairing socket: %w", err)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("inspect pairing socket: %w", err)
	}
	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		return nil, fmt.Errorf("listen pairing socket: %w", err)
	}
	if err := os.Chmod(sockPath, 0o600); err != nil {
		ln.Close()
		return nil, fmt.Errorf("chmod pairing socket: %w", err)
	}

	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go servePairingControlConn(conn)
		}
	}()
	return ln, nil
}

func servePairingControlConn(c net.Conn) {
	defer c.Close()
	_ = c.SetWriteDeadline(time.Now().Add(3 * time.Second))
	code, err := globalPairingStore.issueSetupCode()
	if err != nil {
		return
	}
	_, _ = io.WriteString(c, code+"\n")
}

func readSetupCodeFromConn(c net.Conn) (string, error) {
	_ = c.SetReadDeadline(time.Now().Add(3 * time.Second))
	line, err := bufio.NewReader(io.LimitReader(c, 1024)).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", fmt.Errorf("read setup code: %w", err)
	}
	code := strings.TrimSpace(line)
	if code == "" {
		return "", errors.New("empty setup code received")
	}
	return code, nil
}

func requestSetupCodeFromSocket(sockPath string) (string, error) {
	conn, err := net.DialTimeout("unix", sockPath, 3*time.Second)
	if err != nil {
		return "", fmt.Errorf("connect to pairing control socket %s: %w", sockPath, err)
	}
	defer conn.Close()
	return readSetupCodeFromConn(conn)
}
