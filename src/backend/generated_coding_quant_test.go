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

func setupVerifiedQuantTestEnv(t *testing.T, sweFlag, mleFlag, quantFlag string) string {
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
		Rounds: []string{"mle-unaided-coding"},
	})
	writeTestJSON("tracks/quant-research.json", InterviewTrack{
		ID:     "quant-research",
		Title:  "Quant Research",
		Rounds: []string{"quant-research-unaided-numerical", "quant-research-probability-math"},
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
		Statement:       "Original MLE coding prompt",
		PrivateFixture:  "mle-unaided-coding/v1",
		Evaluator:       "exact",
		Rubric:          []string{"Numerical stability"},
	})
	writeTestJSON("templates/quant-research-unaided-numerical.json", InterviewTemplate{
		ID:              "quant-research-unaided-numerical",
		Title:           "Unaided Numerical Coding",
		Primitive:       "code",
		DurationMinutes: 35,
		Weight:          20,
		AIPolicy:        "blocked",
		Language:        "python",
		Statement:       "Compute an exponentially weighted moving mean (EWMA) series.",
		PrivateFixture:  "quant-research-unaided-numerical/v1",
		Evaluator:       "numeric",
		Rubric:          []string{"Algorithmic efficiency", "Numerical precision", "Edge case handling"},
	})
	writeTestJSON("templates/quant-research-probability-math.json", InterviewTemplate{
		ID:              "quant-research-probability-math",
		Title:           "Probability & Statistics",
		Primitive:       "explain",
		DurationMinutes: 30,
		Weight:          20,
		AIPolicy:        "blocked",
		Statement:       "Explain a probability problem.",
		Evaluator:       "none",
		Rubric:          []string{"Rigor"},
	})

	fixtureDir := filepath.Join(root, "private", "quant-research-unaided-numerical", "v1")
	if err := os.MkdirAll(fixtureDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fixtureDir, "01.in"), []byte("3 0.5\n1.0 2.0 3.0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fixtureDir, "01.out"), []byte("1.0000 1.5000 2.2500\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	t.Setenv("CQ_INTERVIEW_DIR", root)
	t.Setenv("CQ_LOCAL_PAIRING", "1")
	t.Setenv("CQ_LOCAL_PAIRING_ORIGIN", "https://127.0.0.1:8443")
	t.Setenv("CQ_VERIFIED_CODING_PILOT", sweFlag)
	t.Setenv("CQ_VERIFIED_CODING_PILOT_MLE", mleFlag)
	t.Setenv("CQ_VERIFIED_CODING_PILOT_QUANT_RESEARCH", quantFlag)
	t.Setenv("OPENAI_API_KEY", "sk-test-quant-pilot-key")
	return root
}

func validQuantProposalJSON() string {
	// Private tests cover:
	// 1. w=1: [-5, 0, 5] -> [0, 0, 0]
	// 2. n=w with mixed signed values: w=3, [-10, 20, -10] -> [1800] (distinguishes abs(x), clamp<0, wrong scaling, floor div)
	// 3. rolling large-value 64-bit witness: w=2, [1000000, -1000000, 1000000, 500000, -500000] -> [4000000000000, 4000000000000, 250000000000, 1000000000000]
	// 4. rolling wider window: w=3, [1, -1, 3, 2] -> [24, 26]
	return `{
		"publicExamples": [
			{"window": 2, "ticks": [1, 2, 3], "outputs": [1, 1]},
			{"window": 3, "ticks": [-2, 0, 2, 4], "outputs": [24, 24]}
		],
		"privateTests": [
			{"window": 1, "ticks": [-5, 0, 5], "outputs": [0, 0, 0]},
			{"window": 3, "ticks": [-10, 20, -10], "outputs": [1800]},
			{"window": 2, "ticks": [1000000, -1000000, 1000000, 500000, -500000], "outputs": [4000000000000, 4000000000000, 250000000000, 1000000000000]},
			{"window": 3, "ticks": [1, -1, 3, 2], "outputs": [24, 26]}
		]
	}`
}

