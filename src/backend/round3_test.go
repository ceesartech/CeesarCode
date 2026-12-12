package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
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

// --- candidate projection ---------------------------------------------------

func TestCandidateViewHidesReviewerEvidence(t *testing.T) {
	s := &InterviewSession{ID: "s", Rounds: []*InterviewRound{{
		ID: "r", PrivateFixture: "secret/v1",
		Rating:    &InterviewRating{Notes: "reviewer only"},
		Verdict:   &InterviewVerdict{Verdict: "Rejected", Passed: 1, Total: 2, Tests: []InterviewTestSummary{{Name: "01", Status: "WA", TimeMS: 9}}},
		LLMReview: &InterviewLLMReview{Notes: "candidate feedback", Status: "complete"},
	}}}

	t.Setenv("CQ_INTERVIEWER_TOKEN", "tok")
	candidate := sessionView(httptest.NewRequest(http.MethodGet, "/x", nil), s)
	round := candidate.Rounds[0]
	if round.Rating != nil {
		t.Fatal("a candidate must not see the human rating")
	}
	if round.Verdict == nil || round.Verdict.Tests != nil {
		t.Fatal("a candidate sees the pass count but not per-test results")
	}
	if round.Verdict.Passed != 1 || round.Verdict.Total != 2 {
		t.Fatal("the pass count should survive projection")
	}
	if round.PrivateFixture != "" {
		t.Fatal("the private fixture reference must not leak")
	}
	if round.LLMReview == nil {
		t.Fatal("the LLM review is candidate feedback and should stay visible")
	}
	if s.Rounds[0].Rating == nil {
		t.Fatal("projection must not mutate the stored session")
	}

	req := httptest.NewRequest(http.MethodGet, "/x", nil)
	req.Header.Set(interviewerTokenHeader, "tok")
	if sessionView(req, s).Rounds[0].Rating == nil {
		t.Fatal("an interviewer sees the rating")
	}
}

func TestReportIsGatedForCandidates(t *testing.T) {
	setupInterviewFixture(t)
	session := createTestSession(t)
	t.Setenv("CQ_INTERVIEWER_TOKEN", "tok")

	get := func(token string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/x", nil)
		if token != "" {
			req.Header.Set(interviewerTokenHeader, token)
		}
		rec := httptest.NewRecorder()
		handleInterviewReport(rec, req, session.ID)
		return rec
	}
	if rec := get(""); rec.Code != http.StatusForbidden {
		t.Fatalf("an unpublished report should be 403 for a candidate, got %d", rec.Code)
	}
	if rec := get("tok"); rec.Code != http.StatusOK {
		t.Fatalf("an interviewer reads the report, got %d", rec.Code)
	}

	pub := httptest.NewRequest(http.MethodPost, "/x", strings.NewReader(`{"force":true}`))
	pub.Header.Set(interviewerTokenHeader, "tok")
	handleInterviewPublish(httptest.NewRecorder(), pub, session.ID)

	rec := get("")
	if rec.Code != http.StatusOK {
		t.Fatalf("a published report is readable, got %d", rec.Code)
	}
	if strings.Contains(rec.Body.String(), `"rounds"`) {
		t.Fatal("a candidate gets the candidate view, not the reviewer breakdown")
	}
	if !strings.Contains(rec.Body.String(), "candidateView") {
		t.Fatal("the candidate view should be present")
	}
}

// --- gated AI and pools -----------------------------------------------------

func TestLLMReviewNeedsTokenAndStopsAfterPublish(t *testing.T) {
	setupArtifactFixture(t)
	stubAssistant(t, func(string) (string, error) {
		return `{"outcome":2,"reasoning":2,"verification":2,"notes":"ok"}`, nil
	})
	session := createSessionForTrack(t, "rev")
	postJSON(t, func(w http.ResponseWriter, r *http.Request) { handleRoundStart(w, r, session.ID, "rev-design") }, "/x", map[string]string{})
	postJSON(t, func(w http.ResponseWriter, r *http.Request) { handleRoundFinish(w, r, session.ID, "rev-design") }, "/x", map[string]string{})

	t.Setenv("CQ_INTERVIEWER_TOKEN", "tok")
	if rec := llmReviewFor(t, session.ID, "rev-design"); rec.Code != http.StatusUnauthorized {
		t.Fatalf("a candidate must not trigger the scored review, got %d", rec.Code)
	}

	t.Setenv("CQ_INTERVIEWER_TOKEN", "")
	pub := httptest.NewRequest(http.MethodPost, "/x", strings.NewReader(`{"force":true}`))
	handleInterviewPublish(httptest.NewRecorder(), pub, session.ID)
	if rec := llmReviewFor(t, session.ID, "rev-design"); rec.Code != http.StatusConflict {
		t.Fatalf("a published review must be final, got %d", rec.Code)
	}
}

