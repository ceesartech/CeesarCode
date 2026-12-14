package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func setupVerifiedPilotTestEnv(t *testing.T, enablePilot bool) string {
	t.Helper()
	root := t.TempDir()
	t.Setenv("CQ_INTERVIEW_DIR", root)
	t.Setenv("CQ_LOCAL_PAIRING", "1")
	t.Setenv("CQ_LOCAL_PAIRING_ORIGIN", "https://127.0.0.1:8443")
	if enablePilot {
		t.Setenv("CQ_VERIFIED_CODING_PILOT", "1")
	} else {
		t.Setenv("CQ_VERIFIED_CODING_PILOT", "")
	}
	t.Setenv("OPENAI_API_KEY", "sk-test-pilot-key")

	// Minimal SWE and ML tracks and templates so session creation works without repo data/.
	writeTestJSON := func(rel string, v interface{}) {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", p, err)
		}
		raw, err := json.MarshalIndent(v, "", "  ")
		if err != nil {
			t.Fatalf("marshal %s: %v", p, err)
		}
		if err := os.WriteFile(p, raw, 0o644); err != nil {
			t.Fatalf("write %s: %v", p, err)
		}
	}

	writeTestJSON("tracks/swe.json", InterviewTrack{
		ID:     "swe",
		Title:  "Software Engineering",
		Rounds: []string{"swe-unaided-coding", "swe-system-design"},
	})
	writeTestJSON("tracks/ml.json", InterviewTrack{
		ID:     "ml",
		Title:  "Machine Learning",
		Rounds: []string{"ml-written"},
	})
	writeTestJSON("templates/swe-unaided-coding.json", InterviewTemplate{
		ID:              "swe-unaided-coding",
		Title:           "Unaided Coding",
		Primitive:       "code",
		DurationMinutes: 35,
		Weight:          20,
		AIPolicy:        "blocked",
		Language:        "python",
		Statement:       "Original interval merge statement.",
		PrivateFixture:  "swe-unaided-coding/v1",
		ProblemID:       "swe-unaided-coding",
		Evaluator:       "exact",
		Rubric:          []string{"Problem decomposition", "Edge case handling", "Time and space complexity"},
	})
	writeTestJSON("templates/swe-system-design.json", InterviewTemplate{
		ID:              "swe-system-design",
		Title:           "System Design",
		Primitive:       "design",
		DurationMinutes: 45,
		Weight:          30,
		AIPolicy:        "assisted",
		Language:        "markdown",
		Statement:       "Original system design statement.",
		Evaluator:       "none",
	})
	writeTestJSON("templates/ml-written.json", InterviewTemplate{
		ID:              "ml-written",
		Title:           "ML Written",
		Primitive:       "written",
		DurationMinutes: 30,
		Weight:          50,
		AIPolicy:        "blocked",
		Language:        "markdown",
		Statement:       "Original ML written statement.",
		Evaluator:       "none",
	})
	return root
}

func validPilotProposalJSON() string {
	return `{
		"threshold": 5,
		"comparison": "gte",
		"publicExamples": [
			{"array": [1, 5, 6, 2, 5], "count": 2},
			{"array": [0, 4, 3], "count": 0}
		],
		"privateTests": [
			{"array": [], "count": 0},
			{"array": [5], "count": 1},
			{"array": [5, 6, 7], "count": 1},
			{"array": [4, 5, 4, 6, 7], "count": 2},
			{"array": [1, 2, 3, 4], "count": 0}
		]
	}`
}

