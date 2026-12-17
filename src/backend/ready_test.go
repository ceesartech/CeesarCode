package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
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

func TestReadyCheckHealthy(t *testing.T) {
	origDataDir := dataDir
	dataDir = t.TempDir()
	t.Cleanup(func() { dataDir = origDataDir })

	checker := &readinessChecker{
		checkDataDir: checkReadableDir,
		checkDockerInfo: func(ctx context.Context) error {
			return nil
		},
		checkSandboxImage: func(ctx context.Context, image string) error {
			if image == "" {
				return errors.New("empty image")
			}
			return nil
		},
	}

	req := httptest.NewRequest(http.MethodGet, "/api/ready", nil)
	rec := httptest.NewRecorder()
	checker.handler()(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d (body: %s)", rec.Code, http.StatusOK, rec.Body.String())
	}
	var payload readinessResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("invalid json: %v", err)
	}
	if payload.Status != "ready" {
		t.Fatalf("payload.Status = %q, want ready", payload.Status)
	}
	if payload.Checks["data_dir"] != "ok" || payload.Checks["docker"] != "ok" || payload.Checks["sandbox_image"] != "ok" {
		t.Fatalf("unexpected checks: %+v", payload.Checks)
	}
}

func TestReadyCheckDataDirMissing(t *testing.T) {
	origDataDir := dataDir
	dataDir = filepath.Join(t.TempDir(), "does-not-exist")
	t.Cleanup(func() { dataDir = origDataDir })

	checker := &readinessChecker{
		checkDataDir:      checkReadableDir,
		checkDockerInfo:   func(ctx context.Context) error { return nil },
		checkSandboxImage: func(ctx context.Context, image string) error { return nil },
	}

	req := httptest.NewRequest(http.MethodGet, "/api/ready", nil)
	rec := httptest.NewRecorder()
	checker.handler()(rec, req)

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusServiceUnavailable)
	}
	var payload readinessResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("invalid json: %v", err)
	}
	if payload.Status != "not_ready" {
		t.Fatalf("payload.Status = %q, want not_ready", payload.Status)
	}
	if payload.Checks["data_dir"] != "unavailable" {
		t.Fatalf("data_dir check = %q, want unavailable", payload.Checks["data_dir"])
	}
}

func TestReadyCheckDockerUnreachable(t *testing.T) {
	origDataDir := dataDir
	dataDir = t.TempDir()
	t.Cleanup(func() { dataDir = origDataDir })

	secretLeak := "super-secret-daemon-stderr-token"
	checker := &readinessChecker{
		checkDataDir: checkReadableDir,
		checkDockerInfo: func(ctx context.Context) error {
			return errors.New("Cannot connect to the Docker daemon: " + secretLeak)
		},
		checkSandboxImage: func(ctx context.Context, image string) error {
			t.Fatal("checkSandboxImage should not be called when docker info fails")
			return nil
		},
	}

	req := httptest.NewRequest(http.MethodGet, "/api/ready", nil)
	rec := httptest.NewRecorder()
	checker.handler()(rec, req)

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusServiceUnavailable)
	}
	if strings.Contains(rec.Body.String(), secretLeak) {
		t.Fatalf("response leaked raw error details: %s", rec.Body.String())
	}
	var payload readinessResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("invalid json: %v", err)
	}
	if payload.Status != "not_ready" {
		t.Fatalf("payload.Status = %q, want not_ready", payload.Status)
	}
	if payload.Checks["docker"] != "unavailable" || payload.Checks["sandbox_image"] != "unavailable" {
		t.Fatalf("unexpected checks: %+v", payload.Checks)
	}
}

func TestReadyCheckSandboxImageMissing(t *testing.T) {
	origDataDir := dataDir
	dataDir = t.TempDir()
	t.Cleanup(func() { dataDir = origDataDir })

	checker := &readinessChecker{
		checkDataDir:    checkReadableDir,
		checkDockerInfo: func(ctx context.Context) error { return nil },
		checkSandboxImage: func(ctx context.Context, image string) error {
			return errors.New("Error: No such object: " + image)
		},
	}

	req := httptest.NewRequest(http.MethodGet, "/api/ready", nil)
	rec := httptest.NewRecorder()
	checker.handler()(rec, req)

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusServiceUnavailable)
	}
	var payload readinessResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("invalid json: %v", err)
	}
	if payload.Status != "not_ready" {
		t.Fatalf("payload.Status = %q, want not_ready", payload.Status)
	}
	if payload.Checks["docker"] != "ok" || payload.Checks["sandbox_image"] != "unavailable" {
		t.Fatalf("unexpected checks: %+v", payload.Checks)
	}
}

