package main

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

const (
	verifiedCodingPilotQuantTrack  = "quant-research"
	verifiedCodingQuantFamily      = "rolling-scaled-variance"
	verifiedCodingQuantFamilyVer   = 1
	verifiedCodingQuantQuestionTit = "Rolling Scaled Variance"

	minQuantN            = 1
	maxQuantN            = 100
	minQuantTick         = -1000000
	maxQuantTick         = 1000000
	minQuantPublicCases  = 2
	maxQuantPublicCases  = 3
	minQuantPrivateCases = 4
	maxQuantPrivateCases = 8
)

type pilotQuantModelProposal struct {
	PublicExamples []pilotQuantModelCase `json:"publicExamples"`
	PrivateTests   []pilotQuantModelCase `json:"privateTests"`
}

type pilotQuantModelCase struct {
	Window  *int     `json:"window"`
	Ticks   []*int   `json:"ticks"`
	Outputs []*int64 `json:"outputs"`
}

// VerifiedCodingQuantCase is one verified input/output test case for rolling-scaled-variance.
type VerifiedCodingQuantCase struct {
	Window  int     `json:"window"`
	Ticks   []int   `json:"ticks"`
	Outputs []int64 `json:"outputs"`
	Input   string  `json:"input"`
	Output  string  `json:"output"`
}

// VerifiedCodingQuantBundle is the private, content-addressed test suite for a Quant Research pilot round.
type VerifiedCodingQuantBundle struct {
	Version        int                       `json:"version"`
	Family         string                    `json:"family"`
	PublicExamples []VerifiedCodingQuantCase `json:"publicExamples"`
	PrivateTests   []VerifiedCodingQuantCase `json:"privateTests"`
}

func verifiedCodingPilotQuantEnabled() bool {
	return localPairingEnabled() && strings.TrimSpace(getEnv("CQ_VERIFIED_CODING_PILOT_QUANT_RESEARCH", "")) == "1"
}

func buildVerifiedQuantPrompt(req PoolRequest) string {
	var b strings.Builder
	b.WriteString("Generate test cases for one Python quant research coding problem.\n")
	b.WriteString("Problem family: given integer window w and n signed integer ticks (1 <= w <= n <= 100), print n - w + 1 lines, one integer per full window in order, equal to w * sum(x^2) - (sum(x))^2.\n")
	fmt.Fprintf(&b, "Context: Company %s, Role %s, Level %s.\n\n", req.Company, req.Role, req.Level)
	b.WriteString("Constraints:\n")
	fmt.Fprintf(&b, "- publicExamples: %d to %d cases\n", minQuantPublicCases, maxQuantPublicCases)
	fmt.Fprintf(&b, "- privateTests: %d to %d cases\n", minQuantPrivateCases, maxQuantPrivateCases)
	fmt.Fprintf(&b, "- each case has {\"window\": <int>, \"ticks\": [<ints>], \"outputs\": [<ints>]} with %d <= window <= len(ticks) <= %d, ticks in [%d, %d], and len(outputs) == len(ticks) - window + 1\n", minQuantN, maxQuantN, minQuantTick, maxQuantTick)
	b.WriteString("- all cases across publicExamples and privateTests must be distinct\n")
	b.WriteString("- use short, original cases\n")
	b.WriteString("- privateTests must include: a w=1 case, an n=w>1 case, a rolling case with n>w>2 and a positive output, both positive and negative ticks, and an output above 2147483647. A single case can satisfy multiple conditions.\n\n")
	b.WriteString("Reply with only a JSON object containing publicExamples and privateTests. No prose, code fences or extra fields.")
	return b.String()
}

func validateQuantCaseParams(w int, ticks []int) error {
	if len(ticks) < minQuantN || len(ticks) > maxQuantN {
		return fmt.Errorf("verified coding pilot: tick count out of bounds")
	}
	if w < minQuantN || w > len(ticks) {
		return fmt.Errorf("verified coding pilot: window out of bounds")
	}
	for _, x := range ticks {
		if x < minQuantTick || x > maxQuantTick {
			return fmt.Errorf("verified coding pilot: tick out of bounds")
		}
	}
	return nil
}

func rollingScaledVariance(w int, ticks []int) ([]int64, error) {
	if err := validateQuantCaseParams(w, ticks); err != nil {
		return nil, err
	}
	n := len(ticks)
	out := make([]int64, n-w+1)
	w64 := int64(w)
	for i := 0; i <= n-w; i++ {
		var sum int64
		var sumSq int64
		for j := 0; j < w; j++ {
			x := int64(ticks[i+j])
			sum += x
			sumSq += x * x
		}
		out[i] = w64*sumSq - sum*sum
	}
	return out, nil
}

