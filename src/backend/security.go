package main

// Server hardening that applies to every request, kept in one place so it is reviewable:
// the interviewer token, the startup bind check, the static web root guard, request body
// limits, and execution admission control.

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"
)

const interviewerTokenHeader = "X-Interviewer-Token"

// interviewerToken is read on every check rather than cached, so tests can set it per case
// and an operator can rotate it with a restart.
func interviewerToken() string {
	return os.Getenv("CQ_INTERVIEWER_TOKEN")
}

// interviewerAuthEnabled reports whether interviewer actions require authentication,
// either via a static CQ_INTERVIEWER_TOKEN or via opt-in local HTTPS browser pairing.
func interviewerAuthEnabled() bool {
	return interviewerToken() != "" || localPairingEnabled()
}

func interviewerAccessMode() string {
	if localPairingEnabled() {
		return "local-pairing"
	}
	if interviewerToken() != "" {
		return "token"
	}
	return "none"
}

// requireInterviewer guards interviewer-only actions. With no auth configured the server is
// in local practice mode and the action is allowed; startup refuses that mode on any bind
// other than loopback, so an exposed server always has auth.
func requireInterviewer(w http.ResponseWriter, r *http.Request) bool {
	if !interviewerAuthEnabled() {
		return true
	}
	if localPairingEnabled() {
		if !isPairedInterviewer(r) {
			writeJSONError(w, http.StatusUnauthorized, "interviewer pairing required")
			return false
		}
		return true
	}
	want := interviewerToken()
	got := r.Header.Get(interviewerTokenHeader)
	if subtle.ConstantTimeCompare([]byte(got), []byte(want)) != 1 {
		writeJSONError(w, http.StatusUnauthorized, "interviewer token required")
		return false
	}
	return true
}

func isLoopbackBind(bind string) bool {
	host := strings.Trim(strings.TrimSpace(bind), "[]")
	switch strings.ToLower(host) {
	case "", "0.0.0.0", "::":
		return false
	}
	if ip := net.ParseIP(host); ip != nil {
		return ip.IsLoopback()
	}
	// A hostname is loopback only if every address it resolves to is, because "localhost"
	// or any other name can be remapped in /etc/hosts.
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	addrs, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil || len(addrs) == 0 {
		return false
	}
	for _, a := range addrs {
		if !a.IP.IsLoopback() {
			return false
		}
	}
	return true
}