func TestVerifiedCodingOracleAndDiscriminator(t *testing.T) {
	// Reference oracle checks: n=0, gte, lte, negatives, boundary equals threshold.
	got, err := countContiguousRuns([]int{}, "gte", 5)
	if err != nil || got != 0 {
		t.Fatalf("empty array gte: got (%d, %v), want (0, nil)", got, err)
	}
	got, err = countContiguousRuns([]int{-3, -5, 0, -5, -6}, "lte", -5)
	if err != nil || got != 2 {
		t.Fatalf("negatives lte: got (%d, %v), want (2, nil)", got, err)
	}

	for _, incomplete := range []string{
		strings.Replace(validPilotProposalJSON(), `"threshold": 5`, `"threshold": null`, 1),
		strings.Replace(validPilotProposalJSON(), `"threshold": 5,`, ``, 1),
		strings.Replace(validPilotProposalJSON(), `, "count": 0`, ``, 1),
		strings.Replace(validPilotProposalJSON(), `"count": 0`, `"count": null`, 1),
		strings.Replace(validPilotProposalJSON(), `[0, 4, 3]`, `[null, 4, 3]`, 1),
	} {
		if _, _, err := verifyPilotProposal(incomplete); err == nil {
			t.Fatal("incomplete proposal was accepted")
		}
	}

	// Valid proposal succeeds and builds canonical bundle + statement.
	bundle, statement, err := verifyPilotProposal(validPilotProposalJSON())
	if err != nil {
		t.Fatalf("valid proposal failed: %v", err)
	}
	if bundle.Version != verifiedCodingFamilyVer || bundle.Family != verifiedCodingFamily {
		t.Fatalf("unexpected bundle metadata: %+v", bundle)
	}
	if !strings.Contains(statement, "greater than or equal to 5") || !strings.Contains(statement, "Example 1:") {
		t.Fatalf("canonical statement missing expected contract/examples: %q", statement)
	}
	if len(bundle.PublicExamples) != 2 || len(bundle.PrivateTests) != 5 {
		t.Fatalf("unexpected case counts: pub=%d priv=%d", len(bundle.PublicExamples), len(bundle.PrivateTests))
	}

	// Reject unknown fields (prohibit arbitrary statement, file paths, logic, code).
	withExtra := `{
		"threshold": 5,
		"comparison": "gte",
		"statement": "custom prose",
		"publicExamples": [{"array": [1, 5, 6, 2, 5], "count": 2}, {"array": [0, 4, 3], "count": 0}],
		"privateTests": [{"array": [], "count": 0}, {"array": [5], "count": 1}, {"array": [5, 6, 7], "count": 1}, {"array": [4, 5, 4, 6, 7], "count": 2}]
	}`
	if _, _, err := verifyPilotProposal(withExtra); err == nil {
		t.Fatal("expected unknown field 'statement' to be rejected")
	}

	// Reject mismatched count and never echo raw model text/cases in error.
	badCount := `{
		"threshold": 5,
		"comparison": "gte",
		"publicExamples": [{"array": [1, 5, 6, 2, 5], "count": 2}, {"array": [0, 4, 3], "count": 0}],
		"privateTests": [{"array": [99, 88, 77], "count": 999}, {"array": [5], "count": 1}, {"array": [5, 6, 7], "count": 1}, {"array": [4, 5, 4, 6, 7], "count": 2}]
	}`
	_, _, err = verifyPilotProposal(badCount)
	if err == nil {
		t.Fatal("expected mismatched count to be rejected")
	}
	if strings.Contains(err.Error(), "999") || strings.Contains(err.Error(), "99, 88") {
		t.Fatalf("error echoed raw model data: %v", err)
	}

	// Reject duplicates across public and private.
	dupAcross := `{
		"threshold": 5,
		"comparison": "gte",
		"publicExamples": [{"array": [5, 6], "count": 1}, {"array": [0, 4, 3], "count": 0}],
		"privateTests": [{"array": [], "count": 0}, {"array": [5, 6], "count": 1}, {"array": [5], "count": 1}, {"array": [4, 5, 4, 6, 7], "count": 2}]
	}`
	if _, _, err := verifyPilotProposal(dupAcross); err == nil {
		t.Fatal("expected duplicate case across public/private to be rejected")
	}

	// Reject weak suite: all private cases have no adjacent runs -> counts-individual-matches passes!
	weakNoRuns := `{
		"threshold": 5,
		"comparison": "gte",
		"publicExamples": [{"array": [5, 6], "count": 1}, {"array": [0, 4, 3], "count": 0}],
		"privateTests": [
			{"array": [], "count": 0},
			{"array": [5], "count": 1},
			{"array": [5, 1, 5], "count": 2},
			{"array": [1, 5, 1], "count": 1}
		]
	}`
	if _, _, err := verifyPilotProposal(weakNoRuns); err == nil {
		t.Fatal("expected weak suite (no multi-element run) to be rejected")
	}

	// Each private case is solvable by checking only whether any element qualifies.
	weakAtMostOne := strings.Replace(validPilotProposalJSON(), `{"array": [4, 5, 4, 6, 7], "count": 2}`, `{"array": [4, 5, 6, 7], "count": 1}`, 1)
	if _, _, err := verifyPilotProposal(weakAtMostOne); err == nil {
		t.Fatal("expected rejection of a presence-only private suite")
	}

	// Reject weak suite: no boundary equality (5) in private tests -> strict-boundary passes!
	weakNoBoundary := `{
		"threshold": 5,
		"comparison": "gte",
		"publicExamples": [{"array": [5, 6], "count": 1}, {"array": [0, 4, 3], "count": 0}],
		"privateTests": [
			{"array": [], "count": 0},
			{"array": [6], "count": 1},
			{"array": [6, 7], "count": 1},
			{"array": [1, 6, 2, 7, 8], "count": 2}
		]
	}`
	if _, _, err := verifyPilotProposal(weakNoBoundary); err == nil {
		t.Fatal("expected weak suite (no boundary value) to be rejected")
	}

	// Reject weak suite: every private test ends with a non-matching element -> misses-final-run passes!
	weakNoFinalRun := `{
		"threshold": 5,
		"comparison": "gte",
		"publicExamples": [{"array": [5, 6], "count": 1}, {"array": [0, 4, 3], "count": 0}],
		"privateTests": [
			{"array": [], "count": 0},
			{"array": [5, 1], "count": 1},
			{"array": [5, 6, 1], "count": 1},
			{"array": [1, 5, 6, 1, 7, 1], "count": 2}
		]
	}`
	if _, _, err := verifyPilotProposal(weakNoFinalRun); err == nil {
		t.Fatal("expected weak suite (misses final run) to be rejected")
	}

	// Reject oversized array (n > 100) and out-of-bounds value.
	oversized := make([]int, 101)
	rawOversized, _ := json.Marshal(map[string]interface{}{
		"threshold":      5,
		"comparison":     "gte",
		"publicExamples": []map[string]interface{}{{"array": []int{5, 6}, "count": 1}, {"array": []int{1}, "count": 0}},
		"privateTests":   []map[string]interface{}{{"array": oversized, "count": 0}, {"array": []int{5}, "count": 1}, {"array": []int{5, 6}, "count": 1}, {"array": []int{1, 2}, "count": 0}},
	})
	if _, _, err := verifyPilotProposal(string(rawOversized)); err == nil {
		t.Fatal("expected n > 100 to be rejected")
	}
}