func formatQuantCaseInput(w int, ticks []int) string {
	parts := make([]string, len(ticks))
	for i, v := range ticks {
		parts[i] = strconv.Itoa(v)
	}
	return fmt.Sprintf("%d %d\n%s\n", len(ticks), w, strings.Join(parts, " "))
}

func formatQuantCaseOutput(outputs []int64) string {
	var b strings.Builder
	for _, v := range outputs {
		fmt.Fprintf(&b, "%d\n", v)
	}
	return b.String()
}

func quantCaseKey(w int, ticks []int) string {
	var b strings.Builder
	b.WriteString(strconv.Itoa(w))
	b.WriteByte(':')
	b.WriteString(strconv.Itoa(len(ticks)))
	b.WriteByte(':')
	for i, v := range ticks {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(strconv.Itoa(v))
	}
	return b.String()
}

func verifyQuantPilotProposal(raw string) (*VerifiedCodingQuantBundle, string, error) {
	var proposal pilotQuantModelProposal
	if err := decodeStrictJSONObject(raw, &proposal); err != nil {
		return nil, "", err
	}
	if len(proposal.PublicExamples) < minQuantPublicCases || len(proposal.PublicExamples) > maxQuantPublicCases {
		return nil, "", fmt.Errorf("verified coding pilot: invalid public example count")
	}
	if len(proposal.PrivateTests) < minQuantPrivateCases || len(proposal.PrivateTests) > maxQuantPrivateCases {
		return nil, "", fmt.Errorf("verified coding pilot: invalid private test count")
	}

	seen := make(map[string]bool, len(proposal.PublicExamples)+len(proposal.PrivateTests))
	buildCases := func(cases []pilotQuantModelCase) ([]VerifiedCodingQuantCase, error) {
		out := make([]VerifiedCodingQuantCase, 0, len(cases))
		for _, c := range cases {
			if c.Window == nil || c.Ticks == nil || c.Outputs == nil {
				return nil, fmt.Errorf("verified coding pilot: missing case window, ticks, or outputs")
			}
			if len(c.Ticks) < minQuantN || len(c.Ticks) > maxQuantN {
				return nil, fmt.Errorf("verified coding pilot: case tick count out of bounds")
			}
			ticksCopy := make([]int, len(c.Ticks))
			for i, v := range c.Ticks {
				if v == nil || *v < minQuantTick || *v > maxQuantTick {
					return nil, fmt.Errorf("verified coding pilot: invalid tick value")
				}
				ticksCopy[i] = *v
			}
			expected, err := rollingScaledVariance(*c.Window, ticksCopy)
			if err != nil {
				return nil, err
			}
			if len(c.Outputs) != len(expected) {
				return nil, fmt.Errorf("verified coding pilot: case output count mismatch")
			}
			outputsCopy := make([]int64, len(c.Outputs))
			for i, v := range c.Outputs {
				if v == nil {
					return nil, fmt.Errorf("verified coding pilot: null output value")
				}
				if *v != expected[i] {
					return nil, fmt.Errorf("verified coding pilot: case output mismatch")
				}
				outputsCopy[i] = *v
			}
			key := quantCaseKey(*c.Window, ticksCopy)
			if seen[key] {
				return nil, fmt.Errorf("verified coding pilot: duplicate test case")
			}
			seen[key] = true

			out = append(out, VerifiedCodingQuantCase{
				Window:  *c.Window,
				Ticks:   ticksCopy,
				Outputs: outputsCopy,
				Input:   formatQuantCaseInput(*c.Window, ticksCopy),
				Output:  formatQuantCaseOutput(outputsCopy),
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

	bundle := &VerifiedCodingQuantBundle{
		Version:        verifiedCodingQuantFamilyVer,
		Family:         verifiedCodingQuantFamily,
		PublicExamples: pub,
		PrivateTests:   priv,
	}
	if err := verifyQuantCodingBundle(bundle); err != nil {
		return nil, "", err
	}
	// Keep new coverage requirements out of the reader for pinned bundles.
	if err := checkQuantProposalCoverage(bundle.PrivateTests); err != nil {
		return nil, "", err
	}
	statement := renderVerifiedQuantStatement(bundle.PublicExamples)
	return bundle, statement, nil
}

func verifyQuantCodingBundle(bundle *VerifiedCodingQuantBundle) error {
	if bundle == nil || bundle.Version != verifiedCodingQuantFamilyVer || bundle.Family != verifiedCodingQuantFamily {
		return fmt.Errorf("verified coding pilot: unsupported bundle version or family")
	}
	if len(bundle.PublicExamples) < minQuantPublicCases || len(bundle.PublicExamples) > maxQuantPublicCases {
		return fmt.Errorf("verified coding pilot: invalid public example count")
	}
	if len(bundle.PrivateTests) < minQuantPrivateCases || len(bundle.PrivateTests) > maxQuantPrivateCases {
		return fmt.Errorf("verified coding pilot: invalid private test count")
	}

	seen := make(map[string]bool, len(bundle.PublicExamples)+len(bundle.PrivateTests))
	checkSlice := func(cases []VerifiedCodingQuantCase) error {
		for _, c := range cases {
			expected, err := rollingScaledVariance(c.Window, c.Ticks)
			if err != nil {
				return err
			}
			key := quantCaseKey(c.Window, c.Ticks)
			if seen[key] {
				return fmt.Errorf("verified coding pilot: duplicate test case")
			}
			seen[key] = true

			if len(c.Outputs) != len(expected) {
				return fmt.Errorf("verified coding pilot: case output count mismatch")
			}
			for i := range expected {
				if c.Outputs[i] != expected[i] {
					return fmt.Errorf("verified coding pilot: case output mismatch")
				}
			}
			if c.Input != formatQuantCaseInput(c.Window, c.Ticks) {
				return fmt.Errorf("verified coding pilot: case input mismatch")
			}
			if c.Output != formatQuantCaseOutput(expected) {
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
	return checkQuantSuiteDistinguishesWrongAlgorithms(bundle.PrivateTests)
}

func int64SlicesEqual(a, b []int64) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func checkQuantProposalCoverage(cases []VerifiedCodingQuantCase) error {
	const maxSigned32 = 1<<31 - 1
	unitWindow, fullLength, wideRolling, wideOutput := false, false, false, false
	for _, tc := range cases {
		unitWindow = unitWindow || tc.Window == 1
		fullLength = fullLength || (tc.Window > 1 && tc.Window == len(tc.Ticks))
		for _, output := range tc.Outputs {
			wideRolling = wideRolling || (output > 0 && tc.Window > 2 && tc.Window < len(tc.Ticks))
			wideOutput = wideOutput || output > maxSigned32
		}
	}
	switch {
	case !unitWindow:
		return fmt.Errorf("verified coding pilot: private suite needs a window of one")
	case !fullLength:
		return fmt.Errorf("verified coding pilot: private suite needs a full-length window larger than one")
	case !wideRolling:
		return fmt.Errorf("verified coding pilot: private suite needs a nonzero result in a rolling window wider than two")
	case !wideOutput:
		return fmt.Errorf("verified coding pilot: private suite needs an output above signed 32-bit range")
	default:
		return nil
	}
}

func checkQuantSuiteDistinguishesWrongAlgorithms(cases []VerifiedCodingQuantCase) error {
	type wrongAlgo func(w int, ticks []int) []int64

	algos := []wrongAlgo{
		// 1. Wrong eviction: cumulative prefix (never subtracts outgoing ticks[i-w]).
		func(w int, ticks []int) []int64 {
			n := len(ticks)
			out := make([]int64, n-w+1)
			var sum, sumSq int64
			w64 := int64(w)
			for i := 0; i < n; i++ {
				x := int64(ticks[i])
				sum += x
				sumSq += x * x
				if i >= w-1 {
					out[i-w+1] = w64*sumSq - sum*sum
				}
			}
			return out
		},
		// 2. Wrong eviction: off-by-one eviction (subtracts ticks[i-w+1] instead of ticks[i-w]).
		func(w int, ticks []int) []int64 {
			n := len(ticks)
			out := make([]int64, n-w+1)
			var sum, sumSq int64
			w64 := int64(w)
			for i := 0; i < w; i++ {
				x := int64(ticks[i])
				sum += x
				sumSq += x * x
			}
			out[0] = w64*sumSq - sum*sum
			for i := w; i < n; i++ {
				in := int64(ticks[i])
				evict := int64(ticks[i-w+1])
				sum += in - evict
				sumSq += in*in - evict*evict
				out[i-w+1] = w64*sumSq - sum*sum
			}
			return out
		},
		// 3. Wrong scaling: omits *w factor (sum(x^2) - sum(x)^2).
		func(w int, ticks []int) []int64 {
			n := len(ticks)
			out := make([]int64, n-w+1)
			for i := 0; i <= n-w; i++ {
				var sum, sumSq int64
				for j := 0; j < w; j++ {
					x := int64(ticks[i+j])
					sum += x
					sumSq += x * x
				}
				out[i] = sumSq - sum*sum
			}
			return out
		},
		// 4. Wrong scaling: uses (w-1)*sum(x^2) - sum(x)^2.
		func(w int, ticks []int) []int64 {
			n := len(ticks)
			out := make([]int64, n-w+1)
			wMinus1 := int64(w - 1)
			for i := 0; i <= n-w; i++ {
				var sum, sumSq int64
				for j := 0; j < w; j++ {
					x := int64(ticks[i+j])
					sum += x
					sumSq += x * x
				}
				out[i] = wMinus1*sumSq - sum*sum
			}
			return out
		},
		// 5. Wrong scaling: floor-divides by w*w.
		func(w int, ticks []int) []int64 {
			exact, _ := rollingScaledVariance(w, ticks)
			ww := int64(w) * int64(w)
			for i := range exact {
				exact[i] /= ww
			}
			return exact
		},
		// 6. Wrong formula: forgets to square sum(x).
		func(w int, ticks []int) []int64 {
			n := len(ticks)
			out := make([]int64, n-w+1)
			w64 := int64(w)
			for i := 0; i <= n-w; i++ {
				var sum, sumSq int64
				for j := 0; j < w; j++ {
					x := int64(ticks[i+j])
					sum += x
					sumSq += x * x
				}
				out[i] = w64*sumSq - sum
			}
			return out
		},
		// 7. Wrong signed handling: takes abs(x).
		func(w int, ticks []int) []int64 {
			absTicks := make([]int, len(ticks))
			for i, x := range ticks {
				if x < 0 {
					absTicks[i] = -x
				} else {
					absTicks[i] = x
				}
			}
			out, _ := rollingScaledVariance(w, absTicks)
			return out
		},
		// 8. Wrong signed handling: clamps negative ticks to 0.
		func(w int, ticks []int) []int64 {
			clamped := make([]int, len(ticks))
			for i, x := range ticks {
				if x > 0 {
					clamped[i] = x
				}
			}
			out, _ := rollingScaledVariance(w, clamped)
			return out
		},
		// 9. Degenerate constant-zero answer.
		func(w int, ticks []int) []int64 {
			return make([]int64, len(ticks)-w+1)
		},
	}

	for _, algo := range algos {
		distinguished := false
		for _, c := range cases {
			expected, _ := rollingScaledVariance(c.Window, c.Ticks)
			if !int64SlicesEqual(algo(c.Window, c.Ticks), expected) {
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

func renderVerifiedQuantStatement(publicExamples []VerifiedCodingQuantCase) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Given an integer series of n (%d <= n <= %d) signed integer ticks and a window size w (1 <= w <= n), compute the exact rolling scaled population variance for each contiguous window of length w.\n\n", minQuantN, maxQuantN)
	b.WriteString("For each window of w consecutive ticks, output the exact integer w * sum(x^2) - (sum(x))^2 using 64-bit integer arithmetic.\n\n")
	fmt.Fprintf(&b, "Input: line 1 contains two space-separated integers n and w. Line 2 contains n space-separated signed integers in [%d, %d].\n", minQuantTick, maxQuantTick)
	b.WriteString("Output: print n - w + 1 nonnegative integers in window order, one integer per line.\n\n")
	for i, ex := range publicExamples {
		fmt.Fprintf(&b, "Example %d:\nInput:\n%sOutput:\n%s\n", i+1, ex.Input, ex.Output)
	}
	b.WriteString("Include a brief note explaining time and space complexity.")
	return b.String()
}

func projectVerifiedQuantPublicExamples(examples []VerifiedCodingQuantCase) []PublicExample {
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

func saveVerifiedCodingQuantBundle(bundle *VerifiedCodingQuantBundle) (string, error) {
	if err := verifyQuantCodingBundle(bundle); err != nil {
		return "", err
	}
	canonical, err := json.Marshal(bundle)
	if err != nil {
		return "", err
	}
	return saveVerifiedBundleJSON(canonical)
}

func decodeVerifiedQuantCodingBundle(raw []byte) (*VerifiedCodingQuantBundle, error) {
	var bundle VerifiedCodingQuantBundle
	if err := decodeStrictBundleJSON(raw, &bundle); err != nil {
		return nil, err
	}
	if err := verifyQuantCodingBundle(&bundle); err != nil {
		return nil, err
	}
	return &bundle, nil
}
