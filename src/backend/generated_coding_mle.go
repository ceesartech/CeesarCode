package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
)

const (
	verifiedCodingPilotMLETrack  = "mle"
	verifiedCodingMLEFamily      = "binary-threshold-best-f1"
	verifiedCodingMLEFamilyVer   = 1
	verifiedCodingMLEQuestionTit = "Binary Threshold Maximizing F1"

	minMLEPairs        = 1
	maxMLEPairs        = 100
	minMLEScore        = 0
	maxMLEScore        = 1000
	minMLEPublicCases  = 2
	maxMLEPublicCases  = 3
	minMLEPrivateCases = 4
	maxMLEPrivateCases = 8
)

type pilotMLEModelProposal struct {
	PublicExamples []pilotMLEModelCase `json:"publicExamples"`
	PrivateTests   []pilotMLEModelCase `json:"privateTests"`
}

type pilotMLEModelCase struct {
	Pairs     []pilotMLEModelPair `json:"pairs"`
	Threshold *int                `json:"threshold"`
}

type pilotMLEModelPair struct {
	Score *int `json:"score"`
	Label *int `json:"label"`
}

// VerifiedCodingMLEPair is one (score, label) observation for binary-threshold-best-f1.
type VerifiedCodingMLEPair struct {
	Score int `json:"score"`
	Label int `json:"label"`
}

// VerifiedCodingMLECase is one verified input/output test case for binary-threshold-best-f1.
type VerifiedCodingMLECase struct {
	Pairs  []VerifiedCodingMLEPair `json:"pairs"`
	Input  string                  `json:"input"`
	Output string                  `json:"output"`
}

// VerifiedCodingMLEBundle is the private, content-addressed test suite for an MLE pilot round.
type VerifiedCodingMLEBundle struct {
	Version        int                     `json:"version"`
	Family         string                  `json:"family"`
	PublicExamples []VerifiedCodingMLECase `json:"publicExamples"`
	PrivateTests   []VerifiedCodingMLECase `json:"privateTests"`
}

func verifiedCodingPilotMLEEnabled() bool {
	return localPairingEnabled() && strings.TrimSpace(getEnv("CQ_VERIFIED_CODING_PILOT_MLE", "")) == "1"
}

func buildVerifiedMLEPrompt(req PoolRequest) string {
	var b strings.Builder
	b.WriteString("Generate test cases for one Python ML engineering coding problem.\n")
	b.WriteString("Problem family: given n pairs of (score, label), choose the observed threshold t (an integer score present in the input) that maximizes F1 when predicting positive for score >= t.\n")
	b.WriteString("F1 = 2*TP / (2*TP + FP + FN), or 0 when TP == 0. Break F1 ties toward the highest threshold. In an all-negative input, every observed threshold has F1 = 0, so output the highest observed score.\n")
	fmt.Fprintf(&b, "Context: Company %s, Role %s, Level %s.\n\n", req.Company, req.Role, req.Level)
	b.WriteString("Constraints:\n")
	fmt.Fprintf(&b, "- publicExamples: %d to %d cases\n", minMLEPublicCases, maxMLEPublicCases)
	fmt.Fprintf(&b, "- privateTests: %d to %d cases\n", minMLEPrivateCases, maxMLEPrivateCases)
	fmt.Fprintf(&b, "- each case has {\"pairs\": [{\"score\": <int>, \"label\": <0 or 1>}, ...], \"threshold\": <int>} with %d <= len(pairs) <= %d, score in [%d, %d], label in {0, 1}\n", minMLEPairs, maxMLEPairs, minMLEScore, maxMLEScore)
	b.WriteString("- all cases across publicExamples and privateTests must be distinct even if rows are reordered\n")
	b.WriteString("- use short, original cases\n")
	b.WriteString("- privateTests must include a tie at a positive best F1, an all-negative case with a nonzero maximum score, and mixed-label duplicate scores where scoring each row of a stable descending score sort gives a wrong threshold. Put a positive label first among the tied rows in that last case.\n\n")
	b.WriteString("Reply with only a JSON object containing publicExamples and privateTests. No prose, code fences or extra fields.")
	return b.String()
}

