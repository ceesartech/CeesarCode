# Extend verified coding to ML Engineering and Quant Research

Status: implemented; interview smoke confirmed by the operator; practice smoke pending

## Problem

The verified pilot exercises only the SWE threshold-run family. ML Engineering and Quant Research need generated practice that tests their own skills without letting a model decide the correct output. Leave their existing scored fixture-backed rounds unchanged unless an interviewer explicitly selects a verified pool for that track.

## Requirements

1. Deliver ML Engineering first. For an opt-in pool, use one Python question on selecting a binary classification threshold that maximizes F1. Input: 1 to 100 pairs of integer scores from 0 to 1000 and labels 0 or 1. Predict positive at scores greater than or equal to a threshold observed in the input. Output the threshold with the best F1, breaking ties toward the highest. The trusted Go oracle compares F1 fractions exactly; private cases distinguish wrong tie-breaking, split treatment of equal scores, and incorrect handling of an all-negative set. Bind only to `mle-unaided-coding`; preserve its other settings and leave the regular softmax fixture unchanged.
2. Deliver Quant Research second. For an opt-in pool, use one Python question on rolling variance of integer prices in ticks. Input: `n w` with `1 <= w <= n <= 100`, followed by `n` signed tick values with absolute value at most 1,000,000. Print `n-w+1` integers, one per full window, equal to `w*sum(x*x)-sum(x)*sum(x)` in order. This is population variance scaled by `w*w`. The trusted Go oracle uses 64-bit arithmetic and private cases that distinguish wrong window eviction, an incorrect scaling factor, and signed values. Bind only to `quant-research-unaided-numerical`; use exact matching for this variant and leave the regular EWMA template's numeric evaluator unchanged.
3. Give each family a stable identifier and version; retain the existing SWE reader. Select the family on the server from the track and reviewed configuration. Use one bounded call to the selected model, reject incorrect outputs or weak suites, and bind the question and public examples to the verified digest. Reuse public Run sample inputs and private stdin-only Finish grading. No inference or search during grading.
4. Give each track an independent default-off configuration. Reject generation or binding outside the matching track. After disabling new selection, continue grading already-pinned sessions without modifying their fixtures.

## Non-goals

1. No Quant Development, arbitrary model-authored problem families, metric checkers, changed scoring weights, web search, providers, or infrastructure.
2. No default-on rollout or automatic expansion from the SWE flag.

## Acceptance checks

- [x] The operator confirmed the Software Engineering local HTTPS Docker smoke check.
- [x] The ML Engineering and Quant Research oracle and proposal tests cover known answers, incorrect outputs, duplicate cases, and weak private suites.
- [x] Offline lifecycle tests cover cross-track and flag-off rejection, preservation of the built-in fixtures and evaluators, and pinned grading after rollback. The SWE lifecycle and version 1 reader tests still pass.
- [x] The operator confirmed the live interview smoke test across Software Engineering, ML Engineering, and Quant Research, covering verdicts, public samples, and private-case redaction.
- [x] Fake-Docker executor regression tests check that absent or unstarted containers produce an infrastructure error, not a candidate verdict. They also check that confirmed program exits 125, 126, and 127 remain candidate runtime errors. The backend's judge failure test checks that no verdict is assigned.
- [ ] Verify the new failure handling against a live daemon on an isolated local stack. The normal interview smoke predates this fix.
- [x] `make verify` exited 0 after each family and after the private-suite review fixes.

## Affected components

Verified Go generators, the pool and round binding contract, track-specific pilot configuration and browser setup, and the existing Python execution path. The executor needs no new evaluator.

## Risks

The hardest part is authoring discriminating tests reliably within the bounded model budget. Reject weak proposals, and measure rejection rates during the local smoke test before enabling anything by default. Never coerce invalid cases or route failed verified suites to ordinary fixtures.

## Rollout and rollback

Implement and verify the ML Engineering family before taking the Quant Research slice. Keep both off by default and require the SWE and new-track Docker checks before release. Roll back by turning off a track's generation and selection, not by removing readers or bundles for existing sessions.

## Follow-ups after the extension

1. Reproduce and fix `make start-practice` in Docker. Verify that keyless HTTP practice starts, serves the library, and runs a fixture-backed coding submission without changing the HTTPS interview flow.
2. Bring solo coding practice closer to the coding interview workspace: a consistent prompt, editor, sample input, and output layout with distinct Run and Submit actions. Keep the type filter and ungraded design canvas.

The practice changes use the existing APIs and do not need a data migration. `scripts/start-practice.test.mjs` exercises command selection, Engine version gating, and reporting startup failure without a live daemon. `src/frontend/scripts/practice-workspace.test.mjs` covers input, result parsing, and action lifecycles. The real Docker library and fixture-submit smoke remains open; it needs a local Docker daemon and is described in [local practice setup](../../LOCAL_PRACTICE_SETUP.md).