func TestVerifiedCodingStorageAndTamperDetection(t *testing.T) {
	setupVerifiedPilotTestEnv(t, true)

	bundle, _, err := verifyPilotProposal(validPilotProposalJSON())
	if err != nil {
		t.Fatalf("verify: %v", err)
	}
	digest, err := saveVerifiedCodingBundle(bundle)
	if err != nil {
		t.Fatalf("save: %v", err)
	}
	if len(digest) != 64 {
		t.Fatalf("expected 64-char sha256 digest, got %q", digest)
	}

	// Verify mode 0600 on disk.
	p, err := verifiedCodingBundlePath(digest)
	if err != nil {
		t.Fatalf("path: %v", err)
	}
	info, err := os.Stat(p)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("expected mode 0600, got %o", info.Mode().Perm())
	}

	// Load succeeds and matches.
	loaded, err := loadVerifiedCodingBundle(digest)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if loaded.Threshold != bundle.Threshold || len(loaded.PrivateTests) != len(bundle.PrivateTests) {
		t.Fatalf("loaded mismatch: %+v", loaded)
	}

	// Materialize writes ONLY privateTests as .in/.out.
	scratch, caseCount, cleanup, err := materializeVerifiedCodingBundle(digest)
	if err != nil {
		t.Fatalf("materialize: %v", err)
	}
	if caseCount != len(bundle.PrivateTests) {
		t.Fatalf("materialized count = %d, want %d pinned cases", caseCount, len(bundle.PrivateTests))
	}
	entries, err := os.ReadDir(filepath.Join(scratch, "stdin-only"))
	if err != nil {
		t.Fatalf("readdir public: %v", err)
	}
	if len(entries) != len(bundle.PrivateTests)*2 {
		t.Fatalf("expected %d files in public, got %d", len(bundle.PrivateTests)*2, len(entries))
	}
	cleanup()
	if _, err := os.Stat(scratch); !os.IsNotExist(err) {
		t.Fatalf("expected cleanup to remove scratch dir")
	}

	// Tamper with file content -> hash mismatch error.
	raw, _ := os.ReadFile(p)
	tampered := strings.Replace(string(raw), `"threshold":5`, `"threshold":6`, 1)
	if tampered == string(raw) {
		tampered = string(raw) + " "
	}
	_ = os.WriteFile(p, []byte(tampered), 0o600)
	if _, err := loadVerifiedCodingBundle(digest); err == nil {
		t.Fatal("expected tampered bundle to fail hash check")
	}
}

func issueTestPairingCookie(t *testing.T) *http.Cookie {
	t.Helper()
	code, err := globalPairingStore.issueSetupCode()
	if err != nil {
		t.Fatalf("issueSetupCode: %v", err)
	}
	body, _ := json.Marshal(map[string]string{"code": code})
	pairReq := newTLSRequest(http.MethodPost, "/api/v1/interviewer/pair", body)
	pairRec := httptest.NewRecorder()
	handleInterviewerPair(pairRec, pairReq)
	if pairRec.Code != http.StatusOK {
		t.Fatalf("pair failed (%d): %s", pairRec.Code, pairRec.Body.String())
	}
	for _, c := range pairRec.Result().Cookies() {
		if c.Name == pairingCookieName {
			return c
		}
	}
	t.Fatalf("missing %s cookie", pairingCookieName)
	return nil
}

