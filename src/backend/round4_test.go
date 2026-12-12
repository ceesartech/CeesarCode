package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// --- projection and pools ---------------------------------------------------

func TestCandidateViewHidesNotesSummaryAndPool(t *testing.T) {
	s := &InterviewSession{ID: "s", PoolID: "pool-1", PoolLabel: "Acme SWE", Rounds: []*InterviewRound{{
		ID: "r", DrawnQuestionID: "q7",
		NotesSummary: &InterviewNotesSummary{Summary: "probe their caching story", Status: "complete"},
	}}}
	t.Setenv("CQ_INTERVIEWER_TOKEN", "tok")
	view := sessionView(httptest.NewRequest(http.MethodGet, "/x", nil), s)
	if view.PoolID != "" || view.PoolLabel != "" || view.Rounds[0].DrawnQuestionID != "" {
		t.Fatal("pool identifiers would let a candidate draw from the bank")
	}
	if view.Rounds[0].NotesSummary != nil {
		t.Fatal("the notes summary is reviewer guidance")
	}
	if s.PoolID == "" || s.Rounds[0].NotesSummary == nil {
		t.Fatal("projection must not mutate the stored session")
	}
}

func TestPooledSessionCreationNeedsToken(t *testing.T) {
	setupInterviewFixture(t)
	t.Setenv("CQ_INTERVIEWER_TOKEN", "tok")
	raw, _ := json.Marshal(map[string]string{"track": "swe", "poolId": "anything"})
	rec := httptest.NewRecorder()
	handleInterviewsRoot(rec, httptest.NewRequest(http.MethodPost, "/api/v1/interviews", strings.NewReader(string(raw))))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("a candidate must not choose a question pool, got %d", rec.Code)
	}
}

// --- publication seals the session -----------------------------------------

func publishForced(t *testing.T, id string) {
	t.Helper()
	rec := httptest.NewRecorder()
	handleInterviewPublish(rec, httptest.NewRequest(http.MethodPost, "/x", strings.NewReader(`{"force":true}`)), id)
	if rec.Code != http.StatusOK {
		t.Fatalf("publish: %d %s", rec.Code, rec.Body.String())
	}
}

func TestPublishedSessionRejectsWrites(t *testing.T) {
	setupArtifactFixture(t)
	session := createSessionForTrack(t, "assist")
	postJSON(t, func(w http.ResponseWriter, r *http.Request) { handleRoundStart(w, r, session.ID, "rev-assist") }, "/x", map[string]string{})
	publishForced(t, session.ID)

	draft := map[string]interface{}{"files": map[string]string{"Main.py": "print(2)"}, "language": "python"}
	cases := map[string]func(http.ResponseWriter, *http.Request){
		"draft": func(w http.ResponseWriter, r *http.Request) { handleRoundDraft(w, r, session.ID, "rev-assist") },
		"run":   func(w http.ResponseWriter, r *http.Request) { handleRoundRun(w, r, session.ID, "rev-assist") },
		"assistant": func(w http.ResponseWriter, r *http.Request) {
			handleAssistantMessage(w, r, session.ID, "rev-assist")
		},
		"decision": func(w http.ResponseWriter, r *http.Request) {
			handleAssistantDecision(w, r, session.ID, "rev-assist")
		},
		"rating": func(w http.ResponseWriter, r *http.Request) { handleInterviewRating(w, r, session.ID) },
	}
	for name, h := range cases {
		body := draft
		if name == "assistant" {
			body = map[string]interface{}{"message": "hi"}
		}
		if rec := postJSON(t, h, "/x", body); rec.Code != http.StatusConflict {
			t.Fatalf("%s after publish should be 409, got %d", name, rec.Code)
		}
	}
}

func TestPublishedReportIsASnapshot(t *testing.T) {
	setupInterviewFixture(t)
	session := createTestSession(t)
	publishForced(t, session.ID)

	before := httptest.NewRecorder()
	handleInterviewReport(before, httptest.NewRequest(http.MethodGet, "/x", nil), session.ID)

	// Evidence that lands after publication, such as a slow verdict, must not change it.
	interviewMu.Lock()
	s, _ := loadSession(session.ID)
	s.CandidateLabel = "changed-after-publish"
	if err := saveSession(s); err != nil {
		t.Fatalf("save: %v", err)
	}
	interviewMu.Unlock()

	after := httptest.NewRecorder()
	handleInterviewReport(after, httptest.NewRequest(http.MethodGet, "/x", nil), session.ID)
	if before.Body.String() != after.Body.String() {
		t.Fatal("the published report changed after publication")
	}
	dir, _ := sessionDir(session.ID)
	if _, err := os.Stat(filepath.Join(dir, "report.json")); err != nil {
		t.Fatalf("the sealed report should be on disk: %v", err)
	}
}

