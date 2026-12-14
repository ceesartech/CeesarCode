---
id: "2031"
title: Verify generated coding tests before grading
status: accepted
paths:
  - src/backend/generated_coding*.go
  - src/backend/pools.go
  - src/backend/interview.go
  - src/backend/main.go
  - src/executor/src/main.rs
  - docker-compose.local-https.yml
invariants:
  - "The model proposes bounded cases; trusted deterministic code supplies the grading outputs"
  - "An auto-graded session pins a versioned bundle digest and never falls back to unrelated cases"
  - "Verified private cases stay outside the read-only submission mount; each case enters the sandbox only through stdin"
  - "A truncated output or incomplete suite cannot earn a passing verdict"
  - "Each track opts in independently to one reviewed family and version; pinned readers do not depend on current flags"
---
# Verify generated coding tests before grading

## Context

Research drafts can propose expected outputs, but a plausible answer from a model is not sufficient evidence for a grading decision. Ordinary question pools must keep their existing behavior.

## Decision

Pilot one reviewed family per track. Software Engineering counts contiguous runs of integers that meet a threshold (`contiguous-runs-threshold` v1). ML Engineering chooses the observed score threshold with the highest binary classification F1 score (`binary-threshold-best-f1` v1). Quant Research computes exact scaled population variance over rolling windows (`rolling-scaled-variance` v1). A model proposes cases. A Go reference recomputes each output, and the private suite must distinguish representative incorrect solutions. The canonical statement uses that verified contract, not model prose. Each track is off by default; require local HTTPS Docker smoke tests before release.

Bind the digest of the verified bundle at session creation. The executor reads private fixtures from a `stdin-only` directory outside the candidate mount. Each case gets read-only access to the same frozen source and its own temporary directory. An older executor cannot recognize this layout; it fails rather than staging the cases as public inputs. Existing public fixture behavior is unchanged.

## Alternatives considered

- Treating the model's output as truth would let the author grade its own mistakes.
- Executing a model-written reference would require a new trust boundary without establishing that the reference solves the stated problem.
- Reusing the executor's public fixture directory would stage every input in the candidate mount rather than exposing just the current case.

## Consequences

This pilot supports reviewed families rather than arbitrary graded questions. Keep versioned readers and fixtures while sessions reference them. Turning off a track's flag stops its new generation and selection, not grading of already pinned sessions.