func newPairedTLSJSONRequest(t *testing.T, method, path string, body interface{}, cookie *http.Cookie) *http.Request {
	t.Helper()
	var raw []byte
	if body != nil {
		var err error
		raw, err = json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
	}
	req := newTLSRequest(method, path, raw)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if cookie != nil {
		req.AddCookie(cookie)
	}
	return req
}

func TestVerifiedCodingLifecycleAuthFlagBindRedactAndGrade(t *testing.T) {
	// 1. Flag off by default (even if CQ_LOCAL_PAIRING=1), and also false if CQ_LOCAL_PAIRING != 1.
	setupVerifiedPilotTestEnv(t, false)
	cookie := issueTestPairingCookie(t)
	cfgRec := httptest.NewRecorder()
	handleLLMConfig(cfgRec, newPairedTLSJSONRequest(t, http.MethodGet, "/api/v1/llm/config", nil, cookie))
	if cfgRec.Code != http.StatusOK {
		t.Fatalf("llm config status %d", cfgRec.Code)
	}
	var cfgBody map[string]interface{}
	_ = json.Unmarshal(cfgRec.Body.Bytes(), &cfgBody)
	if cfgBody["verifiedCodingPilotEnabled"] != false {
		t.Fatalf("expected verifiedCodingPilotEnabled=false when flag off, got %v", cfgBody["verifiedCodingPilotEnabled"])
	}

	// Calls to create pilot pool when flag is off must fail BEFORE calling llmCompleteFn.
	calls := 0
	origComplete := llmCompleteFn
	llmCompleteFn = func(providerID, modelID string, req llmRequest) (string, error) {
		calls++
		return validPilotProposalJSON(), nil
	}
	t.Cleanup(func() { llmCompleteFn = origComplete })

	offRec := httptest.NewRecorder()
	handleInterviewPools(offRec, newPairedTLSJSONRequest(t, http.MethodPost, "/api/v1/interviews/pools", map[string]interface{}{
		"company":      "Acme",
		"role":         "Backend Engineer",
		"level":        "Senior",
		"questionType": "verified-coding-pilot",
		"count":        1,
		"llm":          map[string]string{"provider": "openai", "model": "gpt-6.2-sol"},
	}, cookie))
	if offRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 when pilot flag is off, got %d: %s", offRec.Code, offRec.Body.String())
	}
	if calls != 0 {
		t.Fatalf("expected 0 LLM calls when flag is off, got %d", calls)
	}

	// 2. Enable flag, check config and unauthenticated rejection.
	root := setupVerifiedPilotTestEnv(t, true)
	cookie = issueTestPairingCookie(t)
	cfgRec2 := httptest.NewRecorder()
	handleLLMConfig(cfgRec2, newPairedTLSJSONRequest(t, http.MethodGet, "/api/v1/llm/config", nil, cookie))
	_ = json.Unmarshal(cfgRec2.Body.Bytes(), &cfgBody)
	if cfgBody["verifiedCodingPilotEnabled"] != true {
		t.Fatalf("expected verifiedCodingPilotEnabled=true, got %v", cfgBody["verifiedCodingPilotEnabled"])
	}

	unauthRec := httptest.NewRecorder()
	handleInterviewPools(unauthRec, newPairedTLSJSONRequest(t, http.MethodPost, "/api/v1/interviews/pools", map[string]interface{}{
		"company":      "Acme",
		"role":         "Backend Engineer",
		"level":        "Senior",
		"questionType": "verified-coding-pilot",
		"count":        1,
	}, nil))
	if unauthRec.Code != http.StatusUnauthorized && unauthRec.Code != http.StatusForbidden {
		t.Fatalf("expected 401/403 for unauthenticated pool create, got %d", unauthRec.Code)
	}

	// 3. Bad model output: calls llmCompleteFn ONCE, no retries, no pool saved.
	calls = 0
	llmCompleteFn = func(providerID, modelID string, req llmRequest) (string, error) {
		calls++
		return `{"threshold": 5, "comparison": "gte", "publicExamples": [], "privateTests": []}`, nil
	}
	badRec := httptest.NewRecorder()
	handleInterviewPools(badRec, newPairedTLSJSONRequest(t, http.MethodPost, "/api/v1/interviews/pools", map[string]interface{}{
		"company":      "Acme",
		"role":         "Backend Engineer",
		"level":        "Senior",
		"questionType": "verified-coding-pilot",
		"count":        1,
		"llm":          map[string]string{"provider": "openai", "model": "gpt-6.2-sol"},
	}, cookie))
	if badRec.Code != http.StatusBadGateway {
		t.Fatalf("expected 502 on bad model data, got %d: %s", badRec.Code, badRec.Body.String())
	}
	if calls != 1 {
		t.Fatalf("expected exactly 1 completion call (no retries), got %d", calls)
	}
	if pools, _ := listPools(); len(pools) != 0 {
		t.Fatalf("expected 0 saved pools on failure, got %d", len(pools))
	}

	// 4. Valid model output: creates pool, exposes kind & track, redacts verifiedDigest & privateTests.
	calls = 0
	llmCompleteFn = func(providerID, modelID string, req llmRequest) (string, error) {
		calls++
		if req.MaxTokens <= 0 {
			t.Fatalf("expected bounded MaxTokens > 0")
		}
		return validPilotProposalJSON(), nil
	}
	okRec := httptest.NewRecorder()
	handleInterviewPools(okRec, newPairedTLSJSONRequest(t, http.MethodPost, "/api/v1/interviews/pools", map[string]interface{}{
		"company":      "Acme",
		"role":         "Backend Engineer",
		"level":        "Senior",
		"questionType": "verified-coding-pilot",
		"count":        1,
		"llm":          map[string]string{"provider": "openai", "model": "gpt-6.2-sol"},
	}, cookie))
	if okRec.Code != http.StatusCreated {
		t.Fatalf("expected 201 on valid pilot create, got %d: %s", okRec.Code, okRec.Body.String())
	}
	if calls != 1 {
		t.Fatalf("expected 1 completion call, got %d", calls)
	}
	if strings.Contains(okRec.Body.String(), "verifiedDigest") || strings.Contains(okRec.Body.String(), "privateTests") {
		t.Fatalf("create response leaked private reference or tests: %s", okRec.Body.String())
	}
	var createBody struct {
		Pool struct {
			ID        string         `json:"id"`
			Kind      string         `json:"kind"`
			Track     string         `json:"track"`
			Questions []PoolQuestion `json:"questions"`
		} `json:"pool"`
	}
	if err := json.Unmarshal(okRec.Body.Bytes(), &createBody); err != nil {
		t.Fatalf("unmarshal create: %v", err)
	}
	if createBody.Pool.Kind != "verified-coding-pilot" || createBody.Pool.Track != "swe" {
		t.Fatalf("unexpected kind/track: %+v", createBody.Pool)
	}
	poolID := createBody.Pool.ID

	// List pools exposes kind & track for pilot pool only.
	listRec := httptest.NewRecorder()
	handleInterviewPools(listRec, newPairedTLSJSONRequest(t, http.MethodGet, "/api/v1/interviews/pools", nil, cookie))
	if listRec.Code != http.StatusOK {
		t.Fatalf("list status %d", listRec.Code)
	}
	if !strings.Contains(listRec.Body.String(), `"kind":"verified-coding-pilot"`) || !strings.Contains(listRec.Body.String(), `"track":"swe"`) {
		t.Fatalf("pool list missing kind/track: %s", listRec.Body.String())
	}

	// 5. Reject binding pilot pool to non-SWE track.
	mlRec := httptest.NewRecorder()
	handleInterviewsRoot(mlRec, newPairedTLSJSONRequest(t, http.MethodPost, "/api/v1/interviews", map[string]interface{}{
		"track":  "ml",
		"poolId": poolID,
	}, cookie))
	if mlRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 binding pilot pool to ml track, got %d: %s", mlRec.Code, mlRec.Body.String())
	}

	// An edited pool statement must not override the verified contract, even for new sessions.
	pool, err := loadPool(poolID)
	if err != nil {
		t.Fatal(err)
	}
	pool.Questions[0].Statement = "Unverified statement from an edited pool."
	if err := savePool(pool); err != nil {
		t.Fatal(err)
	}

	// Bind only swe-unaided-coding, preserving timer and weight and redacting the digest.
	sessRec := httptest.NewRecorder()
	handleInterviewsRoot(sessRec, newPairedTLSJSONRequest(t, http.MethodPost, "/api/v1/interviews", map[string]interface{}{
		"track":          "swe",
		"candidateLabel": "Jane Doe",
		"poolId":         poolID,
	}, cookie))
	if sessRec.Code != http.StatusCreated {
		t.Fatalf("expected 201 creating swe session with pilot pool, got %d: %s", sessRec.Code, sessRec.Body.String())
	}
	if strings.Contains(sessRec.Body.String(), "verifiedCodingDigest") || strings.Contains(sessRec.Body.String(), "privateTests") {
		t.Fatalf("session create response leaked digest or private tests: %s", sessRec.Body.String())
	}
	var sessBody struct {
		Session InterviewSession `json:"session"`
	}
	if err := json.Unmarshal(sessRec.Body.Bytes(), &sessBody); err != nil {
		t.Fatalf("unmarshal session: %v", err)
	}
	sid := sessBody.Session.ID
	if len(sessBody.Session.Rounds) != 2 {
		t.Fatalf("expected 2 rounds, got %d", len(sessBody.Session.Rounds))
	}
	codingRound := sessBody.Session.Rounds[0]
	designRound := sessBody.Session.Rounds[1]
	if codingRound.ID != "swe-unaided-coding" || codingRound.DurationMinutes != 35 || codingRound.Weight != 20 {
		t.Fatalf("coding round timer/weight not preserved: %+v", codingRound)
	}
	if codingRound.ProblemID != "" || codingRound.PrivateFixture != "" {
		t.Fatalf("expected ProblemID and PrivateFixture cleared, got problemId=%q privateFixture=%q", codingRound.ProblemID, codingRound.PrivateFixture)
	}
	if !strings.Contains(codingRound.Statement, "greater than or equal to 5") {
		t.Fatalf("expected canonical statement on coding round, got %q", codingRound.Statement)
	}
	if designRound.Statement != "Original system design statement." {
		t.Fatalf("expected non-target round unchanged, got %q", designRound.Statement)
	}
	wantPublicExamples := []PublicExample{
		{Stdin: "5\n1 5 6 2 5\n", ExpectedStdout: "2\n"},
		{Stdin: "3\n0 4 3\n", ExpectedStdout: "0\n"},
	}
	assertRawRoundPublicExamples(t, sessRec.Body.Bytes(), 0, wantPublicExamples)
	assertRawRoundOmitsPublicExamples(t, sessRec.Body.Bytes(), 1)

	// Interviewer GET and candidate GET both redact verifiedCodingDigest and expose the exact publicExamples.
	for _, ck := range []*http.Cookie{cookie, nil} {
		getRec := httptest.NewRecorder()
		handleInterviewRoutes(getRec, newPairedTLSJSONRequest(t, http.MethodGet, "/api/v1/interviews/"+sid, nil, ck))
		if getRec.Code != http.StatusOK {
			t.Fatalf("get session (paired=%v) status %d", ck != nil, getRec.Code)
		}
		if strings.Contains(getRec.Body.String(), "verifiedCodingDigest") || strings.Contains(getRec.Body.String(), "privateTests") {
			t.Fatalf("GET session (paired=%v) leaked verifiedCodingDigest or privateTests", ck != nil)
		}
		assertRawRoundPublicExamples(t, getRec.Body.Bytes(), 0, wantPublicExamples)
		assertRawRoundOmitsPublicExamples(t, getRec.Body.Bytes(), 1)
	}

	// 7. Practice Run uses custom stdin only (practiceBundle is empty).
	storedSession, err := loadSession(sid)
	if err != nil {
		t.Fatalf("loadSession: %v", err)
	}
	if len(storedSession.Rounds[0].PublicExamples) != len(wantPublicExamples) ||
		storedSession.Rounds[0].PublicExamples[0] != wantPublicExamples[0] ||
		storedSession.Rounds[0].PublicExamples[1] != wantPublicExamples[1] {
		t.Fatalf("persisted round publicExamples mismatch: got %+v want %+v", storedSession.Rounds[0].PublicExamples, wantPublicExamples)
	}
	if pb := practiceBundle(storedSession.Rounds[0]); pb != "" {
		t.Fatalf("expected empty practiceBundle for pilot round, got %q", pb)
	}

	// Simulate a later pool edit. The persisted session keeps its original digest.
	pool.VerifiedDigest = strings.Repeat("a", 64)
	if err := savePool(pool); err != nil {
		t.Fatal(err)
	}
	storedSession, err = loadSession(sid)
	if err != nil || storedSession.Rounds[0].VerifiedCodingDigest == pool.VerifiedDigest {
		t.Fatalf("session no longer pins the original tests: %v", err)
	}

	// Existing sessions still grade after new generation is disabled.
	t.Setenv("CQ_VERIFIED_CODING_PILOT", "")
	// Selection of a new session when flag is off must be rejected.
	offSelRec := httptest.NewRecorder()
	handleInterviewsRoot(offSelRec, newPairedTLSJSONRequest(t, http.MethodPost, "/api/v1/interviews", map[string]interface{}{
		"track":  "swe",
		"poolId": poolID,
	}, cookie))
	if offSelRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 selecting pilot pool after flag off, got %d", offSelRec.Code)
	}

	// Mock executor for judgeFrozen: check materialized bundle has only privateTests and SubmissionDir has no .out files.
	origExec := callJudgeExecutorFn
	t.Cleanup(func() { callJudgeExecutorFn = origExec })

	callJudgeExecutorFn = func(job ExecJob) ([]byte, error) {
		// Verify no private .in/.out files were placed in SubmissionDir by backend.
		subEntries, _ := os.ReadDir(job.SubmissionDir)
		for _, e := range subEntries {
			if strings.HasSuffix(e.Name(), ".out") || strings.HasSuffix(e.Name(), ".in") {
				t.Fatalf("private test file %s found in submission dir", e.Name())
			}
		}
		if !job.StdinOnly || job.Evaluator != "exact" || job.DatasetDir != "" {
			t.Fatalf("expected exact stdin-only job with no dataset, got %+v", job)
		}
		if _, err := os.Stat(filepath.Join(job.ProblemBundle, "public")); !os.IsNotExist(err) {
			t.Fatal("private tests must not resolve as a public fixture on an old executor")
		}
		// Verify the executor-only directory has all five private cases.
		pubDir := filepath.Join(job.ProblemBundle, "stdin-only")
		pubEntries, err := os.ReadDir(pubDir)
		if err != nil {
			t.Fatalf("read materialized public dir: %v", err)
		}
		if len(pubEntries) != 10 {
			t.Fatalf("expected 10 files (5 cases) in materialized bundle, got %d", len(pubEntries))
		}
		code, err := os.ReadFile(filepath.Join(job.SubmissionDir, "solution.py"))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(code), "PARTIAL_RESULT") {
			return []byte(`{"verdict":"Accepted","tests":[{"name":"01","status":"AC"}]}`), nil
		}
		tests := make([]InterviewTestSummary, 0, 5)
		for i := 1; i <= 5; i++ {
			status := "AC"
			if !strings.Contains(string(code), "CORRECT_SOLUTION") && i > 2 {
				status = "WA"
			}
			tests = append(tests, InterviewTestSummary{
				Name:   fmt.Sprintf("%02d", i),
				Status: status,
			})
		}
		verdict := "Accepted"
		if !strings.Contains(string(code), "CORRECT_SOLUTION") {
			verdict = "Wrong Answer"
		}
		switch {
		case strings.Contains(string(code), "DUPLICATE_RESULT"):
			tests[4] = tests[0]
		case strings.Contains(string(code), "INCONSISTENT_RESULT"):
			verdict = "Accepted"
		}
		return json.Marshal(map[string]interface{}{
			"verdict": verdict,
			"tests":   tests,
		})
	}

	storedSession.Rounds[0].Draft.Files = map[string]string{"solution.py": "# CORRECT_SOLUTION\n"}
	verdictOK, err := judgeFrozen(storedSession.Rounds[0])
	if err != nil {
		t.Fatalf("judgeFrozen correct: %v", err)
	}
	if verdictOK.Verdict != "Accepted" || verdictOK.Passed != 5 || verdictOK.Total != 5 {
		t.Fatalf("unexpected verdict for correct solution: %+v", verdictOK)
	}

	storedSession.Rounds[0].Draft.Files = map[string]string{"solution.py": "# WRONG_SOLUTION\n"}
	verdictWrong, err := judgeFrozen(storedSession.Rounds[0])
	if err != nil {
		t.Fatalf("judgeFrozen wrong: %v", err)
	}
	if verdictWrong.Verdict != "Wrong Answer" || verdictWrong.Passed != 2 || verdictWrong.Total != 5 {
		t.Fatalf("unexpected verdict for wrong solution: %+v", verdictWrong)
	}

	for _, marker := range []string{"PARTIAL_RESULT", "DUPLICATE_RESULT", "INCONSISTENT_RESULT"} {
		storedSession.Rounds[0].Draft.Files = map[string]string{"solution.py": "# " + marker + "\n"}
		if _, err := judgeFrozen(storedSession.Rounds[0]); err == nil {
			t.Fatalf("private test result %s must not be scored", marker)
		}
	}

	// A corrupt or missing pin must fail closed without falling back to built-in tests.
	digest := storedSession.Rounds[0].VerifiedCodingDigest
	if digest == "" {
		t.Fatal("expected non-empty VerifiedCodingDigest on stored round")
	}
	sum := sha256.Sum256([]byte("corrupt"))
	badDigest := hex.EncodeToString(sum[:])
	storedSession.Rounds[0].VerifiedCodingDigest = badDigest
	if _, err := judgeFrozen(storedSession.Rounds[0]); err == nil {
		t.Fatal("expected missing pin to fail closed")
	}

	// Corrupt the real bundle file on disk -> fail closed.
	storedSession.Rounds[0].VerifiedCodingDigest = digest
	bundlePath := filepath.Join(root, "private", "verified-coding", digest+".json")
	_ = os.WriteFile(bundlePath, []byte(`{"corrupt":true}`), 0o600)
	if _, err := judgeFrozen(storedSession.Rounds[0]); err == nil {
		t.Fatal("expected corrupt pin on disk to fail closed")
	}
}