func validateMLEPairs(pairs []VerifiedCodingMLEPair) error {
	if len(pairs) < minMLEPairs || len(pairs) > maxMLEPairs {
		return fmt.Errorf("verified coding pilot: pair count out of bounds")
	}
	for _, p := range pairs {
		if p.Score < minMLEScore || p.Score > maxMLEScore {
			return fmt.Errorf("verified coding pilot: score out of bounds")
		}
		if p.Label != 0 && p.Label != 1 {
			return fmt.Errorf("verified coding pilot: label must be 0 or 1")
		}
	}
	return nil
}

func bestBinaryF1Threshold(pairs []VerifiedCodingMLEPair) (int, error) {
	if err := validateMLEPairs(pairs); err != nil {
		return 0, err
	}
	return bestMLEThreshold(pairs, true, true), nil
}

// The oracle and the comparison/tie mutants differ only in these two rules.
func bestMLEThreshold(pairs []VerifiedCodingMLEPair, inclusive, preferHigher bool) int {
	hasBest := false
	bestNum, bestDen := 0, 1
	bestThresh := 0
	for _, cand := range pairs {
		t := cand.Score
		tp, fp, fn := 0, 0, 0
		for _, p := range pairs {
			if p.Score > t || (inclusive && p.Score == t) {
				if p.Label == 1 {
					tp++
				} else {
					fp++
				}
			} else if p.Label == 1 {
				fn++
			}
		}
		num := 2 * tp
		den := max(1, 2*tp+fp+fn)
		lhs := int64(num) * int64(bestDen)
		rhs := int64(bestNum) * int64(den)
		winsTie := (preferHigher && t > bestThresh) || (!preferHigher && t < bestThresh)
		if !hasBest || lhs > rhs || (lhs == rhs && winsTie) {
			hasBest = true
			bestNum, bestDen, bestThresh = num, den, t
		}
	}
	return bestThresh
}

func formatMLECaseInput(pairs []VerifiedCodingMLEPair) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%d\n", len(pairs))
	for _, p := range pairs {
		fmt.Fprintf(&b, "%d %d\n", p.Score, p.Label)
	}
	return b.String()
}

func mleCaseKey(pairs []VerifiedCodingMLEPair) string {
	var b strings.Builder
	b.WriteString(strconv.Itoa(len(pairs)))
	b.WriteByte(':')
	for i, p := range pairs {
		if i > 0 {
			b.WriteByte(';')
		}
		b.WriteString(strconv.Itoa(p.Score))
		b.WriteByte(',')
		b.WriteString(strconv.Itoa(p.Label))
	}
	return b.String()
}

func decodeStrictMLEPilotProposal(raw string) (*pilotMLEModelProposal, error) {
	if len(raw) > maxPilotCompletionBytes {
		return nil, fmt.Errorf("verified coding pilot: model reply exceeds size limit")
	}
	payload := stripOptionalCodeFence(raw)
	if payload == "" || payload[0] != '{' {
		return nil, fmt.Errorf("verified coding pilot: model reply is not a JSON object")
	}
	var proposal pilotMLEModelProposal
	dec := json.NewDecoder(strings.NewReader(payload))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&proposal); err != nil {
		return nil, fmt.Errorf("verified coding pilot: model reply is invalid JSON")
	}
	var trailing interface{}
	if err := dec.Decode(&trailing); err != io.EOF {
		return nil, fmt.Errorf("verified coding pilot: model reply has trailing data")
	}
	return &proposal, nil
}