func TestVerifiedCodingQuantOracleAndDiscriminator(t *testing.T) {
	// 1. w=1 -> all zeros.
	got, err := rollingScaledVariance(1, []int{5, -3, 0, 1000000})
	if err != nil || len(got) != 4 || got[0] != 0 || got[1] != 0 || got[2] != 0 || got[3] != 0 {
		t.Fatalf("w=1 oracle = (%v, %v), want [0 0 0 0]", got, err)
	}

	// 2. n=w with mixed signed values.
	got, err = rollingScaledVariance(3, []int{-10, 20, -10})
	if err != nil || len(got) != 1 || got[0] != 1800 {
		t.Fatalf("n=w oracle = (%v, %v), want [1800]", got, err)
	}

	// 3. Large-value 64-bit witness (exceeds 32-bit int).
	got, err = rollingScaledVariance(2, []int{1000000, -1000000})
	if err != nil || len(got) != 1 || got[0] != 4000000000000 {
		t.Fatalf("large-value oracle = (%v, %v), want [4000000000000]", got, err)
	}

	// 4. Max-scale 64-bit witness: n=100, w=100, alternating +-1e6 -> 100 * 100 * 10^12 = 10^16.
	maxTicks := make([]int, 100)
	for i := range maxTicks {
		if i%2 == 0 {
			maxTicks[i] = 1000000
		} else {
			maxTicks[i] = -1000000
		}
	}
	got, err = rollingScaledVariance(100, maxTicks)
	if err != nil || len(got) != 1 || got[0] != 10000000000000000 {
		t.Fatalf("max-scale oracle = (%v, %v), want [10000000000000000]", got, err)
	}

	// 5. Rolling case.
	got, err = rollingScaledVariance(2, []int{3, 1, 4, 2})
	if err != nil || len(got) != 3 || got[0] != 4 || got[1] != 9 || got[2] != 4 {
		t.Fatalf("rolling oracle = (%v, %v), want [4 9 4]", got, err)
	}

	// 6. Valid proposal passes verification.
	bundle, stmt, err := verifyQuantPilotProposal(validQuantProposalJSON())
	if err != nil {
		t.Fatalf("expected valid Quant proposal to pass, got: %v", err)
	}
	if bundle.Family != "rolling-scaled-variance" || bundle.Version != 1 {
		t.Fatalf("unexpected bundle metadata: %+v", bundle)
	}
	if !strings.Contains(stmt, "w * sum(x^2) - (sum(x))^2") {
		t.Fatalf("statement missing formula description: %s", stmt)
	}

	// 7. Reject malformed, oversized, mismatched, null-in-array, out-of-bounds, and duplicate proposals.
	oversized := strings.Repeat(" ", maxPilotCompletionBytes+1)
	badProposals := []struct {
		name string
		raw  string
	}{
		{"oversized", oversized},
		{"not-json", "hello"},
		{"unknown-field", `{"publicExamples": [], "privateTests": [], "extra": 1}`},
		{"trailing-data", validQuantProposalJSON() + " {}"},
		{"null-tick", `{"publicExamples":[{"window":1,"ticks":[1],"outputs":[0]},{"window":1,"ticks":[2],"outputs":[0]}],"privateTests":[{"window":1,"ticks":[null],"outputs":[0]},{"window":2,"ticks":[1,2],"outputs":[1]},{"window":2,"ticks":[-1,2],"outputs":[9]},{"window":2,"ticks":[3,1,4],"outputs":[4,9]}]}`},
		{"null-output", `{"publicExamples":[{"window":1,"ticks":[1],"outputs":[0]},{"window":1,"ticks":[2],"outputs":[0]}],"privateTests":[{"window":1,"ticks":[3],"outputs":[null]},{"window":2,"ticks":[1,2],"outputs":[1]},{"window":2,"ticks":[-1,2],"outputs":[9]},{"window":2,"ticks":[3,1,4],"outputs":[4,9]}]}`},
		{"window-gt-n", `{"publicExamples":[{"window":3,"ticks":[1,2],"outputs":[0]},{"window":1,"ticks":[2],"outputs":[0]}],"privateTests":[{"window":1,"ticks":[-5,0,5],"outputs":[0,0,0]},{"window":3,"ticks":[-10,20,-10],"outputs":[1800]},{"window":2,"ticks":[1000000,-1000000,1000000],"outputs":[4000000000000,4000000000000]},{"window":2,"ticks":[3,1,4,2],"outputs":[4,9,4]}]}`},
		{"tick-out-of-bounds", `{"publicExamples":[{"window":1,"ticks":[1000001],"outputs":[0]},{"window":1,"ticks":[2],"outputs":[0]}],"privateTests":[{"window":1,"ticks":[-5,0,5],"outputs":[0,0,0]},{"window":3,"ticks":[-10,20,-10],"outputs":[1800]},{"window":2,"ticks":[1000000,-1000000,1000000],"outputs":[4000000000000,4000000000000]},{"window":2,"ticks":[3,1,4,2],"outputs":[4,9,4]}]}`},
		{"output-count-mismatch", `{"publicExamples":[{"window":2,"ticks":[1,2,3],"outputs":[1]},{"window":1,"ticks":[2],"outputs":[0]}],"privateTests":[{"window":1,"ticks":[-5,0,5],"outputs":[0,0,0]},{"window":3,"ticks":[-10,20,-10],"outputs":[1800]},{"window":2,"ticks":[1000000,-1000000,1000000],"outputs":[4000000000000,4000000000000]},{"window":2,"ticks":[3,1,4,2],"outputs":[4,9,4]}]}`},
		{"wrong-output", `{"publicExamples":[{"window":2,"ticks":[1,2,3],"outputs":[999,1]},{"window":1,"ticks":[2],"outputs":[0]}],"privateTests":[{"window":1,"ticks":[-5,0,5],"outputs":[0,0,0]},{"window":3,"ticks":[-10,20,-10],"outputs":[1800]},{"window":2,"ticks":[1000000,-1000000,1000000],"outputs":[4000000000000,4000000000000]},{"window":2,"ticks":[3,1,4,2],"outputs":[4,9,4]}]}`},
		{"duplicate-case", `{"publicExamples":[{"window":2,"ticks":[1,2,3],"outputs":[1,1]},{"window":2,"ticks":[1,2,3],"outputs":[1,1]}],"privateTests":[{"window":1,"ticks":[-5,0,5],"outputs":[0,0,0]},{"window":3,"ticks":[-10,20,-10],"outputs":[1800]},{"window":2,"ticks":[1000000,-1000000,1000000],"outputs":[4000000000000,4000000000000]},{"window":2,"ticks":[3,1,4,2],"outputs":[4,9,4]}]}`},
	}
	for _, tc := range badProposals {
		if _, _, err := verifyQuantPilotProposal(tc.raw); err == nil {
			t.Fatalf("expected %s proposal to be rejected", tc.name)
		}
	}

	// 8. Weak private suites fail discriminator checks:
	// 8a. Missing rolling (n > w) case -> fails wrong-eviction discriminator.
	noRolling := `{
		"publicExamples": [
			{"window": 2, "ticks": [1, 2, 3], "outputs": [1, 1]},
			{"window": 3, "ticks": [-2, 0, 2, 4], "outputs": [24, 24]}
		],
		"privateTests": [
			{"window": 1, "ticks": [5], "outputs": [0]},
			{"window": 2, "ticks": [-1, 2], "outputs": [9]},
			{"window": 3, "ticks": [-10, 20, -10], "outputs": [1800]},
			{"window": 2, "ticks": [3, 1], "outputs": [4]}
		]
	}`
	if _, _, err := verifyQuantPilotProposal(noRolling); err == nil {
		t.Fatal("expected suite without n > w rolling case to fail eviction discriminator")
	}

	// 8b. All w=1 -> fails wrong-scaling / constant-zero discriminator.
	allW1 := `{
		"publicExamples": [
			{"window": 2, "ticks": [1, 2, 3], "outputs": [1, 1]},
			{"window": 3, "ticks": [-2, 0, 2, 4], "outputs": [24, 24]}
		],
		"privateTests": [
			{"window": 1, "ticks": [1, 2], "outputs": [0, 0]},
			{"window": 1, "ticks": [-1, 2], "outputs": [0, 0]},
			{"window": 1, "ticks": [3, 4, 5], "outputs": [0, 0, 0]},
			{"window": 1, "ticks": [0, -5], "outputs": [0, 0]}
		]
	}`
	if _, _, err := verifyQuantPilotProposal(allW1); err == nil {
		t.Fatal("expected all-w=1 suite to fail discriminator")
	}

	// 8c. All nonnegative ticks -> fails signed-value (abs) discriminator.
	allNonNegative := `{
		"publicExamples": [
			{"window": 2, "ticks": [1, 2, 3], "outputs": [1, 1]},
			{"window": 3, "ticks": [-2, 0, 2, 4], "outputs": [24, 24]}
		],
		"privateTests": [
			{"window": 1, "ticks": [0, 5], "outputs": [0, 0]},
			{"window": 3, "ticks": [10, 20, 10], "outputs": [200]},
			{"window": 2, "ticks": [1, 5, 2], "outputs": [16, 9]},
			{"window": 2, "ticks": [3, 1, 4, 2], "outputs": [4, 9, 4]}
		]
	}`
	if _, _, err := verifyQuantPilotProposal(allNonNegative); err == nil {
		t.Fatal("expected all-nonnegative suite to fail signed-value discriminator")
	}
}

