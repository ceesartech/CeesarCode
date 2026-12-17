package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"time"
	"unicode"

	"golang.org/x/sync/singleflight"
)

const readinessCheckTimeout = 2 * time.Second

type readinessResponse struct {
	Status string            `json:"status"`
	Checks map[string]string `json:"checks"`
}

type readinessResult struct {
	ready  bool
	checks map[string]string
}

type readinessChecker struct {
	checkDataDir      func(ctx context.Context, dir string) error
	checkDockerInfo   func(ctx context.Context) error
	checkSandboxImage func(ctx context.Context, image string) error
	sf                singleflight.Group
	dataSF            singleflight.Group
}

func defaultReadinessChecker() *readinessChecker {
	return &readinessChecker{
		checkDataDir: checkReadableDir,
		checkDockerInfo: func(ctx context.Context) error {
			cmd := exec.CommandContext(ctx, dockerBin(), "info")
			cmd.Env = dockerReadinessEnv(os.Environ())
			return cmd.Run()
		},
		checkSandboxImage: func(ctx context.Context, image string) error {
			if err := validateSandboxImage(image); err != nil {
				return err
			}
			cmd := exec.CommandContext(ctx, dockerBin(), "image", "inspect", "--", image)
			cmd.Env = dockerReadinessEnv(os.Environ())
			return cmd.Run()
		},
	}
}

func dockerBin() string {
	return getEnv("CQ_DOCKER", "docker")
}

func sandboxImageName() string {
	if val, ok := os.LookupEnv("CQ_SANDBOX_IMAGE"); ok {
		return val
	}
	return "ceesarcode/sandbox:latest"
}

func validateSandboxImage(image string) error {
	if image == "" || strings.TrimSpace(image) == "" {
		return errors.New("sandbox image must not be empty")
	}
	if strings.HasPrefix(image, "-") {
		return errors.New("sandbox image must not start with '-'")
	}
	for i, r := range image {
		if r < 0x20 || r == 0x7f || unicode.IsSpace(r) {
			return errors.New("sandbox image contains invalid whitespace or control characters")
		}
		isAlphaNum := (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9')
		if i == 0 && !isAlphaNum {
			return errors.New("sandbox image must start with an alphanumeric character")
		}
		switch {
		case isAlphaNum, r == '.', r == '_', r == ':', r == '/', r == '@', r == '-':
		default:
			return errors.New("sandbox image contains unsupported characters")
		}
	}
	return nil
}

func dockerReadinessEnv(environ []string) []string {
	keep := func(name string) bool {
		switch name {
		case "PATH", "HOME", "DOCKER_HOST", "DOCKER_CONTEXT", "DOCKER_CERT_PATH", "DOCKER_TLS_VERIFY":
			return true
		default:
			return false
		}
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

func checkReadableDir(_ context.Context, dir string) error {
	if strings.TrimSpace(dir) == "" {
		return errors.New("data directory not configured")
	}
	info, err := os.Stat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return errors.New("data path is not a directory")
	}
	f, err := os.Open(dir)
	if err != nil {
		return err
	}
	return f.Close()
}

func (rc *readinessChecker) evaluate(parentCtx context.Context) (bool, map[string]string) {
	checks := map[string]string{
		"data_dir":      "unavailable",
		"docker":        "unavailable",
		"sandbox_image": "unavailable",
	}

	ctx, cancel := context.WithTimeout(parentCtx, readinessCheckTimeout)
	defer cancel()

	if rc.checkDataDir != nil {
		dir := dataDir
		ch := rc.dataSF.DoChan(dir, func() (any, error) {
			return nil, rc.checkDataDir(context.Background(), dir)
		})
		select {
		case res := <-ch:
			if res.Err == nil {
				checks["data_dir"] = "ok"
			}
		case <-ctx.Done():
		}
	}

	if ctx.Err() == nil && rc.checkDockerInfo != nil && rc.checkDockerInfo(ctx) == nil {
		checks["docker"] = "ok"

		img := sandboxImageName()
		if ctx.Err() == nil && validateSandboxImage(img) == nil && rc.checkSandboxImage != nil && rc.checkSandboxImage(ctx, img) == nil {
			checks["sandbox_image"] = "ok"
		}
	}

	ready := checks["data_dir"] == "ok" && checks["docker"] == "ok" && checks["sandbox_image"] == "ok"
	return ready, checks
}

func (rc *readinessChecker) handler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
			return
		}
		ch := rc.sf.DoChan("ready", func() (any, error) {
			ready, checks := rc.evaluate(context.Background())
			return readinessResult{ready: ready, checks: checks}, nil
		})
		var res readinessResult
		select {
		case sfRes := <-ch:
			res = sfRes.Val.(readinessResult)
		case <-r.Context().Done():
			return
		}

		w.Header().Set("Content-Type", "application/json")
		if !res.ready {
			logReadinessFailure(res.checks)
			w.WriteHeader(http.StatusServiceUnavailable)
			_ = json.NewEncoder(w).Encode(readinessResponse{
				Status: "not_ready",
				Checks: res.checks,
			})
			return
		}
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(readinessResponse{
			Status: "ready",
			Checks: res.checks,
		})
	}
}