func verifyMLEPilotProposal(raw string) (*VerifiedCodingMLEBundle, string, error) {
	proposal, err := decodeStrictMLEPilotProposal(raw)
	if err != nil {
		return nil, "", err
	}
	if len(proposal.PublicExamples) < minMLEPublicCases || len(proposal.PublicExamples) > maxMLEPublicCases {
		return nil, "", fmt.Errorf("verified coding pilot: invalid public example count")
	}
	if len(proposal.PrivateTests) < minMLEPrivateCases || len(proposal.PrivateTests) > maxMLEPrivateCases {
		return nil, "", fmt.Errorf("verified coding pilot: invalid private test count")
	}

	seen := make(map[string]bool, len(proposal.PublicExamples)+len(proposal.PrivateTests))
	buildCases := func(cases []pilotMLEModelCase) ([]VerifiedCodingMLECase, error) {
		out := make([]VerifiedCodingMLECase, 0, len(cases))
		for _, c := range cases {
			if c.Pairs == nil || c.Threshold == nil {
				return nil, fmt.Errorf("verified coding pilot: missing case pairs or threshold")
			}
			if len(c.Pairs) < minMLEPairs || len(c.Pairs) > maxMLEPairs {
				return nil, fmt.Errorf("verified coding pilot: case pair count out of bounds")
			}
			pairsCopy := make([]VerifiedCodingMLEPair, len(c.Pairs))
			for i, p := range c.Pairs {
				if p.Score == nil || p.Label == nil {
					return nil, fmt.Errorf("verified coding pilot: missing pair score or label")
				}
				if *p.Score < minMLEScore || *p.Score > maxMLEScore {
					return nil, fmt.Errorf("verified coding pilot: invalid score value")
				}
				if *p.Label != 0 && *p.Label != 1 {
					return nil, fmt.Errorf("verified coding pilot: invalid label value")
				}
				pairsCopy[i] = VerifiedCodingMLEPair{
					Score: *p.Score,
					Label: *p.Label,
				}
			}
			// Row order cannot change the answer; preserve stdin but deduplicate
			// by multiset so public examples cannot cover private cases.
			sorted := append([]VerifiedCodingMLEPair(nil), pairsCopy...)
			sort.Slice(sorted, func(i, j int) bool {
				if sorted[i].Score != sorted[j].Score {
					return sorted[i].Score < sorted[j].Score
				}
				return sorted[i].Label < sorted[j].Label
			})
			key := mleCaseKey(sorted)
			if seen[key] {
				return nil, fmt.Errorf("verified coding pilot: duplicate test case")
			}
			seen[key] = true

			expected, err := bestBinaryF1Threshold(pairsCopy)
			if err != nil {
				return nil, err
			}
			if *c.Threshold != expected {
				return nil, fmt.Errorf("verified coding pilot: case output mismatch")
			}
			out = append(out, VerifiedCodingMLECase{
				Pairs:  pairsCopy,
				Input:  formatMLECaseInput(pairsCopy),
				Output: fmt.Sprintf("%d\n", expected),
			})
		}
		return out, nil
	}

	pub, err := buildCases(proposal.PublicExamples)
	if err != nil {
		return nil, "", err
	}
	priv, err := buildCases(proposal.PrivateTests)
	if err != nil {
		return nil, "", err
	}

	bundle := &VerifiedCodingMLEBundle{
		Version:        verifiedCodingMLEFamilyVer,
		Family:         verifiedCodingMLEFamily,
		PublicExamples: pub,
		PrivateTests:   priv,
	}
	if err := verifyMLECodingBundle(bundle); err != nil {
		return nil, "", err
	}
	// Stronger coverage applies to new pools, not already-pinned bundles.
	if err := checkMLEProposalCoverage(bundle.PrivateTests); err != nil {
		return nil, "", err
	}
	statement := renderVerifiedMLEStatement(bundle.PublicExamples)
	return bundle, statement, nil
}

