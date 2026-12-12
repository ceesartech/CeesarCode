package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// setupInterviewFixture writes a minimal track/template set into a temp interview root and
// points the module at it. Both templates use evaluator "none" so no Docker is needed.
func setupInterviewFixture(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	t.Setenv("CQ_INTERVIEW_DIR", root)
	for _, dir := range []string{"tracks", "templates"} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", dir, err)
		}
	}

	track := map[string]interface{}{
		"id": "swe", "title": "Software Engineering", "description": "test track",
		"rounds": []string{"r1", "r2"},
	}
	writeJSONFile(t, filepath.Join(root, "tracks", "swe.json"), track)

	t1 := map[string]interface{}{
		"id": "r1", "title": "Unaided coding", "primitive": "code",
		"durationMinutes": 35, "weight": 20, "aiPolicy": "blocked",
		"language": "python", "evaluator": "none",
	}
	t2 := map[string]interface{}{
		"id": "r2", "title": "System design", "primitive": "design",
		"durationMinutes": 40, "weight": 80, "aiPolicy": "blocked",
		"language": "python", "evaluator": "none",
	}
	writeJSONFile(t, filepath.Join(root, "templates", "r1.json"), t1)
	writeJSONFile(t, filepath.Join(root, "templates", "r2.json"), t2)
	return root
}

func writeJSONFile(t *testing.T, path string, v interface{}) {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal %s: %v", path, err)
	}
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func postJSON(t *testing.T, handler http.HandlerFunc, path string, body interface{}) *httptest.ResponseRecorder {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("marshal body: %v", err)
	}
	req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(raw))
	rec := httptest.NewRecorder()
	handler(rec, req)
	return rec
}