func TestStructuredLoggerRedactsSecrets(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "sk-test-secret-openai-999")
	t.Setenv("CQ_INTERVIEWER_TOKEN", "tok-test-interviewer-888")

	var buf bytes.Buffer
	logger := newStructuredLogger(&buf)

	logStartupWith(logger, "127.0.0.1:8080", "prod", "127.0.0.1", true)
	logReadinessFailureWith(logger, map[string]string{"data_dir": "ok", "docker": "unavailable"})
	logSandboxErrorWith(logger, "submit", errors.New("failed with sk-test-secret-openai-999 and tok-test-interviewer-888"))
	logger.Error("auth_debug", "api_key", "raw-key-value", "token", "raw-token-value")

	out := buf.String()
	for _, secret := range []string{"sk-test-secret-openai-999", "tok-test-interviewer-888", "raw-key-value", "raw-token-value"} {
		if strings.Contains(out, secret) {
			t.Fatalf("structured log leaked secret %q in output:\n%s", secret, out)
		}
	}

	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != 4 {
		t.Fatalf("expected 4 JSON log lines, got %d:\n%s", len(lines), out)
	}
	for i, line := range lines {
		var obj map[string]any
		if err := json.Unmarshal([]byte(line), &obj); err != nil {
			t.Fatalf("line %d is not valid JSON: %v\nline: %s", i+1, err, line)
		}
	}
}

func TestValidateSandboxImageAndEmptyEnv(t *testing.T) {
	t.Setenv("CQ_SANDBOX_IMAGE", "")
	if got := sandboxImageName(); got != "" {
		t.Fatalf("sandboxImageName() with empty env = %q, want empty string", got)
	}
	if err := validateSandboxImage(sandboxImageName()); err == nil {
		t.Fatal("expected empty CQ_SANDBOX_IMAGE to fail validation")
	}

	for _, bad := range []string{"", "   ", "-flag", "--format={{.Id}}", "bad image", "bad\nimage", "bad\x00image"} {
		if err := validateSandboxImage(bad); err == nil {
			t.Fatalf("validateSandboxImage(%q) = nil, want error", bad)
		}
	}
	for _, good := range []string{
		"ceesarcode/sandbox:latest",
		"ghcr.io/ceesartech/sandbox:v1.2.3",
		"localhost:5000/sandbox@sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
	} {
		if err := validateSandboxImage(good); err != nil {
			t.Fatalf("validateSandboxImage(%q) = %v, want nil", good, err)
		}
	}
}

