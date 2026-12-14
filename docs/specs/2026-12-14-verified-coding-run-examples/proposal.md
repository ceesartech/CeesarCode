# Run a verified coding question with a public example

Status: implemented; operator confirmed the live interview smoke test

## Problem

Run accepts raw standard input, but the user has to copy it out of the question statement. In the local pilot, a Python list pasted into the input box produced a parser traceback even though the grader was working. The pilot already has valid public examples; make those examples usable directly from the editor.

## Requirements

1. At verified pilot session creation, freeze a small, optional `round.publicExamples` list using the same verified bundle as the statement. Each entry is an object with `stdin` and `expectedStdout` strings, preserving the exact line breaks. The browser receives no private fixture data. Existing session responses without this field remain usable.
2. For an active pilot round with public examples, offer **Load sample input** next to the existing input box. Show the selected sample's expected output separately from actual Run output. Loading a sample must not execute code, change the candidate's files, or silently overwrite nonempty custom input. The input remains editable.
3. Clarify that **Run** executes only the input shown in the editor. **Finish round** still grades the frozen submission using the existing private suite. Do not change the input parser, grader, or normal question pools.

## Non-goals

1. No private case data, private expected outputs, or fixture references in browser responses.
2. No additional model call, web search, provider credential, track rollout, or default-flag change.
3. No conversion from Python list syntax or another informal input format. The public examples show the question's actual input format.

## Acceptance checks

- [x] The operator confirmed the live interview smoke test covering correct and wrong verdicts and private-case redaction.
- [x] `TestVerifiedCodingLifecycleAuthFlagBindRedactAndGrade` checks the public sample properties, persistence, and redaction. `TestVerifiedCodingPublicExamplesOldAndNonPilotSessions` checks backward compatibility.
- [x] The frontend sample tests cover copying input verbatim, protecting nonempty input, expected output, and hiding controls when samples are unavailable.
- [x] The operator confirmed public sample Run in the interview smoke test. The automated checks above cover sample loading and custom input preservation.
- [x] `make verify` exited 0 after review fixes.

## Affected components

The interview round response in `src/backend/interview.go`, sample binding in `src/backend/generated_coding.go`, the Run controls in `src/frontend/src/components/InterviewSession.jsx`, and the local setup guide.

## Risks

Copying the entire fixture type into the response could expose private cases or metadata. Project only the public input and expected output into a dedicated response type. Keep candidate-entered standard input separate from the pinned grading suite. Do not change any provider or sandbox settings.

## Rollout and rollback

Keep the pilot opt-in. The samples field is additive and optional; it can be ignored by previous clients. If the UI change needs to be reverted, leave the pinned fixture reader in place so current sessions can still be graded.
