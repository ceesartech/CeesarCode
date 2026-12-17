package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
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
