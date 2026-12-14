package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const (
	verifiedCodingPilotKind  = "verified-coding-pilot"
	verifiedCodingPilotTrack = "swe"
	verifiedCodingFamily     = "contiguous-runs-threshold"
	verifiedCodingFamilyVer  = 1

	maxPilotCompletionBytes  = 32 * 1024
	maxPilotCompletionTokens = 1200
	maxVerifiedBundleBytes   = 128 * 1024

	minPilotThreshold    = -10000
	maxPilotThreshold    = 10000
	minPilotPublicCases  = 2
	maxPilotPublicCases  = 3
	minPilotPrivateCases = 4
	maxPilotPrivateCases = 8
	maxPilotArrayLen     = 100
	minPilotValue        = -100000
	maxPilotValue        = 100000
)

type pilotModelProposal struct {
	Threshold      *int             `json:"threshold"`
	Comparison     string           `json:"comparison"`
	PublicExamples []pilotModelCase `json:"publicExamples"`
	PrivateTests   []pilotModelCase `json:"privateTests"`
}

type pilotModelCase struct {
	Array []*int `json:"array"`
	Count *int   `json:"count"`
}

// VerifiedCodingCase is one verified input/output test case.
type VerifiedCodingCase struct {
	Array  []int  `json:"array"`
	Input  string `json:"input"`
	Output string `json:"output"`
}

// VerifiedCodingBundle is the private, content-addressed test suite for a pilot round.
type VerifiedCodingBundle struct {
	Version        int                  `json:"version"`
	Family         string               `json:"family"`
	Threshold      int                  `json:"threshold"`
	Comparison     string               `json:"comparison"`
	PublicExamples []VerifiedCodingCase `json:"publicExamples"`
	PrivateTests   []VerifiedCodingCase `json:"privateTests"`
}

type verifiedCodingTrackConfig struct {
	family                    string
	version                   int
	roundID                   string
	requiredTemplateEvaluator string
}

func verifiedCodingTrackSpec(track string) (verifiedCodingTrackConfig, bool) {
	switch track {
	case verifiedCodingPilotTrack:
		return verifiedCodingTrackConfig{
			family:                    verifiedCodingFamily,
			version:                   verifiedCodingFamilyVer,
			roundID:                   "swe-unaided-coding",
			requiredTemplateEvaluator: "exact",
		}, true
	case verifiedCodingPilotMLETrack:
		return verifiedCodingTrackConfig{
			family:                    verifiedCodingMLEFamily,
			version:                   verifiedCodingMLEFamilyVer,
			roundID:                   "mle-unaided-coding",
			requiredTemplateEvaluator: "exact",
		}, true
	case verifiedCodingPilotQuantTrack:
		return verifiedCodingTrackConfig{
			family:                    verifiedCodingQuantFamily,
			version:                   verifiedCodingQuantFamilyVer,
			roundID:                   "quant-research-unaided-numerical",
			requiredTemplateEvaluator: "numeric",
		}, true
	default:
		return verifiedCodingTrackConfig{}, false
	}
}

func verifiedCodingPilotEnabled() bool {
	return localPairingEnabled() && strings.TrimSpace(getEnv("CQ_VERIFIED_CODING_PILOT", "")) == "1"
}

func isSupportedVerifiedCodingPilotTrack(track string) bool {
	_, ok := verifiedCodingTrackSpec(track)
	return ok
}

func verifiedCodingPilotTrackEnabled(track string) bool {
	switch track {
	case verifiedCodingPilotTrack:
		return verifiedCodingPilotEnabled()
	case verifiedCodingPilotMLETrack:
		return verifiedCodingPilotMLEEnabled()
	case verifiedCodingPilotQuantTrack:
		return verifiedCodingPilotQuantEnabled()
	default:
		return false
	}
}

func verifiedCodingPilotTracksMap() map[string]bool {
	return map[string]bool{
		verifiedCodingPilotTrack:      verifiedCodingPilotEnabled(),
		verifiedCodingPilotMLETrack:   verifiedCodingPilotMLEEnabled(),
		verifiedCodingPilotQuantTrack: verifiedCodingPilotQuantEnabled(),
	}
}