func verifyMLECodingBundle(bundle *VerifiedCodingMLEBundle) error {
	if bundle == nil || bundle.Version != verifiedCodingMLEFamilyVer || bundle.Family != verifiedCodingMLEFamily {
		return fmt.Errorf("verified coding pilot: unsupported bundle version or family")
	}
	if len(bundle.PublicExamples) < minMLEPublicCases || len(bundle.PublicExamples) > maxMLEPublicCases {
		return fmt.Errorf("verified coding pilot: invalid public example count")
	}
	if len(bundle.PrivateTests) < minMLEPrivateCases || len(bundle.PrivateTests) > maxMLEPrivateCases {
		return fmt.Errorf("verified coding pilot: invalid private test count")
	}

	seen := make(map[string]bool, len(bundle.PublicExamples)+len(bundle.PrivateTests))
	checkSlice := func(cases []VerifiedCodingMLECase) error {
		for _, c := range cases {
			if err := validateMLEPairs(c.Pairs); err != nil {
				return err
			}
			key := mleCaseKey(c.Pairs)
			if seen[key] {
				return fmt.Errorf("verified coding pilot: duplicate test case")
			}
			seen[key] = true

			expected, err := bestBinaryF1Threshold(c.Pairs)
			if err != nil {
				return err
			}
			if c.Input != formatMLECaseInput(c.Pairs) {
				return fmt.Errorf("verified coding pilot: case input mismatch")
			}
			if c.Output != fmt.Sprintf("%d\n", expected) {
				return fmt.Errorf("verified coding pilot: case output mismatch")
			}
		}
		return nil
	}
	if err := checkSlice(bundle.PublicExamples); err != nil {
		return err
	}
	if err := checkSlice(bundle.PrivateTests); err != nil {
		return err
	}
	return checkMLESuiteDistinguishesWrongAlgorithms(bundle.PrivateTests)
}

func checkMLEProposalCoverage(cases []VerifiedCodingMLECase) error {
	positiveTie, stableSplit := false, false
	for _, tc := range cases {
		for _, p := range tc.Pairs {
			if p.Label == 1 {
				positiveTie = positiveTie || strconv.Itoa(bestMLEThreshold(tc.Pairs, true, false))+"\n" != tc.Output
				break
			}
		}
		stableSplit = stableSplit || strconv.Itoa(bestRowF1Threshold(tc.Pairs, false))+"\n" != tc.Output
	}
	if !positiveTie {
		return fmt.Errorf("verified coding pilot: private suite needs a positive F1 tie")
	}
	if !stableSplit {
		return fmt.Errorf("verified coding pilot: private suite does not distinguish stable row-by-row scoring")
	}
	return nil
}

func bestRowF1Threshold(pairs []VerifiedCodingMLEPair, positiveFirst bool) int {
	sorted := append([]VerifiedCodingMLEPair(nil), pairs...)
	sort.SliceStable(sorted, func(i, j int) bool {
		if sorted[i].Score != sorted[j].Score {
			return sorted[i].Score > sorted[j].Score
		}
		return positiveFirst && sorted[i].Label > sorted[j].Label
	})
	positives := 0
	for _, p := range sorted {
		positives += p.Label
	}
	tp, fp := 0, 0
	bestNum, bestDen, bestThreshold := 0, 1, sorted[0].Score
	for _, p := range sorted {
		tp += p.Label
		fp += 1 - p.Label
		num, den := 2*tp, tp+fp+positives
		// Scores descend, so keeping the first tie prefers the higher threshold.
		if int64(num)*int64(bestDen) > int64(bestNum)*int64(den) {
			bestNum, bestDen, bestThreshold = num, den, p.Score
		}
	}
	return bestThreshold
}

