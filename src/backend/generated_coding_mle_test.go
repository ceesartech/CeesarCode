package main

import (
	"crypto/tls"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func setupVerifiedMLETestEnv(t *testing.T, sweFlag, mleFlag string) string {
	t.Helper()
	root := t.TempDir()
	writeTestJSON := func(rel string, v interface{}) {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		raw, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, raw, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	writeTestJSON("tracks/swe.json", InterviewTrack{
		ID:     "swe",
		Title:  "Software Engineering",
		Rounds: []string{"swe-unaided-coding"},
	})
	writeTestJSON("tracks/mle.json", InterviewTrack{
		ID:     "mle",
		Title:  "Machine Learning Engineering",
		Rounds: []string{"mle-unaided-coding", "mle-system-design"},
	})
	writeTestJSON("templates/swe-unaided-coding.json", InterviewTemplate{
		ID:              "swe-unaided-coding",
		Title:           "Unaided Coding",
		Primitive:       "code",
		DurationMinutes: 35,
		Weight:          20,
		AIPolicy:        "blocked",
		Language:        "python",
		Statement:       "Original SWE coding prompt",
		PrivateFixture:  "swe-unaided-coding/v1",
		ProblemID:       "swe-unaided-coding",
		Evaluator:       "exact",
		Rubric:          []string{"Correctness"},
	})
	writeTestJSON("templates/mle-unaided-coding.json", InterviewTemplate{
		ID:              "mle-unaided-coding",
		Title:           "Unaided ML Coding",
		Primitive:       "code",
		DurationMinutes: 40,
		Weight:          20,
		AIPolicy:        "blocked",
		Language:        "python",
		Statement:       "Implement numerically stable row-wise softmax with temperature scaling from scratch.",
		PrivateFixture:  "mle-unaided-coding/v1",
		Evaluator:       "exact",
		Rubric:          []string{"Numerical stability", "Vectorization and shapes", "Edge case handling"},
	})
	writeTestJSON("templates/mle-system-design.json", InterviewTemplate{
		ID:              "mle-system-design",
		Title:           "ML System Design",
		Primitive:       "design",
		DurationMinutes: 45,
		Weight:          25,
		AIPolicy:        "blocked",
		Statement:       "Design an ML system.",
		Evaluator:       "none",
		Rubric:          []string{"Architecture"},
	})

	fixtureDir := filepath.Join(root, "private", "mle-unaided-coding", "v1")
	if err := os.MkdirAll(fixtureDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fixtureDir, "01.in"), []byte("1 2 1.0\n0.0 0.0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fixtureDir, "01.out"), []byte("0.5000 0.5000\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	t.Setenv("CQ_INTERVIEW_DIR", root)
	t.Setenv("CQ_LOCAL_PAIRING", "1")
	t.Setenv("CQ_LOCAL_PAIRING_ORIGIN", "https://127.0.0.1:8443")
	t.Setenv("CQ_VERIFIED_CODING_PILOT", sweFlag)
	t.Setenv("CQ_VERIFIED_CODING_PILOT_MLE", mleFlag)
	t.Setenv("OPENAI_API_KEY", "sk-test-mle-pilot-key")
	return root
}

func validMLEProposalJSON() string {
	// Case 1 (tie-break highest): [(10, 1), (20, 0), (30, 0), (40, 1)] -> F1(10)=2/3, F1(40)=2/3 -> best=40 (lower tie gives 10).
	// Case 2 (duplicate-score row-by-row): [(10, 1), (20, 1), (20, 0), (20, 0), (20, 0)] -> F1(10)=4/7, F1(20)=2/5 -> best=10 (row-by-row gives 20).
	// Case 3 (all-negative): [(10, 0), (50, 0), (30, 0)] -> F1=0 for all -> best=50 (assumed-zero gives 0).
	// Case 4 (strict > vs >=): [(5, 0), (15, 1)] -> best=15; strict > picks 5.
	return `{
		"publicExamples": [
			{"pairs": [{"score": 10, "label": 0}, {"score": 50, "label": 1}, {"score": 80, "label": 1}], "threshold": 50},
			{"pairs": [{"score": 25, "label": 1}, {"score": 75, "label": 0}], "threshold": 25}
		],
		"privateTests": [
			{"pairs": [{"score": 10, "label": 1}, {"score": 20, "label": 0}, {"score": 30, "label": 0}, {"score": 40, "label": 1}], "threshold": 40},
			{"pairs": [{"score": 10, "label": 1}, {"score": 20, "label": 1}, {"score": 20, "label": 0}, {"score": 20, "label": 0}, {"score": 20, "label": 0}], "threshold": 10},
			{"pairs": [{"score": 10, "label": 0}, {"score": 50, "label": 0}, {"score": 30, "label": 0}], "threshold": 50},
			{"pairs": [{"score": 5, "label": 0}, {"score": 15, "label": 1}], "threshold": 15}
		]
	}`
}

func TestVerifiedCodingMLEOracleAndDiscriminator(t *testing.T) {
	// Oracle checks:
	// 1. Tie-breaking toward highest threshold.
	got, err := bestBinaryF1Threshold([]VerifiedCodingMLEPair{
		{Score: 10, Label: 1},
		{Score: 20, Label: 0},
		{Score: 30, Label: 0},
		{Score: 40, Label: 1},
	})
	if err != nil || got != 40 {
		t.Fatalf("tie-break oracle = (%d, %v), want (40, nil)", got, err)
	}

	// 2. Duplicate scores with mixed labels: must evaluate all rows with score >= threshold together.
	got, err = bestBinaryF1Threshold([]VerifiedCodingMLEPair{
		{Score: 10, Label: 1},
		{Score: 20, Label: 1},
		{Score: 20, Label: 0},
		{Score: 20, Label: 0},
		{Score: 20, Label: 0},
	})
	if err != nil || got != 10 {
		t.Fatalf("duplicate-score oracle = (%d, %v), want (10, nil)", got, err)
	}

	// 3. All-negative set: every threshold has F1=0, tie-break to highest observed score.
	got, err = bestBinaryF1Threshold([]VerifiedCodingMLEPair{
		{Score: 10, Label: 0},
		{Score: 50, Label: 0},
		{Score: 30, Label: 0},
	})
	if err != nil || got != 50 {
		t.Fatalf("all-negative oracle = (%d, %v), want (50, nil)", got, err)
	}

	// Reject missing/null fields, unknown fields, trailing data, invalid ranges.
	malformed := []string{
		strings.Replace(validMLEProposalJSON(), `"threshold": 50`, `"threshold": null`, 1),
		strings.Replace(validMLEProposalJSON(), `"label": 0`, `"label": null`, 1),
		strings.Replace(validMLEProposalJSON(), `"score": 10`, `"score": null`, 1),
		strings.Replace(validMLEProposalJSON(), `"pairs":`, `"pairs": null, "ignored":`, 1),
		validMLEProposalJSON() + ` {"extra": true}`,
		strings.Replace(validMLEProposalJSON(), `"threshold": 50`, `"threshold": 50, "extra": 1`, 1),
		strings.Replace(validMLEProposalJSON(), `"score": 80`, `"score": 1001`, 1),
		strings.Replace(validMLEProposalJSON(), `"label": 1`, `"label": 2`, 1),
	}
	for i, raw := range malformed {
		if _, _, err := verifyMLEPilotProposal(raw); err == nil {
			t.Fatalf("malformed case %d should have been rejected", i)
		}
	}

	// Valid proposal succeeds.
	bundle, statement, err := verifyMLEPilotProposal(validMLEProposalJSON())
	if err != nil {
		t.Fatalf("valid MLE proposal rejected: %v", err)
	}
	if bundle.Version != verifiedCodingMLEFamilyVer || bundle.Family != verifiedCodingMLEFamily {
		t.Fatalf("unexpected family/version: %s v%d", bundle.Family, bundle.Version)
	}
	if !strings.Contains(statement, "F1") {
		t.Fatalf("statement missing F1 description: %s", statement)
	}

	// Reject mismatched threshold.
	badThresh := strings.Replace(validMLEProposalJSON(), `"threshold": 40`, `"threshold": 10`, 1)
	if _, _, err := verifyMLEPilotProposal(badThresh); err == nil {
		t.Fatal("expected mismatched threshold to be rejected")
	}

	// Reject duplicate case across publicExamples and privateTests.
	dupCase := strings.Replace(
		validMLEProposalJSON(),
		`{"pairs": [{"score": 5, "label": 0}, {"score": 15, "label": 1}], "threshold": 15}`,
		`{"pairs": [{"score": 25, "label": 1}, {"score": 75, "label": 0}], "threshold": 25}`,
		1,
	)
	if _, _, err := verifyMLEPilotProposal(dupCase); err == nil {
		t.Fatal("expected duplicate case across public/private to be rejected")
	}

	// Reject weak private suites:
	// 1) Missing tie-break discriminator (replace tie case with non-tie case and use single-score all-negative).
	weakNoTie := strings.Replace(
		validMLEProposalJSON(),
		`{"pairs": [{"score": 10, "label": 1}, {"score": 20, "label": 0}, {"score": 30, "label": 0}, {"score": 40, "label": 1}], "threshold": 40}`,
		`{"pairs": [{"score": 10, "label": 0}, {"score": 40, "label": 1}], "threshold": 40}`,
		1,
	)
	weakNoTie = strings.Replace(
		weakNoTie,
		`{"pairs": [{"score": 10, "label": 0}, {"score": 50, "label": 0}, {"score": 30, "label": 0}], "threshold": 50}`,
		`{"pairs": [{"score": 50, "label": 0}], "threshold": 50}`,
		1,
	)
	if _, _, err := verifyMLEPilotProposal(weakNoTie); err == nil {
		t.Fatal("expected weak suite missing tie-break case to be rejected")
	}

	// 2) Missing duplicate-score discriminator.
	weakNoDup := strings.Replace(
		validMLEProposalJSON(),
		`{"pairs": [{"score": 10, "label": 1}, {"score": 20, "label": 1}, {"score": 20, "label": 0}, {"score": 20, "label": 0}, {"score": 20, "label": 0}], "threshold": 10}`,
		`{"pairs": [{"score": 10, "label": 1}, {"score": 30, "label": 0}], "threshold": 10}`,
		1,
	)
	if _, _, err := verifyMLEPilotProposal(weakNoDup); err == nil {
		t.Fatal("expected weak suite missing duplicate-score case to be rejected")
	}

	// 3) Missing all-negative discriminator.
	weakNoAllNeg := strings.Replace(
		validMLEProposalJSON(),
		`{"pairs": [{"score": 10, "label": 0}, {"score": 50, "label": 0}, {"score": 30, "label": 0}], "threshold": 50}`,
		`{"pairs": [{"score": 10, "label": 0}, {"score": 50, "label": 1}], "threshold": 50}`,
		1,
	)
	if _, _, err := verifyMLEPilotProposal(weakNoAllNeg); err == nil {
		t.Fatal("expected weak suite missing all-negative case to be rejected")
	}
}

func TestVerifiedCodingMLEProposalRequiresIndependentCoverage(t *testing.T) {
	t.Parallel()
	const tie = `{"pairs": [{"score": 10, "label": 1}, {"score": 20, "label": 0}, {"score": 30, "label": 0}, {"score": 40, "label": 1}], "threshold": 40}`
	const grouped = `{"pairs": [{"score": 10, "label": 1}, {"score": 20, "label": 1}, {"score": 20, "label": 0}, {"score": 20, "label": 0}, {"score": 20, "label": 0}], "threshold": 10}`
	const finalPublic = `{"pairs": [{"score": 25, "label": 1}, {"score": 75, "label": 0}], "threshold": 25}`
	tests := []struct{ name, old, replacement, reason string }{
		{"permuted public and private case", finalPublic, finalPublic + `, {"pairs": [{"score": 50, "label": 0}, {"score": 30, "label": 0}, {"score": 10, "label": 0}], "threshold": 50}`, "duplicate test case"},
		{"only zero-F1 ties", tie, `{"pairs": [{"score": 10, "label": 0}, {"score": 40, "label": 1}], "threshold": 40}`, "positive F1 tie"},
		{"stable row-by-row scoring would pass", grouped, `{"pairs": [{"score": 10, "label": 1}, {"score": 20, "label": 0}, {"score": 20, "label": 0}, {"score": 20, "label": 0}, {"score": 20, "label": 1}], "threshold": 10}`, "stable row-by-row"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			raw := strings.Replace(validMLEProposalJSON(), tt.old, tt.replacement, 1)
			if _, _, err := verifyMLEPilotProposal(raw); err == nil || !strings.Contains(err.Error(), tt.reason) {
				t.Fatalf("verifyMLEPilotProposal returned %v, want rejection for %s", err, tt.reason)
			}
		})
	}
}

func TestVerifiedCodingMLEStorageAndCrossFamily(t *testing.T) {
	setupVerifiedMLETestEnv(t, "1", "1")

	mleBundle, _, err := verifyMLEPilotProposal(validMLEProposalJSON())
	if err != nil {
		t.Fatalf("verify MLE: %v", err)
	}
	mleDigest, err := saveVerifiedCodingMLEBundle(mleBundle)
	if err != nil {
		t.Fatalf("save MLE: %v", err)
	}

	// SWE v1 reader must reject MLE bundle digest.
	if _, err := loadVerifiedCodingBundle(mleDigest); err == nil {
		t.Fatal("expected SWE v1 reader to reject MLE bundle")
	}

	// Generic loader/materializer handles MLE bundle and writes stdin-only files.
	loaded, err := loadVerifiedBundleAny(mleDigest)
	if err != nil {
		t.Fatalf("loadVerifiedBundleAny: %v", err)
	}
	if loaded.Family != verifiedCodingMLEFamily || loaded.Version != verifiedCodingMLEFamilyVer {
		t.Fatalf("unexpected loaded family/version: %s v%d", loaded.Family, loaded.Version)
	}
	scratch, count, cleanup, err := materializeVerifiedCodingBundle(mleDigest)
	if err != nil {
		t.Fatalf("materialize MLE: %v", err)
	}
	defer cleanup()
	if count != len(mleBundle.PrivateTests) {
		t.Fatalf("materialized count = %d, want %d", count, len(mleBundle.PrivateTests))
	}
	if _, err := os.Stat(filepath.Join(scratch, "stdin-only", "01.in")); err != nil {
		t.Fatalf("expected stdin-only/01.in: %v", err)
	}

	// Coverage rules for new proposals do not rewrite or invalidate older pins.
	legacy := *mleBundle
	legacy.PrivateTests = append([]VerifiedCodingMLECase(nil), mleBundle.PrivateTests...)
	pairs := []VerifiedCodingMLEPair{{Score: 10, Label: 0}, {Score: 40, Label: 1}}
	legacy.PrivateTests[0] = VerifiedCodingMLECase{Pairs: pairs, Input: formatMLECaseInput(pairs), Output: "40\n"}
	legacyDigest, err := saveVerifiedCodingMLEBundle(&legacy)
	if err != nil {
		t.Fatalf("save legacy MLE bundle: %v", err)
	}
	if _, err := loadVerifiedBundleAny(legacyDigest); err != nil {
		t.Fatalf("load legacy MLE bundle: %v", err)
	}

	// Cross-family binding with valid digest must fail closed.
	sweBundle, _, err := verifyPilotProposal(validPilotProposalJSON())
	if err != nil {
		t.Fatalf("verify SWE: %v", err)
	}
	sweDigest, err := saveVerifiedCodingBundle(sweBundle)
	if err != nil {
		t.Fatalf("save SWE: %v", err)
	}

	mlePoolWithSWEDigest := &QuestionPool{
		ID:             "pool-cross-1",
		Kind:           verifiedCodingPilotKind,
		Track:          "mle",
		VerifiedDigest: sweDigest,
		Questions:      []PoolQuestion{{ID: "q1", Title: "T", Statement: "S", Primitive: "code"}},
	}
	mleRounds := []*InterviewRound{{ID: "mle-unaided-coding", Primitive: "code", Language: "python", Evaluator: "exact"}}
	if err := bindVerifiedCodingPilot(mlePoolWithSWEDigest, "mle", mleRounds); err == nil {
		t.Fatal("expected binding SWE digest into MLE round to fail")
	}

	swePoolWithMLEDigest := &QuestionPool{
		ID:             "pool-cross-2",
		Kind:           verifiedCodingPilotKind,
		Track:          "swe",
		VerifiedDigest: mleDigest,
		Questions:      []PoolQuestion{{ID: "q1", Title: "T", Statement: "S", Primitive: "code"}},
	}
	sweRounds := []*InterviewRound{{ID: "swe-unaided-coding", Primitive: "code", Language: "python", Evaluator: "exact"}}
	if err := bindVerifiedCodingPilot(swePoolWithMLEDigest, "swe", sweRounds); err == nil {
		t.Fatal("expected binding MLE digest into SWE round to fail")
	}

	// Tampered bundle on disk must fail.
	p, err := verifiedCodingBundlePath(mleDigest)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(`{"version":1,"family":"binary-threshold-best-f1"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadVerifiedBundleAny(mleDigest); err == nil {
		t.Fatal("expected tampered MLE bundle to fail digest check")
	}
}

func TestVerifiedCodingMLELifecycleAuthFlagsBindRedactAndGrade(t *testing.T) {
	setupVerifiedMLETestEnv(t, "1", "0") // SWE on, MLE off
	cookie := issueTestPairingCookie(t)

	// 1. Config exposes independent track flags.
	cfgRec := httptest.NewRecorder()
	handleLLMConfig(cfgRec, newPairedTLSJSONRequest(t, http.MethodGet, "/api/v1/llm/config", nil, cookie))
	if cfgRec.Code != http.StatusOK {
		t.Fatalf("llm config status=%d", cfgRec.Code)
	}
	var cfgBody map[string]interface{}
	if err := json.Unmarshal(cfgRec.Body.Bytes(), &cfgBody); err != nil {
		t.Fatal(err)
	}
	if cfgBody["verifiedCodingPilotEnabled"] != true {
		t.Fatalf("expected verifiedCodingPilotEnabled=true, got %v", cfgBody["verifiedCodingPilotEnabled"])
	}
	tracks, ok := cfgBody["verifiedCodingPilotTracks"].(map[string]interface{})
	if !ok {
		t.Fatalf("expected verifiedCodingPilotTracks object, got %T", cfgBody["verifiedCodingPilotTracks"])
	}
	if tracks["swe"] != true || tracks["mle"] != false {
		t.Fatalf("expected tracks={swe:true, mle:false}, got %v", tracks)
	}

	// 2. MLE generation rejected (403) when MLE flag is off even if SWE flag is on.
	genPayload := map[string]interface{}{
		"company":       "Acme",
		"role":          "ML Engineer",
		"level":         "Senior",
		"interviewType": "mle",
		"questionType":  "verified-coding-pilot",
		"count":         1,
		"llm":           map[string]string{"provider": "openai", "model": "gpt-6.2-sol"},
	}
	genOffRec := httptest.NewRecorder()
	handleInterviewPools(genOffRec, newPairedTLSJSONRequest(t, http.MethodPost, "/api/v1/interviews/pools", genPayload, cookie))
	if genOffRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 when MLE pilot off, got %d: %s", genOffRec.Code, genOffRec.Body.String())
	}

	// 3. Enable MLE flag; verify config reflects mle:true, swe:true.
	t.Setenv("CQ_VERIFIED_CODING_PILOT_MLE", "1")
	cfgRec2 := httptest.NewRecorder()
	handleLLMConfig(cfgRec2, newPairedTLSJSONRequest(t, http.MethodGet, "/api/v1/llm/config", nil, cookie))
	var cfgBody2 map[string]interface{}
	_ = json.Unmarshal(cfgRec2.Body.Bytes(), &cfgBody2)
	tracks2 := cfgBody2["verifiedCodingPilotTracks"].(map[string]interface{})
	if tracks2["swe"] != true || tracks2["mle"] != true {
		t.Fatalf("expected tracks={swe:true, mle:true}, got %v", tracks2)
	}

	// 4. Unsupported track rejected (400).
	quantRec := httptest.NewRecorder()
	handleInterviewPools(quantRec, newPairedTLSJSONRequest(t, http.MethodPost, "/api/v1/interviews/pools", map[string]interface{}{
		"company":       "Acme",
		"role":          "Quant Researcher",
		"level":         "Senior",
		"interviewType": "quant",
		"questionType":  "verified-coding-pilot",
		"count":         1,
	}, cookie))
	if quantRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for unsupported track quant, got %d: %s", quantRec.Code, quantRec.Body.String())
	}

	// 5. Mock llmCompleteFn: bad output called once, no retries, no pool saved.
	origLLM := llmCompleteFn
	defer func() { llmCompleteFn = origLLM }()
	calls := 0
	llmCompleteFn = func(providerID, modelID string, req llmRequest) (string, error) {
		calls++
		return `{"publicExamples": [], "privateTests": []}`, nil
	}
	badRec := httptest.NewRecorder()
	handleInterviewPools(badRec, newPairedTLSJSONRequest(t, http.MethodPost, "/api/v1/interviews/pools", genPayload, cookie))
	if badRec.Code != http.StatusBadGateway {
		t.Fatalf("expected 502 on invalid MLE model output, got %d: %s", badRec.Code, badRec.Body.String())
	}
	if calls != 1 {
		t.Fatalf("expected 1 LLM call with no retries, got %d", calls)
	}
	if pools, _ := listPools(); len(pools) != 0 {
		t.Fatalf("expected 0 saved pools on failure, got %d", len(pools))
	}

	// 6. Valid MLE generation saves pool with kind=verified-coding-pilot, track=mle, no private data.
	llmCompleteFn = func(providerID, modelID string, req llmRequest) (string, error) {
		return validMLEProposalJSON(), nil
	}
	okRec := httptest.NewRecorder()
	handleInterviewPools(okRec, newPairedTLSJSONRequest(t, http.MethodPost, "/api/v1/interviews/pools", genPayload, cookie))
	if okRec.Code != http.StatusCreated {
		t.Fatalf("expected 201 generating MLE pilot pool, got %d: %s", okRec.Code, okRec.Body.String())
	}
	if strings.Contains(okRec.Body.String(), "privateTests") || strings.Contains(okRec.Body.String(), "verifiedDigest") {
		t.Fatalf("pool response leaked private data: %s", okRec.Body.String())
	}
	var createPoolResp struct {
		Pool QuestionPool `json:"pool"`
	}
	_ = json.Unmarshal(okRec.Body.Bytes(), &createPoolResp)
	if createPoolResp.Pool.Kind != verifiedCodingPilotKind || createPoolResp.Pool.Track != "mle" {
		t.Fatalf("unexpected pool kind/track: %+v", createPoolResp.Pool)
	}
	mlePoolID := createPoolResp.Pool.ID

	listRec := httptest.NewRecorder()
	handleInterviewPools(listRec, newPairedTLSJSONRequest(t, http.MethodGet, "/api/v1/interviews/pools", nil, cookie))
	if listRec.Code != http.StatusOK || !strings.Contains(listRec.Body.String(), `"track":"mle"`) || strings.Contains(listRec.Body.String(), "verifiedDigest") {
		t.Fatalf("unexpected pool list response: %d %s", listRec.Code, listRec.Body.String())
	}

	// 7. Cross-track binding rejected (MLE pool on SWE session).
	sweSessRec := httptest.NewRecorder()
	handleInterviewsRoot(sweSessRec, newPairedTLSJSONRequest(t, http.MethodPost, "/api/v1/interviews", map[string]interface{}{
		"track":          "swe",
		"candidateLabel": "Cand",
		"poolId":         mlePoolID,
	}, cookie))
	if sweSessRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 binding MLE pool to SWE session, got %d: %s", sweSessRec.Code, sweSessRec.Body.String())
	}

	// 8. Built-in MLE session without pilot pool preserves softmax fixture unchanged even when MLE flag is on.
	plainSessRec := httptest.NewRecorder()
	handleInterviewsRoot(plainSessRec, newPairedTLSJSONRequest(t, http.MethodPost, "/api/v1/interviews", map[string]interface{}{
		"track":          "mle",
		"candidateLabel": "Plain MLE",
	}, cookie))
	if plainSessRec.Code != http.StatusCreated {
		t.Fatalf("create plain MLE session failed: %d %s", plainSessRec.Code, plainSessRec.Body.String())
	}
	var plainSessResp struct {
		Session InterviewSession `json:"session"`
	}
	_ = json.Unmarshal(plainSessRec.Body.Bytes(), &plainSessResp)
	plainLoaded, err := loadSession(plainSessResp.Session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if plainLoaded.Rounds[0].VerifiedCodingPilot || plainLoaded.Rounds[0].PrivateFixture != "mle-unaided-coding/v1" {
		t.Fatalf("plain MLE session should keep original softmax fixture, got pilot=%v fixture=%q", plainLoaded.Rounds[0].VerifiedCodingPilot, plainLoaded.Rounds[0].PrivateFixture)
	}

	// 9. Bind MLE pilot pool to MLE session: preserves defaults, redacts digest/privateTests, sets publicExamples.
	mleSessPayload := map[string]interface{}{
		"track":          "mle",
		"candidateLabel": "Pilot MLE",
		"poolId":         mlePoolID,
	}
	mleSessRec := httptest.NewRecorder()
	handleInterviewsRoot(mleSessRec, newPairedTLSJSONRequest(t, http.MethodPost, "/api/v1/interviews", mleSessPayload, cookie))
	if mleSessRec.Code != http.StatusCreated {
		t.Fatalf("create pilot MLE session failed: %d %s", mleSessRec.Code, mleSessRec.Body.String())
	}
	if strings.Contains(mleSessRec.Body.String(), "verifiedCodingDigest") || strings.Contains(mleSessRec.Body.String(), "privateTests") {
		t.Fatalf("session response leaked private fields")
	}
	var mleSessResp struct {
		Session        InterviewSession `json:"session"`
		CandidateToken string           `json:"candidateToken"`
	}
	_ = json.Unmarshal(mleSessRec.Body.Bytes(), &mleSessResp)
	r0 := mleSessResp.Session.Rounds[0]
	if r0.ID != "mle-unaided-coding" || r0.DurationMinutes != 40 || r0.Weight != 20 || r0.AIPolicy != "blocked" {
		t.Fatalf("round defaults not preserved: %+v", r0)
	}
	if !r0.VerifiedCodingPilot || len(r0.PublicExamples) != 2 {
		t.Fatalf("expected verifiedCodingPilot=true and 2 publicExamples, got pilot=%v pub=%d", r0.VerifiedCodingPilot, len(r0.PublicExamples))
	}

	// Candidate GET also redacts verifiedCodingDigest and privateTests.
	candReq := httptest.NewRequest(http.MethodGet, "/api/v1/interviews/"+mleSessResp.Session.ID, nil)
	candReq.TLS = &tls.ConnectionState{}
	candReq.Header.Set("Authorization", "Bearer "+mleSessResp.CandidateToken)
	candRec := httptest.NewRecorder()
	handleInterviewRoutes(candRec, candReq)
	if candRec.Code != http.StatusOK || strings.Contains(candRec.Body.String(), "verifiedCodingDigest") || strings.Contains(candRec.Body.String(), "privateTests") {
		t.Fatalf("candidate GET failed or leaked: %d %s", candRec.Code, candRec.Body.String())
	}

	// 10. Disable MLE flag: new binding fails (403), but already-pinned session still grades!
	t.Setenv("CQ_VERIFIED_CODING_PILOT_MLE", "0")

	mleSessRec2 := httptest.NewRecorder()
	handleInterviewsRoot(mleSessRec2, newPairedTLSJSONRequest(t, http.MethodPost, "/api/v1/interviews", mleSessPayload, cookie))
	if mleSessRec2.Code != http.StatusForbidden {
		t.Fatalf("expected 403 binding new MLE session after flag disabled, got %d: %s", mleSessRec2.Code, mleSessRec2.Body.String())
	}

	// Grade the already-pinned session while MLE flag is 0.
	origJudge := callJudgeExecutorFn
	defer func() { callJudgeExecutorFn = origJudge }()
	callJudgeExecutorFn = func(job ExecJob) ([]byte, error) {
		if !job.StdinOnly || job.Evaluator != "exact" || job.Language != "python" {
			return nil, fmt.Errorf("unexpected exec job: %+v", job)
		}
		entries, err := os.ReadDir(filepath.Join(job.ProblemBundle, "stdin-only"))
		if err != nil || len(entries) != 8 {
			return nil, fmt.Errorf("expected 8 files (4 private cases) in stdin-only, got %d (%v)", len(entries), err)
		}
		return json.Marshal(InterviewVerdict{
			Verdict: "Accepted",
			Passed:  4,
			Total:   4,
			Tests: []InterviewTestSummary{
				{Name: "01", Status: "AC"},
				{Name: "02", Status: "AC"},
				{Name: "03", Status: "AC"},
				{Name: "04", Status: "AC"},
			},
		})
	}

	pinned, err := loadSession(mleSessResp.Session.ID)
	if err != nil {
		t.Fatal(err)
	}
	pinned.Rounds[0].Draft = InterviewDraft{
		Language: "python",
		Files:    map[string]string{"solution.py": "print(0)\n"},
	}
	verdict, err := judgeFrozen(pinned.Rounds[0])
	if err != nil {
		t.Fatalf("expected already-pinned MLE session to grade after flag disabled, got: %v", err)
	}
	if verdict.Verdict != "Accepted" || verdict.Passed != 4 || verdict.Total != 4 {
		t.Fatalf("unexpected verdict: %+v", verdict)
	}
}