func createTestSession(t *testing.T) *InterviewSession {
	t.Helper()
	rec := postJSON(t, handleInterviewsRoot, "/api/v1/interviews", map[string]string{"track": "swe"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create session: status %d body %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Session InterviewSession `json:"session"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode session: %v", err)
	}
	return &out.Session
}

// The clock is server-owned: a second start, or a page reload, must not move the deadline.
func TestRoundStartDoesNotResetTheClock(t *testing.T) {
	setupInterviewFixture(t)
	session := createTestSession(t)

	first := postJSON(t, func(w http.ResponseWriter, r *http.Request) {
		handleRoundStart(w, r, session.ID, "r1")
	}, "/api/v1/interviews/x/rounds/r1/start", map[string]string{})
	if first.Code != http.StatusOK {
		t.Fatalf("first start: %d %s", first.Code, first.Body.String())
	}
	var s1 struct {
		Session InterviewSession `json:"session"`
	}
	json.Unmarshal(first.Body.Bytes(), &s1)
	deadline := s1.Session.Rounds[0].Deadline
	if deadline == "" {
		t.Fatal("start did not stamp a deadline")
	}
	if s1.Session.Rounds[0].RemainingSeconds <= 0 {
		t.Fatalf("remaining seconds should be positive, got %d", s1.Session.Rounds[0].RemainingSeconds)
	}

	time.Sleep(1100 * time.Millisecond)

	second := postJSON(t, func(w http.ResponseWriter, r *http.Request) {
		handleRoundStart(w, r, session.ID, "r1")
	}, "/api/v1/interviews/x/rounds/r1/start", map[string]string{})
	var s2 struct {
		Session InterviewSession `json:"session"`
	}
	json.Unmarshal(second.Body.Bytes(), &s2)
	if s2.Session.Rounds[0].Deadline != deadline {
		t.Fatalf("restart moved the deadline: %q -> %q", deadline, s2.Session.Rounds[0].Deadline)
	}
	if s2.Session.Rounds[0].RemainingSeconds >= s1.Session.Rounds[0].RemainingSeconds {
		t.Fatal("remaining time must decrease, not reset")
	}
}

// Finish is idempotent: a second call, or one racing the deadline, freezes the same artifact.
func TestFinishFreezesOnceAndIsIdempotent(t *testing.T) {
	setupInterviewFixture(t)
	session := createTestSession(t)

	postJSON(t, func(w http.ResponseWriter, r *http.Request) {
		handleRoundStart(w, r, session.ID, "r1")
	}, "/api/v1/interviews/x/rounds/r1/start", map[string]string{})

	finish := func() *InterviewRound {
		rec := postJSON(t, func(w http.ResponseWriter, r *http.Request) {
			handleRoundFinish(w, r, session.ID, "r1")
		}, "/api/v1/interviews/x/rounds/r1/finish", map[string]interface{}{
			"files": map[string]string{"Main.py": "print(1)"},
			"notes": "first attempt",
		})
		if rec.Code != http.StatusOK {
			t.Fatalf("finish: %d %s", rec.Code, rec.Body.String())
		}
		var out struct {
			Round InterviewRound `json:"round"`
		}
		json.Unmarshal(rec.Body.Bytes(), &out)
		return &out.Round
	}

	a := finish()
	b := finish()
	if a.Status != roundFrozen || b.Status != roundFrozen {
		t.Fatalf("round not frozen: %q %q", a.Status, b.Status)
	}
	if a.ArtifactHash == "" {
		t.Fatal("artifact hash missing")
	}
	if a.ArtifactHash != b.ArtifactHash {
		t.Fatalf("second finish produced a different artifact: %s vs %s", a.ArtifactHash, b.ArtifactHash)
	}
	if a.FrozenAt != b.FrozenAt {
		t.Fatalf("second finish re-froze the round: %s vs %s", a.FrozenAt, b.FrozenAt)
	}
}

// A round that runs past its deadline still freezes the latest acknowledged draft.
func TestFreezeAfterDeadlineKeepsLastDraft(t *testing.T) {
	setupInterviewFixture(t)
	session := &InterviewSession{ID: "s1", Track: "swe", Status: "active"}
	round := &InterviewRound{
		ID: "r1", Evaluator: "none", Status: roundActive,
		Deadline: time.Now().Add(-time.Hour).UTC().Format(time.RFC3339),
		Draft:    InterviewDraft{Language: "python", Files: map[string]string{"Main.py": "print(2)"}},
	}
	session.Rounds = []*InterviewRound{round}

	freezeRound(session, round)
	if round.Status != roundFrozen {
		t.Fatalf("expected frozen, got %q", round.Status)
	}
	if round.ArtifactHash != hashDraft(round.Draft) {
		t.Fatal("frozen artifact does not match the stored draft")
	}
}

// Draft file names may not escape the submission directory.
func TestDraftRejectsPathTraversal(t *testing.T) {
	setupInterviewFixture(t)
	session := createTestSession(t)

	postJSON(t, func(w http.ResponseWriter, r *http.Request) {
		handleRoundStart(w, r, session.ID, "r1")
	}, "/api/v1/interviews/x/rounds/r1/start", map[string]string{})

	rec := postJSON(t, func(w http.ResponseWriter, r *http.Request) {
		handleRoundDraft(w, r, session.ID, "r1")
	}, "/api/v1/interviews/x/rounds/r1/draft", map[string]interface{}{
		"files": map[string]string{"../escape.py": "print(1)"},
	})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for traversal, got %d", rec.Code)
	}
}

func TestUnknownTrackIsRejected(t *testing.T) {
	setupInterviewFixture(t)
	rec := postJSON(t, handleInterviewsRoot, "/api/v1/interviews", map[string]string{"track": "astronaut"})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", rec.Code)
	}
}

// Scoring: 50% outcome, 30% reasoning, 20% verification.
func TestReportScoringModel(t *testing.T) {
	session := &InterviewSession{
		ID: "s1", Track: "swe", TrackTitle: "SWE", Status: "active",
		Rounds: []*InterviewRound{
			{
				ID: "r1", Title: "Coding", Weight: 100, Evaluator: "exact",
				Verdict: &InterviewVerdict{Passed: 3, Total: 4},
				Rating:  &InterviewRating{Dimensions: map[string]int{"reasoning": 4, "verification": 2}},
			},
		},
	}
	report := buildReport(session)
	row := report.Rounds[0]
	// outcome 0.75, reasoning 1.0, verification 0.5
	want := 0.5*0.75 + 0.3*1.0 + 0.2*0.5
	if diff := row.RoundScore - want; diff > 0.0001 || diff < -0.0001 {
		t.Fatalf("round score = %v, want %v", row.RoundScore, want)
	}
	if !report.Complete {
		t.Fatal("a fully evidenced session should be complete")
	}
}

// Missing evidence is pending, never zero.
func TestMissingEvidenceIsPendingNotZero(t *testing.T) {
	session := &InterviewSession{
		ID: "s1", Track: "swe", Status: "active",
		Rounds: []*InterviewRound{
			{ID: "r1", Title: "Coding", Weight: 50, Evaluator: "exact", Verdict: &InterviewVerdict{Passed: 2, Total: 2}, Rating: &InterviewRating{Dimensions: map[string]int{"reasoning": 4, "verification": 4}}},
			{ID: "r2", Title: "Design", Weight: 50, Evaluator: "none"},
		},
	}
	report := buildReport(session)
	if report.Complete {
		t.Fatal("session with an unrated round must not be complete")
	}
	if len(report.Pending) != 1 || report.Pending[0] != "Design" {
		t.Fatalf("unexpected pending list: %v", report.Pending)
	}
	// The total must reflect only the evidenced round, not a zero for the missing one.
	if diff := report.Total - 1.0; diff > 0.0001 || diff < -0.0001 {
		t.Fatalf("total should be the evidenced round score 1.0, got %v", report.Total)
	}
}

func TestCandidateViewGivesTwoPriorities(t *testing.T) {
	session := &InterviewSession{
		ID: "s1", Track: "swe", Status: "active",
		Rounds: []*InterviewRound{
			{ID: "r1", Title: "Coding", Weight: 50, Evaluator: "none", Rating: &InterviewRating{Dimensions: map[string]int{"outcome": 4, "reasoning": 4, "verification": 4}}},
			{ID: "r2", Title: "Design", Weight: 50, Evaluator: "none", Rating: &InterviewRating{Dimensions: map[string]int{"outcome": 1, "reasoning": 1, "verification": 1}}},
		},
	}
	view := candidateView(buildReport(session))
	priorities, ok := view["priorities"].([]string)
	if !ok {
		t.Fatalf("priorities missing or wrong type: %T", view["priorities"])
	}
	if len(priorities) != 2 {
		t.Fatalf("expected 2 priorities, got %d", len(priorities))
	}
	if !strings.Contains(strings.ToLower(priorities[0]), "design") {
		t.Fatalf("weakest round should be named first: %q", priorities[0])
	}
}

// Private fixture references may not escape the interview root.
func TestResolveInterviewBundleRejectsEscape(t *testing.T) {
	root := t.TempDir()
	t.Setenv("CQ_INTERVIEW_DIR", root)

	if _, err := resolveInterviewBundle("../../../etc/passwd"); err == nil {
		t.Fatal("expected traversal to be rejected")
	}
	if _, err := resolveInterviewBundle(""); err == nil {
		t.Fatal("expected empty reference to be rejected")
	}
}

func TestHashDraftIsOrderIndependent(t *testing.T) {
	a := InterviewDraft{Language: "python", Files: map[string]string{"a.py": "1", "b.py": "2"}}
	b := InterviewDraft{Language: "python", Files: map[string]string{"b.py": "2", "a.py": "1"}}
	if hashDraft(a) != hashDraft(b) {
		t.Fatal("hash must not depend on map iteration order")
	}
	c := InterviewDraft{Language: "python", Files: map[string]string{"a.py": "1", "b.py": "3"}}
	if hashDraft(a) == hashDraft(c) {
		t.Fatal("different content must hash differently")
	}
}

// The judge must never hand the candidate the expected output.
func TestVerdictRedactionDropsMessages(t *testing.T) {
	var raw struct {
		Verdict string `json:"verdict"`
		Tests   []struct {
			Name    string `json:"name"`
			Status  string `json:"status"`
			TimeMS  int    `json:"time_ms"`
			Message string `json:"message"`
		} `json:"tests"`
	}
	raw.Verdict = "Rejected"
	raw.Tests = append(raw.Tests, struct {
		Name    string `json:"name"`
		Status  string `json:"status"`
		TimeMS  int    `json:"time_ms"`
		Message string `json:"message"`
	}{Name: "01", Status: "WA", TimeMS: 3, Message: "Expected: '42', Got: '41'"})

	v := &InterviewVerdict{Verdict: raw.Verdict, Total: len(raw.Tests)}
	for _, tr := range raw.Tests {
		if tr.Status == "AC" {
			v.Passed++
		}
		v.Tests = append(v.Tests, InterviewTestSummary{Name: tr.Name, Status: tr.Status, TimeMS: tr.TimeMS})
	}
	encoded, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal verdict: %v", err)
	}
	if strings.Contains(string(encoded), "Expected") || strings.Contains(string(encoded), "42") {
		t.Fatalf("verdict leaked the expected answer: %s", encoded)
	}
}

// A draft may only be saved while the round is running.
func TestDraftRequiresActiveRound(t *testing.T) {
	setupInterviewFixture(t)
	session := createTestSession(t)

	rec := postJSON(t, func(w http.ResponseWriter, r *http.Request) {
		handleRoundDraft(w, r, session.ID, "r1")
	}, "/api/v1/interviews/x/rounds/r1/draft", map[string]interface{}{
		"files": map[string]string{"Main.py": "print(1)"},
	})
	if rec.Code != http.StatusConflict {
		t.Fatalf("expected 409 for a pending round, got %d", rec.Code)
	}
}

// Evidence is recorded against a frozen artifact, never a live round.
func TestRatingRequiresFrozenRound(t *testing.T) {
	setupInterviewFixture(t)
	session := createTestSession(t)

	postJSON(t, func(w http.ResponseWriter, r *http.Request) {
		handleRoundStart(w, r, session.ID, "r1")
	}, "/api/v1/interviews/x/rounds/r1/start", map[string]string{})

	rec := postJSON(t, func(w http.ResponseWriter, r *http.Request) {
		handleInterviewRating(w, r, session.ID)
	}, "/api/v1/interviews/x/ratings", map[string]interface{}{
		"roundId":    "r1",
		"dimensions": map[string]int{"outcome": 3},
	})
	if rec.Code != http.StatusConflict {
		t.Fatalf("expected 409 for an unfrozen round, got %d", rec.Code)
	}
}

// Leaving a round open must not buy time: a read past the deadline freezes it.
func TestDeadlineAutoFreezesOnRead(t *testing.T) {
	setupInterviewFixture(t)
	session := createTestSession(t)

	postJSON(t, func(w http.ResponseWriter, r *http.Request) {
		handleRoundStart(w, r, session.ID, "r1")
	}, "/api/v1/interviews/x/rounds/r1/start", map[string]string{})

	// Move the stored deadline into the past, simulating a candidate who walked away.
	stored, err := loadSession(session.ID)
	if err != nil {
		t.Fatalf("load session: %v", err)
	}
	for _, round := range stored.Rounds {
		if round.ID == "r1" {
			round.Deadline = time.Now().Add(-time.Minute).UTC().Format(time.RFC3339)
		}
	}
	if err := saveSession(stored); err != nil {
		t.Fatalf("save session: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/v1/interviews/"+session.ID, nil)
	rec := httptest.NewRecorder()
	handleInterviewGet(rec, req, session.ID)
	if rec.Code != http.StatusOK {
		t.Fatalf("get: %d %s", rec.Code, rec.Body.String())
	}

	var out struct {
		Session InterviewSession `json:"session"`
	}
	json.Unmarshal(rec.Body.Bytes(), &out)
	if out.Session.Rounds[0].Status != roundFrozen {
		t.Fatalf("expired round should be frozen, got %q", out.Session.Rounds[0].Status)
	}
}

// Publishing while evidence is pending is refused unless explicitly forced.
func TestPublishBlockedWhileEvidencePending(t *testing.T) {
	setupInterviewFixture(t)
	session := createTestSession(t)

	rec := postJSON(t, func(w http.ResponseWriter, r *http.Request) {
		handleInterviewPublish(w, r, session.ID)
	}, "/api/v1/interviews/x/publish", map[string]interface{}{})
	if rec.Code != http.StatusConflict {
		t.Fatalf("expected 409 while pending, got %d", rec.Code)
	}

	forced := postJSON(t, func(w http.ResponseWriter, r *http.Request) {
		handleInterviewPublish(w, r, session.ID)
	}, "/api/v1/interviews/x/publish", map[string]interface{}{"force": true})
	if forced.Code != http.StatusOK {
		t.Fatalf("forced publish should succeed, got %d %s", forced.Code, forced.Body.String())
	}
}

// Profiles are server-owned: a round selects one by name and unknown names fall back to
// standard rather than failing open to an unbounded container.
func TestSandboxProfiles(t *testing.T) {
	config.ExecutionTimeoutSeconds = 10
	config.MaxMemoryMB = 256

	standard := profileFor("")
	if standard.TimeoutSeconds != 10 || standard.MemoryMB != 256 {
		t.Fatalf("standard should follow config, got %+v", standard)
	}
	if standard.CPUs != 1 || standard.PidsLimit != 128 {
		t.Fatalf("standard limits wrong: %+v", standard)
	}

	modeling := profileFor("modeling")
	if modeling.TimeoutSeconds != 60 || modeling.MemoryMB != 2048 {
		t.Fatalf("modeling limits wrong: %+v", modeling)
	}
	if modeling.Image == "" {
		t.Fatal("modeling must select the ML sandbox image")
	}

	benchmark := profileFor("benchmark")
	if benchmark.TimeoutSeconds != 15 || benchmark.MemoryMB != 512 {
		t.Fatalf("benchmark limits wrong: %+v", benchmark)
	}

	unknown := profileFor("unbounded-please")
	if unknown != standard {
		t.Fatalf("unknown profile must fall back to standard, got %+v", unknown)
	}
}

// setupArtifactFixture adds a review, a design and a debug round to a fresh root.
func setupArtifactFixture(t *testing.T) string {
	t.Helper()
	root := setupInterviewFixture(t)

	writeJSONFile(t, filepath.Join(root, "tracks", "rev.json"), map[string]interface{}{
		"id": "rev", "title": "Review track", "description": "t",
		"rounds": []string{"rev-review", "rev-design", "rev-debug"},
	})
	writeJSONFile(t, filepath.Join(root, "templates", "rev-review.json"), map[string]interface{}{
		"id": "rev-review", "title": "Review", "primitive": "review",
		"durationMinutes": 20, "weight": 40, "aiPolicy": "blocked", "language": "python",
		"evaluator": "none", "privateFixture": "rev-review/v1", "reviewDiff": "review.diff",
	})
	writeJSONFile(t, filepath.Join(root, "templates", "rev-design.json"), map[string]interface{}{
		"id": "rev-design", "title": "Design", "primitive": "design",
		"durationMinutes": 20, "weight": 30, "aiPolicy": "blocked", "language": "python",
		"evaluator": "none", "sections": []string{"Requirements", "Data flow"},
	})
	writeJSONFile(t, filepath.Join(root, "templates", "rev-debug.json"), map[string]interface{}{
		"id": "rev-debug", "title": "Debug", "primitive": "debug",
		"durationMinutes": 20, "weight": 30, "aiPolicy": "blocked", "language": "python",
		"evaluator": "none", "privateFixture": "rev-debug/v1", "starterDir": "starter",
	})

	reviewDir := filepath.Join(root, "private", "rev-review", "v1")
	if err := os.MkdirAll(reviewDir, 0o755); err != nil {
		t.Fatalf("mkdir review fixture: %v", err)
	}
	diff := "+def rate(x):\n+    return x * 2\n+print(rate(3))\n"
	if err := os.WriteFile(filepath.Join(reviewDir, "review.diff"), []byte(diff), 0o644); err != nil {
		t.Fatalf("write review diff: %v", err)
	}

	starterDir := filepath.Join(root, "private", "rev-debug", "v1", "starter")
	if err := os.MkdirAll(starterDir, 0o755); err != nil {
		t.Fatalf("mkdir starter: %v", err)
	}
	if err := os.WriteFile(filepath.Join(starterDir, "Main.py"), []byte("print('broken')\n"), 0o644); err != nil {
		t.Fatalf("write starter: %v", err)
	}

	// A track with one AI-assisted round, used by the assistant tests.
	writeJSONFile(t, filepath.Join(root, "tracks", "assist.json"), map[string]interface{}{
		"id": "assist", "title": "Assist track", "description": "t",
		"rounds": []string{"rev-assist"},
	})
	writeJSONFile(t, filepath.Join(root, "templates", "rev-assist.json"), map[string]interface{}{
		"id": "rev-assist", "title": "Assisted change", "primitive": "code",
		"durationMinutes": 30, "weight": 100, "aiPolicy": "allowed", "language": "python",
		"evaluator": "none", "defenseMinutes": 5,
	})
	return root
}

func createSessionForTrack(t *testing.T, track string) *InterviewSession {
	t.Helper()
	rec := postJSON(t, handleInterviewsRoot, "/api/v1/interviews", map[string]string{"track": track})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create session: %d %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Session InterviewSession `json:"session"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode session: %v", err)
	}
	return &out.Session
}

// A review round is shipped the fixed diff, snapshotted into the session.
func TestReviewRoundCarriesTheDiff(t *testing.T) {
	setupArtifactFixture(t)
	session := createSessionForTrack(t, "rev")

	if len(session.Rounds) != 3 {
		t.Fatalf("expected 3 rounds, got %d", len(session.Rounds))
	}
	review := session.Rounds[0]
	if len(review.ReviewLines) != 3 {
		t.Fatalf("expected 3 diff lines, got %d", len(review.ReviewLines))
	}
	if !strings.Contains(review.ReviewLines[0], "def rate") {
		t.Fatalf("unexpected first diff line: %q", review.ReviewLines[0])
	}
}

// A debug round begins from its starter files rather than an empty editor.
func TestDebugRoundSeedsStarterFiles(t *testing.T) {
	setupArtifactFixture(t)
	session := createSessionForTrack(t, "rev")

	debug := session.Rounds[2]
	if got := debug.Draft.Files["Main.py"]; !strings.Contains(got, "broken") {
		t.Fatalf("starter not seeded, got %q", got)
	}
}

// A finding must point at a real diff line, with a real severity.
func TestReviewCommentsAreAnchored(t *testing.T) {
	setupArtifactFixture(t)
	session := createSessionForTrack(t, "rev")

	postJSON(t, func(w http.ResponseWriter, r *http.Request) {
		handleRoundStart(w, r, session.ID, "rev-review")
	}, "/api/v1/interviews/x/rounds/rev-review/start", map[string]string{})

	draft := func(comments []map[string]interface{}) int {
		rec := postJSON(t, func(w http.ResponseWriter, r *http.Request) {
			handleRoundDraft(w, r, session.ID, "rev-review")
		}, "/api/v1/interviews/x/rounds/rev-review/draft", map[string]interface{}{
			"reviewComments": comments,
		})
		return rec.Code
	}

	if code := draft([]map[string]interface{}{{"line": 2, "severity": "high", "comment": "off by one"}}); code != http.StatusOK {
		t.Fatalf("a valid anchor should be accepted, got %d", code)
	}
	if code := draft([]map[string]interface{}{{"line": 99, "severity": "high", "comment": "x"}}); code != http.StatusBadRequest {
		t.Fatalf("an out of range line should be rejected, got %d", code)
	}
	if code := draft([]map[string]interface{}{{"line": 1, "severity": "catastrophic", "comment": "x"}}); code != http.StatusBadRequest {
		t.Fatalf("an unknown severity should be rejected, got %d", code)
	}
	if code := draft([]map[string]interface{}{{"line": 1, "severity": "low", "comment": "   "}}); code != http.StatusBadRequest {
		t.Fatalf("an empty comment should be rejected, got %d", code)
	}
}

// A design round only accepts answers to the prompts it actually asked.
func TestDesignSectionsAreValidated(t *testing.T) {
	setupArtifactFixture(t)
	session := createSessionForTrack(t, "rev")

	postJSON(t, func(w http.ResponseWriter, r *http.Request) {
		handleRoundStart(w, r, session.ID, "rev-design")
	}, "/api/v1/interviews/x/rounds/rev-design/start", map[string]string{})

	section := func(sections map[string]string) int {
		rec := postJSON(t, func(w http.ResponseWriter, r *http.Request) {
			handleRoundDraft(w, r, session.ID, "rev-design")
		}, "/api/v1/interviews/x/rounds/rev-design/draft", map[string]interface{}{
			"sections": sections,
		})
		return rec.Code
	}

	if code := section(map[string]string{"Requirements": "low latency"}); code != http.StatusOK {
		t.Fatalf("a known section should be accepted, got %d", code)
	}
	if code := section(map[string]string{"Made up": "x"}); code != http.StatusBadRequest {
		t.Fatalf("an unknown section should be rejected, got %d", code)
	}
}

// stubAssistant replaces the shared inference entry point, so every feature that calls the
// provider (assistant, review, summarisation) is stubbed by one function and no test needs
// a network or an API key.
func stubAssistant(t *testing.T, fn func(string) (string, error)) {
	t.Helper()
	original := llmCompleteFn
	llmCompleteFn = func(providerID, modelID string, req llmRequest) (string, error) {
		return fn(req.Prompt)
	}
	t.Cleanup(func() { llmCompleteFn = original })
}

func assistantMessage(t *testing.T, sessionID, roundID string, body map[string]interface{}) *httptest.ResponseRecorder {
	t.Helper()
	return postJSON(t, func(w http.ResponseWriter, r *http.Request) {
		handleAssistantMessage(w, r, sessionID, roundID)
	}, "/api/v1/interviews/x/rounds/"+roundID+"/assistant/messages", body)
}

// Assistance is refused outright in a round whose policy blocks it.
func TestAssistantBlockedByPolicy(t *testing.T) {
	setupArtifactFixture(t)
	session := createSessionForTrack(t, "rev")
	postJSON(t, func(w http.ResponseWriter, r *http.Request) {
		handleRoundStart(w, r, session.ID, "rev-design")
	}, "/api/v1/interviews/x/rounds/rev-design/start", map[string]string{})

	rec := assistantMessage(t, session.ID, "rev-design", map[string]interface{}{"message": "help"})
	if rec.Code != http.StatusConflict {
		t.Fatalf("expected 409 for a blocked round, got %d", rec.Code)
	}
}

// Assistance is refused before the round starts and after it freezes.
func TestAssistantRequiresActiveRound(t *testing.T) {
	setupArtifactFixture(t)
	stubAssistant(t, func(string) (string, error) { return "ok", nil })
	session := createSessionForTrack(t, "assist")

	rec := assistantMessage(t, session.ID, "rev-assist", map[string]interface{}{"message": "help"})
	if rec.Code != http.StatusConflict {
		t.Fatalf("expected 409 before start, got %d", rec.Code)
	}
}

// A successful call records both turns server side.
func TestAssistantRecordsTurns(t *testing.T) {
	setupArtifactFixture(t)
	stubAssistant(t, func(prompt string) (string, error) {
		if !strings.Contains(prompt, "help me") {
			t.Fatalf("prompt should carry the candidate message")
		}
		return "use a heap", nil
	})
	session := createSessionForTrack(t, "assist")
	postJSON(t, func(w http.ResponseWriter, r *http.Request) {
		handleRoundStart(w, r, session.ID, "rev-assist")
	}, "/api/v1/interviews/x/rounds/rev-assist/start", map[string]string{})

	rec := assistantMessage(t, session.ID, "rev-assist", map[string]interface{}{
		"message": "help me", "requestId": "req-1",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Turns []AssistantTurn `json:"turns"`
	}
	json.Unmarshal(rec.Body.Bytes(), &out)
	if len(out.Turns) != 2 {
		t.Fatalf("expected 2 turns, got %d", len(out.Turns))
	}
	if out.Turns[1].Role != "assistant" || out.Turns[1].Status != "ok" {
		t.Fatalf("unexpected assistant turn: %+v", out.Turns[1])
	}
}

// A retried request must not create a second turn or a second provider call.
func TestAssistantIsIdempotent(t *testing.T) {
	setupArtifactFixture(t)
	calls := 0
	stubAssistant(t, func(string) (string, error) { calls++; return "reply", nil })
	session := createSessionForTrack(t, "assist")
	postJSON(t, func(w http.ResponseWriter, r *http.Request) {
		handleRoundStart(w, r, session.ID, "rev-assist")
	}, "/api/v1/interviews/x/rounds/rev-assist/start", map[string]string{})

	body := map[string]interface{}{"message": "help", "requestId": "same-id"}
	assistantMessage(t, session.ID, "rev-assist", body)
	second := assistantMessage(t, session.ID, "rev-assist", body)

	if calls != 1 {
		t.Fatalf("provider should be called once, got %d", calls)
	}
	var out struct {
		Turns        []AssistantTurn `json:"turns"`
		Deduplicated bool            `json:"deduplicated"`
	}
	json.Unmarshal(second.Body.Bytes(), &out)
	if !out.Deduplicated {
		t.Fatal("second call should report deduplicated")
	}
	if len(out.Turns) != 2 {
		t.Fatalf("expected 2 turns, got %d", len(out.Turns))
	}
}

// A provider outage is recorded and surfaced, never charged to the candidate.
func TestAssistantProviderOutageIsRecordedNotFatal(t *testing.T) {
	setupArtifactFixture(t)
	stubAssistant(t, func(string) (string, error) { return "", fmt.Errorf("upstream down") })
	session := createSessionForTrack(t, "assist")
	postJSON(t, func(w http.ResponseWriter, r *http.Request) {
		handleRoundStart(w, r, session.ID, "rev-assist")
	}, "/api/v1/interviews/x/rounds/rev-assist/start", map[string]string{})

	rec := assistantMessage(t, session.ID, "rev-assist", map[string]interface{}{"message": "help"})
	if rec.Code != http.StatusOK {
		t.Fatalf("a provider outage must not fail the request, got %d", rec.Code)
	}
	var out struct {
		Turns []AssistantTurn `json:"turns"`
	}
	json.Unmarshal(rec.Body.Bytes(), &out)
	if len(out.Turns) != 2 || out.Turns[1].Status != "provider-error" {
		t.Fatalf("expected a provider-error turn, got %+v", out.Turns)
	}
}

// The trailing unaided defense closes assistance even though the round is still active.
func TestAssistantClosedDuringDefense(t *testing.T) {
	setupArtifactFixture(t)
	stubAssistant(t, func(string) (string, error) { return "reply", nil })
	session := createSessionForTrack(t, "assist")
	postJSON(t, func(w http.ResponseWriter, r *http.Request) {
		handleRoundStart(w, r, session.ID, "rev-assist")
	}, "/api/v1/interviews/x/rounds/rev-assist/start", map[string]string{})

	stored, err := loadSession(session.ID)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	// Two minutes left, inside the five minute defense window.
	stored.Rounds[0].Deadline = time.Now().Add(2 * time.Minute).UTC().Format(time.RFC3339)
	if err := saveSession(stored); err != nil {
		t.Fatalf("save: %v", err)
	}

	rec := assistantMessage(t, session.ID, "rev-assist", map[string]interface{}{"message": "help"})
	if rec.Code != http.StatusConflict {
		t.Fatalf("expected 409 during defense, got %d", rec.Code)
	}
}

// A decision must point at a real assistant turn, and a repeat is a no-op.
func TestAssistantDecisionValidation(t *testing.T) {
	setupArtifactFixture(t)
	stubAssistant(t, func(string) (string, error) { return "reply", nil })
	session := createSessionForTrack(t, "assist")
	postJSON(t, func(w http.ResponseWriter, r *http.Request) {
		handleRoundStart(w, r, session.ID, "rev-assist")
	}, "/api/v1/interviews/x/rounds/rev-assist/start", map[string]string{})

	rec := assistantMessage(t, session.ID, "rev-assist", map[string]interface{}{"message": "help"})
	var out struct {
		Turns []AssistantTurn `json:"turns"`
	}
	json.Unmarshal(rec.Body.Bytes(), &out)
	turnID := out.Turns[1].ID

	decide := func(turnID, decision string) int {
		r := postJSON(t, func(w http.ResponseWriter, r *http.Request) {
			handleAssistantDecision(w, r, session.ID, "rev-assist")
		}, "/api/v1/interviews/x/rounds/rev-assist/assistant/decisions", map[string]interface{}{
			"turnId": turnID, "decision": decision,
		})
		return r.Code
	}

	if code := decide(turnID, "applied"); code != http.StatusOK {
		t.Fatalf("a valid decision should be accepted, got %d", code)
	}
	if code := decide(turnID, "applied"); code != http.StatusOK {
		t.Fatalf("a repeated decision should be a no-op, got %d", code)
	}
	if code := decide("does-not-exist", "applied"); code != http.StatusNotFound {
		t.Fatalf("an unknown turn should be 404, got %d", code)
	}
	if code := decide(turnID, "maybe"); code != http.StatusBadRequest {
		t.Fatalf("an invalid decision should be 400, got %d", code)
	}
}

func llmReviewFor(t *testing.T, sessionID, roundID string) *httptest.ResponseRecorder {
	t.Helper()
	return postJSON(t, func(w http.ResponseWriter, r *http.Request) {
		handleRoundLLMReview(w, r, sessionID, roundID)
	}, "/api/v1/interviews/x/rounds/"+roundID+"/llm-review", map[string]string{})
}

func finishRoundForTest(t *testing.T, sessionID, roundID string) {
	t.Helper()
	rec := postJSON(t, func(w http.ResponseWriter, r *http.Request) {
		handleRoundFinish(w, r, sessionID, roundID)
	}, "/api/v1/interviews/x/rounds/"+roundID+"/finish", map[string]interface{}{
		"files": map[string]string{"Main.py": "print(1)"},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("finish: %d %s", rec.Code, rec.Body.String())
	}
}

// A frozen round gets an LLM review section with real scores.
func TestLLMReviewIsRecorded(t *testing.T) {
	setupArtifactFixture(t)
	stubAssistant(t, func(string) (string, error) {
		return `{"outcome": 2, "reasoning": 3, "verification": 2, "notes": "Handles the base case, no tests shown."}`, nil
	})
	session := createSessionForTrack(t, "assist")
	postJSON(t, func(w http.ResponseWriter, r *http.Request) {
		handleRoundStart(w, r, session.ID, "rev-assist")
	}, "/api/v1/interviews/x/rounds/rev-assist/start", map[string]string{})
	finishRoundForTest(t, session.ID, "rev-assist")

	rec := llmReviewFor(t, session.ID, "rev-assist")
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Session InterviewSession   `json:"session"`
		Review  InterviewLLMReview `json:"llmReview"`
	}
	json.Unmarshal(rec.Body.Bytes(), &out)
	if out.Review.Status != "complete" {
		t.Fatalf("expected complete, got %q", out.Review.Status)
	}
	if out.Review.Dimensions["outcome"] != 2 || out.Review.Dimensions["reasoning"] != 3 {
		t.Fatalf("dimensions not parsed: %+v", out.Review.Dimensions)
	}
	if out.Review.Provider == "" || out.Review.Model == "" {
		t.Fatalf("provider/model not recorded: %+v", out.Review)
	}
	if !strings.Contains(out.Review.Notes, "base case") {
		t.Fatalf("notes not captured: %q", out.Review.Notes)
	}
}

// The review requires a frozen artifact.
func TestLLMReviewRequiresFrozenRound(t *testing.T) {
	setupArtifactFixture(t)
	stubAssistant(t, func(string) (string, error) {
		return `{"outcome":1,"reasoning":1,"verification":1,"notes":"x"}`, nil
	})
	session := createSessionForTrack(t, "assist")
	postJSON(t, func(w http.ResponseWriter, r *http.Request) {
		handleRoundStart(w, r, session.ID, "rev-assist")
	}, "/api/v1/interviews/x/rounds/rev-assist/start", map[string]string{})

	if rec := llmReviewFor(t, session.ID, "rev-assist"); rec.Code != http.StatusConflict {
		t.Fatalf("expected 409 before freeze, got %d", rec.Code)
	}
}

// A model that returns prose yields a visible error, never a silent zero score.
func TestLLMReviewHandlesUnparseableReply(t *testing.T) {
	setupArtifactFixture(t)
	stubAssistant(t, func(string) (string, error) { return "I think they did fine.", nil })
	session := createSessionForTrack(t, "assist")
	postJSON(t, func(w http.ResponseWriter, r *http.Request) {
		handleRoundStart(w, r, session.ID, "rev-assist")
	}, "/api/v1/interviews/x/rounds/rev-assist/start", map[string]string{})
	finishRoundForTest(t, session.ID, "rev-assist")

	rec := llmReviewFor(t, session.ID, "rev-assist")
	if rec.Code != http.StatusOK {
		t.Fatalf("an unparseable reply must not fail the request, got %d", rec.Code)
	}
	var out struct {
		Review InterviewLLMReview `json:"llmReview"`
	}
	json.Unmarshal(rec.Body.Bytes(), &out)
	if out.Review.Status != "error" {
		t.Fatalf("expected an error review, got %q", out.Review.Status)
	}
	if out.Review.Dimensions != nil {
		t.Fatalf("an error review must not carry scores: %+v", out.Review.Dimensions)
	}
}

// A review can be regenerated: it is not evidence awaiting approval.
func TestLLMReviewCanBeRegenerated(t *testing.T) {
	setupArtifactFixture(t)
	calls := 0
	stubAssistant(t, func(string) (string, error) {
		calls++
		return `{"outcome":2,"reasoning":2,"verification":2,"notes":"ok"}`, nil
	})
	session := createSessionForTrack(t, "assist")
	postJSON(t, func(w http.ResponseWriter, r *http.Request) {
		handleRoundStart(w, r, session.ID, "rev-assist")
	}, "/api/v1/interviews/x/rounds/rev-assist/start", map[string]string{})
	finishRoundForTest(t, session.ID, "rev-assist")

	if rec := llmReviewFor(t, session.ID, "rev-assist"); rec.Code != http.StatusOK {
		t.Fatalf("first review failed: %d", rec.Code)
	}
	if rec := llmReviewFor(t, session.ID, "rev-assist"); rec.Code != http.StatusOK {
		t.Fatalf("regeneration should be allowed, got %d", rec.Code)
	}
	if calls != 2 {
		t.Fatalf("expected 2 model calls, got %d", calls)
	}
}

// LLM-first: with no human review, the LLM review scores the round instead of leaving it
// pending. This is the behaviour the earlier draft model made impossible.
func TestLLMReviewScoresWithoutAHuman(t *testing.T) {
	setupArtifactFixture(t)
	stubAssistant(t, func(string) (string, error) {
		return `{"outcome": 2, "reasoning": 3, "verification": 1, "notes": "Clear path."}`, nil
	})
	session := createSessionForTrack(t, "rev")
	postJSON(t, func(w http.ResponseWriter, r *http.Request) {
		handleRoundStart(w, r, session.ID, "rev-design")
	}, "/api/v1/interviews/x/rounds/rev-design/start", map[string]string{})
	finishRoundForTest(t, session.ID, "rev-design")
	llmReviewFor(t, session.ID, "rev-design")

	rec := postJSON(t, func(w http.ResponseWriter, r *http.Request) {
		handleInterviewReport(w, r, session.ID)
	}, "/api/v1/interviews/x/report", map[string]string{})
	if rec.Code != http.StatusOK {
		t.Fatalf("report: %d %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Report InterviewReport `json:"report"`
	}
	json.Unmarshal(rec.Body.Bytes(), &out)
	var row InterviewReportRound
	for _, candidate := range out.Report.Rounds {
		if candidate.ID == "rev-design" {
			row = candidate
		}
	}
	if row.ID == "" {
		t.Fatal("rev-design row missing from the report")
	}
	if row.Source != "llm" {
		t.Fatalf("expected source llm, got %q", row.Source)
	}
	if !row.Complete {
		t.Fatal("a round with an LLM review should be complete")
	}
	if row.Reasoning != 0.75 || row.Verification != 0.25 {
		t.Fatalf("LLM dimensions not used: reasoning %v verification %v", row.Reasoning, row.Verification)
	}
	// 0.5*0.5 + 0.3*0.75 + 0.2*0.25
	if diff := row.RoundScore - 0.525; diff > 0.0001 || diff < -0.0001 {
		t.Fatalf("round score = %v, want 0.525", row.RoundScore)
	}
}

// A human review takes precedence over the LLM review when both exist.
func TestHumanReviewOverridesLLMReview(t *testing.T) {
	setupArtifactFixture(t)
	stubAssistant(t, func(string) (string, error) {
		return `{"outcome": 4, "reasoning": 4, "verification": 4, "notes": "great"}`, nil
	})
	session := createSessionForTrack(t, "rev")
	postJSON(t, func(w http.ResponseWriter, r *http.Request) {
		handleRoundStart(w, r, session.ID, "rev-design")
	}, "/api/v1/interviews/x/rounds/rev-design/start", map[string]string{})
	finishRoundForTest(t, session.ID, "rev-design")
	llmReviewFor(t, session.ID, "rev-design")

	rec := postJSON(t, func(w http.ResponseWriter, r *http.Request) {
		handleInterviewRating(w, r, session.ID)
	}, "/api/v1/interviews/x/ratings", map[string]interface{}{
		"roundId":    "rev-design",
		"dimensions": map[string]int{"outcome": 1, "reasoning": 1, "verification": 1},
		"notes":      "Thin.",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("rating: %d %s", rec.Code, rec.Body.String())
	}

	rec = postJSON(t, func(w http.ResponseWriter, r *http.Request) {
		handleInterviewReport(w, r, session.ID)
	}, "/api/v1/interviews/x/report", map[string]string{})
	var out struct {
		Report InterviewReport `json:"report"`
	}
	json.Unmarshal(rec.Body.Bytes(), &out)
	var row InterviewReportRound
	for _, candidate := range out.Report.Rounds {
		if candidate.ID == "rev-design" {
			row = candidate
		}
	}
	if row.Source != "human" {
		t.Fatalf("expected source human, got %q", row.Source)
	}
	if row.Reasoning != 0.25 {
		t.Fatalf("human reasoning should win, got %v", row.Reasoning)
	}
	if row.LLMReview == nil || row.LLMReview.Dimensions["reasoning"] != 4 {
		t.Fatal("the LLM review should still be visible in the report")
	}
}

// On an executable round the judge owns outcome, even when an LLM review exists. Checked
// directly on scoreRound because the artifact fixture has no judged round.
func TestExecutableOutcomeStaysAutomated(t *testing.T) {
	round := &InterviewRound{
		Evaluator: "exact",
		Verdict:   &InterviewVerdict{Passed: 2, Total: 4},
		LLMReview: &InterviewLLMReview{
			Status:     "complete",
			Dimensions: map[string]int{"outcome": 4, "reasoning": 4, "verification": 4},
		},
	}
	outcome, reasoning, verification, complete, source := scoreRound(round)
	if outcome != 0.5 {
		t.Fatalf("outcome must come from the judge (0.5), got %v", outcome)
	}
	if reasoning != 1 || verification != 1 {
		t.Fatalf("reasoning and verification should come from the review, got %v/%v", reasoning, verification)
	}
	if !complete || source != "llm" {
		t.Fatalf("expected complete with source llm, got %v/%q", complete, source)
	}
}

// With no evidence at all a round stays pending, not zero.
func TestNoEvidenceStaysPending(t *testing.T) {
	round := &InterviewRound{Evaluator: "none"}
	_, _, _, complete, source := scoreRound(round)
	if complete || source != "none" {
		t.Fatalf("expected pending, got complete=%v source=%q", complete, source)
	}
}

func notesSummaryFor(t *testing.T, sessionID, roundID string) *httptest.ResponseRecorder {
	t.Helper()
	return postJSON(t, func(w http.ResponseWriter, r *http.Request) {
		handleRoundNotesSummary(w, r, sessionID, roundID)
	}, "/api/v1/interviews/x/rounds/"+roundID+"/notes-summary", map[string]string{})
}

// The summary is built from the candidate's own notes and nothing else.
func TestNotesSummaryUsesCandidateNotes(t *testing.T) {
	setupArtifactFixture(t)
	var seenPrompt string
	stubAssistant(t, func(prompt string) (string, error) {
		seenPrompt = prompt
		return "- Considered Kafka\n- Left failure handling open\n- Probe ordering guarantees", nil
	})
	session := createSessionForTrack(t, "rev")
	postJSON(t, func(w http.ResponseWriter, r *http.Request) {
		handleRoundStart(w, r, session.ID, "rev-design")
	}, "/api/v1/interviews/x/rounds/rev-design/start", map[string]string{})
	postJSON(t, func(w http.ResponseWriter, r *http.Request) {
		handleRoundFinish(w, r, session.ID, "rev-design")
	}, "/api/v1/interviews/x/rounds/rev-design/finish", map[string]interface{}{
		"notes": "I would use Kafka for ingest and worry about ordering later.",
	})

	rec := notesSummaryFor(t, session.ID, "rev-design")
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(seenPrompt, "Kafka for ingest") {
		t.Fatalf("the prompt should carry the candidate notes, got %q", seenPrompt)
	}
	var out struct {
		Summary InterviewNotesSummary `json:"notesSummary"`
	}
	json.Unmarshal(rec.Body.Bytes(), &out)
	if out.Summary.Status != "complete" {
		t.Fatalf("expected complete, got %q", out.Summary.Status)
	}
	if !strings.Contains(out.Summary.Summary, "Kafka") {
		t.Fatalf("summary not stored: %q", out.Summary.Summary)
	}
	if out.Summary.Provider == "" || out.Summary.Model == "" {
		t.Fatalf("provider/model not recorded: %+v", out.Summary)
	}
}

// Summarising requires a frozen round and something to summarise.
func TestNotesSummaryGuards(t *testing.T) {
	setupArtifactFixture(t)
	stubAssistant(t, func(string) (string, error) { return "- ok", nil })
	session := createSessionForTrack(t, "rev")
	postJSON(t, func(w http.ResponseWriter, r *http.Request) {
		handleRoundStart(w, r, session.ID, "rev-design")
	}, "/api/v1/interviews/x/rounds/rev-design/start", map[string]string{})

	if rec := notesSummaryFor(t, session.ID, "rev-design"); rec.Code != http.StatusConflict {
		t.Fatalf("expected 409 before freeze, got %d", rec.Code)
	}

	postJSON(t, func(w http.ResponseWriter, r *http.Request) {
		handleRoundFinish(w, r, session.ID, "rev-design")
	}, "/api/v1/interviews/x/rounds/rev-design/finish", map[string]string{})
	if rec := notesSummaryFor(t, session.ID, "rev-design"); rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 with no notes, got %d", rec.Code)
	}
}

// A provider outage leaves a visible error and does not fail the request.
func TestNotesSummaryProviderOutage(t *testing.T) {
	setupArtifactFixture(t)
	stubAssistant(t, func(string) (string, error) { return "", fmt.Errorf("upstream down") })
	session := createSessionForTrack(t, "rev")
	postJSON(t, func(w http.ResponseWriter, r *http.Request) {
		handleRoundStart(w, r, session.ID, "rev-design")
	}, "/api/v1/interviews/x/rounds/rev-design/start", map[string]string{})
	postJSON(t, func(w http.ResponseWriter, r *http.Request) {
		handleRoundFinish(w, r, session.ID, "rev-design")
	}, "/api/v1/interviews/x/rounds/rev-design/finish", map[string]interface{}{
		"notes": "spoken notes here",
	})

	rec := notesSummaryFor(t, session.ID, "rev-design")
	if rec.Code != http.StatusOK {
		t.Fatalf("an outage must not fail the request, got %d", rec.Code)
	}
	var out struct {
		Summary InterviewNotesSummary `json:"notesSummary"`
	}
	json.Unmarshal(rec.Body.Bytes(), &out)
	if out.Summary.Status != "error" {
		t.Fatalf("expected error status, got %q", out.Summary.Status)
	}
}

// The summary reaches the reviewer through the report.
func TestNotesSummaryAppearsInReport(t *testing.T) {
	setupArtifactFixture(t)
	stubAssistant(t, func(string) (string, error) { return "- one\n- two", nil })
	session := createSessionForTrack(t, "rev")
	postJSON(t, func(w http.ResponseWriter, r *http.Request) {
		handleRoundStart(w, r, session.ID, "rev-design")
	}, "/api/v1/interviews/x/rounds/rev-design/start", map[string]string{})
	postJSON(t, func(w http.ResponseWriter, r *http.Request) {
		handleRoundFinish(w, r, session.ID, "rev-design")
	}, "/api/v1/interviews/x/rounds/rev-design/finish", map[string]interface{}{
		"notes": "notes for the report",
	})
	notesSummaryFor(t, session.ID, "rev-design")

	rec := postJSON(t, func(w http.ResponseWriter, r *http.Request) {
		handleInterviewReport(w, r, session.ID)
	}, "/api/v1/interviews/x/report", map[string]string{})
	var out struct {
		Report InterviewReport `json:"report"`
	}
	json.Unmarshal(rec.Body.Bytes(), &out)
	var found bool
	for _, row := range out.Report.Rounds {
		if row.ID == "rev-design" && row.NotesSummary != nil && row.NotesSummary.Summary != "" {
			found = true
		}
	}
	if !found {
		t.Fatal("the notes summary should be present in the report")
	}
}

func TestLLMProviderAllowlistIsConsistent(t *testing.T) {
	seen := map[string]bool{}
	for i := range llmProviders {
		p := &llmProviders[i]
		if p.ID == "" || p.Label == "" || p.Kind == "" || p.KeyEnv == "" {
			t.Fatalf("provider is missing required metadata: %+v", p)
		}
		if seen[p.ID] {
			t.Fatalf("duplicate provider id %q", p.ID)
		}
		seen[p.ID] = true
		if len(p.Models) == 0 {
			t.Fatalf("provider %q has no models", p.ID)
		}
		for _, m := range p.Models {
			if m.ID == "" || m.Label == "" {
				t.Fatalf("provider %q has an incomplete model: %+v", p.ID, m)
			}
		}
		if p.Kind != "gemini" && p.BaseURL == "" {
			t.Fatalf("provider %q has no base URL", p.ID)
		}
	}
}

// An unlisted model must be refused before any network call is attempted.
func TestLLMRejectsUnlistedModel(t *testing.T) {
	t.Setenv("GEMINI_API_KEY", "test-key")
	_, err := llmComplete("gemini", "gpt-4o", llmRequest{Prompt: "hi"})
	if err == nil || !strings.Contains(err.Error(), "not allowlisted") {
		t.Fatalf("expected an allowlist rejection, got %v", err)
	}
}

func TestLLMRejectsUnknownProvider(t *testing.T) {
	_, err := llmComplete("some-vendor", "some-model", llmRequest{Prompt: "hi"})
	if err == nil || !strings.Contains(err.Error(), "unknown provider") {
		t.Fatalf("expected an unknown provider rejection, got %v", err)
	}
}

// A missing key is reported by variable name and never by value.
func TestLLMMissingKeyNamesTheVariable(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "")
	_, err := llmComplete("openai", "gpt-6.2-sol", llmRequest{Prompt: "hi"})
	if err == nil {
		t.Fatal("expected an error with no key")
	}
	if !strings.Contains(err.Error(), "OPENAI_API_KEY") {
		t.Fatalf("error should name the variable, got %v", err)
	}
}

// The config endpoint exposes the allowlist and a configured flag, never a key.
func TestLLMConfigHidesKeys(t *testing.T) {
	t.Setenv("GEMINI_API_KEY", "super-secret-value")
	t.Setenv("OPENAI_API_KEY", "")

	req := httptest.NewRequest(http.MethodGet, "/api/v1/llm/config", nil)
	rec := httptest.NewRecorder()
	handleLLMConfig(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "super-secret-value") {
		t.Fatal("the response leaked a key value")
	}

	var out struct {
		Providers []struct {
			ID         string     `json:"id"`
			Configured bool       `json:"configured"`
			Models     []LLMModel `json:"models"`
		} `json:"providers"`
		Default struct {
			Provider string `json:"provider"`
			Model    string `json:"model"`
		} `json:"default"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(out.Providers) != len(llmProviders) {
		t.Fatalf("expected %d providers, got %d", len(llmProviders), len(out.Providers))
	}
	for _, p := range out.Providers {
		switch p.ID {
		case "gemini":
			if !p.Configured {
				t.Fatal("gemini should read as configured")
			}
		case "openai":
			if p.Configured {
				t.Fatal("openai should read as unconfigured")
			}
		}
	}
	if out.Default.Model == "" {
		t.Fatal("default model missing")
	}
}

// A session override must name an allowlisted pair, and a valid one is stored.
func TestSessionLLMSelection(t *testing.T) {
	setupArtifactFixture(t)
	t.Setenv("OPENAI_API_KEY", "test-key")
	session := createSessionForTrack(t, "rev")

	pick := func(provider, model string) int {
		rec := postJSON(t, func(w http.ResponseWriter, r *http.Request) {
			handleSessionLLM(w, r, session.ID)
		}, "/api/v1/interviews/x/llm", map[string]string{"provider": provider, "model": model})
		return rec.Code
	}

	if code := pick("openai", "gpt-6.2-sol"); code != http.StatusOK {
		t.Fatalf("a valid pair should be accepted, got %d", code)
	}
	if code := pick("openai", "gemini-2.5-pro"); code != http.StatusBadRequest {
		t.Fatalf("a model from another provider should be rejected, got %d", code)
	}
	if code := pick("nope", "gpt-6.2-sol"); code != http.StatusBadRequest {
		t.Fatalf("an unknown provider should be rejected, got %d", code)
	}

	stored, err := loadSession(session.ID)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if stored.LLMProvider != "openai" || stored.LLMModel != "gpt-6.2-sol" {
		t.Fatalf("override not stored: %q/%q", stored.LLMProvider, stored.LLMModel)
	}

	providerID, modelID := selectionForSession(stored)
	if providerID != "openai" || modelID != "gpt-6.2-sol" {
		t.Fatalf("selection should follow the override, got %q/%q", providerID, modelID)
	}
}

// A stale override that is no longer allowlisted falls back to the default.
func TestStaleLLMOverrideFallsBack(t *testing.T) {
	s := &InterviewSession{LLMProvider: "retired-vendor", LLMModel: "retired-model"}
	providerID, modelID := selectionForSession(s)
	provider := findProvider(providerID)
	if provider == nil || !provider.hasModel(modelID) {
		t.Fatalf("fallback produced a non-allowlisted pair: %q/%q", providerID, modelID)
	}
}

// --- question pools -------------------------------------------------------

func createPoolForTest(t *testing.T, body map[string]interface{}) *httptest.ResponseRecorder {
	t.Helper()
	return postJSON(t, handleInterviewPools, "/api/v1/interviews/pools", body)
}

const poolReply = `{"questions":[
  {"title":"Design a rate limiter","statement":"Design a distributed rate limiter for a public API.","primitive":"design"},
  {"title":"Review a cache layer","statement":"Review this caching approach and name the risks.","primitive":"review"},
  {"title":"Estimate storage","statement":"Estimate the storage needed for one year of events.","primitive":"written"},
  {"title":"Tell us about an outage","statement":"Describe an outage you owned and what you changed.","primitive":"behavioral"}
]}`

func TestPoolGenerationStoresQuestions(t *testing.T) {
	setupInterviewFixture(t)
	stubAssistant(t, func(string) (string, error) { return poolReply, nil })

	rec := createPoolForTest(t, map[string]interface{}{
		"company": "Canva", "role": "ML Engineer", "level": "Senior", "count": 4,
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Pool QuestionPool `json:"pool"`
	}
	json.Unmarshal(rec.Body.Bytes(), &out)
	if len(out.Pool.Questions) != 4 {
		t.Fatalf("expected 4 questions, got %d", len(out.Pool.Questions))
	}
	if out.Pool.Provider == "" || out.Pool.Model == "" {
		t.Fatalf("provider/model not recorded: %+v", out.Pool)
	}
	for _, q := range out.Pool.Questions {
		if q.ID == "" || q.Title == "" || q.Statement == "" {
			t.Fatalf("incomplete question stored: %+v", q)
		}
	}

	// It must be readable back from disk.
	loaded, err := loadPool(out.Pool.ID)
	if err != nil {
		t.Fatalf("pool not persisted: %v", err)
	}
	if len(loaded.Questions) != 4 {
		t.Fatalf("persisted pool lost questions: %d", len(loaded.Questions))
	}
}

// A bad model reply must not store a partial pool.
func TestPoolGenerationRejectsGarbage(t *testing.T) {
	setupInterviewFixture(t)
	stubAssistant(t, func(string) (string, error) { return "here are some questions!", nil })

	rec := createPoolForTest(t, map[string]interface{}{
		"company": "Canva", "role": "ML Engineer", "level": "Senior",
	})
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("expected 502, got %d", rec.Code)
	}
	pools, err := listPools()
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(pools) != 0 {
		t.Fatalf("a failed generation must not store a pool, found %d", len(pools))
	}
}

func TestPoolRequiresFormFields(t *testing.T) {
	setupInterviewFixture(t)
	stubAssistant(t, func(string) (string, error) { return poolReply, nil })
	if rec := createPoolForTest(t, map[string]interface{}{"company": "Canva"}); rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 without role and level, got %d", rec.Code)
	}
}

// A session with a pool draws statements for non-executable rounds only.
func TestSessionDrawsFromPool(t *testing.T) {
	setupArtifactFixture(t)
	stubAssistant(t, func(string) (string, error) { return poolReply, nil })

	rec := createPoolForTest(t, map[string]interface{}{
		"company": "Canva", "role": "ML Engineer", "level": "Senior", "count": 4,
	})
	var created struct {
		Pool QuestionPool `json:"pool"`
	}
	json.Unmarshal(rec.Body.Bytes(), &created)

	rec = postJSON(t, handleInterviewsRoot, "/api/v1/interviews", map[string]string{
		"track": "rev", "poolId": created.Pool.ID,
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create session: %d %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Session InterviewSession `json:"session"`
	}
	json.Unmarshal(rec.Body.Bytes(), &out)

	if out.Session.PoolID != created.Pool.ID {
		t.Fatalf("pool id not recorded: %q", out.Session.PoolID)
	}

	poolStatements := map[string]bool{}
	for _, q := range created.Pool.Questions {
		poolStatements[q.Statement] = true
	}

	usedQuestions := map[string]bool{}
	replaced := 0
	for _, round := range out.Session.Rounds {
		if round.DrawnQuestionID == "" {
			continue
		}
		replaced++
		if usedQuestions[round.DrawnQuestionID] {
			t.Fatalf("the same question was drawn twice: %q", round.DrawnQuestionTitle)
		}
		usedQuestions[round.DrawnQuestionID] = true
		if !poolStatements[round.Statement] {
			t.Fatalf("round statement is not from the pool: %q", round.Statement)
		}
	}
	if replaced == 0 {
		t.Fatal("no round drew a question from the pool")
	}
}

// An unknown pool is refused rather than silently ignored.
func TestSessionRejectsUnknownPool(t *testing.T) {
	setupArtifactFixture(t)
	rec := postJSON(t, handleInterviewsRoot, "/api/v1/interviews", map[string]string{
		"track": "rev", "poolId": "does-not-exist",
	})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for an unknown pool, got %d", rec.Code)
	}
}

// Executable rounds must keep their fixture-backed statement: a generated question has no
// test cases, so drawing one would create a round that can never be judged.
func TestDrawSkipsExecutableRounds(t *testing.T) {
	pool := &QuestionPool{
		ID: "p1",
		Questions: []PoolQuestion{
			{ID: "q1", Title: "A", Statement: "pool statement A", Primitive: "design"},
		},
	}
	executable := &InterviewRound{ID: "r1", Evaluator: "exact", Primitive: "code", Statement: "fixture statement"}
	human := &InterviewRound{ID: "r2", Evaluator: "none", Primitive: "design", Statement: "static statement"}

	drawQuestions(pool, []*InterviewRound{executable, human})

	if executable.Statement != "fixture statement" || executable.DrawnQuestionID != "" {
		t.Fatalf("an executable round must not be replaced: %+v", executable)
	}
	if human.Statement != "pool statement A" || human.DrawnQuestionID != "q1" {
		t.Fatalf("a non-executable round should draw: %+v", human)
	}
}

// With more rounds than questions, later rounds keep their original statement rather than
// repeating a question the candidate already saw.
func TestDrawDoesNotRepeatQuestions(t *testing.T) {
	pool := &QuestionPool{
		ID: "p1",
		Questions: []PoolQuestion{
			{ID: "q1", Title: "A", Statement: "s1", Primitive: "design"},
			{ID: "q2", Title: "B", Statement: "s2", Primitive: "design"},
		},
	}
	r1 := &InterviewRound{ID: "r1", Evaluator: "none", Primitive: "design", Statement: "orig1"}
	r2 := &InterviewRound{ID: "r2", Evaluator: "none", Primitive: "design", Statement: "orig2"}
	r3 := &InterviewRound{ID: "r3", Evaluator: "none", Primitive: "design", Statement: "orig3"}

	drawQuestions(pool, []*InterviewRound{r1, r2, r3})

	seen := map[string]bool{}
	for _, round := range []*InterviewRound{r1, r2, r3} {
		if round.DrawnQuestionID == "" {
			continue
		}
		if seen[round.DrawnQuestionID] {
			t.Fatalf("question repeated: %q", round.DrawnQuestionID)
		}
		seen[round.DrawnQuestionID] = true
	}
	if r3.DrawnQuestionID != "" || r3.Statement != "orig3" {
		t.Fatalf("the third round should keep its original statement: %+v", r3)
	}
}

// --- regressions from the branch review -----------------------------------

// The assistant endpoints must be reachable through the real router. The previous bug was
// an off-by-one in the segment count, and handler-level tests could not see it.
func TestAssistantRoutesAreReachableThroughRouter(t *testing.T) {
	setupArtifactFixture(t)
	stubAssistant(t, func(string) (string, error) { return "reply", nil })
	session := createSessionForTrack(t, "assist")
	postJSON(t, func(w http.ResponseWriter, r *http.Request) {
		handleRoundStart(w, r, session.ID, "rev-assist")
	}, "/api/v1/interviews/x/rounds/rev-assist/start", map[string]string{})

	// Post through handleInterviewRoutes, not the handler, so the routing itself is tested.
	call := func(path string, body map[string]interface{}) int {
		raw, _ := json.Marshal(body)
		req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(raw))
		rec := httptest.NewRecorder()
		handleInterviewRoutes(rec, req)
		return rec.Code
	}

	code := call("/api/v1/interviews/"+session.ID+"/rounds/rev-assist/assistant/messages",
		map[string]interface{}{"message": "help", "requestId": "r1"})
	if code != http.StatusOK {
		t.Fatalf("assistant messages should route, got %d", code)
	}
}

// A round that was never started cannot be finished.
func TestFinishRequiresActiveRound(t *testing.T) {
	setupInterviewFixture(t)
	session := createTestSession(t)
	rec := postJSON(t, func(w http.ResponseWriter, r *http.Request) {
		handleRoundFinish(w, r, session.ID, "r1")
	}, "/api/v1/interviews/x/rounds/r1/finish", map[string]interface{}{
		"files": map[string]string{"Main.py": "print(1)"},
	})
	if rec.Code != http.StatusConflict {
		t.Fatalf("expected 409 for a pending round, got %d", rec.Code)
	}
}

// A finish that arrives after the deadline must return the artifact frozen at the deadline,
// not accept fresher work.
func TestFinishAfterDeadlineKeepsFrozenArtifact(t *testing.T) {
	setupInterviewFixture(t)
	session := createTestSession(t)
	postJSON(t, func(w http.ResponseWriter, r *http.Request) {
		handleRoundStart(w, r, session.ID, "r1")
	}, "/api/v1/interviews/x/rounds/r1/start", map[string]string{})

	// The candidate saved something, then the deadline passed.
	postJSON(t, func(w http.ResponseWriter, r *http.Request) {
		handleRoundDraft(w, r, session.ID, "r1")
	}, "/api/v1/interviews/x/rounds/r1/draft", map[string]interface{}{
		"files": map[string]string{"Main.py": "print('at deadline')"},
	})

	stored, err := loadSession(session.ID)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	stored.Rounds[0].Deadline = time.Now().Add(-time.Minute).UTC().Format(time.RFC3339)
	if err := saveSession(stored); err != nil {
		t.Fatalf("save: %v", err)
	}

	// The late finish tries to submit different work.
	rec := postJSON(t, func(w http.ResponseWriter, r *http.Request) {
		handleRoundFinish(w, r, session.ID, "r1")
	}, "/api/v1/interviews/x/rounds/r1/finish", map[string]interface{}{
		"files": map[string]string{"Main.py": "print('after deadline')"},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d %s", rec.Code, rec.Body.String())
	}

	var out struct {
		Round InterviewRound `json:"round"`
	}
	json.Unmarshal(rec.Body.Bytes(), &out)
	if out.Round.Status != roundFrozen {
		t.Fatalf("expected frozen, got %q", out.Round.Status)
	}
	got := out.Round.Draft.Files["Main.py"]
	if strings.Contains(got, "after deadline") {
		t.Fatalf("a late finish must not replace the frozen work, got %q", got)
	}
	if !strings.Contains(got, "at deadline") {
		t.Fatalf("expected the work saved at the deadline, got %q", got)
	}
}

// A truncated model reply must not be read as explicit zeroes.
func TestLLMReviewRejectsMissingDimensions(t *testing.T) {
	setupArtifactFixture(t)
	stubAssistant(t, func(string) (string, error) {
		return `{"reasoning": 3, "notes": "only one dimension"}`, nil
	})
	session := createSessionForTrack(t, "assist")
	postJSON(t, func(w http.ResponseWriter, r *http.Request) {
		handleRoundStart(w, r, session.ID, "rev-assist")
	}, "/api/v1/interviews/x/rounds/rev-assist/start", map[string]string{})
	finishRoundForTest(t, session.ID, "rev-assist")

	rec := llmReviewFor(t, session.ID, "rev-assist")
	var out struct {
		Review InterviewLLMReview `json:"llmReview"`
	}
	json.Unmarshal(rec.Body.Bytes(), &out)
	if out.Review.Status != "error" {
		t.Fatalf("expected error for a truncated reply, got %q", out.Review.Status)
	}
	if out.Review.Dimensions != nil {
		t.Fatalf("a truncated reply must not produce scores: %+v", out.Review.Dimensions)
	}
}

// The redactor is the mechanism that stops a key reaching a response or a session file.
func TestRedactKeyRemovesCredentials(t *testing.T) {
	msg := `Post "https://example/v1?key=SECRET123": tls error`
	got := redactKey(msg, "SECRET123")
	if strings.Contains(got, "SECRET123") {
		t.Fatalf("key survived redaction: %q", got)
	}
	if !strings.Contains(got, "[redacted]") {
		t.Fatalf("redaction marker missing: %q", got)
	}
	// An empty key must not corrupt the message.
	if redactKey(msg, "") != msg {
		t.Fatal("empty key should leave the message untouched")
	}
}

// A track that repeats a template would produce duplicate round ids.
func TestTrackWithDuplicateTemplateIsRejected(t *testing.T) {
	root := setupInterviewFixture(t)
	writeJSONFile(t, filepath.Join(root, "tracks", "dup.json"), map[string]interface{}{
		"id": "dup", "title": "Dup", "description": "t",
		"rounds": []string{"r1", "r1"},
	})
	rec := postJSON(t, handleInterviewsRoot, "/api/v1/interviews", map[string]string{"track": "dup"})
	if rec.Code == http.StatusCreated {
		t.Fatal("a track with duplicate round ids should be refused")
	}
}