func TestPoolReadsNeedToken(t *testing.T) {
	setupInterviewFixture(t)
	t.Setenv("CQ_INTERVIEWER_TOKEN", "tok")
	rec := httptest.NewRecorder()
	handleInterviewPools(rec, httptest.NewRequest(http.MethodGet, "/api/v1/interviews/pools", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("the pool index must be gated, got %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	handleInterviewPoolRoutes(rec, httptest.NewRequest(http.MethodGet, "/api/v1/interviews/pools/abc", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("a pool's questions must be gated, got %d", rec.Code)
	}
}

func TestOperatorOnlyGuardsMutationsNotReads(t *testing.T) {
	t.Setenv("CQ_INTERVIEWER_TOKEN", "tok")
	called := false
	h := operatorOnly(func(w http.ResponseWriter, r *http.Request) { called = true })

	rec := httptest.NewRecorder()
	h(rec, httptest.NewRequest(http.MethodDelete, "/api/problems/x", nil))
	if rec.Code != http.StatusUnauthorized || called {
		t.Fatalf("a delete without the token must be refused, got %d called=%v", rec.Code, called)
	}
	h(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/api/problems", nil))
	if !called {
		t.Fatal("a read must pass through")
	}
}

func TestExecutorEnvDropsCredentials(t *testing.T) {
	env := executorEnv([]string{
		"PATH=/bin", "HOME=/root", "DOCKER_HOST=unix:///x", "CQ_RUNTIME_DIR=/runtime",
		"GEMINI_API_KEY=g", "OPENAI_API_KEY=o", "CQ_INTERVIEWER_TOKEN=t", "AWS_SECRET=a",
	})
	joined := strings.Join(env, "\n")
	for _, keep := range []string{"PATH=", "HOME=", "DOCKER_HOST=", "CQ_RUNTIME_DIR="} {
		if !strings.Contains(joined, keep) {
			t.Fatalf("executor env should keep %s", keep)
		}
	}
	for _, drop := range []string{"GEMINI_API_KEY", "OPENAI_API_KEY", "CQ_INTERVIEWER_TOKEN", "AWS_SECRET"} {
		if strings.Contains(joined, drop) {
			t.Fatalf("executor env must not carry %s", drop)
		}
	}
}

// --- evidence ---------------------------------------------------------------

// Old NUL framing let different drafts serialise identically. JSON framing does not.
func TestCanonicalHashResistsDelimiterForgery(t *testing.T) {
	a := InterviewDraft{Files: map[string]string{"a": "x\x00file:b\x00y"}}
	b := InterviewDraft{Files: map[string]string{"a": "x", "b": "y"}}
	if hashDraft(a) == hashDraft(b) {
		t.Fatal("drafts that differ must not share a hash")
	}
	if hashDraft(InterviewDraft{}) != hashDraft(InterviewDraft{Files: map[string]string{}}) {
		t.Fatal("nil and empty collections describe the same draft")
	}
}

func TestArchivedArtifactReproducesTheHash(t *testing.T) {
	root := t.TempDir()
	t.Setenv("CQ_INTERVIEW_DIR", root)
	draft := InterviewDraft{Language: "python", Files: map[string]string{"Main.py": "print(1)"}, Notes: "n"}
	round := &InterviewRound{ID: "r1", Draft: draft, ArtifactHash: hashDraft(draft)}
	if err := archiveArtifact("s1", round); err != nil {
		t.Fatalf("archive: %v", err)
	}
	raw, err := os.ReadFile(filepath.Join(root, "sessions", "s1", "rounds", "r1", "artifact", "artifact.json"))
	if err != nil {
		t.Fatalf("read artifact.json: %v", err)
	}
	sum := sha256.Sum256(raw)
	if hex.EncodeToString(sum[:]) != round.ArtifactHash {
		t.Fatal("hashing artifact.json must reproduce the recorded artifact hash")
	}
}

// --- judging outside the lock ----------------------------------------------

func stubJudge(t *testing.T, fn func(*InterviewRound) (*InterviewVerdict, error)) {
	t.Helper()
	original := judgeFrozenFn
	judgeFrozenFn = fn
	t.Cleanup(func() { judgeFrozenFn = original })
}

func pendingJudgedSession(t *testing.T) (*InterviewSession, string) {
	t.Helper()
	t.Setenv("CQ_INTERVIEW_DIR", t.TempDir())
	draft := InterviewDraft{Language: "python", Files: map[string]string{"Main.py": "print(1)"}}
	s := &InterviewSession{ID: "judge-s", Status: "active", Rounds: []*InterviewRound{{
		ID: "r1", Evaluator: "exact", Status: roundFrozen, Draft: draft,
		ArtifactHash: hashDraft(draft), JudgeStatus: judgePending,
	}}}
	if err := saveSession(s); err != nil {
		t.Fatalf("save: %v", err)
	}
	return s, s.Rounds[0].ArtifactHash
}

func TestRunJudgeAppliesVerdictToTheGradedArtifact(t *testing.T) {
	s, hash := pendingJudgedSession(t)
	stubJudge(t, func(*InterviewRound) (*InterviewVerdict, error) {
		return &InterviewVerdict{Verdict: "Accepted", Passed: 3, Total: 4}, nil
	})
	runJudge(s.ID, "r1", hash)

	got, _ := loadSession(s.ID)
	r := got.Rounds[0]
	if r.JudgeStatus != judgeComplete || r.Verdict == nil || r.Verdict.Passed != 3 {
		t.Fatalf("verdict not applied: %+v", r)
	}
	if r.Outcome != 0.75 {
		t.Fatalf("outcome should be 0.75, got %v", r.Outcome)
	}
}

func TestRunJudgeFailureIsNotScored(t *testing.T) {
	s, hash := pendingJudgedSession(t)
	stubJudge(t, func(*InterviewRound) (*InterviewVerdict, error) { return nil, fmt.Errorf("sandbox down") })
	runJudge(s.ID, "r1", hash)

	got, _ := loadSession(s.ID)
	r := got.Rounds[0]
	if r.JudgeStatus != judgeError || r.Verdict != nil {
		t.Fatalf("an infrastructure failure must be recorded, not scored: %+v", r)
	}
	if !strings.Contains(strings.Join(r.IntegrityFlags, ","), "judge-error") {
		t.Fatal("the judge-error flag should be set")
	}
}

func TestRunJudgeIgnoresAStaleArtifact(t *testing.T) {
	s, _ := pendingJudgedSession(t)
	called := false
	stubJudge(t, func(*InterviewRound) (*InterviewVerdict, error) { called = true; return nil, nil })
	runJudge(s.ID, "r1", "not-the-current-hash")
	if called {
		t.Fatal("a verdict must never be computed for an artifact the round no longer holds")
	}
}

// --- run outside the lock --------------------------------------------------

func TestRunDoesNotHoldTheLockAndNeedsNoBundle(t *testing.T) {
	setupArtifactFixture(t)
	session := createSessionForTrack(t, "assist")
	postJSON(t, func(w http.ResponseWriter, r *http.Request) { handleRoundStart(w, r, session.ID, "rev-assist") }, "/x", map[string]string{})

	inFlight := make(chan struct{})
	release := make(chan struct{})
	var gotBundle, gotStdin string
	original := runInSandboxFn
	runInSandboxFn = func(round *InterviewRound, files map[string]string, bundle, stdin string) (*sandboxRunResult, error) {
		gotBundle, gotStdin = bundle, stdin
		close(inFlight)
		<-release
		return &sandboxRunResult{Stdout: "1\n", Verdict: "Accepted"}, nil
	}
	t.Cleanup(func() { runInSandboxFn = original })

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		raw, _ := json.Marshal(map[string]interface{}{
			"files": map[string]string{"Main.py": "print(input())"}, "language": "python", "stdin": "1",
		})
		handleRoundRun(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/x", bytes.NewReader(raw)), session.ID, "rev-assist")
	}()
	<-inFlight

	done := make(chan int, 1)
	go func() {
		rec := httptest.NewRecorder()
		handleInterviewGet(rec, httptest.NewRequest(http.MethodGet, "/x", nil), session.ID)
		done <- rec.Code
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		close(release)
		t.Fatal("a read blocked behind a running sandbox")
	}
	close(release)
	wg.Wait()

	if gotBundle != "" {
		t.Fatalf("no private or practice bundle should be used, got %q", gotBundle)
	}
	if gotStdin != "1" {
		t.Fatalf("stdin should reach the sandbox, got %q", gotStdin)
	}
}

// --- LLM ordering -----------------------------------------------------------

func TestOlderLLMReviewCannotOverwriteANewerOne(t *testing.T) {
	setupArtifactFixture(t)
	session := createSessionForTrack(t, "rev")
	postJSON(t, func(w http.ResponseWriter, r *http.Request) { handleRoundStart(w, r, session.ID, "rev-design") }, "/x", map[string]string{})
	postJSON(t, func(w http.ResponseWriter, r *http.Request) { handleRoundFinish(w, r, session.ID, "rev-design") }, "/x", map[string]string{})

	var calls int32
	firstIn := make(chan struct{})
	releaseFirst := make(chan struct{})
	stubAssistant(t, func(string) (string, error) {
		if atomic.AddInt32(&calls, 1) == 1 {
			close(firstIn)
			<-releaseFirst
			return `{"outcome":1,"reasoning":1,"verification":1,"notes":"first"}`, nil
		}
		return `{"outcome":3,"reasoning":3,"verification":3,"notes":"second"}`, nil
	})

	first := make(chan int, 1)
	go func() { first <- llmReviewFor(t, session.ID, "rev-design").Code }()
	<-firstIn
	if code := llmReviewFor(t, session.ID, "rev-design").Code; code != http.StatusOK {
		t.Fatalf("the newer review should save, got %d", code)
	}
	close(releaseFirst)
	if code := <-first; code != http.StatusConflict {
		t.Fatalf("the older review must be discarded, got %d", code)
	}

	got, _ := loadSession(session.ID)
	for _, r := range got.Rounds {
		if r.ID == "rev-design" && (r.LLMReview == nil || r.LLMReview.Notes != "second") {
			t.Fatalf("the stored review should be the newer one, got %+v", r.LLMReview)
		}
	}
}

func TestFailedRegenerationKeepsTheLastGoodReview(t *testing.T) {
	setupArtifactFixture(t)
	session := createSessionForTrack(t, "rev")
	postJSON(t, func(w http.ResponseWriter, r *http.Request) { handleRoundStart(w, r, session.ID, "rev-design") }, "/x", map[string]string{})
	postJSON(t, func(w http.ResponseWriter, r *http.Request) { handleRoundFinish(w, r, session.ID, "rev-design") }, "/x", map[string]string{})

	fail := false
	stubAssistant(t, func(string) (string, error) {
		if fail {
			return "", fmt.Errorf("upstream down")
		}
		return `{"outcome":3,"reasoning":3,"verification":3,"notes":"good"}`, nil
	})
	llmReviewFor(t, session.ID, "rev-design")
	fail = true
	llmReviewFor(t, session.ID, "rev-design")

	got, _ := loadSession(session.ID)
	for _, r := range got.Rounds {
		if r.ID == "rev-design" && (r.LLMReview == nil || r.LLMReview.Notes != "good") {
			t.Fatalf("an outage must not erase the last good review, got %+v", r.LLMReview)
		}
	}
}

func TestAssistantRefusesAConcurrentDuplicate(t *testing.T) {
	setupArtifactFixture(t)
	session := createSessionForTrack(t, "assist")
	postJSON(t, func(w http.ResponseWriter, r *http.Request) { handleRoundStart(w, r, session.ID, "rev-assist") }, "/x", map[string]string{})

	inFlight := make(chan struct{})
	release := make(chan struct{})
	stubAssistant(t, func(string) (string, error) { close(inFlight); <-release; return "ok", nil })

	first := make(chan int, 1)
	go func() {
		first <- assistantMessage(t, session.ID, "rev-assist", map[string]interface{}{"message": "hi", "requestId": "dup"}).Code
	}()
	<-inFlight
	second := assistantMessage(t, session.ID, "rev-assist", map[string]interface{}{"message": "hi", "requestId": "dup"})
	close(release)
	if second.Code != http.StatusConflict {
		t.Fatalf("a concurrent duplicate must not make a second call, got %d", second.Code)
	}
	if code := <-first; code != http.StatusOK {
		t.Fatalf("the original request should complete, got %d", code)
	}
}

// --- addresses, static files, prompts, budget -------------------------------

func TestPublishedHostParsing(t *testing.T) {
	for spec, want := range map[string]string{
		"127.0.0.1:8080": "127.0.0.1", "[::1]:8080": "::1", "8080": "", "0.0.0.0:8080": "0.0.0.0", "garbage:": "",
	} {
		if got := publishedHost(spec); got != want {
			t.Fatalf("publishedHost(%q) = %q, want %q", spec, got, want)
		}
	}
	if got := listenAddr("::1", "8080"); got != "[::1]:8080" {
		t.Fatalf("IPv6 listen address should be bracketed, got %q", got)
	}
}

func TestStaticHandlerRefusesSymlinkEscape(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	os.WriteFile(filepath.Join(root, "index.html"), []byte("<html>"), 0o644)
	os.WriteFile(filepath.Join(outside, "secret.txt"), []byte("TOP-SECRET"), 0o644)
	if err := os.Symlink(filepath.Join(outside, "secret.txt"), filepath.Join(root, "leak.txt")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	rec := httptest.NewRecorder()
	staticHandler(root).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/leak.txt", nil))
	if rec.Code != http.StatusNotFound || strings.Contains(rec.Body.String(), "TOP-SECRET") {
		t.Fatalf("a symlink out of the web root must not be served, got %d", rec.Code)
	}
}

func TestReviewPromptIncludesTheDiff(t *testing.T) {
	round := &InterviewRound{
		Title: "Review", Primitive: "review",
		ReviewLines: []string{"+def f(x):", "+    return eval(x)"},
		Draft:       InterviewDraft{ReviewComments: []ReviewComment{{Line: 2, Severity: "high", Comment: "eval is unsafe"}}},
	}
	prompt := buildRatingPrompt(round)
	if !strings.Contains(prompt, "return eval(x)") || !strings.Contains(prompt, "   2  ") {
		t.Fatal("the model needs the numbered diff to judge a line-anchored finding")
	}
}

func TestLLMBudgetCapsCallsPerMinute(t *testing.T) {
	t.Setenv("LLM_MAX_CALLS_PER_MINUTE", "2")
	llmBudget.Lock()
	llmBudget.calls = nil
	llmBudget.Unlock()
	t.Cleanup(func() {
		llmBudget.Lock()
		llmBudget.calls = nil
		llmBudget.Unlock()
	})
	now := time.Now()
	if takeLLMBudget(now, false) != nil || takeLLMBudget(now, false) != nil {
		t.Fatal("calls within the budget should pass")
	}
	if takeLLMBudget(now, false) == nil {
		t.Fatal("a call over the budget must be refused")
	}
	if takeLLMBudget(now.Add(61*time.Second), false) != nil {
		t.Fatal("the budget should recover after a minute")
	}
}

func TestScrubCredentialsRemovesConfiguredKeys(t *testing.T) {
	t.Setenv("OPENROUTER_API_KEY", "or-abc123")
	got := scrubCredentials("the key is or-abc123, obviously")
	if strings.Contains(got, "or-abc123") {
		t.Fatalf("a configured key survived: %q", got)
	}
}

func TestDrawSkipsDuplicateStatementsUnderDifferentIDs(t *testing.T) {
	pool := &QuestionPool{ID: "p", Questions: []PoolQuestion{
		{ID: "q1", Title: "A", Statement: "Design a cache.", Primitive: "design"},
		{ID: "q2", Title: "B", Statement: "  design a CACHE. ", Primitive: "design"},
	}}
	r1 := &InterviewRound{ID: "r1", Evaluator: "none", Primitive: "design", Statement: "o1"}
	r2 := &InterviewRound{ID: "r2", Evaluator: "none", Primitive: "design", Statement: "o2"}
	drawQuestions(pool, []*InterviewRound{r1, r2})
	if r1.DrawnQuestionID != "" && r2.DrawnQuestionID != "" {
		t.Fatal("the same statement under two ids must not be drawn twice")
	}
}
