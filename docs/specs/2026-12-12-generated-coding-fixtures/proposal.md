# Research and generate interview questions and test cases

Status: proposed

## Problem

CeesarCode is an interview practice tool. Today its question pools vary open-ended rounds but leave executable questions fixed. Candidates should be able to practice with original questions grounded in current public material, including coding questions with examples and private tests. Unverified expected outputs should not decide whether a candidate is correct.

## Requirements

1. **Research.** Add an explicit research-backed authoring mode for Software Engineering, Machine Learning Engineering, and Quant tracks. Use a bounded search API independent of inference. Keep the selected LLM for drafting and answer review, without requiring that it support hosted search. Show missing search configuration and failures explicitly. Preserve existing non-researched generation as a separate choice.
2. **Source handling.** The pilot sends only track and seniority selected from predefined options. Do not send candidate data, submissions, job-summary text, or credentials in the model input. Bound the search HTTPS request, response size, and process usage. Use one basic search with generated answers disabled. Do not fetch model-supplied URLs or follow redirects. Treat evidence as data, not instructions. Use public documentation and curricula, not leaked interview banks. Accept citations from allowlisted search results, not links invented in generated text, and require the draft to reference returned source IDs. Show citations with the draft without exposing private tests or solution hints in a timed round.
3. **Author original questions.** The selected LLM generates a versioned, validated question record: track, round type, skill, difficulty, statement, constraints, rubric, and source IDs. For code, it also drafts an exact standard input and output contract, public worked examples, and private normal and edge cases with proposed outputs. For design, ML modeling, and open-ended Quant work, it can generate rubrics without promising a deterministic score. Do not restrict question authoring to fixed task families.
4. **Verify before grading.** Schema validation alone is not enough. Promote an exact-input/output question to automated grading only if a trusted deterministic reference independently computes the expected outputs from the stated rules, agrees with the examples, and the suite rejects representative wrong solutions. Generated inputs are proposals; any disagreement blocks promotion. An unsupported or unverified question can still be offered as **Practice only** with LLM feedback and no automated test score. Clearly distinguish that status from **Auto-graded**, and do not replace an exact-graded round with a practice-only question.
5. **Pin and isolate tests.** Bind the verified question and its immutable fixture version and digest when the session starts. Missing or changed pinned fixtures leave the round unscored; never fall back to unrelated tests. The candidate sandbox receives only the current case on standard input, not the full suite, expected outputs, or reference. Reject truncated output. Practice Run uses public examples or custom input; candidate APIs expose aggregate verdicts, and later LLM review requests never include approved private fixtures or reference code.
6. **Preserve existing behavior.** Keep existing pools, fixed fixture rounds, timers, artifact hashes, and the split between human assessment and LLM review. Authenticate research-backed generation, cap provider and search usage independently, and reuse a completed result on retry rather than starting another paid request. Failures must not publish an incomplete bundle or log credentials or private cases.

## Non-goals

1. No unrestricted web browsing, authenticated websites, executing web content, or trusting model-authored code as a grading oracle. No generated executable checkers or new host execution path.
2. No automated grading of novel ML metrics or Quant benchmarks in the first release. Existing modeling and benchmark rounds keep their reviewed fixtures. This proposal does not change provider credential policy or retroactively regrade sessions.

## Acceptance checks

- [ ] A mocked search and LLM produce structured original practice questions for each supported track. The app issues only bounded, non-sensitive queries and rejects fabricated citations, invalid drafts, and unusable research. Failure is visible and never silently presented as successful research.
- [ ] Search is independent of the selected provider; the selected model stays in use for authoring and review. A bounded research quota stops requests without changing the LLM selection. An unauthenticated request cannot trigger research or authoring.
- [ ] One researched coding question is promoted with independently verified outputs. A correct solution passes and a representative wrong solution fails in the real Compose sandbox. Disagreeing, oversized, or incomplete suites cannot become auto-graded.
- [ ] A restart or pool edit cannot change a live session's tests; corrupt bundles remain unscored. Candidate APIs, practice Run, and later review requests reveal no private fixture data. Each sandbox case sees only its own input, with no access to other private inputs or any expected outputs. Existing exact, metric, benchmark, and open-ended rounds retain their behavior.
- [ ] `make verify` passes, with backend, frontend, and executor regression tests for the parts changed.

## Affected components

Add a bounded Tavily adapter to the Go backend and extend the setup UI. Tavily requires an optional server-side search key and no new self-hosted service or database. The pilot returns a preview only, separate from pool creation. Later slices can extend pool validation and reuse session pinning, the existing exact comparator, and the sandbox with isolated per-case staging.

## Risks

Web evidence can be stale, misleading, or copied. Prefer authoritative sources, validate citations outside the model, and label insufficient research explicitly. Even well-written tests can encode a bad assumption; keep unverified questions available for practice without claiming an automated correctness verdict. Search adds cost and latency; bound both and expose failures separately from inference.

## Rollout and rollback

First deliver an opt-in preview for one coding question, with visible sources and public and private case drafts, and no unverified score. Use Tavily basic search with one draft completion on the selected model. The pilot uses `POST /api/v1/interviews/research-draft` and does not persist or draw the draft. Then add the verified grading gate and real sandbox acceptance before enabling automated grading. To roll back, disable new research and generated draws while retaining the reader for existing pinned fixtures and sessions.
