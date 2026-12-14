# Verify one generated coding question

Status: implemented; live interview smoke confirmed by the operator

## Problem

Question pools vary open-ended rounds. The existing researched coding draft is preview-only and its expected outputs are model suggestions, not grading evidence. Try the smallest verifiable path without using web search or adding a credential.

## Requirements

1. Keep **Verified coding pilot** visible in Question Pool during new interview setup. Explain why generation is unavailable when the track, server flag, browser pairing, or model is not ready. The action remains off by default and uses local HTTPS with browser pairing. It uses the same selected provider and model, makes one bounded completion request, and generates exactly one SWE Unaided Coding variant. Ordinary pools remain unchanged.
2. For this pilot only, use a reviewed family: count contiguous runs of integers meeting a generated threshold under a generated comparison. The model proposes parameters, public examples, and private tests. A pure Go reference computes all expected outputs; reject disagreements, malformed cases, duplicate inputs, or a suite that cannot distinguish reviewed wrong answers. Render the statement from the verified contract and public examples. Never execute model output.
3. Save a pool only after verification. When explicitly selected for a new SWE session, the pilot replaces only `swe-unaided-coding`. Pin the versioned verified bundle by content digest. Edits to the pool or changes to flags must not alter a running session's question or tests.
4. Materialize only the verified private cases for the existing exact grader. The candidate sandbox receives stdin for the current case only through the existing executor. Practice Run never resolves the verified private bundle. Missing or corrupt pinned data leaves the round unscored, with no fallback to other tests. Do not return private cases, expected outputs, or the private bundle reference in browser APIs.

## Non-goals

No web search, new keys, automatic retries, arbitrary generated problem families, new execution mode, changed timing or scoring, or generated ML and Quant grading. No enabling this option by default before a real Compose verdict has been checked.

## Acceptance checks

- [x] `TestVerifiedCodingOracleAndDiscriminator` covers malformed, oversized, mismatched, repeated, and weak cases. The mocked generation lifecycle checks that rejected proposals do not publish a pool.
- [x] `TestVerifiedCodingLifecycleAuthFlagBindRedactAndGrade` covers authorization, one completion, round selection, pinning, redaction and refusal to score missing, corrupt or incomplete results. Rust tests confirm private inputs stay out of the read-only submission mount and truncated output is rejected.
- [x] UI tests verify the pilot stays visible with an explanation when generation is blocked. The API test verifies one bounded SWE pilot request via the existing pool endpoint.
- [x] The operator confirmed the Software Engineering interview smoke test in local Docker, including correct and wrong solutions and visibility of public versus private grading data. The pilot remains off by default.

## Rollback

Disable new pilot generation and selection. Keep the versioned bundle reader for existing sessions. Do not remove pinned fixtures as part of rollback.