func TestVerifiedCodingQuantProposalRequiresBoundaryAndWidthCoverage(t *testing.T) {
	t.Parallel()
	tests := []struct{ name, old, replacement, reason string }{
		{"missing w=1", `{"window": 1, "ticks": [-5, 0, 5], "outputs": [0, 0, 0]}`, `{"window": 2, "ticks": [-2, 1, 4], "outputs": [9, 9]}`, "window of one"},
		{"missing n=w", `{"window": 3, "ticks": [-10, 20, -10], "outputs": [1800]}`, `{"window": 2, "ticks": [3, 1, 4, 2], "outputs": [4, 9, 4]}`, "full-length window"},
		{"missing wide rolling window", `{"window": 3, "ticks": [1, -1, 3, 2], "outputs": [24, 26]}`, `{"window": 2, "ticks": [3, 1, 4, 2], "outputs": [4, 9, 4]}`, "rolling window wider than two"},
		{"all outputs fit in 32 bits", `{"window": 2, "ticks": [1000000, -1000000, 1000000, 500000, -500000], "outputs": [4000000000000, 4000000000000, 250000000000, 1000000000000]}`, `{"window": 2, "ticks": [-2, 1, 4], "outputs": [9, 9]}`, "32-bit range"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			raw := strings.Replace(validQuantProposalJSON(), tt.old, tt.replacement, 1)
			if _, _, err := verifyQuantPilotProposal(raw); err == nil || !strings.Contains(err.Error(), tt.reason) {
				t.Fatalf("verifyQuantPilotProposal returned %v, want rejection for %s", err, tt.reason)
			}
		})
	}
}

