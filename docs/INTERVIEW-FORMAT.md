# CeesarCode interview format

Status: proposal. This document is a design, not a description of shipped behavior.

**Key decision:** separate unaided work from disclosed AI-assisted work. That measures
independent reasoning and the ability to verify AI output, without pretending the platform
can detect outside assistance.

## 1. How modern technical interviews actually work (2024-2026)

This is a synthesis of widely published practice, not a survey. Reference points include
[Amazon SDE II interview prep](https://www.amazon.jobs/content/en/how-we-hire/sde-ii-interview-prep),
[Microsoft technical interviewing](https://careers.microsoft.com/v2/global/en/hiring-tips/technical-interviewing.html),
[Atlassian engineering interview guidance](https://www.atlassian.com/company/careers/resources/interviewing/engineering),
[PostHog's public handbook](https://posthog.com/handbook), and
[CoderPad interview documentation](https://coderpad.io/docs/interview/). External requests
were blocked while writing this, so current wording and policies were not verified. The
durations below are planning ranges, not measured averages.

Large tech loops commonly progress from an initial screen to several interviews covering
coding, role-appropriate design, and behavior. Mid-level and senior candidates are more
likely to face substantial design discussion. Some AI-era startups favor a shorter loop
with a pair session, a realistic work sample, and a team or founder conversation. They may
combine debugging and review rather than schedule separate rounds. AI permission varies
even between rounds at the same employer. Agentic rounds are emerging; there is no reliable
standard for their adoption, timing, or scoring.

| Round | Typical planning range | What it measures and what interviewers record |
|---|---:|---|
| Coding / data structures and algorithms | 35-60 min | Problem decomposition and implementation. Record the approach, hints needed, edge cases tested, and complexity explanation. |
| System design | 45-60 min | Reasoning under ambiguity. Record requirements clarified, interfaces, tradeoffs, and failure handling. |
| Debugging / incident | 30-60 min when separate | Diagnosis and safe recovery. Record hypotheses, evidence, mitigation order, and regression checks. |
| Code review | 20-45 min when separate | Judgment and communication. Record which risks the candidate found, how they prioritized them, and what they asked the author to verify. |
| Behavioral | 30-60 min | Ownership and collaboration. Record specific actions, outcomes, and learning, not personality impressions. |
| AI-assisted coding | 30-60 min, low confidence | Effective collaboration with a coding assistant. Record what was delegated, challenged, accepted, and independently tested. |
| Agentic work sample | 45-90 min, low confidence | Supervising a tool that can perform multi-step work. Record task boundaries, checkpoints, rejected changes, and final validation. |

## 2. How CeesarCode compares today

The workspace has no scoring rubric, per-round timer, durable interview transcript, or
structured feedback artifact. `App.jsx` tracks code, selected parts, and results;
`AgentPanel.jsx` holds chat in React state and sends client-supplied history to stateless
handlers. AI question generation authors practice content, not interview sessions.

| Round | What exists | What is missing |
|---|---|---|
| Coding | Single-shot submissions and multipart follow-ups with part-specific stubs and tests. | Timed progression, frozen submissions, private assessment fixtures, and a reasoning rubric. |
| Debugging / incident | Reruns, batch standard input, console output, and coaching chat. | A reproducible failing scenario, evidence trail, mitigation decision, and regression artifact. |
| Code review | Pair agent review mode. | A fixed diff with line anchors, candidate findings, severity, and rationale. |
| System design | Design problems, Excalidraw, and system-design chat. | A frozen design artifact and evidence-backed assessment. |
| Behavioral | No dedicated flow. | Fixed prompts, structured notes, and behavioral anchors. |
| AI-assisted / agentic | Suggestion-based pair and design chat. | Enforced in-app policy, server-owned transcript, patch provenance, and an unaided defense. No bounded tool delegation. |

The judge's only correctness criterion is stdout equality against `.out` files after
trimming surrounding whitespace. Execution failures also affect the verdict. Tests may look
hidden from the editor, but the executor loads `public/` or `sql/public/`; the practice API
exposes test cases, and wrong-answer messages can reveal expected output. This is not a
private assessment bank. There is no streaming terminal in the route table; batch stdin
works through `/api/run`.

## 3. A proposed interview format

Start with a briefing: show the agenda, allowed tools, rubric, and what will be retained.
The operator starts each round separately; breaks do not consume round time. The server owns
each deadline. Candidates can revise a draft until they finish or time expires, at which
point the latest acknowledged draft freezes. Private tests run only against the frozen
submission. The interviewer records evidence before publishing a report.

| Default sequence | Time / weight | Candidate artifact | Automated signal | Human signal |
|---|---:|---|---|---|
| 1. Unaided coding | 35 min / 20% | Source and a short complexity note | Private case pass rate | Approach, edge cases, and explanation |
| 2. Debugging | 30 min / 20% | Patch, regression test, and diagnosis | Reproduction and regression case pass rate | Evidence, root cause, and safe mitigation |
| 3. Code review | 20 min / 10% | Prioritized comments on a fixed diff | Validate line anchors only | Correctness, severity, and actionable feedback |
| 4. System design | 40 min / 20% | Diagram and tradeoff notes | None for merit | Requirements, data flow, and failure handling |
| 5. AI-assisted change | 35 min / 20% | Patch, test evidence, and accept/reject rationale | Private case pass rate | Delegation, skepticism, verification, and defense |
| 6. Behavioral | 20 min / 10% | Notes on one concrete example and follow-ups | None | Ownership, impact, and reflection |

**AI policy.** Only round 5 permits candidate-facing generative AI, and only through the
instrumented assistant. Candidates may decline it without penalty. Reserve the final five
minutes for an unaided defense: disable assistant calls and hide chat, but keep the
candidate's patch and tests visible. Approved references and accessibility tools are
declared up front. Block generic AI routes in the interview deployment, not just in the UI.
External AI is disallowed but cannot be reliably detected. Do not infer misconduct from
paste events, typing speed, or lack of recorded usage.

Record prompts, replies, model, timestamps, and explicit apply/reject decisions with patch
references. Label changes without recorded provenance as unattributed, not human-authored.
Disclose provider transfer before the round; never send private fixtures. Rate judgment, not
message count. Start with suggestions and candidate-triggered tests, not autonomous tool
execution. A human owns each rating; AI may later draft evidence-linked feedback for
approval, never assign a final grade.

**Score.** Each round is 50% outcome, 30% reasoning, and 20% verification or supporting
evidence. Outcome uses the pass fraction on executable rounds and a human rating otherwise.
Human dimensions use 0-4 anchors: absent, weak, partial, meets, exceeds. Divide ratings by
four and apply the published weights. Missing evidence from an infrastructure failure stays
pending, not zero; do not publish a complete total while required evidence is missing. Show
both automated and human contributions.

**Report.** The interviewer gets rubric and task versions, timestamps, artifact links, test
aggregates, evidence-linked ratings, assistant activity, and exceptions. The candidate gets
their artifacts, approved scores and feedback, and two concrete practice priorities. Neither
projection exposes private fixtures; the candidate view also omits reviewer-only notes.

## 4. Implementation plan mapped to this codebase

Keep one Go service, the React editor and panels, and the Rust Docker executor. Keep
`manifest.json` unchanged, including its casing variants and optional multipart fields. Add
separate versioned round templates referencing problem ID, part, fixture revision, rubric,
duration, and AI policy. The problem catalog owns practice content; the Go interview module
owns session snapshots, events, and reports. Private fixtures and session data live outside
public roots and the sandbox runtime. Use bounded JSON files with atomic replacement and one
writer, not a database or broker. Record that departure in
`docs/decisions/local-interview-session-storage.md`; revisit it for concurrent or shared
hosting.

The repo has a `Makefile`, not a `justfile`. Extend it with a `verify` target in slice 1 and
require it at every slice boundary: format check, lint, build, unit tests, and one
integration check against the real Docker sandbox. These are proposed gates, not results.

| Slice | Files, data, and API | Acceptance check before `make verify` |
|---|---|---|
| 1. Timed coding and report | Add `verify` to `Makefile`, `src/backend/interview*.go` and tests, one private round template and fixture bundle, and `src/frontend/src/components/InterviewSession.jsx`. Wire `main.go` and `App.jsx`; update `src/executor/src/main.rs` and `docs/BACKEND_API.md`. Under `/api/v1/interviews`, add session creation and read, plus round `start`, `draft`, `run`, `finish`, and session `ratings`, `report`, and `publish`. Persist the deadline, draft, frozen source, verdict, and report revision. | A reload cannot reset the clock. Deadline and finish races produce one frozen artifact. Candidate cannot reach private fixtures, raw judge output, generic AI, or reviewer notes. Existing practice still works in its normal profile. |
| 2. Practical rounds and full sequence | Extend templates, `interview*.go`, and the interview UI. Reuse the editor and design canvas. Add artifact variants for a starter patch and regression tests, a fixed diff with line anchors, a diagram and notes, and behavioral notes. Reuse draft, finish, and ratings routes; no new endpoints. | Seeded debug scenarios reproduce deterministically. Invalid review anchors are rejected. Every round publishes the correct evidence without requiring a live terminal. |
| 3. Observed AI assistance | Update `AgentPanel.jsx` and the Go interview module. Add round-scoped `POST /assistant/messages` and `POST /assistant/decisions`. Persist server-owned turns, provider outcomes, and patch references. | Direct calls fail in blocked phases. Duplicate requests do not create duplicate turns. Provider outage is visible and does not become a candidate failure. The unaided defense still starts on time. |

**Contracts and recovery.** Version session events with `eventId`, `sessionId`, `roundId`,
sequence, server timestamp, and correlation and causation IDs. Facts include `RoundStarted`,
`ArtifactFrozen`, `JudgeCompleted`, `AssistantReplyRecorded`, and `ReportPublished`. Commit
state and events together; there are no external consumers yet. Require idempotency keys on
commands and draft revisions on writes. Replay identical commands, reject conflicting reuse,
and tie verdicts to frozen artifact hashes. Resume interrupted grading from that artifact
with bounded retries; mark persistent fixture, Docker, or storage failures for operator
review.

**Sandbox, rollout, and rollback.** Reuse network isolation, timeouts, memory caps, and
bounded output from `docs/SANDBOX.md`. The executor currently mounts the whole shared runtime
volume; for interview fixtures, require job-scoped mounts and pass each private input through
stdin instead of staging the private suite. Redact private verdict details. Live interactive
stdin and terminal transcript capture would require a new lifecycle, quotas, and cleanup;
defer both. Pilot on a dedicated loopback instance with one active session, separate operator
and candidate credentials, and legacy APIs disabled in that profile. Roll back by disabling
session creation, exporting or explicitly closing active sessions, and restoring the practice
profile without migrating manifests. Assume supervised local use. Provider approval and
retention policy are open before use with real candidates.

## 5. What to build first

Ship slice 1 with one curated coding task. It proves the clock, fixture confidentiality,
recovery, and report quality using the editor and judge already in place. Do not build live
terminals, incident simulations, autonomous agents, automatic AI grading, proctoring, shared
hosting, or an interview-template editor yet.
