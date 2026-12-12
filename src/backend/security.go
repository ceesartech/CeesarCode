package main

// Server hardening that applies to every request, kept in one place so it is reviewable:
// the interviewer token, the startup bind check, the static web root guard, request body
// limits, and execution admission control.

import (
	"context"
	"crypto/subtle"
	"fmt"
	"net"
	"net/http"
	"os"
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

// requireInterviewer guards interviewer-only actions. With no token configured the server is
// in local practice mode and the action is allowed; startup refuses that mode on any bind
// other than loopback, so an exposed server always has a token.
func requireInterviewer(w http.ResponseWriter, r *http.Request) bool {
	want := interviewerToken()
	if want == "" {
		return true
	}
	got := r.Header.Get(interviewerTokenHeader)
	if subtle.ConstantTimeCompare([]byte(got), []byte(want)) != 1 {
		writeJSONError(w, http.StatusUnauthorized, "interviewer token required")
		return false
	}
	return true
}

// isLoopbackBind reports whether a listen address only accepts local connections.
func isLoopbackBind(bind string) bool {
	switch strings.ToLower(strings.TrimSpace(bind)) {
	case "localhost":
		return true
	case "", "0.0.0.0", "::", "[::]":
		return false
	}
	ip := net.ParseIP(strings.Trim(bind, "[]"))
	return ip != nil && ip.IsLoopback()
}

// validateStartupSecurity fails closed: a server reachable from the network must have an
// interviewer token, or a candidate could rate and publish their own interview.
//
// In a container the server must bind 0.0.0.0 to be reachable through a published port, so
// the in-container bind says nothing about real exposure. Compose passes its host publish
// spec as CQ_PUBLISHED_ADDR; a 0.0.0.0 bind is accepted when that spec is loopback-only.
func validateStartupSecurity(bind string) error {
	if interviewerToken() != "" || isLoopbackBind(bind) {
		return nil
	}
	if published := os.Getenv("CQ_PUBLISHED_ADDR"); published != "" && isLoopbackBind(publishedHost(published)) {
		return nil
	}
	return fmt.Errorf("refusing to bind %q without CQ_INTERVIEWER_TOKEN: a server reachable from the "+
		"network must protect interviewer actions; set the token, bind 127.0.0.1, or publish "+
		"only to a loopback address", bind)
}

// publishedHost extracts the host from a Docker publish spec such as "127.0.0.1:8080",
// "[::1]:8080" or "8080". A bare port publishes on every interface, so it returns "".
func publishedHost(spec string) string {
	spec = strings.TrimSpace(spec)
	i := strings.LastIndex(spec, ":")
	if i < 0 {
		return ""
	}
	return strings.Trim(spec[:i], "[]")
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

// staticHandler serves the web root, refusing dotfiles and source maps so a deployment
// cannot leak a stray .env or the original source through the bundle.
func staticHandler(root string) http.Handler {
	files := http.FileServer(http.Dir(root))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for _, segment := range strings.Split(r.URL.Path, "/") {
			if strings.HasPrefix(segment, ".") && segment != "" {
				http.NotFound(w, r)
				return
			}
		}
		if strings.HasSuffix(r.URL.Path, ".map") {
			http.NotFound(w, r)
			return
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
		return nil, fmt.Errorf("execution capacity exhausted; try again shortly")
	}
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
