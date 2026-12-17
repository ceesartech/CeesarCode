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
)

const readinessCheckTimeout = 2 * time.Second

type readinessResponse struct {
	Status string            `json:"status"`
	Checks map[string]string `json:"checks"`
}

type readinessChecker struct {
	checkDataDir      func(ctx context.Context, dir string) error
	checkDockerInfo   func(ctx context.Context) error
	checkSandboxImage func(ctx context.Context, image string) error
}

func defaultReadinessChecker() *readinessChecker {
	return &readinessChecker{
		checkDataDir: checkReadableDir,
		checkDockerInfo: func(ctx context.Context) error {
			cmd := exec.CommandContext(ctx, dockerBin(), "info")
			return cmd.Run()
		},
		checkSandboxImage: func(ctx context.Context, image string) error {
			cmd := exec.CommandContext(ctx, dockerBin(), "image", "inspect", image)
			return cmd.Run()
		},
	}
}

func dockerBin() string {
	return getEnv("CQ_DOCKER", "docker")
}

func sandboxImageName() string {
	return getEnv("CQ_SANDBOX_IMAGE", "ceesarcode/sandbox:latest")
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

	ctxData, cancelData := context.WithTimeout(parentCtx, readinessCheckTimeout)
	defer cancelData()
	if rc.checkDataDir != nil && rc.checkDataDir(ctxData, dataDir) == nil {
		checks["data_dir"] = "ok"
	}

	ctxDocker, cancelDocker := context.WithTimeout(parentCtx, readinessCheckTimeout)
	defer cancelDocker()
	if rc.checkDockerInfo != nil && rc.checkDockerInfo(ctxDocker) == nil {
		checks["docker"] = "ok"

		ctxImg, cancelImg := context.WithTimeout(parentCtx, readinessCheckTimeout)
		defer cancelImg()
		if rc.checkSandboxImage != nil && rc.checkSandboxImage(ctxImg, sandboxImageName()) == nil {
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
		ready, checks := rc.evaluate(r.Context())
		w.Header().Set("Content-Type", "application/json")
		if !ready {
			logReadinessFailure(checks)
			w.WriteHeader(http.StatusServiceUnavailable)
			_ = json.NewEncoder(w).Encode(readinessResponse{
				Status: "not_ready",
				Checks: checks,
			})
			return
		}
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(readinessResponse{
			Status: "ready",
			Checks: checks,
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

func logSandboxError(op string, err error) {
	logSandboxErrorWith(appLogger, op, err)
}

func logSandboxErrorWith(logger *slog.Logger, op string, err error) {
	if logger == nil || err == nil {
		return
	}
	logger.Error("sandbox_execution_error",
		"op", op,
		"error", err.Error(),
	)
}