func TestLLMReviewIsDiscardedIfPublishedMeanwhile(t *testing.T) {
	setupArtifactFixture(t)
	session := createSessionForTrack(t, "rev")
	postJSON(t, func(w http.ResponseWriter, r *http.Request) { handleRoundStart(w, r, session.ID, "rev-design") }, "/x", map[string]string{})
	postJSON(t, func(w http.ResponseWriter, r *http.Request) { handleRoundFinish(w, r, session.ID, "rev-design") }, "/x", map[string]string{})

	inFlight := make(chan struct{})
	release := make(chan struct{})
	stubAssistant(t, func(string) (string, error) {
		close(inFlight)
		<-release
		return `{"outcome":4,"reasoning":4,"verification":4,"notes":"late"}`, nil
	})
	result := make(chan int, 1)
	go func() { result <- llmReviewFor(t, session.ID, "rev-design").Code }()
	<-inFlight
	publishForced(t, session.ID)
	close(release)
	if code := <-result; code != http.StatusConflict {
		t.Fatalf("a review finishing after publication must be discarded, got %d", code)
	}
}

// --- judging ----------------------------------------------------------------

func TestBusySandboxLeavesJudgingPending(t *testing.T) {
	s, hash := pendingJudgedSession(t)
	original := judgeRetryDelay
	judgeRetryDelay = time.Hour // the retry must not fire during the test
	t.Cleanup(func() { judgeRetryDelay = original })
	stubJudge(t, func(*InterviewRound) (*InterviewVerdict, error) { return nil, errExecCapacity })

	runJudge(s.ID, "r1", hash)
	got, _ := loadSession(s.ID)
	r := got.Rounds[0]
	if r.JudgeStatus != judgePending || r.Verdict != nil {
		t.Fatalf("a busy sandbox is retryable, not a judge error: %+v", r)
	}
	if strings.Contains(strings.Join(r.IntegrityFlags, ","), "judge-error") {
		t.Fatal("capacity exhaustion must not be flagged as a judge failure")
	}
}