func assertRawRoundPublicExamples(t *testing.T, body []byte, roundIdx int, want []PublicExample) {
	t.Helper()
	var raw struct {
		Session struct {
			Rounds []map[string]json.RawMessage `json:"rounds"`
		} `json:"session"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		t.Fatalf("unmarshal raw session: %v", err)
	}
	if roundIdx >= len(raw.Session.Rounds) {
		t.Fatalf("round index %d out of range (%d)", roundIdx, len(raw.Session.Rounds))
	}
	rawExamples, ok := raw.Session.Rounds[roundIdx]["publicExamples"]
	if !ok {
		t.Fatalf("round %d missing publicExamples key", roundIdx)
	}
	var items []map[string]interface{}
	if err := json.Unmarshal(rawExamples, &items); err != nil {
		t.Fatalf("unmarshal publicExamples: %v", err)
	}
	if len(items) != len(want) {
		t.Fatalf("round %d publicExamples count=%d want=%d", roundIdx, len(items), len(want))
	}
	for i, item := range items {
		if len(item) != 2 {
			t.Fatalf("round %d publicExamples[%d] must have exactly 2 keys, got %v", roundIdx, i, item)
		}
		stdin, ok1 := item["stdin"].(string)
		expectedStdout, ok2 := item["expectedStdout"].(string)
		if !ok1 || !ok2 {
			t.Fatalf("round %d publicExamples[%d] missing string stdin/expectedStdout: %v", roundIdx, i, item)
		}
		if stdin != want[i].Stdin || expectedStdout != want[i].ExpectedStdout {
			t.Fatalf("round %d publicExamples[%d] got {stdin:%q, expectedStdout:%q} want {stdin:%q, expectedStdout:%q}",
				roundIdx, i, stdin, expectedStdout, want[i].Stdin, want[i].ExpectedStdout)
		}
	}
}

func assertRawRoundOmitsPublicExamples(t *testing.T, body []byte, roundIdx int) {
	t.Helper()
	var raw struct {
		Session struct {
			Rounds []map[string]json.RawMessage `json:"rounds"`
		} `json:"session"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		t.Fatalf("unmarshal raw session: %v", err)
	}
	if roundIdx >= len(raw.Session.Rounds) {
		t.Fatalf("round index %d out of range (%d)", roundIdx, len(raw.Session.Rounds))
	}
	if _, ok := raw.Session.Rounds[roundIdx]["publicExamples"]; ok {
		t.Fatalf("round %d unexpectedly included publicExamples", roundIdx)
	}
}