func TestDefaultReadinessCheckerScrubsEnvAndPassesDashDash(t *testing.T) {
	origDataDir := dataDir
	dataDir = t.TempDir()
	t.Cleanup(func() { dataDir = origDataDir })

	tmpDir := t.TempDir()
	envLog := filepath.Join(tmpDir, "docker-env.log")
	argsLog := filepath.Join(tmpDir, "docker-args.log")
	fakeDocker := filepath.Join(tmpDir, "docker")
	script := "#!/bin/sh\n" +
		"env >> " + envLog + "\n" +
		"printf '%s\\n' \"$*\" >> " + argsLog + "\n" +
		"exit 0\n"
	if err := os.WriteFile(fakeDocker, []byte(script), 0o755); err != nil {
		t.Fatalf("write fake docker: %v", err)
	}

	t.Setenv("CQ_DOCKER", fakeDocker)
	t.Setenv("CQ_SANDBOX_IMAGE", "ceesarcode/sandbox:test")
	t.Setenv("DOCKER_HOST", "unix:///tmp/test-docker.sock")
	t.Setenv("OPENAI_API_KEY", "sk-secret-openai-123")
	t.Setenv("ANTHROPIC_API_KEY", "sk-ant-secret-456")
	t.Setenv("GEMINI_API_KEY", "test-gemini-placeholder-789")
	t.Setenv("TAVILY_API_KEY", "tvly-secret-000")
	t.Setenv("CQ_INTERVIEWER_TOKEN", "tok-secret-interviewer")

	ready, checks := defaultReadinessChecker().evaluate(context.Background())
	if !ready {
		t.Fatalf("expected ready=true, got false (checks=%+v)", checks)
	}

	envBytes, err := os.ReadFile(envLog)
	if err != nil {
		t.Fatalf("read env log: %v", err)
	}
	envStr := string(envBytes)
	for _, secret := range []string{
		"OPENAI_API_KEY", "sk-secret-openai-123",
		"ANTHROPIC_API_KEY", "sk-ant-secret-456",
		"GEMINI_API_KEY", "test-gemini-placeholder-789",
		"TAVILY_API_KEY", "tvly-secret-000",
		"CQ_INTERVIEWER_TOKEN", "tok-secret-interviewer",
	} {
		if strings.Contains(envStr, secret) {
			t.Fatalf("fake docker received secret %q in env:\n%s", secret, envStr)
		}
	}
	if !strings.Contains(envStr, "DOCKER_HOST=unix:///tmp/test-docker.sock") {
		t.Fatalf("fake docker missing DOCKER_HOST in env:\n%s", envStr)
	}

	argsBytes, err := os.ReadFile(argsLog)
	if err != nil {
		t.Fatalf("read args log: %v", err)
	}
	if !strings.Contains(string(argsBytes), "image inspect -- ceesarcode/sandbox:test") {
		t.Fatalf("expected '--' before image name in args log, got:\n%s", string(argsBytes))
	}
}

func TestReadyCheckCoalescesConcurrentProbes(t *testing.T) {
	origDataDir := dataDir
	dataDir = t.TempDir()
	t.Cleanup(func() { dataDir = origDataDir })

	var calls atomic.Int32
	gate := make(chan struct{})
	checker := &readinessChecker{
		checkDataDir: func(ctx context.Context, dir string) error {
			calls.Add(1)
			<-gate
			return nil
		},
		checkDockerInfo:   func(ctx context.Context) error { return nil },
		checkSandboxImage: func(ctx context.Context, image string) error { return nil },
	}

	handler := checker.handler()
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			req := httptest.NewRequest(http.MethodGet, "/api/ready", nil)
			rec := httptest.NewRecorder()
			handler(rec, req)
			if rec.Code != http.StatusOK {
				t.Errorf("status = %d, want 200", rec.Code)
			}
		}()
	}

	time.Sleep(30 * time.Millisecond)
	close(gate)
	wg.Wait()

	if got := calls.Load(); got != 1 {
		t.Fatalf("expected 1 coalesced checkDataDir call, got %d", got)
	}
}

func TestLogSandboxErrorRedactsSecretsOnStderr(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "sk-stderr-secret-openai-111")
	t.Setenv("CQ_INTERVIEWER_TOKEN", "tok-stderr-secret-222")

	var buf bytes.Buffer
	origLogger := appLogger
	appLogger = newStructuredLogger(&buf)
	t.Cleanup(func() { appLogger = origLogger })

	logSandboxError("submit", errors.New("executor failed with sk-stderr-secret-openai-111 and tok-stderr-secret-222"),
		"submission_id", "sub-123",
		"problem_id", "two-sum",
	)

	out := buf.String()
	for _, secret := range []string{"sk-stderr-secret-openai-111", "tok-stderr-secret-222"} {
		if strings.Contains(out, secret) {
			t.Fatalf("logSandboxError leaked secret %q: %s", secret, out)
		}
	}
	var obj map[string]any
	if err := json.Unmarshal(bytes.TrimSpace(buf.Bytes()), &obj); err != nil {
		t.Fatalf("invalid JSON log line: %v (%s)", err, out)
	}
	if obj["op"] != "submit" || obj["submission_id"] != "sub-123" || obj["problem_id"] != "two-sum" {
		t.Fatalf("missing correlation fields in log: %+v", obj)
	}
}