// validateStartupSecurity refuses configurations that would expose interviewer actions or
// private fixtures. Loopback and local practice mode stay frictionless.
func validateStartupSecurity(bind string) error {
	reachable := networkReachable(bind)
	if reachable && !interviewerAuthEnabled() {
		return fmt.Errorf("refusing to bind %q without CQ_INTERVIEWER_TOKEN: a server reachable from the "+
			"network must protect interviewer actions; set the token, bind 127.0.0.1, or publish "+
			"only to a loopback address", bind)
	}
	// A shared runtime volume lets one candidate's container read another job's staged
	// private inputs. That is tolerable for one person practising, never for real interviews.
	if interviewerAuthEnabled() && os.Getenv("CQ_SANDBOX_SCOPE") == "volume" {
		return fmt.Errorf("refusing CQ_SANDBOX_SCOPE=volume while interviewer authentication is enabled: a shared " +
			"sandbox volume breaks isolation between candidates; use a container engine with " +
			"volume subpath support and leave CQ_SANDBOX_SCOPE unset")
	}
	cert, key := tlsFiles()
	if (cert == "") != (key == "") {
		return fmt.Errorf("CQ_TLS_CERT and CQ_TLS_KEY must be set together")
	}
	if cert != "" {
		for _, f := range []string{cert, key} {
			if _, err := os.Stat(f); err != nil {
				return fmt.Errorf("TLS file %s is not readable: %w", f, err)
			}
		}
	}
	if localPairingEnabled() {
		if interviewerToken() != "" {
			return fmt.Errorf("refusing CQ_LOCAL_PAIRING=1 with CQ_INTERVIEWER_TOKEN: choose one interviewer auth mode")
		}
		if os.Getenv("CQ_BEHIND_TLS_PROXY") == "1" {
			return fmt.Errorf("refusing CQ_LOCAL_PAIRING=1 with CQ_BEHIND_TLS_PROXY=1: local pairing requires direct HTTPS")
		}
		if reachable {
			return fmt.Errorf("refusing CQ_LOCAL_PAIRING=1 on non-loopback bind/publish %q: local pairing is loopback-only", bind)
		}
		if cert == "" || key == "" {
			return fmt.Errorf("refusing CQ_LOCAL_PAIRING=1 without CQ_TLS_CERT and CQ_TLS_KEY: local pairing requires direct HTTPS")
		}
		if _, _, err := canonicalPairingOrigin(); err != nil {
			return fmt.Errorf("refusing CQ_LOCAL_PAIRING=1 with invalid origin: %w", err)
		}
		if err := validatePairingSocketPath(pairingSocketPath()); err != nil {
			return fmt.Errorf("refusing CQ_LOCAL_PAIRING=1 with invalid socket: %w", err)
		}
	}
	// The interviewer token is a bearer credential. Over plain HTTP anyone on the path can
	// copy and replay it, so a reachable server needs HTTPS, here or at a trusted proxy.
	if reachable && cert == "" && os.Getenv("CQ_BEHIND_TLS_PROXY") != "1" {
		return fmt.Errorf("refusing to serve the interviewer token over plain HTTP on %q: set CQ_TLS_CERT "+
			"and CQ_TLS_KEY to serve HTTPS, or set CQ_BEHIND_TLS_PROXY=1 when a trusted proxy "+
			"terminates TLS and is the only client that can reach this port", bind)
	}
	return nil
}

// networkReachable reports whether clients other than this host can connect. Inside a
// container the bind is 0.0.0.0, so the published address decides.
func networkReachable(bind string) bool {
	if isLoopbackBind(bind) {
		return false
	}
	if published := os.Getenv("CQ_PUBLISHED_ADDR"); published != "" && isLoopbackBind(publishedHost(published)) {
		return false
	}
	return true
}

// tlsFiles returns the certificate and key the server should serve HTTPS with, if any.
func tlsFiles() (string, string) {
	return strings.TrimSpace(os.Getenv("CQ_TLS_CERT")), strings.TrimSpace(os.Getenv("CQ_TLS_KEY"))
}

// noStoreAPI marks every API response uncacheable. Interviewer and candidate responses
// share URLs, so a cache that kept one could hand reviewer data to a candidate.
func noStoreAPI(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			w.Header().Set("Cache-Control", "no-store")
		}
		next.ServeHTTP(w, r)
	})
}

// publishedHost extracts the host from a Docker publish spec such as "127.0.0.1:8080",
// "[::1]:8080" or "8080". A bare port publishes on every interface, so it returns "". A
// spec that does not parse also returns "", which is treated as exposed.
func publishedHost(spec string) string {
	spec = strings.TrimSpace(spec)
	if !strings.Contains(spec, ":") {
		return ""
	}
	host, port, err := net.SplitHostPort(spec)
	if err != nil || port == "" {
		return ""
	}
	return host
}

// listenAddr joins bind and port correctly for IPv6 as well as IPv4.
func listenAddr(bind, port string) string {
	return net.JoinHostPort(strings.Trim(bind, "[]"), port)
}

// operatorOnly guards routes that change or delete shared data or spend provider credit.
// Reads stay open; with no token configured everything stays open for local practice.
func operatorOnly(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead && !requireInterviewer(w, r) {
			return
		}
		next(w, r)
	}
}

// isInterviewer reports, without writing a response, whether the caller may see
// interviewer-only data. With no auth configured every caller may.
func isInterviewer(r *http.Request) bool {
	if !interviewerAuthEnabled() {
		return true
	}
	if localPairingEnabled() {
		return isPairedInterviewer(r)
	}
	want := interviewerToken()
	return subtle.ConstantTimeCompare([]byte(r.Header.Get(interviewerTokenHeader)), []byte(want)) == 1
}