func TestVerifiedCodingPublicExamplesOldAndNonPilotSessions(t *testing.T) {
	setupVerifiedPilotTestEnv(t, true)
	cookie := issueTestPairingCookie(t)

	// 1. Non-pilot session omits publicExamples on all rounds.
	nonPilotRec := httptest.NewRecorder()
	handleInterviewsRoot(nonPilotRec, newPairedTLSJSONRequest(t, http.MethodPost, "/api/v1/interviews", map[string]interface{}{
		"track":          "swe",
		"candidateLabel": "Non Pilot",
	}, cookie))
	if nonPilotRec.Code != http.StatusCreated {
		t.Fatalf("expected 201 creating non-pilot session, got %d: %s", nonPilotRec.Code, nonPilotRec.Body.String())
	}
	if strings.Contains(nonPilotRec.Body.String(), "publicExamples") {
		t.Fatalf("non-pilot session unexpectedly contained publicExamples: %s", nonPilotRec.Body.String())
	}

	// 2. Old session JSON on disk without publicExamples still loads and omits publicExamples.
	oldSID := "old-session-no-examples"
	oldSessionJSON := `{
  "id": "old-session-no-examples",
  "track": "swe",
  "trackTitle": "Software Engineering",
  "createdAt": "2026-12-01T00:00:00Z",
  "rev": 1,
  "status": "active",
  "rounds": [
    {
      "id": "swe-unaided-coding",
      "title": "Unaided coding",
      "primitive": "code",
      "durationMinutes": 35,
      "weight": 20,
      "aiPolicy": "none",
      "language": "python",
      "statement": "Legacy statement",
      "evaluator": "exact",
      "verifiedCodingPilot": true,
      "status": "pending",
      "remainingSeconds": 2100,
      "draft": {"language": "python", "files": {}, "notes": ""}
    }
  ]
}`
	dir, err := sessionDir(oldSID)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "session.json"), []byte(oldSessionJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, ck := range []*http.Cookie{cookie, nil} {
		getRec := httptest.NewRecorder()
		handleInterviewRoutes(getRec, newPairedTLSJSONRequest(t, http.MethodGet, "/api/v1/interviews/"+oldSID, nil, ck))
		if getRec.Code != http.StatusOK {
			t.Fatalf("GET old session (paired=%v) status %d: %s", ck != nil, getRec.Code, getRec.Body.String())
		}
		assertRawRoundOmitsPublicExamples(t, getRec.Body.Bytes(), 0)
	}
}
