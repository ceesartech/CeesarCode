# CeesarCode interview format

Status: partially implemented. Slices 1 and 2 are built (timed sessions, four tracks,
private fixtures, redacted judging, resource profiles, numeric evaluator, trusted checker
protocol, read-only datasets, ML sandbox image). Slices 3 and 4 are design only. This
document remains the design of record; `docs/BACKEND_API.md` describes what actually ships.

**Key decisions:**

1. **Separate unaided work from disclosed AI-assisted work.** That measures independent
   reasoning and the ability to verify AI output, without pretending the platform can
   detect outside assistance.
2. **One interview engine, four role tracks.** Software Engineering (`swe`), Machine
   Learning Engineering (`mle`), Quant Research (`quant-research`), and Quant Development
   (`quant-dev`) are data-driven compositions of the same session clock, sandbox, artifact
   store, and report pipeline. Only the round templates, evaluator adapters, resource
   profiles, and rubrics vary by track.

## 1. How modern technical interviews actually work (2024-2026)

This is a synthesis of widely published practice, not a survey. Reference points include
[Amazon SDE II interview prep](https://www.amazon.jobs/content/en/how-we-hire/sde-ii-interview-prep),
[Microsoft technical interviewing](https://careers.microsoft.com/v2/global/en/hiring-tips/technical-interviewing.html),
[Atlassian engineering interview guidance](https://www.atlassian.com/company/careers/resources/interviewing/engineering),
[PostHog's public handbook](https://posthog.com/handbook),
[CoderPad interview documentation](https://coderpad.io/docs/interview/), and public
engineering/quant interview guides (for example Jane Street, Two Sigma, Citadel, and Meta
MLE prep guides). External requests were blocked while writing this, so current wording
and employer policies were not verified. Durations below are planning ranges, not measured
averages.

Across SWE, MLE, and Quant loops, screening usually leads to four to six focused rounds.
Seniority shifts weight toward design, judgment, and trade-offs. AI-era startups often
compress loops into shorter practical work samples; quantitative firms strongly separate
research roles (probability, statistics, noisy data modeling) from engineering roles
(low-latency systems, C++/Rust, numerical correctness). Quant Trader (QT) interviews focus
heavily on live oral market-making games and mental math; that format is interactive and
conversational rather than artifact-driven and is out of scope for v1.

| Round | Primary tracks | Typical planning range | What it measures and what interviewers record |
|---|---|---:|---|
| Coding / DS&A | SWE, MLE, QD | 35-60 min | Problem decomposition and implementation. Record approach, hints needed, edge cases, and complexity. |
| ML / numerical coding from scratch | MLE, QR | 45-60 min | Translating math to clean vectorized code (attention, loss/gradients, k-means, EWMA, Monte Carlo, covariance shrinkage) without black-box wrappers. Record numerical stability, shapes, and edge cases. |
| Applied modeling / alpha case study | MLE, QR | 45-90 min | Working on dirty, imbalanced, or noisy time-series data. Record EDA, leakage/lookahead prevention, baseline discipline, validation split, cost/turnover realism, and error analysis. |
| Low-latency / systems coding | QD | 45-60 min | Writing allocation-aware, deterministic C++/Rust (order book, ring buffer, tick aggregator, fixed-point math). Record correctness, memory layout, complexity, and performance reasoning. |
| Probability, statistics & math | QR, (short for MLE/QD) | 30-45 min | Derivations under uncertainty (expectation, conditional probability, martingales, hypothesis testing, regularization, estimators). Record assumptions, rigor, and sanity checks. |
| Debugging / incident | All | 30-60 min | Diagnosis and safe recovery: service bug (SWE), training/serving skew or silent leakage (MLE), backtest lookahead or latency regression (Quant). Record hypotheses, evidence, and regression tests. |
| Code / research review | All | 20-45 min | Judgment and communication on a fixed diff (logic/security in SWE, leakage/metrics in MLE, lookahead/precision/UB in Quant). Record risk prioritization and verification asks. |
| System / ML / trading design | SWE, MLE, QD | 45-60 min | Reasoning under ambiguity: distributed services (SWE), data/labels/features/retrieval/drift (MLE), tick-to-trade/determinism/risk controls (QD). Record interfaces, trade-offs, and failure modes. |
| AI-assisted coding or modeling | All | 30-60 min (low confidence) | Supervising a coding assistant without letting subtle bugs through. Record delegation, skepticism, caught defects, independent testing, and unaided defense. |
| Behavioral / research judgment | All | 30-60 min | Ownership, collaboration, risk discipline, and how candidates handle failed bets or production incidents. Record concrete actions and outcomes. |

## 2. How CeesarCode compares today

The workspace has no scoring rubric, per-round timer, durable interview transcript, role
track selection, or structured feedback artifact. `App.jsx` holds code and results in local
state; `AgentPanel.jsx` sends client-supplied chat history to stateless handlers. Inspecting
the existing problem bank and sandbox also surfaces concrete ML and Quant gaps:

| Capability / round | What exists today | What is missing |
|---|---|---|
| SWE coding | Single-shot and multi-part submissions with `.in`/`.out` files in a Docker sandbox. | Timed rounds, frozen artifacts, private fixtures, and a reasoning rubric. |
| Numeric / metric grading | `data/problems/float-mean/v1/checker/checker.py` exists on disk (tolerance `1e-4`), returning `{"ok","message"}`. | **Not wired.** `src/executor/src/main.rs` only checks trimmed exact string equality. No tolerance, metric-threshold, or benchmark evaluator exists. |
| ML / Quant datasets & packages | `ml-iris-classification` bundles `iris.csv` and imports `scikit-learn`, `matplotlib`, `numpy`, `pandas`. | `src/executor/src/main.rs` only stages `.in`, `schema.sql`, and `.db` (not `.csv`/`.parquet`), and `config/Dockerfile.sandbox` ships only `numpy` and `pandas` (no `scipy`, `scikit-learn`, `statsmodels`, `pyarrow`, or CPU `torch`). |
| Exploratory ML notebook | `JupyterLiteNotebook` in `App.jsx` loads Pyodide from `cdn.jsdelivr.net`. | Runs client-side outside the Docker sandbox, bypasses timeouts/policy/capture, and requires external CDN access. Unusable for graded interviews. |
| ML & Quant system design | `canva-machine learning engineer-senior-*` prompts plus Excalidraw canvas and design chat. | Existing ML design problems are stuffed into comment-only code stubs. No structured design rubric, frozen diagram + notes artifact, or trading-system template. |
| Probability & math rounds | Nothing dedicated. | No LaTeX/KaTeX math rendering or structured written-proof + scratchpad-verification artifact. |
| Low-latency / QD benchmarks | C++17 and Rust compile in the sandbox (`-O2` / `-O`). | No deterministic benchmark harness, allocation/timing reporting, or per-round resource profile (`10s` / `256 MB` is fixed across all tasks; BLAS thread env vars are not pinned against `--pids-limit=128`). |
| Debugging & review | Reruns, batch stdin, and pair-agent review chat. | No seeded failing scenario with regression checks, no fixed diff with line anchors, no leakage/lookahead review fixtures. |
| AI-assisted round | Suggestion-based pair and design chat. | No enforced phase policy, server-owned transcript, patch provenance, or domain-specific unaided defense. |

## 3. A proposed interview format

### Session lifecycle (shared across all tracks)

Start with a briefing showing the selected track, round agenda, allowed tools/libraries,
rubric, and retention notice. The operator starts each round separately; breaks do not
consume round time. The server owns each deadline. Candidates revise drafts until they
finish or time expires, freezing the latest acknowledged draft. Private fixtures and
held-out datasets run only against the frozen artifact. Interviewers record evidence-linked
ratings before publishing a report.

### Six shared round primitives

Rather than building custom engines per role, every track is assembled from six primitives:

1. **Code + judge** - editor artifact graded by an exact, numeric-tolerance, AST-constrained
   (from-scratch), or benchmark evaluator.
2. **Dataset + modeling script** - read-only public train/dev dataset (`/data:ro`), script
   producing predictions and a short methodology note, graded by re-running the frozen
   script against a private holdout dataset and scoring metrics + integrity checks.
3. **Debug / fix** - seeded broken script or pipeline (code bug, leakage, skew, lookahead,
   or latency issue), graded on reproduction + regression tests plus written diagnosis.
4. **Fixed-diff review** - read-only code or research diff with line-anchored comments,
   severity tags, and verification asks.
5. **Structured design + diagram** - Excalidraw canvas paired with track-specific section
   prompts (frozen together).
6. **Structured written / math / behavioral** - Markdown notes with client-side KaTeX math
   rendering, optional scratchpad execution for numerical sanity checks (when enabled by
   template), and fixed follow-up prompts.

### Default track loops

Each track sums to 100% weight and pairs an unaided technical baseline with practical
domain work, one disclosed AI-assisted round (with a mandatory 5-minute unaided defense),
and behavioral evaluation. Operators may drop optional rounds for shorter loops, in which
case weights renormalize explicitly on the briefing and report.

#### Track A: Software Engineering (`swe`) - ~180 min

| Round | Time / weight | Primitive & artifact | Automated signal | Human signal |
|---|---:|---|---|---|
| 1. Unaided coding | 35 min / 20% | Code + exact judge; source + complexity note | Private pass rate | Approach, edge cases, complexity |
| 2. Debugging | 30 min / 20% | Debug; patch, regression test, diagnosis | Repro + regression pass rate | Evidence, root cause, safe fix |
| 3. Code review | 20 min / 10% | Fixed-diff review; prioritized comments | Line-anchor validation | Risk finding, severity, tone |
| 4. System design | 40 min / 20% | Design + diagram; architecture & trade-offs | None for merit | Requirements, interfaces, failures |
| 5. AI-assisted change | 35 min / 20% | Code + instrumented AI + 5-min defense | Private pass rate | Delegation, skepticism, defense |
| 6. Behavioral | 20 min / 10% | Structured notes + follow-ups | None | Ownership, impact, reflection |

#### Track B: Machine Learning Engineering (`mle`) - ~210 min

| Round | Time / weight | Primitive & artifact | Automated signal | Human signal |
|---|---:|---|---|---|
| 1. Unaided ML coding | 40 min / 20% | Code + numeric/AST judge (from-scratch NumPy/PyTorch algorithm + complexity/stability note) | Tolerance pass rate + import/shape checks | Vectorization, numerical stability, edge cases |
| 2. Applied modeling case study | 50 min / 20% | Dataset + modeling script; pipeline, `predictions.csv`, methodology note | Private holdout metric band (AUC/F1/RMSE) + leakage/runtime checks | Baseline discipline, split hygiene, error analysis |
| 3. ML debugging & review | 30 min / 15% | Debug or fixed-diff review (silent leakage, train/serve skew, bad loss, or latency regression) | Repro/regression pass or anchor check | Root cause, statistical rigor, mitigation |
| 4. ML system design | 45 min / 20% | Design + diagram; structured sections (data/labels, features, offline/online metrics, serving, drift) | None for merit | Problem framing, skew prevention, latency/cost |
| 5. AI-assisted ML task | 30 min / 15% | Code/modeling + instrumented AI + 5-min defense | Private pass/metric check | Catching AI leakage/metric/shape errors, defense |
| 6. Behavioral & product judgment | 15 min / 10% | Structured notes + follow-ups | None | Shipping pragmatic baselines, cross-team alignment |

#### Track C: Quant Research (`quant-research`) - ~210 min

| Round | Time / weight | Primitive & artifact | Automated signal | Human signal |
|---|---:|---|---|---|
| 1. Probability, statistics & math | 40 min / 20% | Written/KaTeX proofs + optional Python simulation scratchpad | None for proof merit (scratchpad is candidate-only) | Assumptions, derivation rigor, boundary checks |
| 2. Unaided numerical coding | 35 min / 20% | Code + numeric judge (rolling stats, Monte Carlo, covariance/optimization, seeded RNG) | Tolerance pass rate + determinism/timing check | Algorithmic efficiency, precision, edge cases |
| 3. Alpha / statistical modeling | 50 min / 25% | Dataset + modeling script on synthetic/anonymized time-series panel + research note | Private out-of-sample metric band (IC/Sharpe/loss) + turnover/lookahead checks | Hypothesis quality, lookahead hygiene, cost realism, overfitting control |
| 4. Backtest / research review | 25 min / 10% | Fixed-diff review (lookahead `.shift`, full-sample scaling, survivorship, wrong annualization) | Line-anchor validation | Detecting invalid inference, prioritizing fatal flaws |
| 5. AI-assisted research task | 40 min / 15% | Modeling/numerical code + instrumented AI + 5-min defense | Private numeric/OOS check | Auditing AI math/formulas, catching lookahead, defense |
| 6. Behavioral & research discipline | 20 min / 10% | Structured notes + follow-ups | None | Killing weak hypotheses, risk awareness, honesty on failures |

#### Track D: Quant Development (`quant-dev`) - ~200 min

| Round | Time / weight | Primitive & artifact | Automated signal | Human signal |
|---|---:|---|---|---|
| 1. Low-latency / systems coding | 45 min / 25% | Code + benchmark judge (C++17/20 or Rust: order book, ring buffer, fixed-point matcher) | Private correctness gate + pinned-CPU latency/memory band | Data layout, zero/low allocation, concurrency/edge cases |
| 2. Debugging & performance review | 30 min / 15% | Debug or fixed-diff review (UB, precision loss, lock contention, hot-path allocations) | Regression + benchmark delta or anchor check | Profiling instinct, root cause, safe fix |
| 3. Quant & numerical foundations | 25 min / 10% | Written/KaTeX + short numeric code (probability/EV + floating-point/numerical stability) | Tolerance pass rate on numeric sub-task | Math clarity, precision awareness |
| 4. Trading / market-data design | 45 min / 20% | Design + diagram; structured sections (tick-to-trade, determinism, replay, risk/kill-switch) | None for merit | Latency budget, failure/reconciliation, operational safety |
| 5. AI-assisted systems change | 35 min / 20% | C++/Rust/Python + instrumented AI + 5-min defense | Private correctness + benchmark check | Catching UB/races/precision bugs in AI code, defense |
| 6. Behavioral & production ownership | 20 min / 10% | Structured notes + follow-ups | None | Incident rigor, defensive engineering, communication |

### AI policy and domain defense

Only the track's designated AI-assisted round permits candidate-facing generative AI, and
only through the instrumented assistant. Candidates may decline it without penalty.
Reserve the final five minutes for an unaided defense: disable assistant calls and hide
chat, while keeping the candidate's frozen patch, metrics, and tests visible. Approved
documentation references and accessibility tools are declared up front. Block generic AI
routes (`/api/agent/*`, `/api/v1/agent/*`) in the interview deployment, not just in the UI.
External AI is disallowed outside that round but cannot be reliably detected; never infer
misconduct from paste events, typing speed, or low message counts.

Record prompts, replies, model, timestamps, and explicit apply/reject decisions with patch
references. Label edits without recorded provenance as unattributed, not human-authored.
Disclose external provider transfer before the round; never send private fixtures or
held-out datasets to any AI provider. Rate judgment, not message volume. The unaided
defense probes track-specific AI failure modes:

- **SWE:** edge cases, invariants, security boundaries, and failure handling.
- **MLE:** preprocessing fit before train/val split, target or temporal leakage, wrong
  loss/metric for class imbalance, silent tensor broadcasting bugs.
- **Quant Research:** lookahead bias (negative shifts, full-sample z-scoring, peeking at
  future volatility), ignored transaction costs/slippage, wrong Sharpe/vol annualization,
  hallucinated closed-form math.
- **Quant Dev:** undefined behavior, hidden heap allocations on hot paths, race conditions,
  floating-point money/tick rounding bugs.

A human owns every rating. AI may later draft evidence-linked feedback for human approval,
never assign a final grade.

### Scoring model

Keep one scoring formula across all four tracks so reports remain legible and comparable:
each round is **50% outcome**, **30% reasoning**, and **20% verification or supporting
evidence**. Human dimensions use 0-4 anchors (`0` absent, `1` weak, `2` partial, `3` meets,
`4` exceeds), divided by four.

Outcome adapts cleanly to the evaluator type:

- **Exact or tolerance code rounds:** fraction of private test cases passed.
- **Applied modeling / alpha rounds:** banded private holdout metric score (`0.0` below
  naive baseline or invalid format, `0.5` beats baseline, `1.0` meets target metric band).
  **Integrity gate:** failing an automated leakage, lookahead, or forbidden-import check
  caps automated outcome at `0.0` and surfaces an explicit integrity flag on the report
  rather than burying it in an aggregate score.
- **Low-latency QD rounds:** private correctness is a hard gate (`0.0` if incorrect);
  meeting the deterministic latency/memory band awards `1.0` (`0.5` if correct but over
  budget).
- **Math, review, design, and behavioral rounds:** human 0-4 outcome anchor divided by four.

Missing evidence caused by an infrastructure failure (Docker crash, provider outage) stays
`pending`, never zero. Do not publish a complete total while required evidence is pending.
Always show automated and human contributions separately.

### Output reports

The **interviewer report** includes track, rubric and task versions, timestamps, frozen
artifact links, automated breakdown (pass counts, private metric values vs. baseline/target,
benchmark p50/max, integrity flags), evidence-linked human ratings, instrumented AI
activity, and infrastructure exceptions.

The **candidate report** includes their frozen artifacts, approved scores and feedback, and
two concrete practice priorities. Neither report exposes private test fixtures or held-out
labels; the candidate report omits reviewer-only notes.

## 4. Implementation plan mapped to this codebase

### Data model and backward compatibility

Keep `manifest.json` unchanged (including its casing variants and optional multi-part
fields) so all existing practice problems keep working. Add two versioned directories
outside public roots and outside the sandbox runtime:

- `data/interviews/tracks/<track>.json` - track definition (`swe`, `mle`, `quant-research`,
  `quant-dev`), ordered rounds, default weights, and allowed sandbox profiles.
- `data/interviews/templates/<template>.json` - round template referencing `problemId` (or
  standalone review/design/math prompt), `primitive`, `durationMinutes`, `aiPolicy`,
  `sandboxProfile`, `evaluator` (`exact`, `numeric`, `metric`, `benchmark`, `none`),
  `publicDatasetDir`, `privateFixtureRef`, and `rubricRef`.

The Go interview module owns session snapshots, append-only events, and reports using
bounded JSON files with atomic replacement and a single writer (no database or broker yet;
record that PostgreSQL departure in `docs/decisions/local-interview-session-storage.md` and
revisit for concurrent or shared hosting).

### Sandbox and evaluator extensions for MLE and Quant

The Docker sandbox from `docs/SANDBOX.md` already provides `--network=none`, `--read-only`,
`--cap-drop=ALL`, `--security-opt=no-new-privileges`, container-level kill on timeout, and
capped output. Four targeted extensions unlock MLE and Quant cleanly:

1. **Job-scoped mounts + read-only datasets.** Today `src/executor/src/main.rs` mounts the
   whole `ceesarcode-runtime` volume. Scope each container mount to its own job directory
   (`/runtime/<subId>`) and mount datasets read-only at `/data:ro`. For modeling rounds,
   draft `run` calls mount public train/dev data; frozen `judge` runs swap `/data:ro` to a
   private holdout input dataset (same schema, unseen rows, **no labels**), so the frozen
   script produces `predictions.csv` on out-of-sample data without ever seeing ground truth.
2. **Trusted out-of-sandbox checker protocol.** Wire the pattern already started in
   `data/problems/float-mean/v1/checker/checker.py`: after the untrusted candidate container
   exits, invoke the problem's trusted checker in a separate step (separate container or
   restricted host runner) with read-only access to the candidate output (`stdout` or
   `predictions.csv`) and the private expected output/labels. Standardize its JSON result:
   `{"ok": bool, "score": float, "metrics": {...}, "flags": [...], "message": str}`. This
   one interface handles float tolerance, held-out ML/Quant metrics (AUC, F1, RMSE, OOS
   Sharpe/IC, turnover), AST forbidden-import checks, and QD benchmark assertions.
3. **Server-owned resource profiles and BLAS thread pinning.** Replace the single global
   timeout/memory pair with named profiles defined in backend config (never request input):
   - `standard`: `10s`, `256 MB`, `1 CPU`, `128` PIDs (SWE coding, short numeric tasks).
   - `modeling`: `60s`, `2048 MB`, `2 CPUs`, `256` PIDs (MLE/QR training & simulation).
   - `benchmark`: `15s`, `512 MB`, `1 CPU`, `128` PIDs (QD latency runs; report median of
     multiple runs and treat host jitter transparently as a band, not microsecond truth).
   Always inject `OMP_NUM_THREADS=1`, `OPENBLAS_NUM_THREADS=1`, `MKL_NUM_THREADS=1`,
   `NUMEXPR_NUM_THREADS=1`, and `PYTHONHASHSEED=0` into sandbox containers so OpenBLAS or
   PyTorch does not spawn one thread per host core and trip `--pids-limit`.
4. **Optional ML/Quant sandbox image.** Keep `config/Dockerfile.sandbox` lean for SWE. Add
   an optional `config/Dockerfile.sandbox-ml` (`ceesarcode/sandbox-ml:latest`, built via
   `make sandbox-ml`) that layers `scipy`, `scikit-learn`, `statsmodels`, `pyarrow`,
   `matplotlib` (headless `Agg`), and CPU-only `torch` onto the base image. Round templates
   select the image by profile key against a server allowlist.

**Notebook stance:** disable `JupyterLiteNotebook` (Pyodide CDN) in interview mode. All
graded Python runs in the Docker sandbox. Candidates in modeling rounds can iterate via
`/api/v1/interviews/{id}/rounds/{rid}/run`, inspecting stdout tables and optional bounded
PNG plots saved under the job directory. Server-managed Jupyter kernels are deferred.

### Ordered implementation slices

`Makefile` already provides `make verify` (fmt checks, `go vet`, `go build`, `go test`,
`cargo test`). Extend `make verify` in slice 1 to cover interview tests and an optional
Docker-sandbox integration target (`make verify-e2e`), and require it at every slice
boundary.

| Slice | Files, data, and API | Acceptance check before `make verify` |
|---|---|---|
| 1. Timed session engine, tracks & report | Add `src/backend/interview*.go` + tests, `data/interviews/tracks/*.json` (all 4 tracks wired to schema), one curated SWE template + private fixture, and `src/frontend/src/components/InterviewSession.jsx`. Update `src/backend/main.go`, `src/frontend/src/App.jsx`, `src/executor/src/main.rs` (job-scoped mount, private stdin without staging `.out`, redacted private errors), and `docs/BACKEND_API.md`. Routes under `/api/v1/interviews`: create/read session (with `track`), round `start`, `draft`, `run`, `finish`, and session `ratings`, `report`, `publish`. | Reload cannot reset the clock. Deadline and finish races freeze one artifact. Candidate cannot reach private fixtures, raw judge output, generic AI, Pyodide, or reviewer notes. Existing practice mode still works unchanged. |
| 2. Evaluators, datasets & ML/Quant sandbox | Wire trusted checker execution (`numeric`, `metric`, `benchmark`, AST check) and `/data:ro` dataset + holdout swap in `src/executor/src/main.rs`; add named resource profiles + BLAS thread env pinning; add `config/Dockerfile.sandbox-ml` + `make sandbox-ml`. Seed one MLE modeling task (upgrading `ml-iris-classification` or a clean leakage-tested dataset), one numeric task (wiring `float-mean/v1/checker/checker.py`), one QR time-series modeling task, and one QD C++/Rust benchmark task. | `float-mean` passes via `checker.py`. Modeling task runs against public data in `run` and unseen holdout in `judge` without leaking labels. OpenBLAS/NumPy runs stay within `pids-limit`. Forbidden-import or lookahead failure triggers the integrity cap cleanly. |
| 3. Non-code & practical rounds across tracks | Extend templates, `interview*.go`, and `InterviewSession.jsx`. Add Markdown + KaTeX rendering for QR math/proofs and structured design templates (SWE, MLE, QD) paired with Excalidraw; add fixed-diff viewer with line anchors (SWE, ML leakage, Quant backtest diffs) and debug/behavioral views. Reuse `draft`, `finish`, and `ratings` routes; no new endpoints. | Seeded debug bugs reproduce deterministically. Invalid review anchors are rejected. Math expressions render offline without external CDN calls. All four tracks run end to end and publish complete reports. |
| 4. Observed AI assistance & domain defense | Update `AgentPanel.jsx` and `src/backend/interview*.go`. Add round-scoped `POST /assistant/messages` and `POST /assistant/decisions` with track-aware system prompts and unaided-defense phase lock. Persist server-owned turns, provider outcomes, and patch references. | Direct calls fail in blocked rounds and during the 5-minute defense. Duplicate requests do not duplicate turns. Provider outage marks evidence `pending`, not zero. Private fixtures and holdout datasets are never sent to AI providers. |

### Contracts, recovery, rollout, and rollback

Version session events with `eventId`, `sessionId`, `roundId`, sequence, server timestamp,
and correlation/causation IDs (`RoundStarted`, `ArtifactFrozen`, `JudgeCompleted`,
`CheckerFlagRaised`, `AssistantReplyRecorded`, `ReportPublished`). Commit state and events
together. Require idempotency keys on commands and draft revisions on writes; tie verdicts
and metric scores to frozen artifact hashes. Resume interrupted grading from the frozen
artifact with bounded retries, marking persistent fixture, Docker, or storage failures for
operator review.

Pilot on a dedicated loopback instance with one active session, separate operator and
candidate credentials, and practice/generic-AI routes disabled in the interview profile.
Roll back by disabling session creation, exporting or closing active sessions, and
restoring the practice profile without migrating `manifest.json`. Provider approval and
data-retention policy remain open decisions before use with real candidates.

## 5. What to build first

Ship **Slice 1** first with one curated coding task (proving clock, job-scoped isolation,
recovery, and reporting), followed immediately by **Slice 2** (wiring the trusted checker
protocol, read-only datasets, BLAS pinning, and `sandbox-ml`), because Slice 2 is what
turns CeesarCode from a string-matching SWE judge into a real MLE and Quant platform.

**Explicitly do not build yet:** GPU training or LLM fine-tuning sandboxes, live market-data
feeds, interactive Quant Trader mental-math/market-making rooms, server-managed Jupyter
kernels, automated LLM grading of proofs or designs, anti-cheating heuristics, shared
multi-tenant hosting, or a GUI template editor.
