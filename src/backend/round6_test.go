package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"testing"
	"time"
)

// --- the judge budget fits the fixture ------------------------------------

func writeCases(t *testing.T, dir, ext string, n int) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < n; i++ {
		if err := os.WriteFile(filepath.Join(dir, strconv.Itoa(i)+ext), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestJudgeBudgetIsSizedToTheFixture(t *testing.T) {
	t.Setenv("JUDGE_DEADLINE_SECONDS", "")
	t.Setenv("JUDGE_DEADLINE_MAX_SECONDS", "")

	small := t.TempDir()
	writeCases(t, filepath.Join(small, "public"), ".in", 3)
	if got := judgeDeadlineSeconds(small, 10, "exact"); got != 300 {
		t.Fatalf("a small suite keeps the 300 s floor, got %d", got)
	}

	large := t.TempDir()
	writeCases(t, filepath.Join(large, "public"), ".in", 100)
	if got := judgeDeadlineSeconds(large, 10, "exact"); got != 100*(10+5)+30 {
		t.Fatalf("a long suite needs every case's full limit plus overhead, got %d", got)
	}
	if got := judgeDeadlineSeconds(large, 10, "metric"); got != 1800 {
		t.Fatalf("checker suites double the per-case cost and are capped at 1800 s, got %d", got)
	}

	sql := t.TempDir()
	writeCases(t, filepath.Join(sql, "sql", "public"), ".out", 40)
	if got := judgeDeadlineSeconds(sql, 10, "exact"); got != 40*(10+5)+30 {
		t.Fatalf("SQL suites are counted by their expected outputs, got %d", got)
	}
}

// --- responses are written after the session lock is released --------------

type lockProbeWriter struct {
	header         http.Header
	lockFreeOnSend bool
	status         int
	body           []byte
}

func (p *lockProbeWriter) Header() http.Header { return p.header }
func (p *lockProbeWriter) WriteHeader(code int) {
	p.status = code
	// If the handler still held the lock while sending, a slow client would stall everyone.
	if interviewMu.TryLock() {
		p.lockFreeOnSend = true
		interviewMu.Unlock()
	}
}
func (p *lockProbeWriter) Write(b []byte) (int, error) {
	p.body = append(p.body, b...)
	return len(b), nil
}

func TestResponsesAreSentAfterTheLockIsReleased(t *testing.T) {
	handler := writeAfterReturn(func(w http.ResponseWriter, r *http.Request) {
		interviewMu.Lock()
		defer interviewMu.Unlock()
		writeJSON(w, http.StatusTeapot, map[string]string{"ok": "yes"})
	})
	probe := &lockProbeWriter{header: http.Header{}}
	handler(probe, httptest.NewRequest(http.MethodGet, "/x", nil))

	if !probe.lockFreeOnSend {
		t.Fatal("the response was sent while the session lock was held")
	}
	if probe.status != http.StatusTeapot || probe.header.Get("Content-Type") != "application/json" {
		t.Fatalf("status and headers must survive buffering: %d %q", probe.status, probe.header.Get("Content-Type"))
	}
	var body map[string]string
	if err := json.Unmarshal(probe.body, &body); err != nil || body["ok"] != "yes" {
		t.Fatalf("body must survive buffering: %s", probe.body)
	}
}

// --- finish does not wait for the judge ------------------------------------

func TestFinishReturnsWhileJudgingRuns(t *testing.T) {
	t.Setenv("CQ_INTERVIEW_DIR", t.TempDir())
	t.Setenv("CQ_INTERVIEWER_TOKEN", "")
	s := &InterviewSession{ID: "async-s", Status: "active", Rounds: []*InterviewRound{{
		ID: "r1", Evaluator: "exact", Primitive: "code", Status: roundActive,
		Draft: InterviewDraft{Language: "python", Files: map[string]string{"Main.py": "print(1)"}},
	}}}
	if err := saveSession(s); err != nil {
		t.Fatal(err)
	}

	inFlight := make(chan struct{})
	release := make(chan struct{})
	stubJudge(t, func(*InterviewRound) (*InterviewVerdict, error) {
		close(inFlight)
		<-release
		return &InterviewVerdict{Verdict: "Accepted", Passed: 1, Total: 1}, nil
	})

	rec := postJSON(t, func(w http.ResponseWriter, r *http.Request) { handleRoundFinish(w, r, s.ID, "r1") }, "/x", map[string]string{})
	if rec.Code != http.StatusOK {
		t.Fatalf("finish: %d %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Round InterviewRound `json:"round"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Round.JudgeStatus != judgePending {
		t.Fatalf("finish should return with judging pending, got %q", resp.Round.JudgeStatus)
	}

	<-inFlight // the judge really is running in the background
	close(release)
	// Wait for the background judge to finish before the temporary directory is removed.
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, busy := judging.Load(s.ID + "/r1"); !busy {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the background judge did not finish")
		}
		runtime.Gosched()
	}
	got, _ := loadSession(s.ID)
	if got.Rounds[0].JudgeStatus != judgeComplete {
		t.Fatalf("the background judge should complete the round, got %q", got.Rounds[0].JudgeStatus)
	}
}

// --- judging leaves sandbox slots for interactive runs ---------------------

func TestJudgingLeavesSlotsForRuns(t *testing.T) {
	for slots, want := range map[int]int{0: 1, 1: 1, 2: 1, 3: 2, 4: 3, 10: 8} {
		if got := judgeConcurrency(slots); got != want {
			t.Fatalf("judgeConcurrency(%d) = %d, want %d", slots, got, want)
		}
	}
}

func TestStaleRetryForgetsItsBookkeeping(t *testing.T) {
	s, _ := pendingJudgedSession(t)
	key := s.ID + "/r1"
	judgeCapacityRetries.Store(key, 3)
	judgeNotBefore.Store(key, time.Now().Add(time.Hour))
	t.Cleanup(func() { forgetJudgeRetries(key) })

	// A retry that fires for an artifact the round no longer holds is dropped, and so is its
	// bookkeeping.
	runJudge(s.ID, "r1", "stale-hash")
	if _, ok := judgeCapacityRetries.Load(key); ok {
		t.Fatal("the retry counter leaked")
	}
	if _, ok := judgeNotBefore.Load(key); ok {
		t.Fatal("the backoff marker leaked")
	}
}

// --- capacity retries are bounded -------------------------------------------

func TestCapacityRetriesAreBounded(t *testing.T) {
	s, hash := pendingJudgedSession(t)
	original := judgeMaxCapacityRetries
	judgeMaxCapacityRetries = 0
	t.Cleanup(func() {
		judgeMaxCapacityRetries = original
		judgeCapacityRetries.Delete(s.ID + "/r1")
	})
	stubJudge(t, func(*InterviewRound) (*InterviewVerdict, error) { return nil, errExecCapacity })

	runJudge(s.ID, "r1", hash)
	got, _ := loadSession(s.ID)
	if got.Rounds[0].JudgeStatus != judgeError {
		t.Fatalf("a sandbox busy past the retry limit must end as a judge error, got %q", got.Rounds[0].JudgeStatus)
	}
}