func buildVerifiedCodingPrompt(req PoolRequest) string {
	var b strings.Builder
	b.WriteString("Generate parameters and test cases for one Python coding problem.\n")
	b.WriteString("Problem family: count maximal contiguous runs of integers in an array that satisfy a threshold comparison.\n")
	fmt.Fprintf(&b, "Context: Company %s, Role %s, Level %s.\n\n", req.Company, req.Role, req.Level)
	b.WriteString("Constraints:\n")
	fmt.Fprintf(&b, "- comparison: \"gte\" (>=) or \"lte\" (<=)\n")
	fmt.Fprintf(&b, "- threshold: integer in [%d, %d]\n", minPilotThreshold, maxPilotThreshold)
	fmt.Fprintf(&b, "- publicExamples: %d to %d cases\n", minPilotPublicCases, maxPilotPublicCases)
	fmt.Fprintf(&b, "- privateTests: %d to %d cases\n", minPilotPrivateCases, maxPilotPrivateCases)
	fmt.Fprintf(&b, "- each case has {\"array\": [<ints>], \"count\": <int>} with 0 <= len(array) <= %d and values in [%d, %d]\n", maxPilotArrayLen, minPilotValue, maxPilotValue)
	b.WriteString("- all arrays across publicExamples and privateTests must be distinct\n")
	b.WriteString("- use short, original cases\n")
	b.WriteString("- privateTests must include: a zero-run case, two or more separate runs in one case, a multi-element run, a boundary case, and a run ending at the end of the array\n\n")
	b.WriteString("Reply with only a JSON object containing threshold, comparison, publicExamples, and privateTests. No prose, code fences or extra fields.")
	return b.String()
}

func countContiguousRuns(arr []int, op string, threshold int) (int, error) {
	if op != "gte" && op != "lte" {
		return 0, fmt.Errorf("verified coding pilot: invalid comparison")
	}
	runs := 0
	inRun := false
	for _, v := range arr {
		match := (op == "gte" && v >= threshold) || (op == "lte" && v <= threshold)
		if match {
			if !inRun {
				runs++
				inRun = true
			}
		} else {
			inRun = false
		}
	}
	return runs, nil
}

func formatVerifiedCaseInput(arr []int) string {
	if len(arr) == 0 {
		return "0\n"
	}
	parts := make([]string, len(arr))
	for i, v := range arr {
		parts[i] = strconv.Itoa(v)
	}
	return fmt.Sprintf("%d\n%s\n", len(arr), strings.Join(parts, " "))
}

func caseArrayKey(arr []int) string {
	if len(arr) == 0 {
		return "0:"
	}
	var b strings.Builder
	b.WriteString(strconv.Itoa(len(arr)))
	b.WriteByte(':')
	for i, v := range arr {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(strconv.Itoa(v))
	}
	return b.String()
}

func stripOptionalCodeFence(raw string) string {
	s := strings.TrimSpace(raw)
	if !strings.HasPrefix(s, "```") || !strings.HasSuffix(s, "```") {
		return s
	}
	nl := strings.IndexByte(s, '\n')
	if nl < 0 {
		return s
	}
	inner := strings.TrimSpace(s[nl+1 : len(s)-3])
	return inner
}

func decodeStrictJSONObject(raw string, dst interface{}) error {
	if len(raw) > maxPilotCompletionBytes {
		return fmt.Errorf("verified coding pilot: model reply exceeds size limit")
	}
	payload := stripOptionalCodeFence(raw)
	if payload == "" || payload[0] != '{' {
		return fmt.Errorf("verified coding pilot: model reply is not a JSON object")
	}
	dec := json.NewDecoder(strings.NewReader(payload))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return fmt.Errorf("verified coding pilot: model reply is invalid JSON")
	}
	var trailing interface{}
	if err := dec.Decode(&trailing); err != io.EOF {
		return fmt.Errorf("verified coding pilot: model reply has trailing data")
	}
	return nil
}

func decodeStrictBundleJSON(raw []byte, dst interface{}) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return fmt.Errorf("verified coding pilot: pinned bundle is corrupt")
	}
	var trailing interface{}
	if err := dec.Decode(&trailing); err != io.EOF {
		return fmt.Errorf("verified coding pilot: pinned bundle has trailing data")
	}
	return nil
}

func decodeStrictPilotProposal(raw string) (*pilotModelProposal, error) {
	var proposal pilotModelProposal
	if err := decodeStrictJSONObject(raw, &proposal); err != nil {
		return nil, err
	}
	return &proposal, nil
}