var readyCheck = defaultReadinessChecker().handler()

var appLogger = newStructuredLogger(os.Stderr)

func scrubLogSecrets(s string) string {
	s = scrubCredentials(s)
	for _, envKey := range []string{"CQ_INTERVIEWER_TOKEN", "TAVILY_API_KEY"} {
		if val := os.Getenv(envKey); val != "" {
			s = strings.ReplaceAll(s, val, "[redacted]")
		}
	}
	return s
}

func isSensitiveLogKey(key string) bool {
	k := strings.ToLower(strings.TrimSpace(key))
	switch k {
	case "api_key", "apikey", "token", "secret", "password", "authorization":
		return true
	default:
		return false
	}
}

func newStructuredLogger(w io.Writer) *slog.Logger {
	if w == nil {
		w = os.Stderr
	}
	handler := slog.NewJSONHandler(w, &slog.HandlerOptions{
		ReplaceAttr: func(_ []string, a slog.Attr) slog.Attr {
			if isSensitiveLogKey(a.Key) {
				return slog.String(a.Key, "[redacted]")
			}
			if a.Value.Kind() == slog.KindString {
				return slog.String(a.Key, scrubLogSecrets(a.Value.String()))
			}
			return a
		},
	})
	return slog.New(handler)
}

func logStartup(addr, env, bind string, authEnabled bool) {
	logStartupWith(appLogger, addr, env, bind, authEnabled)
}

func logStartupWith(logger *slog.Logger, addr, env, bind string, authEnabled bool) {
	if logger == nil {
		return
	}
	logger.Info("server_starting",
		"addr", addr,
		"env", env,
		"bind", bind,
		"auth_enabled", authEnabled,
	)
}

func logReadinessFailure(checks map[string]string) {
	logReadinessFailureWith(appLogger, checks)
}

func logReadinessFailureWith(logger *slog.Logger, checks map[string]string) {
	if logger == nil {
		return
	}
	logger.Warn("readiness_check_failed",
		"data_dir", checks["data_dir"],
		"docker", checks["docker"],
		"sandbox_image", checks["sandbox_image"],
	)
}

func logSandboxError(op string, err error, attrs ...any) {
	logSandboxErrorWith(appLogger, op, err, attrs...)
}

func logSandboxErrorWith(logger *slog.Logger, op string, err error, attrs ...any) {
	if logger == nil || err == nil {
		return
	}
	args := make([]any, 0, 4+len(attrs))
	args = append(args, "op", op, "error", err.Error())
	args = append(args, attrs...)
	logger.Error("sandbox_execution_error", args...)
}