func TestFreezeFailureIsReportedNotHidden(t *testing.T) {
	root := t.TempDir()
	t.Setenv("CQ_INTERVIEW_DIR", root)
	// A file where the sessions directory should be makes every save fail.
	if err := os.WriteFile(filepath.Join(root, "sessions"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	s := &InterviewSession{ID: "s1", Rounds: []*InterviewRound{{ID: "r1", Status: roundActive, Evaluator: "none"}}}
	if err := freezeRound(s, s.Rounds[0]); err == nil {
		t.Fatal("a freeze that was not persisted must return an error")
	}
}

// --- LLM budget ------------------------------------------------------------

func TestCandidateCannotUseTheInterviewerReserve(t *testing.T) {
	t.Setenv("LLM_MAX_CALLS_PER_MINUTE", "4")
	llmBudget.Lock()
	llmBudget.calls = nil
	llmBudget.Unlock()
	t.Cleanup(func() {
		llmBudget.Lock()
		llmBudget.calls = nil
		llmBudget.Unlock()
	})
	now := time.Now()
	for i := 0; i < 3; i++ {
		if err := takeLLMBudget(now, true); err != nil {
			t.Fatalf("candidate call %d should fit in 75%% of 4: %v", i+1, err)
		}
	}
	if err := takeLLMBudget(now, true); !errors.Is(err, errLLMBudget) {
		t.Fatalf("the fourth candidate call must hit the reserve, got %v", err)
	}
	if err := takeLLMBudget(now, false); err != nil {
		t.Fatalf("an interviewer call can use the reserve: %v", err)
	}
	if candidateBudget(1) != 1 {
		t.Fatal("a budget of one must still let the assistant work")
	}
}

func TestThrottledAssistantRecordsNothing(t *testing.T) {
	setupArtifactFixture(t)
	session := createSessionForTrack(t, "assist")
	postJSON(t, func(w http.ResponseWriter, r *http.Request) { handleRoundStart(w, r, session.ID, "rev-assist") }, "/x", map[string]string{})
	original := llmCompleteFn
	llmCompleteFn = func(string, string, llmRequest) (string, error) { return "", errLLMBudget }
	t.Cleanup(func() { llmCompleteFn = original })

	rec := assistantMessage(t, session.ID, "rev-assist", map[string]interface{}{"message": "hi"})
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("throttling should be 429, got %d", rec.Code)
	}
	got, _ := loadSession(session.ID)
	if len(got.AssistantTurns) != 0 {
		t.Fatalf("a throttled call must not grow the transcript, got %d turns", len(got.AssistantTurns))
	}
}

// --- startup, transport, static files --------------------------------------

func TestStartupSecurityRules(t *testing.T) {
	clear := func() {
		for _, k := range []string{"CQ_INTERVIEWER_TOKEN", "CQ_PUBLISHED_ADDR", "CQ_SANDBOX_SCOPE", "CQ_TLS_CERT", "CQ_TLS_KEY", "CQ_BEHIND_TLS_PROXY"} {
			t.Setenv(k, "")
		}
	}

	clear()
	if err := validateStartupSecurity("127.0.0.1"); err != nil {
		t.Fatalf("loopback practice mode must start: %v", err)
	}

	clear()
	t.Setenv("CQ_INTERVIEWER_TOKEN", "tok")
	if err := validateStartupSecurity("0.0.0.0"); err == nil || !strings.Contains(err.Error(), "plain HTTP") {
		t.Fatalf("a reachable server must not send the token over plain HTTP, got %v", err)
	}
	t.Setenv("CQ_BEHIND_TLS_PROXY", "1")
	if err := validateStartupSecurity("0.0.0.0"); err != nil {
		t.Fatalf("a declared TLS proxy should be accepted: %v", err)
	}

	clear()
	t.Setenv("CQ_INTERVIEWER_TOKEN", "tok")
	t.Setenv("CQ_PUBLISHED_ADDR", "127.0.0.1:8080")
	if err := validateStartupSecurity("0.0.0.0"); err != nil {
		t.Fatalf("a container published only to loopback needs no TLS: %v", err)
	}

	clear()
	t.Setenv("CQ_INTERVIEWER_TOKEN", "tok")
	t.Setenv("CQ_SANDBOX_SCOPE", "volume")
	if err := validateStartupSecurity("127.0.0.1"); err == nil || !strings.Contains(err.Error(), "volume") {
		t.Fatalf("a shared sandbox volume must be refused for real interviews, got %v", err)
	}
	t.Setenv("CQ_INTERVIEWER_TOKEN", "")
	if err := validateStartupSecurity("127.0.0.1"); err != nil {
		t.Fatalf("practice mode may use the volume fallback: %v", err)
	}

	clear()
	t.Setenv("CQ_TLS_CERT", "/only/cert.pem")
	if err := validateStartupSecurity("127.0.0.1"); err == nil {
		t.Fatal("a certificate without a key must be refused")
	}
	t.Setenv("CQ_TLS_KEY", "/missing/key.pem")
	if err := validateStartupSecurity("127.0.0.1"); err == nil {
		t.Fatal("unreadable TLS files must be refused at startup")
	}
}

func TestAPIResponsesAreNotCacheable(t *testing.T) {
	h := noStoreAPI(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/interviews/x", nil))
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("API responses must be no-store")
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/assets/app.js", nil))
	if rec.Header().Get("Cache-Control") != "" {
		t.Fatal("static assets keep their normal caching")
	}
}

func TestStaticHandlerRefusesIndexSymlinkEscape(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	os.WriteFile(filepath.Join(root, "index.html"), []byte("<html>"), 0o644)
	os.WriteFile(filepath.Join(outside, "secret.html"), []byte("TOP-SECRET"), 0o644)
	if err := os.Mkdir(filepath.Join(root, "docs"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "secret.html"), filepath.Join(root, "docs", "index.html")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	rec := httptest.NewRecorder()
	staticHandler(root).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/docs/", nil))
	if strings.Contains(rec.Body.String(), "TOP-SECRET") {
		t.Fatalf("an index.html symlink out of the web root was served (%d)", rec.Code)
	}
}
