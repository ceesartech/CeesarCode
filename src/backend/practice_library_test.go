package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestSeedProblemTypesAndCatalogListing(t *testing.T) {
	origDataDir := dataDir
	dataDir = filepath.Join("..", "..", "data", "problems")
	t.Cleanup(func() { dataDir = origDataDir })

	wantTypes := map[string]string{
		"canva-machine learning engineer-senior-design-embedding-pipeline":                       "system_design",
		"canva-machine learning engineer-senior-design-feature-store":                            "system_design",
		"canva-machine learning engineer-senior-optimize-machine-learning-model-serving-latency": "system_design",
		"canva-machine learning engineer-senior-detect-and-remove-unnecessary-layers":            "draft",
		"canva-machine learning engineer-senior-predict-image-quality-score":                     "draft",
		"ml-iris-classification": "draft",
	}

	for id, wantType := range wantTypes {
		p := loadProblem(id)
		if p.ID != id {
			t.Fatalf("loadProblem(%q).ID = %q, want %q", id, p.ID, id)
		}
		if p.Type != wantType {
			t.Errorf("loadProblem(%q).Type = %q, want %q", id, p.Type, wantType)
		}
	}

	coding := loadProblem("float-mean")
	if coding.ID != "float-mean" {
		t.Fatalf("loadProblem(float-mean).ID = %q, want float-mean", coding.ID)
	}
	if coding.Type != "" && coding.Type != "coding" {
		t.Errorf("loadProblem(float-mean).Type = %q, want empty or coding", coding.Type)
	}

	// API listing must still return all manifests (including draft and system_design) for management/bookmarks.
	req := httptest.NewRequest(http.MethodGet, "/api/problems", nil)
	rec := httptest.NewRecorder()
	listProblems(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("listProblems status = %d, want 200", rec.Code)
	}

	var listed []Problem
	if err := json.Unmarshal(rec.Body.Bytes(), &listed); err != nil {
		t.Fatalf("unmarshal listProblems response: %v", err)
	}
	seen := make(map[string]string, len(listed))
	for _, p := range listed {
		seen[p.ID] = p.Type
	}
	for id, wantType := range wantTypes {
		gotType, ok := seen[id]
		if !ok {
			t.Errorf("listProblems missing %q", id)
			continue
		}
		if gotType != wantType {
			t.Errorf("listProblems[%q].Type = %q, want %q", id, gotType, wantType)
		}
	}
	if _, ok := seen["float-mean"]; !ok {
		t.Errorf("listProblems missing float-mean")
	}
}

func TestSubmitGuardNonGradedAndBackwardCompatible(t *testing.T) {
	tmpData := t.TempDir()
	tmpRuntime := t.TempDir()
	t.Setenv("CQ_RUNTIME_DIR", tmpRuntime)

	origDataDir := dataDir
	dataDir = tmpData
	t.Cleanup(func() { dataDir = origDataDir })

	// Fake executor writes a marker file if invoked and outputs valid JSON.
	markerPath := filepath.Join(t.TempDir(), "executor-invoked")
	execPath := filepath.Join(t.TempDir(), "fake-executor.sh")
	script := "#!/bin/sh\ntouch \"" + markerPath + "\"\nprintf '{\"verdict\":\"Accepted\",\"passed\":1,\"total\":1}\\n'\n"
	if err := os.WriteFile(execPath, []byte(script), 0o755); err != nil {
		t.Fatalf("write fake executor: %v", err)
	}
	t.Setenv("CQ_EXECUTOR", execPath)

	writeProblemFixture := func(id, problemType string, withManifest, withV1 bool) {
		t.Helper()
		pdir := filepath.Join(tmpData, id)
		if err := os.MkdirAll(pdir, 0o755); err != nil {
			t.Fatalf("mkdir problem: %v", err)
		}
		if withManifest {
			m := map[string]interface{}{
				"id":        id,
				"title":     id,
				"statement": "test",
				"languages": []string{"python"},
				"stub":      map[string]string{"python": "pass"},
			}
			if problemType != "" {
				m["Type"] = problemType
			}
			b, _ := json.Marshal(m)
			if err := os.WriteFile(filepath.Join(pdir, "manifest.json"), b, 0o644); err != nil {
				t.Fatalf("write manifest: %v", err)
			}
		}
		if withV1 {
			if err := os.MkdirAll(filepath.Join(pdir, "v1"), 0o755); err != nil {
				t.Fatalf("mkdir v1: %v", err)
			}
		}
	}

	writeProblemFixture("design-with-v1", "system_design", true, true)
	writeProblemFixture("design-no-v1", "system_design", true, false)
	writeProblemFixture("draft-with-v1", "draft", true, true)
	writeProblemFixture("coding-explicit", "coding", true, true)
	writeProblemFixture("coding-missing-type", "", true, true)
	writeProblemFixture("legacy-no-manifest", "", false, true)
	writeProblemFixture("invalid-manifest", "", false, true)
	if err := os.WriteFile(filepath.Join(tmpData, "invalid-manifest", "manifest.json"), []byte(`{"type":`), 0o644); err != nil {
		t.Fatalf("write invalid manifest: %v", err)
	}

	doSubmit := func(id string) *httptest.ResponseRecorder {
		body, _ := json.Marshal(SubmitReq{
			ProblemID: id,
			Language:  "python",
			Files:     map[string]string{"main.py": "print(1)"},
		})
		req := httptest.NewRequest(http.MethodPost, "/api/submit", bytes.NewReader(body))
		rec := httptest.NewRecorder()
		submit(rec, req)
		return rec
	}

	// Non-graded types must be rejected before invoking executor.
	for _, id := range []string{"design-with-v1", "design-no-v1", "draft-with-v1"} {
		os.Remove(markerPath)
		rec := doSubmit(id)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("submit(%q) status = %d, want 400 (body: %s)", id, rec.Code, rec.Body.String())
		}
		if _, err := os.Stat(markerPath); !os.IsNotExist(err) {
			t.Errorf("submit(%q) invoked executor, want no executor call", id)
		}
	}

	// Invalid ID and missing problem keep existing status codes without invoking executor.
	for _, tc := range []struct {
		id   string
		want int
	}{
		{id: "../escape", want: http.StatusBadRequest},
		{id: "does-not-exist", want: http.StatusNotFound},
		{id: "invalid-manifest", want: http.StatusInternalServerError},
	} {
		os.Remove(markerPath)
		rec := doSubmit(tc.id)
		if rec.Code != tc.want {
			t.Errorf("submit(%q) status = %d, want %d", tc.id, rec.Code, tc.want)
		}
		if _, err := os.Stat(markerPath); !os.IsNotExist(err) {
			t.Errorf("submit(%q) invoked executor, want no executor call", tc.id)
		}
	}

	// Coding, missing Type, and legacy fixture without manifest.json retain backward-compatible path.
	for _, id := range []string{"coding-explicit", "coding-missing-type", "legacy-no-manifest"} {
		os.Remove(markerPath)
		rec := doSubmit(id)
		if rec.Code != http.StatusOK {
			t.Errorf("submit(%q) status = %d, want 200 (body: %s)", id, rec.Code, rec.Body.String())
		}
		if _, err := os.Stat(markerPath); err != nil {
			t.Errorf("submit(%q) did not invoke executor: %v", id, err)
		}
	}
}