func isLocalEndpoint(addr string) bool {
	host := addr
	if h, _, err := net.SplitHostPort(addr); err == nil {
		host = h
	}
	host = strings.Trim(host, "[]")
	ip := net.ParseIP(host)
	return strings.EqualFold(host, "localhost") || (ip != nil && ip.IsLoopback())
}

// Local plaintext requires a loopback peer, a loopback authority, and a loopback-only
// deployment. Docker port publication and Host/X-Forwarded-Proto headers are not proof of TLS.
// Local pairing mode always requires direct TLS (r.TLS != nil).
func isSecureTransport(r *http.Request) bool {
	if r == nil {
		return false
	}
	if r.TLS != nil {
		return true
	}
	if localPairingEnabled() {
		return false
	}
	if os.Getenv("CQ_BEHIND_TLS_PROXY") == "1" {
		return true
	}
	return isLocalEndpoint(r.RemoteAddr) &&
		isLocalEndpoint(r.Host) &&
		isLoopbackBind(getEnvOrDefault("CQ_BIND", "127.0.0.1"))
}

// temporaryKeysAllowed reports whether the caller may submit or manage temporary provider
// API keys: requires temporary keys enabled, interviewer auth configured, valid
// authentication, and a secure local/TLS/proxy boundary.
func temporaryKeysAllowed(r *http.Request) bool {
	return !temporaryKeysDisabled() && interviewerAuthEnabled() && isInterviewer(r) && isSecureTransport(r)
}

// requireTemporaryKeyAccess enforces the security boundary for temporary-key operations.
func requireTemporaryKeyAccess(w http.ResponseWriter, r *http.Request) bool {
	if !interviewerAuthEnabled() {
		writeJSONError(w, http.StatusForbidden, "interviewer authentication must be configured to use temporary API keys")
		return false
	}
	if !requireInterviewer(w, r) {
		return false
	}
	if !isSecureTransport(r) {
		writeJSONError(w, http.StatusForbidden, "temporary API keys require HTTPS, a trusted TLS proxy, or loopback")
		return false
	}
	return true
}

// unsafeWebRootMarkers are entries that mean a directory is a project or data root rather
// than built frontend assets. Serving one would expose private fixtures and sessions.
var unsafeWebRootMarkers = []string{".git", "data", "go.mod", "interviews", "private", "sessions", "src"}

// validateWebRoot rejects a static root that would expose application data.
func validateWebRoot(dir string) error {
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return fmt.Errorf("resolve web root %q: %w", dir, err)
	}
	info, err := os.Stat(absDir)
	if err != nil {
		return fmt.Errorf("web root %q is not accessible: %w", absDir, err)
	}
	if !info.IsDir() {
		return fmt.Errorf("web root %q is not a directory", absDir)
	}
	for _, marker := range unsafeWebRootMarkers {
		if _, statErr := os.Stat(filepath.Join(absDir, marker)); statErr == nil {
			return fmt.Errorf("web root %q contains %q, so it looks like a project or data "+
				"directory; point CQ_WEB_DIR at the built frontend instead", absDir, marker)
		}
	}
	if _, statErr := os.Stat(filepath.Join(absDir, "index.html")); statErr != nil {
		return fmt.Errorf("web root %q has no index.html", absDir)
	}
	return nil
}

// resolveWebRoot picks the configured root, or the first built frontend it can find for a
// native run. It returns an error rather than falling back to the working directory.
func resolveWebRoot(configured string) (string, error) {
	if configured != "" {
		return configured, validateWebRoot(configured)
	}
	for _, candidate := range []string{"./web", "./dist", "../frontend/dist", "src/frontend/dist"} {
		if validateWebRoot(candidate) == nil {
			return candidate, nil
		}
	}
	return "", fmt.Errorf("no built frontend found; run the frontend build or set CQ_WEB_DIR")
}

