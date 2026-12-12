package main

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

// The judge executes untrusted code, so every path built from a request value must be
// proven to stay inside its base. These tests pin that boundary.

func TestSafeJoinAcceptsOrdinarySegments(t *testing.T) {
	base := filepath.Join("/srv", "data", "problems")

	got, err := safeJoin(base, "float-mean", "v1", "public", "01.in")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := filepath.Join(base, "float-mean", "v1", "public", "01.in")
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestSafeJoinAcceptsIDsWithSpaces(t *testing.T) {
	// Real problem IDs in this repo contain spaces, e.g. "canva-machine learning engineer-...".
	base := "/srv/data/problems"
	got, err := safeJoin(base, "canva-machine learning engineer-senior-predict", "v1")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.HasPrefix(got, base) {
		t.Fatalf("result %q escaped base %q", got, base)
	}
}

func TestSafeJoinRejectsTraversal(t *testing.T) {
	base := filepath.Join("/srv", "data", "problems")

	cases := []string{
		"..",
		"../",
		"../../etc",
		"../../../etc/passwd",
		"v1/../../../etc",
		"./../../escape",
		"foo/../../bar/../../../root",
	}
	for _, c := range cases {
		if got, err := safeJoin(base, c); err == nil {
			t.Errorf("safeJoin(%q) = %q, want an error", c, got)
		}
	}
}

func TestSafeJoinRejectsTraversalAcrossSegments(t *testing.T) {
	base := "/srv/data/problems"
	// Individually harmless segments that only escape when combined.
	if got, err := safeJoin(base, "..", "..", "etc"); err == nil {
		t.Fatalf("safeJoin allowed escape to %q", got)
	}
}

func TestSafeJoinKeepsAbsoluteSegmentInsideBase(t *testing.T) {
	// filepath.Join concatenates rather than resetting on an absolute segment, so this
	// must land inside base, never at /etc/passwd.
	base := "/srv/data/problems"
	got, err := safeJoin(base, "/etc/passwd")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.HasPrefix(got, base) {
		t.Fatalf("absolute segment escaped base: %q", got)
	}
}

func TestRuntimeDirHonoursEnv(t *testing.T) {
	t.Setenv("CQ_RUNTIME_DIR", "/runtime")
	if got := runtimeDir(); got != "/runtime" {
		t.Fatalf("runtimeDir() = %q, want /runtime", got)
	}
}

func TestRuntimeDirFallsBackToTemp(t *testing.T) {
	t.Setenv("CQ_RUNTIME_DIR", "")
	got := runtimeDir()
	if !strings.Contains(got, "ceesarcode-runtime") {
		t.Fatalf("runtimeDir() = %q, want a temp path containing ceesarcode-runtime", got)
	}
}

func TestDefaultBindIsLoopback(t *testing.T) {
	// A clone-and-run instance must never listen on all interfaces by default.
	t.Setenv("CQ_BIND", "")
	initConfig()
	if config.Bind != "127.0.0.1" {
		t.Fatalf("default bind = %q, want 127.0.0.1", config.Bind)
	}
}

func TestBindCanBeOverridden(t *testing.T) {
	t.Setenv("CQ_BIND", "0.0.0.0")
	initConfig()
	if config.Bind != "0.0.0.0" {
		t.Fatalf("bind = %q, want 0.0.0.0", config.Bind)
	}
}

func TestExecJobCarriesSandboxLimits(t *testing.T) {
	// The executor reads these fields; dropping one from the JSON would silently remove
	// the timeout or the memory cap.
	raw, err := json.Marshal(ExecJob{
		SubmissionID:   "abc",
		SubmissionDir:  "/runtime/abc",
		Language:       "python",
		Mode:           "run",
		Stdin:          "1 2 3",
		TimeoutSeconds: 5,
		MemoryMB:       128,
	})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	for _, field := range []string{
		`"mode":"run"`,
		`"timeout_seconds":5`,
		`"memory_mb":128`,
		`"stdin":"1 2 3"`,
	} {
		if !strings.Contains(string(raw), field) {
			t.Errorf("job JSON missing %s: %s", field, raw)
		}
	}
}

func TestExecutionLimitsAreWiredFromConfig(t *testing.T) {
	t.Setenv("EXECUTION_TIMEOUT_SECONDS", "7")
	t.Setenv("MAX_MEMORY_MB", "192")
	initConfig()
	if config.ExecutionTimeoutSeconds != 7 {
		t.Fatalf("ExecutionTimeoutSeconds = %d, want 7", config.ExecutionTimeoutSeconds)
	}
	if config.MaxMemoryMB != 192 {
		t.Fatalf("MaxMemoryMB = %d, want 192", config.MaxMemoryMB)
	}
}