func TestVerifiedCodingQuantStorageAndCrossFamily(t *testing.T) {
	setupVerifiedQuantTestEnv(t, "1", "1", "1")

	quantBundle, _, err := verifyQuantPilotProposal(validQuantProposalJSON())
	if err != nil {
		t.Fatal(err)
	}
	quantDigest, err := saveVerifiedCodingQuantBundle(quantBundle)
	if err != nil {
		t.Fatalf("saveVerifiedCodingQuantBundle failed: %v", err)
	}

	// Quant digest cannot be loaded as SWE or MLE.
	if _, err := loadVerifiedCodingBundle(quantDigest); err == nil {
		t.Fatal("expected SWE loader to reject Quant bundle")
	}
	raw, err := readVerifiedBundleRaw(quantDigest)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := decodeVerifiedMLECodingBundle(raw); err == nil {
		t.Fatal("expected MLE decoder to reject Quant bundle")
	}

	// Materialize stdin-only bundle.
	scratch, count, cleanup, err := materializeVerifiedCodingBundle(quantDigest)
	if err != nil {
		t.Fatalf("materializeVerifiedCodingBundle failed: %v", err)
	}
	defer cleanup()
	if count != 4 {
		t.Fatalf("expected 4 private cases, got %d", count)
	}
	outBytes, err := os.ReadFile(filepath.Join(scratch, "stdin-only", "03.out"))
	if err != nil {
		t.Fatal(err)
	}
	wantOut := "4000000000000\n4000000000000\n250000000000\n1000000000000\n"
	if string(outBytes) != wantOut {
		t.Fatalf("unexpected materialized 03.out: %q, want %q", string(outBytes), wantOut)
	}

	// The reader must retain pins even without the stronger proposal coverage.
	legacy := *quantBundle
	legacy.PrivateTests = append([]VerifiedCodingQuantCase(nil), quantBundle.PrivateTests...)
	ticks, outputs := []int{3, 1, 4, 2}, []int64{4, 9, 4}
	legacy.PrivateTests[3] = VerifiedCodingQuantCase{
		Window: 2, Ticks: ticks, Outputs: outputs,
		Input: formatQuantCaseInput(2, ticks), Output: formatQuantCaseOutput(outputs),
	}
	legacyDigest, err := saveVerifiedCodingQuantBundle(&legacy)
	if err != nil {
		t.Fatalf("save legacy Quant bundle: %v", err)
	}
	if _, err := loadVerifiedBundleAny(legacyDigest); err != nil {
		t.Fatalf("load legacy Quant bundle: %v", err)
	}

	// Cross-track digest mismatch: SWE digest in Quant pool rejected by bindVerifiedCodingPilot.
	sweBundle, _, err := verifyPilotProposal(`{
		"threshold": 5,
		"comparison": "gte",
		"publicExamples": [{"array": [1, 5, 6], "count": 1}, {"array": [5, 1, 5], "count": 2}],
		"privateTests": [
			{"array": [], "count": 0},
			{"array": [1, 2, 3], "count": 0},
			{"array": [5, 6, 1, 7], "count": 2},
			{"array": [4, 5, 5, 5], "count": 1}
		]
	}`)
	if err != nil {
		t.Fatal(err)
	}
	sweDigest, err := saveVerifiedCodingBundle(sweBundle)
	if err != nil {
		t.Fatal(err)
	}
	quantPoolWithSWEDigest := &QuestionPool{
		ID:             "pool-cross-1",
		Kind:           verifiedCodingPilotKind,
		Track:          "quant-research",
		VerifiedDigest: sweDigest,
		Questions:      []PoolQuestion{{ID: "q1", Title: "T", Statement: "S", Primitive: "code"}},
	}
	quantRounds := []*InterviewRound{{ID: "quant-research-unaided-numerical", Primitive: "code", Language: "python", Evaluator: "numeric"}}
	if err := bindVerifiedCodingPilot(quantPoolWithSWEDigest, "quant-research", quantRounds); err == nil {
		t.Fatal("expected bindVerifiedCodingPilot to reject SWE digest on Quant Research track")
	}

	// Wrong template evaluator (e.g. "exact" instead of built-in "numeric") rejected on Quant Research.
	quantPoolValid := &QuestionPool{
		ID:             "pool-quant-valid",
		Kind:           verifiedCodingPilotKind,
		Track:          "quant-research",
		VerifiedDigest: quantDigest,
		Questions:      []PoolQuestion{{ID: "q1", Title: "T", Statement: "S", Primitive: "code"}},
	}
	wrongEvalRounds := []*InterviewRound{{ID: "quant-research-unaided-numerical", Primitive: "code", Language: "python", Evaluator: "exact"}}
	if err := bindVerifiedCodingPilot(quantPoolValid, "quant-research", wrongEvalRounds); err == nil {
		t.Fatal("expected bindVerifiedCodingPilot to reject quant-research round whose template evaluator != numeric")
	}

	// Tampered bundle fails SHA-256 check.
	targetPath, err := verifiedCodingBundlePath(quantDigest)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(targetPath, []byte(`{"version":1,"family":"rolling-scaled-variance"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadVerifiedBundleAny(quantDigest); err == nil {
		t.Fatal("expected tampered Quant bundle to fail digest check")
	}
}

func TestVerifiedCodingQuantLifecycleAuthFlagsBindRedactAndGrade(t *testing.T) {
	setupVerifiedQuantTestEnv(t, "1", "1", "0") // SWE/MLE on, Quant off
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
	tracks, ok := cfgBody["verifiedCodingPilotTracks"].(map[string]interface{})
	if !ok {
		t.Fatalf("expected verifiedCodingPilotTracks object, got %T", cfgBody["verifiedCodingPilotTracks"])
	}
	if tracks["swe"] != true || tracks["mle"] != true || tracks["quant-research"] != false {
		t.Fatalf("expected tracks={swe:true, mle:true, quant-research:false}, got %v", tracks)
	}

	// 2. Quant generation rejected (403) when Quant flag is off even if SWE & MLE are on.
	genPayload := map[string]interface{}{
		"company":       "Acme",
		"role":          "Quant Researcher",
		"level":         "Senior",
		"interviewType": "quant-research",
		"questionType":  "verified-coding-pilot",
		"count":         1,
		"llm":           map[string]string{"provider": "openai", "model": "gpt-6.2-sol"},
	}
	genOffRec := httptest.NewRecorder()
	handleInterviewPools(genOffRec, newPairedTLSJSONRequest(t, http.MethodPost, "/api/v1/interviews/pools", genPayload, cookie))
	if genOffRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 when Quant pilot off, got %d: %s", genOffRec.Code, genOffRec.Body.String())
	}

	// 3. Enable Quant flag, disable SWE/MLE; verify independent config.
	t.Setenv("CQ_VERIFIED_CODING_PILOT", "0")
	t.Setenv("CQ_VERIFIED_CODING_PILOT_MLE", "0")
	t.Setenv("CQ_VERIFIED_CODING_PILOT_QUANT_RESEARCH", "1")
	cfgRec2 := httptest.NewRecorder()
	handleLLMConfig(cfgRec2, newPairedTLSJSONRequest(t, http.MethodGet, "/api/v1/llm/config", nil, cookie))
	var cfgBody2 map[string]interface{}
	_ = json.Unmarshal(cfgRec2.Body.Bytes(), &cfgBody2)
	tracks2 := cfgBody2["verifiedCodingPilotTracks"].(map[string]interface{})
	if tracks2["swe"] != false || tracks2["mle"] != false || tracks2["quant-research"] != true {
		t.Fatalf("expected tracks={swe:false, mle:false, quant-research:true}, got %v", tracks2)
	}

	// 4. Unsupported track rejected (400).
	badTrackRec := httptest.NewRecorder()
	handleInterviewPools(badTrackRec, newPairedTLSJSONRequest(t, http.MethodPost, "/api/v1/interviews/pools", map[string]interface{}{
		"company":       "Acme",
		"role":          "Quant Dev",
		"level":         "Senior",
		"interviewType": "quant-dev",
		"questionType":  "verified-coding-pilot",
		"count":         1,
	}, cookie))
	if badTrackRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for unsupported track quant-dev, got %d: %s", badTrackRec.Code, badTrackRec.Body.String())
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
		t.Fatalf("expected 502 on invalid Quant model output, got %d: %s", badRec.Code, badRec.Body.String())
	}
	if calls != 1 {
		t.Fatalf("expected 1 LLM call with no retries, got %d", calls)
	}
	if pools, _ := listPools(); len(pools) != 0 {
		t.Fatalf("expected 0 saved pools on failure, got %d", len(pools))
	}

	// 6. Valid Quant generation saves pool with kind=verified-coding-pilot, track=quant-research, no private data.
	llmCompleteFn = func(providerID, modelID string, req llmRequest) (string, error) {
		return validQuantProposalJSON(), nil
	}
	okRec := httptest.NewRecorder()
	handleInterviewPools(okRec, newPairedTLSJSONRequest(t, http.MethodPost, "/api/v1/interviews/pools", genPayload, cookie))
	if okRec.Code != http.StatusCreated {
		t.Fatalf("expected 201 generating Quant pilot pool, got %d: %s", okRec.Code, okRec.Body.String())
	}
	if strings.Contains(okRec.Body.String(), "privateTests") || strings.Contains(okRec.Body.String(), "verifiedDigest") {
		t.Fatalf("pool response leaked private data: %s", okRec.Body.String())
	}
	var createPoolResp struct {
		Pool QuestionPool `json:"pool"`
	}
	_ = json.Unmarshal(okRec.Body.Bytes(), &createPoolResp)
	if createPoolResp.Pool.Kind != verifiedCodingPilotKind || createPoolResp.Pool.Track != "quant-research" {
		t.Fatalf("unexpected pool kind/track: %+v", createPoolResp.Pool)
	}
	quantPoolID := createPoolResp.Pool.ID

	// 7. Cross-track binding rejected (Quant pool on SWE session).
	sweSessRec := httptest.NewRecorder()
	handleInterviewsRoot(sweSessRec, newPairedTLSJSONRequest(t, http.MethodPost, "/api/v1/interviews", map[string]interface{}{
		"track":          "swe",
		"candidateLabel": "Cand",
		"poolId":         quantPoolID,
	}, cookie))
	if sweSessRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 binding Quant pool to SWE session, got %d: %s", sweSessRec.Code, sweSessRec.Body.String())
	}

	// 8. Built-in Quant Research session without pilot pool preserves EWMA fixture + numeric evaluator unchanged.
	plainSessRec := httptest.NewRecorder()
	handleInterviewsRoot(plainSessRec, newPairedTLSJSONRequest(t, http.MethodPost, "/api/v1/interviews", map[string]interface{}{
		"track":          "quant-research",
		"candidateLabel": "Plain Quant",
	}, cookie))
	if plainSessRec.Code != http.StatusCreated {
		t.Fatalf("create plain Quant session failed: %d %s", plainSessRec.Code, plainSessRec.Body.String())
	}
	var plainSessResp struct {
		Session InterviewSession `json:"session"`
	}
	_ = json.Unmarshal(plainSessRec.Body.Bytes(), &plainSessResp)
	plainLoaded, err := loadSession(plainSessResp.Session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if plainLoaded.Rounds[0].VerifiedCodingPilot || plainLoaded.Rounds[0].PrivateFixture != "quant-research-unaided-numerical/v1" || plainLoaded.Rounds[0].Evaluator != "numeric" {
		t.Fatalf("plain Quant session should keep EWMA fixture + numeric, got pilot=%v fixture=%q eval=%q", plainLoaded.Rounds[0].VerifiedCodingPilot, plainLoaded.Rounds[0].PrivateFixture, plainLoaded.Rounds[0].Evaluator)
	}

	// 9. Bind Quant pilot pool to Quant session: preserves defaults, sets Evaluator='exact' on snapshot only, redacts digest/privateTests, sets publicExamples.
	quantSessPayload := map[string]interface{}{
		"track":          "quant-research",
		"candidateLabel": "Pilot Quant",
		"poolId":         quantPoolID,
	}
	quantSessRec := httptest.NewRecorder()
	handleInterviewsRoot(quantSessRec, newPairedTLSJSONRequest(t, http.MethodPost, "/api/v1/interviews", quantSessPayload, cookie))
	if quantSessRec.Code != http.StatusCreated {
		t.Fatalf("create pilot Quant session failed: %d %s", quantSessRec.Code, quantSessRec.Body.String())
	}
	if strings.Contains(quantSessRec.Body.String(), "verifiedCodingDigest") || strings.Contains(quantSessRec.Body.String(), "privateTests") {
		t.Fatalf("session response leaked private fields")
	}
	var quantSessResp struct {
		Session        InterviewSession `json:"session"`
		CandidateToken string           `json:"candidateToken"`
	}
	_ = json.Unmarshal(quantSessRec.Body.Bytes(), &quantSessResp)
	r0 := quantSessResp.Session.Rounds[0]
	if r0.ID != "quant-research-unaided-numerical" || r0.Title != "Unaided Numerical Coding" || r0.DurationMinutes != 35 || r0.Weight != 20 || r0.AIPolicy != "blocked" {
		t.Fatalf("round defaults not preserved: %+v", r0)
	}
	if r0.Evaluator != "exact" || r0.DatasetDir != "" || !r0.VerifiedCodingPilot || len(r0.PublicExamples) != 2 {
		t.Fatalf("expected evaluator=exact, datasetDir='', verifiedCodingPilot=true, 2 publicExamples; got eval=%q dataset=%q pilot=%v pub=%d", r0.Evaluator, r0.DatasetDir, r0.VerifiedCodingPilot, len(r0.PublicExamples))
	}
	r1 := quantSessResp.Session.Rounds[1]
	if r1.ID != "quant-research-probability-math" || r1.VerifiedCodingPilot {
		t.Fatalf("other rounds should be untouched: %+v", r1)
	}

	// Template on disk must still have evaluator=numeric.
	tplBytes, err := os.ReadFile(filepath.Join(interviewRoot(), "templates", "quant-research-unaided-numerical.json"))
	if err != nil {
		t.Fatal(err)
	}
	var tplOnDisk InterviewTemplate
	if err := json.Unmarshal(tplBytes, &tplOnDisk); err != nil {
		t.Fatal(err)
	}
	if tplOnDisk.Evaluator != "numeric" || tplOnDisk.PrivateFixture != "quant-research-unaided-numerical/v1" {
		t.Fatalf("template on disk mutated: %+v", tplOnDisk)
	}

	// Candidate GET also redacts verifiedCodingDigest and privateTests.
	candReq := httptest.NewRequest(http.MethodGet, "/api/v1/interviews/"+quantSessResp.Session.ID, nil)
	candReq.TLS = &tls.ConnectionState{}
	candReq.Header.Set("Authorization", "Bearer "+quantSessResp.CandidateToken)
	candRec := httptest.NewRecorder()
	handleInterviewRoutes(candRec, candReq)
	if candRec.Code != http.StatusOK || strings.Contains(candRec.Body.String(), "verifiedCodingDigest") || strings.Contains(candRec.Body.String(), "privateTests") {
		t.Fatalf("candidate GET failed or leaked: %d %s", candRec.Code, candRec.Body.String())
	}

	// 10. Disable Quant flag: new binding fails (403), but already-pinned session still grades with exact judge!
	t.Setenv("CQ_VERIFIED_CODING_PILOT_QUANT_RESEARCH", "0")

	quantSessRec2 := httptest.NewRecorder()
	handleInterviewsRoot(quantSessRec2, newPairedTLSJSONRequest(t, http.MethodPost, "/api/v1/interviews", quantSessPayload, cookie))
	if quantSessRec2.Code != http.StatusForbidden {
		t.Fatalf("expected 403 binding new Quant session after flag disabled, got %d: %s", quantSessRec2.Code, quantSessRec2.Body.String())
	}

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

	pinned, err := loadSession(quantSessResp.Session.ID)
	if err != nil {
		t.Fatal(err)
	}
	pinned.Rounds[0].Draft = InterviewDraft{
		Language: "python",
		Files:    map[string]string{"solution.py": "print(0)\n"},
	}
	verdict, err := judgeFrozen(pinned.Rounds[0])
	if err != nil {
		t.Fatalf("expected already-pinned Quant session to grade after flag disabled, got: %v", err)
	}
	if verdict.Verdict != "Accepted" || verdict.Passed != 4 || verdict.Total != 4 {
		t.Fatalf("unexpected verdict: %+v", verdict)
	}
}