func verifyPilotProposal(raw string) (*VerifiedCodingBundle, string, error) {
	proposal, err := decodeStrictPilotProposal(raw)
	if err != nil {
		return nil, "", err
	}
	op := strings.TrimSpace(proposal.Comparison)
	if op != "gte" && op != "lte" {
		return nil, "", fmt.Errorf("verified coding pilot: invalid comparison")
	}
	if proposal.Threshold == nil || *proposal.Threshold < minPilotThreshold || *proposal.Threshold > maxPilotThreshold {
		return nil, "", fmt.Errorf("verified coding pilot: threshold out of bounds")
	}
	if len(proposal.PublicExamples) < minPilotPublicCases || len(proposal.PublicExamples) > maxPilotPublicCases {
		return nil, "", fmt.Errorf("verified coding pilot: invalid public example count")
	}
	if len(proposal.PrivateTests) < minPilotPrivateCases || len(proposal.PrivateTests) > maxPilotPrivateCases {
		return nil, "", fmt.Errorf("verified coding pilot: invalid private test count")
	}

	seen := make(map[string]bool, len(proposal.PublicExamples)+len(proposal.PrivateTests))
	buildCases := func(cases []pilotModelCase) ([]VerifiedCodingCase, error) {
		out := make([]VerifiedCodingCase, 0, len(cases))
		for _, c := range cases {
			if c.Array == nil || c.Count == nil {
				return nil, fmt.Errorf("verified coding pilot: missing case array or count")
			}
			if len(c.Array) > maxPilotArrayLen {
				return nil, fmt.Errorf("verified coding pilot: case array exceeds length limit")
			}
			arrCopy := make([]int, len(c.Array))
			for i, v := range c.Array {
				if v == nil || *v < minPilotValue || *v > maxPilotValue {
					return nil, fmt.Errorf("verified coding pilot: invalid case value")
				}
				arrCopy[i] = *v
			}
			key := caseArrayKey(arrCopy)
			if seen[key] {
				return nil, fmt.Errorf("verified coding pilot: duplicate test case")
			}
			seen[key] = true

			expected, err := countContiguousRuns(arrCopy, op, *proposal.Threshold)
			if err != nil {
				return nil, err
			}
			if *c.Count != expected {
				return nil, fmt.Errorf("verified coding pilot: case output mismatch")
			}
			out = append(out, VerifiedCodingCase{
				Array:  arrCopy,
				Input:  formatVerifiedCaseInput(arrCopy),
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

	bundle := &VerifiedCodingBundle{
		Version:        verifiedCodingFamilyVer,
		Family:         verifiedCodingFamily,
		Threshold:      *proposal.Threshold,
		Comparison:     op,
		PublicExamples: pub,
		PrivateTests:   priv,
	}
	if err := verifyCodingBundle(bundle); err != nil {
		return nil, "", err
	}
	statement := renderVerifiedCodingStatement(bundle.Threshold, bundle.Comparison, bundle.PublicExamples)
	return bundle, statement, nil
}

func verifyCodingBundle(bundle *VerifiedCodingBundle) error {
	if bundle == nil || bundle.Version != verifiedCodingFamilyVer || bundle.Family != verifiedCodingFamily {
		return fmt.Errorf("verified coding pilot: unsupported bundle version or family")
	}
	if bundle.Comparison != "gte" && bundle.Comparison != "lte" {
		return fmt.Errorf("verified coding pilot: invalid comparison")
	}
	if bundle.Threshold < minPilotThreshold || bundle.Threshold > maxPilotThreshold {
		return fmt.Errorf("verified coding pilot: threshold out of bounds")
	}
	if len(bundle.PublicExamples) < minPilotPublicCases || len(bundle.PublicExamples) > maxPilotPublicCases {
		return fmt.Errorf("verified coding pilot: invalid public example count")
	}
	if len(bundle.PrivateTests) < minPilotPrivateCases || len(bundle.PrivateTests) > maxPilotPrivateCases {
		return fmt.Errorf("verified coding pilot: invalid private test count")
	}

	seen := make(map[string]bool, len(bundle.PublicExamples)+len(bundle.PrivateTests))
	checkSlice := func(cases []VerifiedCodingCase) error {
		for _, c := range cases {
			if c.Array == nil || len(c.Array) > maxPilotArrayLen {
				return fmt.Errorf("verified coding pilot: invalid case array")
			}
			for _, v := range c.Array {
				if v < minPilotValue || v > maxPilotValue {
					return fmt.Errorf("verified coding pilot: case value out of bounds")
				}
			}
			key := caseArrayKey(c.Array)
			if seen[key] {
				return fmt.Errorf("verified coding pilot: duplicate test case")
			}
			seen[key] = true

			expected, err := countContiguousRuns(c.Array, bundle.Comparison, bundle.Threshold)
			if err != nil {
				return err
			}
			if c.Input != formatVerifiedCaseInput(c.Array) {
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
	return checkSuiteDistinguishesWrongAlgorithms(bundle.PrivateTests, bundle.Comparison, bundle.Threshold)
}

func checkSuiteDistinguishesWrongAlgorithms(cases []VerifiedCodingCase, op string, threshold int) error {
	type wrongAlgo func(arr []int) int
	match := func(v int) bool {
		return (op == "gte" && v >= threshold) || (op == "lte" && v <= threshold)
	}
	algos := []wrongAlgo{
		// Counts individual matching elements instead of contiguous runs.
		func(arr []int) int {
			c := 0
			for _, v := range arr {
				if match(v) {
					c++
				}
			}
			return c
		},
		// Uses strict boundary (> instead of >=, < instead of <=).
		func(arr []int) int {
			runs := 0
			inRun := false
			for _, v := range arr {
				strict := (op == "gte" && v > threshold) || (op == "lte" && v < threshold)
				if strict {
					if !inRun {
						runs++
						inRun = true
					}
				} else {
					inRun = false
				}
			}
			return runs
		},
		// Only counts a run when it ends at a non-matching element, missing a final run.
		func(arr []int) int {
			runs := 0
			inRun := false
			for _, v := range arr {
				if match(v) {
					inRun = true
				} else if inRun {
					runs++
					inRun = false
				}
			}
			return runs
		},
		// Checks presence, but cannot distinguish two or more separate runs.
		func(arr []int) int {
			for _, v := range arr {
				if match(v) {
					return 1
				}
			}
			return 0
		},
		// Degenerate constant-zero answer.
		func([]int) int { return 0 },
		// Degenerate constant-one answer.
		func([]int) int { return 1 },
		// Flipped comparison operator.
		func(arr []int) int {
			flipped := "lte"
			if op == "lte" {
				flipped = "gte"
			}
			r, _ := countContiguousRuns(arr, flipped, threshold)
			return r
		},
	}

	for _, algo := range algos {
		distinguished := false
		for _, c := range cases {
			expected, _ := countContiguousRuns(c.Array, op, threshold)
			if algo(c.Array) != expected {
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

func renderVerifiedCodingStatement(threshold int, comparison string, publicExamples []VerifiedCodingCase) string {
	compPhrase := fmt.Sprintf("greater than or equal to %d", threshold)
	if comparison == "lte" {
		compPhrase = fmt.Sprintf("less than or equal to %d", threshold)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Given an integer n (0 <= n <= %d) and a sequence of n integers, count the number of maximal contiguous runs of elements that are %s.\n\n", maxPilotArrayLen, compPhrase)
	b.WriteString("A maximal contiguous run is a non-empty contiguous subarray of qualifying elements that cannot be extended to the left or right.\n\n")
	fmt.Fprintf(&b, "Input: line 1 contains integer n. If n > 0, line 2 contains n space-separated integers in [%d, %d].\n", minPilotValue, maxPilotValue)
	b.WriteString("Output: print a single integer representing the number of qualifying contiguous runs.\n\n")
	for i, ex := range publicExamples {
		fmt.Fprintf(&b, "Example %d:\nInput:\n%sOutput:\n%s\n", i+1, ex.Input, ex.Output)
	}
	b.WriteString("Include a brief note explaining time and space complexity.")
	return b.String()
}

func verifiedCodingDir() string {
	return filepath.Join(interviewRoot(), "private", "verified-coding")
}

func isValidSHA256Hex(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

func verifiedCodingBundlePath(digest string) (string, error) {
	if !isValidSHA256Hex(digest) {
		return "", fmt.Errorf("verified coding pilot: invalid bundle digest")
	}
	return safeJoin(verifiedCodingDir(), digest+".json")
}

func saveVerifiedCodingBundle(bundle *VerifiedCodingBundle) (string, error) {
	if err := verifyCodingBundle(bundle); err != nil {
		return "", err
	}
	canonical, err := json.Marshal(bundle)
	if err != nil {
		return "", err
	}
	return saveVerifiedBundleJSON(canonical)
}

func saveVerifiedBundleJSON(canonical []byte) (string, error) {
	if len(canonical) > maxVerifiedBundleBytes {
		return "", fmt.Errorf("verified coding pilot: bundle exceeds size limit")
	}
	sum := sha256.Sum256(canonical)
	digest := hex.EncodeToString(sum[:])
	target, err := verifiedCodingBundlePath(digest)
	if err != nil {
		return "", err
	}
	dir := filepath.Dir(target)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	tmp, err := os.CreateTemp(dir, digest+".tmp-*")
	if err != nil {
		return "", err
	}
	tmpName := tmp.Name()
	cleanupTmp := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}
	if err := tmp.Chmod(0o600); err != nil {
		cleanupTmp()
		return "", err
	}
	if _, err := tmp.Write(canonical); err != nil {
		cleanupTmp()
		return "", err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return "", err
	}
	if err := os.Rename(tmpName, target); err != nil {
		_ = os.Remove(tmpName)
		return "", err
	}
	return digest, nil
}

func readVerifiedBundleRaw(digest string) ([]byte, error) {
	target, err := verifiedCodingBundlePath(digest)
	if err != nil {
		return nil, err
	}
	f, err := os.Open(target)
	if err != nil {
		return nil, fmt.Errorf("verified coding pilot: pinned bundle missing")
	}
	defer f.Close()

	raw, err := io.ReadAll(io.LimitReader(f, maxVerifiedBundleBytes+1))
	if err != nil {
		return nil, fmt.Errorf("verified coding pilot: cannot read pinned bundle")
	}
	if len(raw) > maxVerifiedBundleBytes {
		return nil, fmt.Errorf("verified coding pilot: pinned bundle exceeds size limit")
	}
	sum := sha256.Sum256(raw)
	if hex.EncodeToString(sum[:]) != digest {
		return nil, fmt.Errorf("verified coding pilot: pinned bundle digest mismatch")
	}
	return raw, nil
}

func loadVerifiedCodingBundle(digest string) (*VerifiedCodingBundle, error) {
	raw, err := readVerifiedBundleRaw(digest)
	if err != nil {
		return nil, err
	}
	var bundle VerifiedCodingBundle
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&bundle); err != nil {
		return nil, fmt.Errorf("verified coding pilot: pinned bundle is corrupt")
	}
	var trailing interface{}
	if err := dec.Decode(&trailing); err != io.EOF {
		return nil, fmt.Errorf("verified coding pilot: pinned bundle has trailing data")
	}
	if err := verifyCodingBundle(&bundle); err != nil {
		return nil, err
	}
	return &bundle, nil
}

type verifiedBundleHeader struct {
	Version int    `json:"version"`
	Family  string `json:"family"`
}

type verifiedCaseIO struct {
	Input  string
	Output string
}

type verifiedBundleMaterialized struct {
	Family         string
	Version        int
	Statement      string
	PublicExamples []PublicExample
	PrivateTests   []verifiedCaseIO
}

func loadVerifiedBundleAny(digest string) (*verifiedBundleMaterialized, error) {
	raw, err := readVerifiedBundleRaw(digest)
	if err != nil {
		return nil, err
	}
	var header verifiedBundleHeader
	if err := json.Unmarshal(raw, &header); err != nil {
		return nil, fmt.Errorf("verified coding pilot: pinned bundle is corrupt")
	}

	switch {
	case header.Family == verifiedCodingFamily && header.Version == verifiedCodingFamilyVer:
		var bundle VerifiedCodingBundle
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&bundle); err != nil {
			return nil, fmt.Errorf("verified coding pilot: pinned bundle is corrupt")
		}
		var trailing interface{}
		if err := dec.Decode(&trailing); err != io.EOF {
			return nil, fmt.Errorf("verified coding pilot: pinned bundle has trailing data")
		}
		if err := verifyCodingBundle(&bundle); err != nil {
			return nil, err
		}
		priv := make([]verifiedCaseIO, len(bundle.PrivateTests))
		for i, tc := range bundle.PrivateTests {
			priv[i] = verifiedCaseIO{Input: tc.Input, Output: tc.Output}
		}
		return &verifiedBundleMaterialized{
			Family:         bundle.Family,
			Version:        bundle.Version,
			Statement:      renderVerifiedCodingStatement(bundle.Threshold, bundle.Comparison, bundle.PublicExamples),
			PublicExamples: projectVerifiedPublicExamples(bundle.PublicExamples),
			PrivateTests:   priv,
		}, nil

	case header.Family == verifiedCodingMLEFamily && header.Version == verifiedCodingMLEFamilyVer:
		bundle, err := decodeVerifiedMLECodingBundle(raw)
		if err != nil {
			return nil, err
		}
		priv := make([]verifiedCaseIO, len(bundle.PrivateTests))
		for i, tc := range bundle.PrivateTests {
			priv[i] = verifiedCaseIO{Input: tc.Input, Output: tc.Output}
		}
		return &verifiedBundleMaterialized{
			Family:         bundle.Family,
			Version:        bundle.Version,
			Statement:      renderVerifiedMLEStatement(bundle.PublicExamples),
			PublicExamples: projectVerifiedMLEPublicExamples(bundle.PublicExamples),
			PrivateTests:   priv,
		}, nil

	case header.Family == verifiedCodingQuantFamily && header.Version == verifiedCodingQuantFamilyVer:
		bundle, err := decodeVerifiedQuantCodingBundle(raw)
		if err != nil {
			return nil, err
		}
		priv := make([]verifiedCaseIO, len(bundle.PrivateTests))
		for i, tc := range bundle.PrivateTests {
			priv[i] = verifiedCaseIO{Input: tc.Input, Output: tc.Output}
		}
		return &verifiedBundleMaterialized{
			Family:         bundle.Family,
			Version:        bundle.Version,
			Statement:      renderVerifiedQuantStatement(bundle.PublicExamples),
			PublicExamples: projectVerifiedQuantPublicExamples(bundle.PublicExamples),
			PrivateTests:   priv,
		}, nil

	default:
		return nil, fmt.Errorf("verified coding pilot: unsupported bundle version or family")
	}
}

func materializeVerifiedCodingBundle(digest string) (string, int, func(), error) {
	bundle, err := loadVerifiedBundleAny(digest)
	if err != nil {
		return "", 0, nil, err
	}
	scratch, err := os.MkdirTemp("", "cq-verified-bundle-*")
	if err != nil {
		return "", 0, nil, err
	}
	cleanup := func() {
		_ = os.RemoveAll(scratch)
	}
	// Unlike public fixtures, this layout cannot be resolved by older executors.
	caseDir := filepath.Join(scratch, "stdin-only")
	if err := os.Mkdir(caseDir, 0o700); err != nil {
		cleanup()
		return "", 0, nil, err
	}
	for i, tc := range bundle.PrivateTests {
		name := verifiedCodingCaseName(i + 1)
		if err := os.WriteFile(filepath.Join(caseDir, name+".in"), []byte(tc.Input), 0o600); err != nil {
			cleanup()
			return "", 0, nil, err
		}
		if err := os.WriteFile(filepath.Join(caseDir, name+".out"), []byte(tc.Output), 0o600); err != nil {
			cleanup()
			return "", 0, nil, err
		}
	}
	return scratch, len(bundle.PrivateTests), cleanup, nil
}

func verifiedCodingCaseName(index int) string {
	return fmt.Sprintf("%02d", index)
}

func isVerifiedCodingPilotPool(pool *QuestionPool) bool {
	return pool != nil && pool.Kind == verifiedCodingPilotKind
}

func bindVerifiedCodingPilot(pool *QuestionPool, track string, rounds []*InterviewRound) error {
	spec, ok := verifiedCodingTrackSpec(track)
	if !ok {
		return fmt.Errorf("verified coding pilot pools do not support the %s track", track)
	}
	if pool == nil || pool.Track != track || len(pool.Questions) != 1 || !isValidSHA256Hex(pool.VerifiedDigest) {
		return fmt.Errorf("verified coding pilot pool is invalid")
	}
	bundle, err := loadVerifiedBundleAny(pool.VerifiedDigest)
	if err != nil {
		return err
	}
	if bundle.Family != spec.family || bundle.Version != spec.version {
		return fmt.Errorf("verified coding pilot bundle family mismatch for track %s", track)
	}
	var target *InterviewRound
	for _, r := range rounds {
		if r.ID == spec.roundID && r.Primitive == "code" && r.Language == "python" && r.Evaluator == spec.requiredTemplateEvaluator {
			target = r
			break
		}
	}
	if target == nil {
		return fmt.Errorf("verified coding pilot requires the %s round", spec.roundID)
	}
	q := pool.Questions[0]
	target.Statement = bundle.Statement
	if len(q.Rubric) > 0 {
		target.Rubric = q.Rubric
	}
	target.DrawnQuestionID = q.ID
	target.DrawnQuestionTitle = q.Title
	target.Evaluator = "exact"
	target.DatasetDir = ""
	target.PrivateFixture = ""
	target.ProblemID = ""
	target.VerifiedCodingDigest = pool.VerifiedDigest
	target.VerifiedCodingPilot = true
	target.PublicExamples = bundle.PublicExamples
	return nil
}

func projectVerifiedPublicExamples(examples []VerifiedCodingCase) []PublicExample {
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
