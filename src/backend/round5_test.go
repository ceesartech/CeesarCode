package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// --- infrastructure errors are never scored --------------------------------

func TestJudgeOutputWithAnyInternalErrorIsNotScored(t *testing.T) {
	// The overall verdict claims a time limit, but one case failed in the infrastructure.
	masked := []byte(`{"verdict":"Time Limit Exceeded","tests":[
		{"name":"01","status":"AC","time_ms":4},
		{"name":"02","status":"IE","time_ms":0},
		{"name":"03","status":"TLE","time_ms":0}]}`)
	if v, err := parseJudgeOutput(masked); err == nil {
		t.Fatalf("an IE case must make the result an infrastructure error, got %+v", v)
	}
	ok := []byte(`{"verdict":"Rejected","tests":[{"name":"01","status":"AC"},{"name":"02","status":"WA"}]}`)
	v, err := parseJudgeOutput(ok)
	if err != nil || v.Passed != 1 || v.Total != 2 {
		t.Fatalf("a normal verdict should parse: %+v %v", v, err)
	}
}

// --- deadline freezes that cannot be saved fail the request ----------------

func TestUnsavableDeadlineFreezeFailsTheRequest(t *testing.T) {
	setupArtifactFixture(t)
	session := createSessionForTrack(t, "assist")
	postJSON(t, func(w http.ResponseWriter, r *http.Request) { handleRoundStart(w, r, session.ID, "rev-assist") }, "/x", map[string]string{})

	interviewMu.Lock()
	s, _ := loadSession(session.ID)
	findRound(s, "rev-assist").Deadline = time.Now().Add(-time.Minute).UTC().Format(time.RFC3339)
	if err := saveSession(s); err != nil {
		t.Fatal(err)
	}
	interviewMu.Unlock()

	dir, _ := sessionDir(session.ID)
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(dir, 0o755) })

	rec := postJSON(t, func(w http.ResponseWriter, r *http.Request) { handleRoundFinish(w, r, session.ID, "rev-assist") }, "/x", map[string]string{})
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("finish must not report a freeze that was not saved, got %d", rec.Code)
	}
}

// --- publication -----------------------------------------------------------

func TestPublishWritesTheSnapshotBeforePublishing(t *testing.T) {
	setupInterviewFixture(t)
	session := createTestSession(t)
	dir, _ := sessionDir(session.ID)
	// A directory where the temporary snapshot file goes makes the snapshot write fail.
	if err := os.Mkdir(filepath.Join(dir, "report.json.tmp"), 0o755); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	handleInterviewPublish(rec, httptest.NewRequest(http.MethodPost, "/x", strings.NewReader(`{"force":true}`)), session.ID)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("a failed snapshot must fail the publish, got %d", rec.Code)
	}
	got, _ := loadSession(session.ID)
	if got.Status == "published" {
		t.Fatal("the session must not be published without its sealed report")
	}
}

func TestSealedSessionWithoutSnapshotFailsClosed(t *testing.T) {
	setupInterviewFixture(t)
	session := createTestSession(t)
	publishForced(t, session.ID)
	dir, _ := sessionDir(session.ID)
	if err := os.Remove(filepath.Join(dir, "report.json")); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	handleInterviewReport(rec, httptest.NewRequest(http.MethodGet, "/x", nil), session.ID)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("a sealed session must not fall back to live evidence, got %d", rec.Code)
	}
}

func TestLegacyPublishedSessionFallsBackToLiveReport(t *testing.T) {
	setupInterviewFixture(t)
	session := createTestSession(t)
	interviewMu.Lock()
	s, _ := loadSession(session.ID)
	s.Status = "published" // published before snapshots existed: no report.json, not sealed
	if err := saveSession(s); err != nil {
		t.Fatal(err)
	}
	interviewMu.Unlock()
	rec := httptest.NewRecorder()
	handleInterviewReport(rec, httptest.NewRequest(http.MethodGet, "/x", nil), session.ID)
	if rec.Code != http.StatusOK {
		t.Fatalf("a legacy published session should still report, got %d", rec.Code)
	}
}

func TestFinishRetryAfterPublishIsIdempotent(t *testing.T) {
	setupArtifactFixture(t)
	session := createSessionForTrack(t, "rev")
	postJSON(t, func(w http.ResponseWriter, r *http.Request) { handleRoundStart(w, r, session.ID, "rev-design") }, "/x", map[string]string{})
	finish := func() *httptest.ResponseRecorder {
		return postJSON(t, func(w http.ResponseWriter, r *http.Request) { handleRoundFinish(w, r, session.ID, "rev-design") }, "/x", map[string]string{})
	}
	if rec := finish(); rec.Code != http.StatusOK {
		t.Fatalf("first finish: %d", rec.Code)
	}
	publishForced(t, session.ID)
	if rec := finish(); rec.Code != http.StatusOK {
		t.Fatalf("a retried finish of a frozen round should return it, got %d", rec.Code)
	}
}

// --- judging backoff --------------------------------------------------------

func TestPollingCannotBypassJudgeBackoff(t *testing.T) {
	s, hash := pendingJudgedSession(t)
	original := judgeRetryDelay
	judgeRetryDelay = time.Hour
	t.Cleanup(func() {
		judgeRetryDelay = original
		judgeNotBefore.Delete(s.ID + "/r1")
	})
	stubJudge(t, func(*InterviewRound) (*InterviewVerdict, error) { return nil, errExecCapacity })

	runJudge(s.ID, "r1", hash)
	got, _ := loadSession(s.ID)
	if started := schedulePendingJudges(got); started != 0 {
		t.Fatalf("a poll during backoff must not restart judging, started %d", started)
	}
}

// --- budget, projection, addresses -----------------------------------------

func TestCandidateBudgetKeepsAReserveAtSmallLimits(t *testing.T) {
	for total, want := range map[int]int{1: 1, 2: 1, 3: 2, 4: 3, 30: 22} {
		if got := candidateBudget(total); got != want {
			t.Fatalf("candidateBudget(%d) = %d, want %d", total, got, want)
		}
	}
}

func TestCandidateViewHidesReviewerCounters(t *testing.T) {
	t.Setenv("CQ_INTERVIEWER_TOKEN", "tok")
	s := &InterviewSession{ID: "s", Rounds: []*InterviewRound{{ID: "r", LLMReviewRev: 3, NotesSummaryRev: 2}}}
	r := sessionView(httptest.NewRequest(http.MethodGet, "/x", nil), s).Rounds[0]
	if r.LLMReviewRev != 0 || r.NotesSummaryRev != 0 {
		t.Fatal("request counters reveal reviewer activity")
	}
}

func TestLoopbackHostnamesAreResolved(t *testing.T) {
	if !isLoopbackBind("localhost") {
		t.Fatal("localhost resolves to loopback here")
	}
	if isLoopbackBind("cq-no-such-host.invalid") {
		t.Fatal("an unresolvable name must not count as loopback")
	}
}
