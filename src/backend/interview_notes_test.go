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

func callInterviewHTTP(t *testing.T, method, path string, rawBody []byte) *httptest.ResponseRecorder {
	t.Helper()
	var bodyReader *bytes.Reader
	if rawBody != nil {
		bodyReader = bytes.NewReader(rawBody)
	} else {
		bodyReader = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, path, bodyReader)
	if rawBody != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	handleInterviewRoutes(rec, req)
	return rec
}

func decodeSessionRound(t *testing.T, rec *httptest.ResponseRecorder, rid string) (InterviewSession, InterviewRound) {
	t.Helper()
	var out struct {
		Session InterviewSession `json:"session"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode session response: %v (body: %s)", err, rec.Body.String())
	}
	r := findRound(&out.Session, rid)
	if r == nil {
		t.Fatalf("round %q not found in session %q", rid, out.Session.ID)
	}
	return out.Session, *r
}

func TestDraftAndFinishNotesOmissionVsExplicitEmpty(t *testing.T) {
	root := setupInterviewFixture(t)
	session := createTestSession(t)
	base := "/api/v1/interviews/" + session.ID + "/rounds"

	if rec := callInterviewHTTP(t, http.MethodPost, base+"/r1/start", []byte(`{}`)); rec.Code != http.StatusOK {
		t.Fatalf("start r1: status %d body %s", rec.Code, rec.Body.String())
	}

	// 1. Save initial notes.
	rec := callInterviewHTTP(t, http.MethodPost, base+"/r1/draft", []byte(`{"language":"python","files":{"Main.py":"print(1)"},"notes":"initial notes"}`))
	if rec.Code != http.StatusOK {
		t.Fatalf("draft initial notes: status %d body %s", rec.Code, rec.Body.String())
	}
	_, round := decodeSessionRound(t, rec, "r1")
	if round.Draft.Notes != "initial notes" {
		t.Fatalf("expected initial notes, got %q", round.Draft.Notes)
	}

	// 2. Legacy/partial payload omitting notes preserves existing notes.
	rec = callInterviewHTTP(t, http.MethodPost, base+"/r1/draft", []byte(`{"files":{"Main.py":"print(2)"}}`))
	if rec.Code != http.StatusOK {
		t.Fatalf("draft omit notes: status %d body %s", rec.Code, rec.Body.String())
	}
	_, round = decodeSessionRound(t, rec, "r1")
	if round.Draft.Notes != "initial notes" {
		t.Fatalf("expected omitted notes to preserve %q, got %q", "initial notes", round.Draft.Notes)
	}

	// 3. Explicit null notes preserves existing notes (backwards compatible).
	rec = callInterviewHTTP(t, http.MethodPost, base+"/r1/draft", []byte(`{"notes":null}`))
	if rec.Code != http.StatusOK {
		t.Fatalf("draft null notes: status %d body %s", rec.Code, rec.Body.String())
	}
	_, round = decodeSessionRound(t, rec, "r1")
	if round.Draft.Notes != "initial notes" {
		t.Fatalf("expected null notes to preserve %q, got %q", "initial notes", round.Draft.Notes)
	}

	// 4. Explicit empty notes clears saved notes.
	rec = callInterviewHTTP(t, http.MethodPost, base+"/r1/draft", []byte(`{"notes":""}`))
	if rec.Code != http.StatusOK {
		t.Fatalf("draft clear notes: status %d body %s", rec.Code, rec.Body.String())
	}
	_, round = decodeSessionRound(t, rec, "r1")
	if round.Draft.Notes != "" {
		t.Fatalf("expected explicit empty notes to clear draft notes, got %q", round.Draft.Notes)
	}

	// Verify persisted session via GET.
	rec = callInterviewHTTP(t, http.MethodGet, "/api/v1/interviews/"+session.ID, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("get session: status %d body %s", rec.Code, rec.Body.String())
	}
	_, round = decodeSessionRound(t, rec, "r1")
	if round.Draft.Notes != "" {
		t.Fatalf("expected persisted notes to be empty after clear, got %q", round.Draft.Notes)
	}

	// 5. Save non-empty notes, then finish with explicit empty notes: frozen submission must have empty notes.
	rec = callInterviewHTTP(t, http.MethodPost, base+"/r1/draft", []byte(`{"notes":"before finish"}`))
	if rec.Code != http.StatusOK {
		t.Fatalf("draft before finish: status %d body %s", rec.Code, rec.Body.String())
	}
	rec = callInterviewHTTP(t, http.MethodPost, base+"/r1/finish", []byte(`{"notes":""}`))
	if rec.Code != http.StatusOK {
		t.Fatalf("finish with empty notes: status %d body %s", rec.Code, rec.Body.String())
	}
	_, round = decodeSessionRound(t, rec, "r1")
	if round.Status != roundFrozen {
		t.Fatalf("expected frozen status, got %q", round.Status)
	}
	if round.Draft.Notes != "" {
		t.Fatalf("expected frozen draft notes to be cleared, got %q", round.Draft.Notes)
	}
	if round.ArtifactHash != hashDraft(round.Draft) {
		t.Fatalf("artifact hash mismatch: got %q, want %q", round.ArtifactHash, hashDraft(round.Draft))
	}
	archivedNotes, err := os.ReadFile(filepath.Join(root, "sessions", session.ID, "rounds", "r1", "artifact", "notes.md"))
	if err != nil {
		t.Fatalf("read archived notes.md: %v", err)
	}
	if string(archivedNotes) != "" {
		t.Fatalf("expected archived notes.md to be empty, got %q", string(archivedNotes))
	}

	// 6. Start r2, save notes, then finish omitting notes: frozen submission preserves notes.
	if rec := callInterviewHTTP(t, http.MethodPost, base+"/r2/start", []byte(`{}`)); rec.Code != http.StatusOK {
		t.Fatalf("start r2: status %d body %s", rec.Code, rec.Body.String())
	}
	if rec := callInterviewHTTP(t, http.MethodPost, base+"/r2/draft", []byte(`{"notes":"keep on finish"}`)); rec.Code != http.StatusOK {
		t.Fatalf("draft r2: status %d body %s", rec.Code, rec.Body.String())
	}
	rec = callInterviewHTTP(t, http.MethodPost, base+"/r2/finish", []byte(`{}`))
	if rec.Code != http.StatusOK {
		t.Fatalf("finish r2 omit notes: status %d body %s", rec.Code, rec.Body.String())
	}
	_, round = decodeSessionRound(t, rec, "r2")
	if round.Status != roundFrozen {
		t.Fatalf("expected r2 frozen status, got %q", round.Status)
	}
	if round.Draft.Notes != "keep on finish" {
		t.Fatalf("expected finish omitting notes to preserve %q, got %q", "keep on finish", round.Draft.Notes)
	}
}

func TestRunNotesOmissionVsExplicitEmpty(t *testing.T) {
	setupInterviewFixture(t)
	origRun := runInSandboxFn
	runInSandboxFn = func(round *InterviewRound, files map[string]string, bundle, stdin string) (*sandboxRunResult, error) {
		return &sandboxRunResult{Verdict: "OK"}, nil
	}
	t.Cleanup(func() { runInSandboxFn = origRun })

	session := createTestSession(t)
	base := "/api/v1/interviews/" + session.ID + "/rounds"
	if rec := callInterviewHTTP(t, http.MethodPost, base+"/r1/start", []byte(`{}`)); rec.Code != http.StatusOK {
		t.Fatalf("start r1: status %d body %s", rec.Code, rec.Body.String())
	}

	// Save initial notes.
	if rec := callInterviewHTTP(t, http.MethodPost, base+"/r1/draft", []byte(`{"language":"python","files":{"Main.py":"print(1)"},"notes":"run notes"}`)); rec.Code != http.StatusOK {
		t.Fatalf("draft r1: status %d body %s", rec.Code, rec.Body.String())
	}

	// Run omitting notes preserves notes.
	if rec := callInterviewHTTP(t, http.MethodPost, base+"/r1/run", []byte(`{"files":{"Main.py":"print(2)"}}`)); rec.Code != http.StatusOK {
		t.Fatalf("run omit notes: status %d body %s", rec.Code, rec.Body.String())
	}
	rec := callInterviewHTTP(t, http.MethodGet, "/api/v1/interviews/"+session.ID, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("get session after run omit: status %d body %s", rec.Code, rec.Body.String())
	}
	_, round := decodeSessionRound(t, rec, "r1")
	if round.Draft.Notes != "run notes" {
		t.Fatalf("expected run omitting notes to preserve %q, got %q", "run notes", round.Draft.Notes)
	}

	// Run with explicit empty notes clears persisted notes.
	if rec := callInterviewHTTP(t, http.MethodPost, base+"/r1/run", []byte(`{"files":{"Main.py":"print(3)"},"notes":""}`)); rec.Code != http.StatusOK {
		t.Fatalf("run clear notes: status %d body %s", rec.Code, rec.Body.String())
	}
	rec = callInterviewHTTP(t, http.MethodGet, "/api/v1/interviews/"+session.ID, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("get session after run clear: status %d body %s", rec.Code, rec.Body.String())
	}
	_, round = decodeSessionRound(t, rec, "r1")
	if round.Draft.Notes != "" {
		t.Fatalf("expected run with explicit empty notes to clear draft notes, got %q", round.Draft.Notes)
	}
}