func checkMLESuiteDistinguishesWrongAlgorithms(cases []VerifiedCodingMLECase) error {
	type wrongAlgo func(pairs []VerifiedCodingMLEPair) int

	algos := []wrongAlgo{
		// Wrong lower tie-breaker.
		func(pairs []VerifiedCodingMLEPair) int { return bestMLEThreshold(pairs, true, false) },
		// Scores equal-score rows individually, with positive labels first.
		func(pairs []VerifiedCodingMLEPair) int { return bestRowF1Threshold(pairs, true) },
		// 3. Assumed zero for all-negative inputs instead of tie-breaking to highest observed score.
		func(pairs []VerifiedCodingMLEPair) int {
			totalPos := 0
			for _, p := range pairs {
				if p.Label == 1 {
					totalPos++
				}
			}
			if totalPos == 0 {
				return 0
			}
			ans, _ := bestBinaryF1Threshold(pairs)
			return ans
		},
		// Strict > instead of >=.
		func(pairs []VerifiedCodingMLEPair) int { return bestMLEThreshold(pairs, false, true) },
		// 5. Degenerate constant-zero answer.
		func([]VerifiedCodingMLEPair) int { return 0 },
		// 6. Degenerate first-score answer.
		func(pairs []VerifiedCodingMLEPair) int { return pairs[0].Score },
	}

	for _, algo := range algos {
		distinguished := false
		for _, c := range cases {
			expected, _ := bestBinaryF1Threshold(c.Pairs)
			if algo(c.Pairs) != expected {
				distinguished = true
				break
			}
		}
		if !distinguished {
			return fmt.Errorf("verified coding pilot: private suite fails discriminator check")
		}
	}
	return nil
}

func renderVerifiedMLEStatement(publicExamples []VerifiedCodingMLECase) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Given n (%d <= n <= %d) pairs of integer classification scores (in [%d, %d]) and binary ground-truth labels (0 or 1), find the observed threshold t that maximizes the F1 score.\n\n", minMLEPairs, maxMLEPairs, minMLEScore, maxMLEScore)
	b.WriteString("A candidate threshold t must be one of the score values present in the input. For a threshold t, every item with score >= t is predicted positive (1) and every item with score < t is predicted negative (0). ")
	b.WriteString("F1 is defined as 2 * TP / (2 * TP + FP + FN), or 0 when TP = 0. If multiple observed thresholds tie for the maximum F1 score, output the highest such threshold.\n\n")
	fmt.Fprintf(&b, "Input: line 1 contains integer n. Each of the next n lines contains two space-separated integers: score label.\n")
	b.WriteString("Output: print a single integer representing the selected threshold.\n\n")
	for i, ex := range publicExamples {
		fmt.Fprintf(&b, "Example %d:\nInput:\n%sOutput:\n%s\n", i+1, ex.Input, ex.Output)
	}
	b.WriteString("Include a brief note explaining time and space complexity.")
	return b.String()
}

func projectVerifiedMLEPublicExamples(examples []VerifiedCodingMLECase) []PublicExample {
	if len(examples) == 0 {
		return nil
	}
	out := make([]PublicExample, len(examples))
	for i, ex := range examples {
		out[i] = PublicExample{
			Stdin:          ex.Input,
			ExpectedStdout: ex.Output,
		}
	}
	return out
}

func saveVerifiedCodingMLEBundle(bundle *VerifiedCodingMLEBundle) (string, error) {
	if err := verifyMLECodingBundle(bundle); err != nil {
		return "", err
	}
	canonical, err := json.Marshal(bundle)
	if err != nil {
		return "", err
	}
	return saveVerifiedBundleJSON(canonical)
}

func decodeVerifiedMLECodingBundle(raw []byte) (*VerifiedCodingMLEBundle, error) {
	var bundle VerifiedCodingMLEBundle
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&bundle); err != nil {
		return nil, fmt.Errorf("verified coding pilot: pinned bundle is corrupt")
	}
	var trailing interface{}
	if err := dec.Decode(&trailing); err != io.EOF {
		return nil, fmt.Errorf("verified coding pilot: pinned bundle has trailing data")
	}
	if err := verifyMLECodingBundle(&bundle); err != nil {
		return nil, err
	}
	return &bundle, nil
}