// staticHandler serves the web root, refusing dotfiles and source maps, and refusing any
// path that resolves outside the root through a symlink. http.Dir follows symlinks, so a
// stray link in a build directory could otherwise expose files elsewhere on disk.
// withinDir reports whether p is root itself or below it. Both must already be resolved.
func withinDir(root, p string) bool {
	rel, err := filepath.Rel(root, p)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func staticHandler(root string) http.Handler {
	files := http.FileServer(http.Dir(root))
	realRoot, rootErr := filepath.EvalSymlinks(root)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for _, segment := range strings.Split(r.URL.Path, "/") {
			if strings.HasPrefix(segment, ".") && segment != "" {
				http.NotFound(w, r)
				return
			}
		}
		if strings.HasSuffix(r.URL.Path, ".map") || rootErr != nil {
			http.NotFound(w, r)
			return
		}
		clean := path.Clean("/" + r.URL.Path)
		if resolved, err := filepath.EvalSymlinks(filepath.Join(root, filepath.FromSlash(clean))); err == nil {
			if !withinDir(realRoot, resolved) {
				http.NotFound(w, r)
				return
			}
			// For a directory the file server opens index.html itself, after this check, so
			// that file needs its own containment check.
			if info, statErr := os.Stat(resolved); statErr == nil && info.IsDir() {
				if index, idxErr := filepath.EvalSymlinks(filepath.Join(resolved, "index.html")); idxErr == nil && !withinDir(realRoot, index) {
					http.NotFound(w, r)
					return
				}
			}
		}
		files.ServeHTTP(w, r)
	})
}

// Body limits. Uploads keep their existing multipart ceiling; everything else is JSON and
// has no business being large.
const (
	maxJSONBodyBytes   = 4 << 20
	maxUploadBodyBytes = 33 << 20
)

// limitBodies caps every API request body before any handler decodes it.
func limitBodies(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") && r.Body != nil {
			limit := int64(maxJSONBodyBytes)
			if r.URL.Path == "/api/upload" {
				limit = maxUploadBodyBytes
			}
			r.Body = http.MaxBytesReader(w, r.Body, limit)
		}
		next.ServeHTTP(w, r)
	})
}

// execSlots bounds concurrent sandbox runs, so a burst of requests cannot start an
// unbounded number of containers on the host.
var execSlots chan struct{}

func initExecSlots(n int) {
	if n <= 0 {
		n = 1
	}
	execSlots = make(chan struct{}, n)
}

// acquireExecSlot waits briefly for capacity and fails loudly instead of queueing forever.
func acquireExecSlot(wait time.Duration) (func(), error) {
	if execSlots == nil {
		initExecSlots(1)
	}
	ctx, cancel := context.WithTimeout(context.Background(), wait)
	defer cancel()
	select {
	case execSlots <- struct{}{}:
		return func() { <-execSlots }, nil
	case <-ctx.Done():
		return nil, errExecCapacity
	}
}

// errExecCapacity means every sandbox slot stayed busy. It is a retryable condition, never a
// verdict on the candidate's code.
var errExecCapacity = errors.New("execution capacity exhausted; try again shortly")

// executorEnv keeps only what the executor needs. It inherits nothing else from the app,
// so provider keys and the interviewer token never reach the process that drives docker.
func executorEnv(environ []string) []string {
	keep := func(name string) bool {
		switch name {
		case "PATH", "HOME", "TMPDIR", "DOCKER_HOST", "DOCKER_CONFIG", "DOCKER_CERT_PATH",
			"DOCKER_TLS_VERIFY", "DOCKER_CONTEXT":
			return true
		}
		return strings.HasPrefix(name, "CQ_") && name != "CQ_INTERVIEWER_TOKEN"
	}
	out := make([]string, 0, len(environ))
	for _, kv := range environ {
		name, _, _ := strings.Cut(kv, "=")
		if keep(name) {
			out = append(out, kv)
		}
	}
	return out
}

// newServer sets the timeouts a public listener needs. Writes are long because a judged
// round or an LLM call can legitimately take minutes.
func newServer(addr string, handler http.Handler) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       60 * time.Second,
		WriteTimeout:      5 * time.Minute,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    1 << 20,
	}
}
