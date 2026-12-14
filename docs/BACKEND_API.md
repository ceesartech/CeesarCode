# Backend API - Comprehensive Documentation

## Overview

The CeesarCode backend is a Go-based REST API server that handles problem management, code execution, file uploads, and AI question generation. It serves as the central hub connecting the frontend UI with the code executor and file system.

## Table of Contents

- [Architecture](#architecture)
- [API Endpoints](#api-endpoints)
- [Interview Mode](#interview-mode)
- [Access and Hardening](#access-and-hardening)
- [Request/Response Formats](#requestresponse-formats)
- [Code Execution](#code-execution)
- [Problem Management](#problem-management)
- [File Upload System](#file-upload-system)
- [Error Handling](#error-handling)
- [Configuration](#configuration)

---

## Architecture

### Server Structure

```
main.go
├── HTTP Server (port 8080)
├── Static File Server (dist/)
├── API Routes
│   ├── Problem Routes
│   ├── Submission Routes
│   ├── Execution Routes
│   ├── Upload Routes
│   └── AI Agent Routes
└── Executor Integration
```

### Core Components

1. **HTTP Server**: Go's `http.ServeMux` for routing
2. **Static File Server**: Serves frontend from `dist/` directory
3. **Problem Loader**: Reads problem manifests and test cases
4. **Code Executor**: Integrates with Rust executor for code execution
5. **File Manager**: Handles file uploads and management

---

## API Endpoints

### Problem Management

#### `GET /api/problems`
Lists all available problems.

**Response**:
```json
[
  {
    "ID": "float-mean",
    "Title": "Float Mean",
    "Statement": "Calculate the mean...",
    "Languages": ["python", "cpp"],
    "Stub": {...}
  }
]
```

#### `GET /api/problem/{id}`
Gets a specific problem by ID.

**Response**:
```json
{
  "ID": "float-mean",
  "Title": "Float Mean",
  "Statement": "Calculate the mean...",
  "Languages": ["python", "cpp"],
  "Stub": {
    "python": "def solution():\n    pass",
    "cpp": "// TODO"
  }
}
```

#### `GET /api/problem/{id}/testcases`
Gets all test cases for a problem.

**Response**:
```json
[
  {
    "name": "01",
    "input": "5\n1 2 3 4 5",
    "output": "3.0"
  }
]
```

#### `PUT /api/problem/{id}/testcases`
Updates test cases for a problem.

**Request**:
```json
[
  {
    "name": "01",
    "input": "5\n1 2 3 4 5",
    "output": "3.0"
  }
]
```

#### `DELETE /api/problem/{id}/testcases`
Deletes all test cases for a problem.

#### `POST /api/problems/create`
Creates a new problem.

**Request**:
```json
{
  "Title": "New Problem",
  "Statement": "Problem description...",
  "Languages": ["python"],
  "Stub": {
    "python": "def solution():\n    pass"
  },
  "Type": "coding",
  "DrawingData": ""
}
```

**Response**:
```json
{
  "status": "success",
  "id": "new-problem"
}
```

#### `DELETE /api/problems/{id}`
Deletes a problem and all associated files.

**Response**:
```json
{
  "status": "success"
}
```

**Notes**:
- Deletes entire problem directory including test cases, uploaded files, and drawings
- Returns 404 if problem not found
- Permanent deletion - cannot be undone

#### `PUT /api/problems/{id}/drawing`
Updates system design drawing data for a problem.

**Request**:
```json
{
  "drawingData": "{\"elements\":[...],\"appState\":{...},\"files\":{...}}"
}
```

**Response**:
```json
{
  "status": "success"
}
```

### Code Execution

#### `POST /api/submit`
Submits coding solutions for evaluation against all test cases. Practice problems
with manifest `Type` of `system_design` or `draft` return `400` before the executor
is invoked. Older coding problems may omit `Type`. An unreadable or invalid manifest
returns `500` rather than assuming grading is allowed.

**Request**:
```json
{
  "problemId": "float-mean",
  "language": "python",
  "files": {
    "Main.py": "def solution():\n    return 3.0"
  }
}
```

**Response**:
```json
{
  "verdict": "Accepted",
  "tests": [
    {
      "name": "01",
      "status": "AC",
      "time_ms": 15,
      "message": ""
    }
  ]
}
```

#### `POST /api/run`
Runs code with optional input (for quick testing).

**Request**:
```json
{
  "language": "python",
  "files": {
    "Main.py": "print('Hello')"
  },
  "input": "optional input"
}
```

**Response**:
```json
{
  "result": "Hello\n",
  "error": ""
}
```

### File Management

#### `POST /api/upload`
Uploads a file for a specific problem.

**Request**: Multipart form data
- `file`: File to upload
- `problemId`: Problem ID

**Response**:
```json
{
  "status": "success",
  "url": "/api/uploads/filename.csv",
  "filename": "filename.csv"
}
```

#### `GET /api/problem/{id}/files`
Lists uploaded files for a problem.

**Response**:
```json
[
  {
    "name": "data.csv",
    "size": 1024,
    "type": "text/csv"
  }
]
```

#### `DELETE /api/problem/{id}/files/{filename}`
Deletes an uploaded file.

### AI Agent

#### `POST /api/agent/generate`
Generates AI questions. See [AI_QUESTION_GENERATION.md](./AI_QUESTION_GENERATION.md).

#### `POST /api/agent/clean`
Cleans AI-generated problems.

### Utility

#### `POST /api/problems/clear`
Clears all problems (use with caution).

---

## Interview Mode

Interview mode runs a timed, server-owned session over the same sandbox and judge that
practice mode uses. The server owns the clock, the round snapshots, the frozen artifacts,
and the report; the client owns only the draft it sends. Private fixtures live under
`data/interviews/private/`, outside `data/problems`, so the practice problem API can never
list or serve them. Judge output is redacted before it leaves the backend: a verdict
carries per-test name, status, and time only, and the executor `message` field (which can
contain the expected output) is dropped. The whole module is built for one supervised
candidate on a local, single-operator instance: one global mutex serializes every session
read and write, and it is released while a provider call is in flight so a slow model
cannot stall other sessions. Interviewer-only actions are guarded by an optional token
(see [Access and Hardening](#access-and-hardening)); there is no tenancy and no
candidate-to-operator split beyond that.

Storage layout, rooted at `CQ_INTERVIEW_DIR`:

```
data/interviews/
├── tracks/<track>.json          # ordered round ids for one track
├── templates/<template>.json    # round definition, copied into each new session
├── private/swe-unaided-coding/v1/public/ # private .in and .out fixtures, never served
└── sessions/<sessionId>/
    ├── session.json             # the durable snapshot
    ├── events.jsonl             # append-only audit trail
    └── rounds/<roundId>/artifact/  # frozen files plus notes.md
```

### Endpoints

| Method | Path | Purpose |
| --- | --- | --- |
| `GET` | `/api/v1/interviews/tracks` | Lists tracks with their rounds and total minutes. |
| `POST` | `/api/v1/interviews` | Creates a session and snapshots the track's rounds into it. |
| `GET` | `/api/v1/interviews/{id}` | Returns the session with `remainingSeconds` recomputed. |
| `POST` | `/api/v1/interviews/{id}/rounds/{rid}/start` | Opens a round and stamps the server-owned deadline. |
| `POST` | `/api/v1/interviews/{id}/rounds/{rid}/draft` | Saves the candidate's latest draft for a round. |
| `POST` | `/api/v1/interviews/{id}/rounds/{rid}/run` | Runs the draft in the sandbox and returns stdout, stderr, and a coarse verdict. |
| `POST` | `/api/v1/interviews/{id}/rounds/{rid}/finish` | Freezes the latest draft, archives it, and judges it outside the session lock. |
| `POST` | `/api/v1/interviews/{id}/rounds/{rid}/assistant/messages` | Sends one message to the instrumented assistant and records both turns. |
| `POST` | `/api/v1/interviews/{id}/rounds/{rid}/assistant/decisions` | Records an `applied` or `rejected` decision on one assistant turn. |
| `POST` | `/api/v1/interviews/{id}/ratings` | Records the interviewer's 0-4 dimensions for one round. |
| `GET` | `/api/v1/interviews/{id}/report` | Builds the weighted report from stored evidence. Without the token it is `403` until published, then the candidate view only. |
| `POST` | `/api/v1/interviews/{id}/publish` | Marks the session published and returns the report. |

`GET /api/v1/interviews/tracks` returns `{"tracks": [{id, title, description,
totalMinutes, rounds: [{id, title, primitive, durationMinutes, weight, aiPolicy,
language}]}]}`, with tracks sorted by id. Round `statement`, `rubric`, `problemId`,
`privateFixture`, and `evaluator` are only revealed once a session exists.

Interviewer actions in interview mode are `ratings`, `publish`, the per-session `llm`
route, `llm-review`, `notes-summary`, and every pool route, reads included. They require
the `X-Interviewer-Token` header whenever `CQ_INTERVIEWER_TOKEN` is set, and a caller
without it sees a projected session. See [Access and Hardening](#access-and-hardening).

### Request and Response Examples

All bodies are JSON. The create example shows a full session with one round; later
examples show only the part of the response that the call changes, because every call
that returns `session` returns the same shape.

#### `POST /api/v1/interviews`

**Request**:
```json
{
  "track": "swe",
  "candidateLabel": "candidate-07"
}
```

**Response** (`201 Created`):
```json
{
  "session": {
    "id": "0f4c1c0a-5b9e-4f3e-9d1a-2b6f0c7a1d33",
    "track": "swe",
    "trackTitle": "Software Engineering",
    "candidateLabel": "candidate-07",
    "createdAt": "2025-03-11T09:00:00Z",
    "status": "active",
    "rounds": [
      {
        "id": "swe-unaided-coding",
        "title": "Unaided Coding",
        "primitive": "code",
        "durationMinutes": 35,
        "weight": 20,
        "aiPolicy": "blocked",
        "language": "python",
        "statement": "Given a list of closed integer intervals, merge all overlapping or touching intervals and sort the result by start ascending.",
        "rubric": ["Problem decomposition", "Edge case handling", "Time and space complexity"],
        "privateFixture": "swe-unaided-coding/v1",
        "evaluator": "exact",
        "status": "pending",
        "remainingSeconds": 0,
        "draft": {
          "language": "python",
          "files": {},
          "notes": ""
        },
        "outcome": 0
      }
    ]
  }
}
```

#### `POST /api/v1/interviews/{id}/rounds/{rid}/start`

Request body: `{}`. The response is `{"session": <session>}` with the round opened:
```json
{
  "status": "active",
  "startedAt": "2025-03-11T09:01:00Z",
  "deadline": "2025-03-11T09:36:00Z",
  "remainingSeconds": 2100,
  "draft": {
    "language": "python",
    "files": {},
    "notes": ""
  }
}
```

#### `POST /api/v1/interviews/{id}/rounds/{rid}/draft`

**Request**:
```json
{
  "language": "python",
  "files": {
    "Main.py": "import sys\n\nlines = sys.stdin.read().split()\nprint(lines[0])\n"
  },
  "notes": "Merging by sorting on start, then extending the current interval."
}
```

The response is `{"session": <session>}` with the round's draft replaced:
```json
{
  "draft": {
    "language": "python",
    "files": {
      "Main.py": "import sys\n\nlines = sys.stdin.read().split()\nprint(lines[0])\n"
    },
    "notes": "Merging by sorting on start, then extending the current interval.",
    "savedAt": "2025-03-11T09:12:40Z"
  }
}
```

#### `POST /api/v1/interviews/{id}/rounds/{rid}/assistant/messages`

Body: `{ "message": string, "requestId": string }`. Response: `{ "turns": [AssistantTurn], "deduplicated"?: bool }`.

Assistance is available only while the round is `active` **and** its `aiPolicy` is
`allowed`. It also closes `defenseMinutes` before the deadline, so the unaided defense
starts on time. A call outside those windows returns `409`.

`requestId` makes the call idempotent: a retried request with the same id returns the
recorded turns and does not call the provider again.

A provider outage is recorded as an `assistant` turn with `status: "provider-error"` and
returns `200`. It is never counted against the candidate.

#### `POST /api/v1/interviews/{id}/rounds/{rid}/assistant/decisions`

Body: `{ "turnId": string, "decision": "applied" | "rejected" }`. Response:
`{ "decisions": [AssistantDecision] }`.

The turn must exist in that round (`404` otherwise) and the decision must be one of the
two values (`400` otherwise). A repeated decision is a no-op, so a double click cannot
double count. The decision records the round's `artifactHash` at the time of the call.

#### `POST /api/v1/interviews/{id}/rounds/{rid}/run`

**Request**: the same draft payload as `draft`, plus an optional `stdin` string passed to
the program and never saved. The draft is applied and saved before the sandbox runs; a
request that is rejected with `400` saves nothing. The sandbox runs without the session
lock, so a slow run never stalls other sessions.

**Response**:
```json
{
  "result": {
    "stdout": "3\n1 3\n4 6\n8 10\n",
    "stderr": "",
    "verdict": "Accepted"
  }
}
```

`verdict` is coarse: `Accepted` means exit code 0, `Rejected` a non-zero exit, and
`Time Limit Exceeded` a kill by the timeout. It is not a correctness judgement, and
stdout is the candidate's own output, never the expected output. `run` never stages test
inputs or expected outputs, and never reads the private fixture. The program runs with
only the given `stdin`. A SQL round is the one exception: it needs the public
`schema.sql` and database from `data/problems/{problemId}/v1/public`, and returns `400`
when the round has no such bundle.

#### `POST /api/v1/interviews/{id}/rounds/{rid}/finish`

**Request**: the same draft payload as `draft`, or `{}` to freeze what is already saved.

**Response**: `{"session": <session>, "round": <round>}` with the round frozen and, for an
executable round, judging still pending:
```json
{
  "status": "frozen",
  "frozenAt": "2025-03-11T09:34:58Z",
  "artifactHash": "9f2c1b7a4d05c8e61a7f4b3d2c9e0a85b6d1f7c3e2a9b4d8c5e6f7a1b2c3d4e5",
  "judgeStatus": "pending",
  "remainingSeconds": 0
}
```

Once judging completes, a session read shows the verdict on the same round (an interviewer
sees `tests`; a caller without the token sees only the counts):
```json
{
  "status": "frozen",
  "verdict": {
    "verdict": "Rejected",
    "passed": 2,
    "total": 3,
    "tests": [
      { "name": "01", "status": "AC", "timeMs": 41 },
      { "name": "02", "status": "WA", "timeMs": 38 },
      { "name": "03", "status": "AC", "timeMs": 44 }
    ]
  },
  "outcome": 0.6666666666666666,
  "judgeStatus": "complete",
  "remainingSeconds": 0
}
```

Judging runs in the background after the freeze, outside the session lock, so `finish`
returns at once with `judgeStatus: "pending"`; a long suite could otherwise outlast the
HTTP write timeout. `judgeStatus` then becomes `complete` or `error`, and the client
refreshes the session until it leaves `pending`. A round frozen by its deadline is judged
the same way. A verdict is applied only if the round still holds the artifact that was
graded, and judging interrupted by a restart resumes at startup.

The judge's whole-job budget is sized to the fixture: every case may use its full
per-case limit plus 5 seconds of container overhead (twice that for `metric` and
`benchmark` evaluators, which run a checker container per case), plus 30 seconds. It is
at least `JUDGE_DEADLINE_SECONDS` and at most `JUDGE_DEADLINE_MAX_SECONDS`. If a suite is
cut short anyway, the cases that did not run, and any case killed early because the
budget clamped its limit, are infrastructure errors: the round gets the `judge-error`
flag for an interviewer and is never scored on them.

#### `POST /api/v1/interviews/{id}/ratings`

**Request**:
```json
{
  "roundId": "swe-unaided-coding",
  "dimensions": {
    "reasoning": 3,
    "verification": 2
  },
  "notes": "Found the merge invariant unprompted; missed touching intervals until asked."
}
```

The response is `{"session": <session>}` with the rating stored on the round:
```json
{
  "rating": {
    "dimensions": { "reasoning": 3, "verification": 2 },
    "notes": "Found the merge invariant unprompted; missed touching intervals until asked.",
    "ratedAt": "2025-03-11T09:41:12Z"
  }
}
```

Only `outcome`, `reasoning`, and `verification` are accepted, each 0 to 4. `outcome` is
only read for rounds whose `evaluator` is `none`; for executable rounds the automated pass
fraction replaces it. A later rating replaces the whole object.

#### `GET /api/v1/interviews/{id}/report`

**Response**:
```json
{
  "report": {
    "sessionId": "0f4c1c0a-5b9e-4f3e-9d1a-2b6f0c7a1d33",
    "track": "swe",
    "trackTitle": "Software Engineering",
    "candidateLabel": "candidate-07",
    "published": false,
    "complete": false,
    "total": 0.6583333333333333,
    "pending": ["System Design"],
    "rounds": [
      {
        "id": "swe-unaided-coding",
        "title": "Unaided Coding",
        "primitive": "code",
        "weight": 20,
        "outcome": 0.6666666666666666,
        "reasoning": 0.75,
        "verification": 0.5,
        "roundScore": 0.6583333333333333,
        "complete": true,
        "evidence": [
          "Rejected: 2/3 tests passed",
          "artifact 9f2c1b7a4d05 frozen at 2025-03-11T09:34:58Z"
        ],
        "notes": "Found the merge invariant unprompted; missed touching intervals until asked."
      },
      {
        "id": "swe-system-design",
        "title": "System Design",
        "primitive": "design",
        "weight": 20,
        "outcome": 0,
        "reasoning": 0,
        "verification": 0,
        "roundScore": 0,
        "complete": false,
        "evidence": null
      }
    ],
    "candidateView": {
      "scores": [
        { "round": "Unaided Coding", "roundScore": 0.66, "complete": true },
        { "round": "System Design", "roundScore": 0, "complete": false }
      ],
      "priorities": [
        "Practice unaided coding and aim to raise it above 0.66."
      ],
      "complete": false
    }
  }
}
```

`POST /api/v1/interviews/{id}/publish` returns the same body with `published: true` and
`publishedAt` stamped on the first call only.

### Data Model

Every field below is either `server`, meaning the backend derives it and a client value
is ignored, or `client`, meaning the client may send it. Server-owned fields must never be
trusted from a request or echoed back into a decision.

#### `InterviewSession`

| Field | Type | Meaning | Owner |
| --- | --- | --- | --- |
| `id` | string | Server-generated UUID, also the session directory name. | server |
| `track` | string | Track id chosen at creation, matched against `tracks/*.json`. | client |
| `trackTitle` | string | Title copied from the track file. | server |
| `candidateLabel` | string | Free-text label the operator supplied, trimmed. | client |
| `createdAt` | string | RFC 3339 creation time. | server |
| `status` | string | `active` or `published`. | server |
| `publishedAt` | string | RFC 3339 time of the first publish. | server |
| `rev` | int | Increases on every save. A client discards any response with a lower `rev` than the state it shows. | server |
| `rounds` | `[]InterviewRound` | Ordered snapshot of the track's rounds. | server |

#### `InterviewRound`

| Field | Type | Meaning | Owner |
| --- | --- | --- | --- |
| `id` | string | Template id, unique inside one session. | server |
| `title` | string | Round title. | server |
| `primitive` | string | Free-form label from the template. Shipped values are `code`, `modeling`, `debug`, `review`, `design`, `written`, and `behavioral`; only `code` and `modeling` have an executable step. | server |
| `durationMinutes` | int | Round length; the deadline is `startedAt` plus this. | server |
| `weight` | int | Relative weight used by the report total. | server |
| `aiPolicy` | string | Declared AI policy for the round, for example `blocked`. | server |
| `language` | string | Default language for the draft. | server |
| `statement` | string | The prompt shown to the candidate. | server |
| `rubric` | `[]string` | Human-scoring prompts. | server |
| `problemId` | string | Optional practice problem used for candidate-triggered runs. | server |
| `privateFixture` | string | Fixture reference resolved under `private/`, with traversal rejected. Used to judge the frozen artifact, and to stage inputs for `run` when the round has no `problemId`. | server |
| `evaluator` | string | `none` disables the automated judge. Any other value judges the frozen artifact against the private fixture, which currently means exact string matching in the executor. | server |
| `status` | string | `pending`, `active`, or `frozen`. | server |
| `startedAt` | string | RFC 3339 time of the first `start`. | server |
| `deadline` | string | RFC 3339 `startedAt` plus `durationMinutes`; never moved. | server |
| `frozenAt` | string | RFC 3339 time the round was frozen. | server |
| `remainingSeconds` | int64 | Recomputed from `deadline` on every read, floored at 0. | server |
| `draft` | `InterviewDraft` | Last acknowledged candidate work. | client |
| `artifactHash` | string | SHA-256 over language, sorted file names, and file contents. | server |
| `verdict` | `InterviewVerdict` | Redacted judge result, absent until judged. A caller without the token gets it without `tests`. | server |
| `judgeStatus` | string | `pending` while the frozen artifact is judged, then `complete` or `error`. Absent for `evaluator: none`. | server |
| `rating` | `InterviewRating` | Interviewer evidence, absent until rated. | server |
| `outcome` | float64 | Pass fraction from the judge, set when judging completes. | server |
| `integrityFlags` | `[]string` | Server-recorded anomalies, for example `judge-error`. | server |
| `llmReviewRev`, `notesSummaryRev` | int | Request counters, so an older provider response cannot overwrite a newer one. | server |

#### `InterviewDraft`

| Field | Type | Meaning | Owner |
| --- | --- | --- | --- |
| `language` | string | Draft language; an empty value leaves the stored one unchanged. | client |
| `files` | map[string]string | File name to content. At most 16 files, each at most 1 MiB, and each name must be a base name with no path separator. When present it replaces the whole set. | client |
| `notes` | string | Free-text notes; an empty value leaves the stored one unchanged. | client |
| `reviewComments` | `[]ReviewComment` | Line-anchored findings for a `review` round. When present it replaces the whole set. | client |
| `sections` | map[string]string | Answers keyed by prompt for a `design` round. When present it replaces the whole set. | client |
| `savedAt` | string | RFC 3339 time of the last write. | server |

#### `ReviewComment`

| Field | Type | Meaning | Owner |
| --- | --- | --- | --- |
| `line` | int | 1-based line number in the round's `reviewLines`. Must be within `1..len(reviewLines)`. | client |
| `severity` | string | One of `low`, `medium`, `high`. | client |
| `comment` | string | Non-empty, at most 2000 characters. | client |

At most 100 findings per round. A finding whose `line` is outside the diff, an unknown
`severity`, or an empty `comment` is rejected with `400`.

#### Round artifacts

Some round types carry read-only inputs, snapshotted into the session at creation so a
later fixture edit cannot rewrite a session in progress.

| Round field | Type | Meaning |
| --- | --- | --- |
| `reviewLines` | `[]string` | The fixed diff a `review` round is shown, one entry per line. |
| `sections` | `[]string` | The structured prompts a `design` round asks. `sections` in a draft may only use these keys. |
| `reviewDiff` | string | Path of the diff inside the private fixture. |
| `starterDir` | string | Directory inside the private fixture whose files seed the draft, used by `debug` rounds. |

#### `InterviewVerdict`

| Field | Type | Meaning | Owner |
| --- | --- | --- | --- |
| `verdict` | string | Judge verdict string, for example `Accepted` or `Rejected`. | server |
| `passed` | int | Tests with status `AC`. | server |
| `total` | int | Number of tests in the private fixture. | server |
| `tests` | `[]InterviewTestSummary` | Per-test `{name, status, timeMs}`. Expected and actual output are dropped. | server |

#### `InterviewRating`

| Field | Type | Meaning | Owner |
| --- | --- | --- | --- |
| `dimensions` | map[string]int | `outcome`, `reasoning`, `verification`, each 0 to 4. Missing keys count as 0. | client |
| `notes` | string | Interviewer evidence notes. Never shown in `candidateView`. | client |
| `ratedAt` | string | RFC 3339 time of the write. | server |

#### `InterviewReport`

Derived on every read from stored state; nothing here is persisted or accepted from a
client.

| Field | Type | Meaning |
| --- | --- | --- |
| `sessionId` | string | Session id. |
| `track`, `trackTitle` | string | Track identity copied from the session. |
| `candidateLabel` | string | Label copied from the session. |
| `published` | bool | True once the session status is `published`. |
| `publishedAt` | string | First publish time, omitted when unpublished. |
| `complete` | bool | True when `pending` is empty. |
| `total` | float64 | Weighted mean of complete rounds only; 0 when nothing is complete. |
| `pending` | `[]string` | Titles of rounds without enough evidence, omitted when empty. |
| `rounds` | `[]InterviewReportRound` | One row per round, in track order. |
| `candidateView` | object | Candidate-safe projection, see below. |

Each `rounds[]` row is `{id, title, primitive, weight, outcome, reasoning,
verification, roundScore, complete, evidence, notes}`. `outcome`, `reasoning`, and
`verification` are normalized to 0 to 1, `roundScore` is the weighted round score,
`evidence` is a list of human-readable strings (`null` when empty), and `notes` is the
rating note, omitted when empty.

`candidateView` is `{scores: [{round, roundScore, complete}], priorities: []string,
complete: bool}`. `roundScore` is rounded to two decimals, and `priorities` holds at most
two sentences naming the weakest complete rounds, or one prompt to finish every round when
none is complete. It contains no reviewer notes and no fixture names.

### Timing and Idempotency

0. `draft`, `run`, and `finish` read and validate the request body before any state
   check, so a malformed body returns `400` even for a frozen round.
1. `start` stamps `startedAt` and `deadline` on the first call only. A repeat `start` on an
   active round returns the session unchanged and never moves the deadline.
2. `remainingSeconds` is recomputed from the stored `deadline` on every read, clamped at
   0. Only an `active` round with a deadline reports a positive value; `pending` and
   `frozen` rounds report 0. A reload or a server restart cannot reset the clock.
3. The server enforces the deadline. Every session read, `start`, `draft`, `run`,
   `finish`, the report, and publish first freeze any active round past its deadline,
   keeping the last acknowledged draft. After that, `draft` and `run` return `409` and
   `finish` returns the frozen artifact. A deadline freeze that cannot be saved fails the
   request with `500`, on reads as well as writes, rather than reporting a freeze that a
   reload would not show. The next request retries the freeze from the stored session.
4. `finish` is idempotent. The first call applies the request draft, freezes the round,
   sets `artifactHash`, archives the round under `sessions/{id}/rounds/{rid}/artifact/`,
   and starts judging it in the background. The archive holds the files, `notes.md`, `artifact.json`, and
   `artifact.sha256`. `artifact.json` is the canonical, versioned encoding that was
   hashed, so `sha256(artifact.json)` reproduces `artifactHash`. A second call returns
   `200` with the same `artifactHash` and `frozenAt` and does not judge again.
5. A `finish` that arrives after the deadline gets the artifact the deadline froze. Its
   body is ignored, so late work cannot replace the frozen draft.
6. A frozen round rejects further `draft` calls with `409` and further `start` calls with
   `409`.
7. `publish` is idempotent: `status` and `publishedAt` are written once, and every call
   returns the report. The first publish writes the report to
   `sessions/{id}/report.json` before it marks the session published, so a published
   session always has its snapshot; if the write fails, publish returns `500` and the
   session stays unpublished. Every later read returns that snapshot, so evidence that
   lands afterwards, such as a slow verdict after a forced publish, cannot change what was
   released. A sealed session whose snapshot is missing returns `500` rather than falling
   back to live evidence; only sessions published before snapshots existed build the
   report live. Publishing also seals the session: `start`, `draft`, `run`, assistant
   messages and decisions, ratings, and `finish` of a round that is still active return
   `409`. A retried `finish` of an already-frozen round still returns it with `200`.
8. One global mutex guards every session read and write, so a `finish` racing the
   deadline cannot produce two artifacts. The sandbox, the judge, and provider calls run
   outside it, and each re-checks the round's state and artifact hash before saving a
   result. Judging uses at most `MAX_CONCURRENT_EXECUTIONS` minus a quarter of it (at
   least one slot) at once, so interactive runs, which wait only 30 seconds for capacity,
   are not starved by long suites; the rest queue. A verdict that lands after a forced
   publish updates the live session but never the sealed report.
   When every sandbox slot stays busy, judging stays `pending` and retries in 15 seconds,
   because a busy host says nothing about the candidate's code. After 40 such retries, ten
   minutes, the round becomes a judge error for an interviewer and the client stops
   polling. A session read restarts judging for any round still `pending`, for example
   after a verdict could not be saved, but never during the 15-second backoff, so a
   polling client cannot defeat it. Interview responses are built in memory and sent only
   after the handler releases the lock, so a client that reads slowly cannot hold it.
9. `llm-review` and `notes-summary` count requests per round. A response that finishes
   after a newer request was made returns `409` and is discarded, as does one that
   finishes after the session was published. A failed regeneration keeps the last
   complete result, and both routes return `409` once the session is published.
10. An assistant `requestId` is reserved while its provider call runs, so a concurrent
    retry gets `409` instead of a second billable call. Deduplication is per round.

### Scoring Model

Each round is scored the same way across tracks:

| Dimension | Weight | Source |
| --- | --- | --- |
| Outcome | 50% | Automated pass fraction for executable rounds, human `outcome` anchor for `evaluator: none` rounds. |
| Reasoning | 30% | Human `reasoning` dimension. |
| Verification | 20% | Human `verification` dimension. |

- Human dimensions are 0 to 4 and are divided by four, so `3` becomes `0.75`.
- `roundScore = 0.5 * outcome + 0.3 * reasoning + 0.2 * verification`.
- Executable rounds (`evaluator` other than `none`) take `outcome` from the private judge
  run as `passed / total`, and are complete only when both a verdict with `total > 0` and a
  rating exist.
- Non-executable rounds (`evaluator: none`) take `outcome` from the human `outcome`
  dimension and are complete once a rating exists.
- Missing evidence is pending, never zero: the round's title is added to `pending`, its
  weight is left out of `total`, and `complete` stays false.
- A judge infrastructure failure appends the `judge-error` integrity flag and leaves the
  verdict absent, so the round stays pending instead of scoring 0. An overall `Error`
  verdict counts as one, and so does an `IE` status on any single test, whatever the
  overall verdict says.
- `total` is `sum(roundScore * weight) / sum(weight)` over complete rounds only.

### Error Codes

Errors always use the shared body shape:

```json
{ "error": "message" }
```

| Status | Condition | Example body |
| --- | --- | --- |
| `400` | Body is not valid JSON, or the body exceeds its limit (4 MiB for any `/api/` path; see [Request limits and timeouts](#request-limits-and-timeouts)). | `{"error": "bad request: unexpected EOF"}` |
| `400` | Track id does not exist. | `{"error": "unknown interview track"}` |
| `400` | Draft file name is not a base name (path traversal). | `{"error": "invalid file name: ../escape.py"}` |
| `400` | More than 16 draft files, or one file over 1 MiB. | `{"error": "too many files"}` |
| `400` | `run` on a round whose `primitive` is neither `code` nor `modeling`. | `{"error": "this round has no executable step"}` |
| `400` | `run` with no files, or with no resolvable bundle. | `{"error": "no files to run"}` |
| `400` | Rating dimension is unknown or outside 0 to 4. | `{"error": "dimension out of range (0-4): reasoning"}` |
| `400` | `llm` with an unknown provider, a model not allowlisted for that provider, or a provider with no credentials. | `{"error": "provider openai has no credentials configured (OPENAI_API_KEY)"}` |
| `401` | Interviewer action without the configured token. | `{"error": "interviewer token required"}` |
| `403` | Report read without the token before the session is published. | `{"error": "the report is available once it is published"}` |
| `409` | An older `llm-review` or `notes-summary` response, or a duplicate in-flight assistant request. | `{"error": "a newer review was requested; this result was discarded"}` |
| `409` | Any write to a published session. | `{"error": "session is published"}` |
| `429` | An assistant message over the candidate share of the LLM budget. Nothing is recorded. | `{"error": "LLM rate limit reached; try again in a minute"}` |
| `404` | Session id does not exist, or escapes the interview root. | `{"error": "session not found"}` |
| `404` | Round id does not exist in the session. | `{"error": "round not found"}` |
| `404` | Unknown path under `/api/v1/interviews/{id}/`, or unknown round action. | `{"error": "not found"}` |
| `405` | Wrong method for the path. | `{"error": "GET only"}` |
| `409` | `draft` on a frozen round. | `{"error": "round is frozen"}` |
| `409` | `start` on a frozen round. | `{"error": "round is already frozen"}` |
| `409` | `start` or `finish` on a published session. | `{"error": "session is published"}` |
| `409` | `run` on a round that is not active. | `{"error": "round is not active"}` |
| `500` | Session storage, track or template loading, or executor failure. | `{"error": "executor binary not found; set CQ_EXECUTOR"}` |

State checks are not uniform, and the table reflects the code: `draft` accepts a round
that was never started but rejects a frozen one, `ratings` is accepted in any round state
including a frozen round and a published session, and `report` is readable at any time.

### Environment Variables

| Variable | Read by | Default | Effect |
| --- | --- | --- | --- |
| `CQ_INTERVIEW_DIR` | Backend (`src/backend/interview.go`) | `data/interviews` | Root of `tracks/`, `templates/`, `private/`, and `sessions/`, resolved against the server's working directory. Keep it outside `data/problems` so the practice API cannot list or serve it. |
| `CQ_SANDBOX_SCOPE` | Executor (`src/executor/src/main.rs`) | `job` | Only the exact value `job` scopes the mount to the current submission at `/runtime` through a volume subpath, and only the exact value `volume` widens it to the whole runtime volume. Any other value, including `VOLUME` or a typo, logs a warning and behaves as `job`. The backend refuses to start with `volume` while `CQ_INTERVIEWER_TOKEN` is set. |
| `CQ_TLS_CERT`, `CQ_TLS_KEY` | Backend (`src/backend/security.go`) | unset | Set both to serve HTTPS directly. Startup refuses one without the other, or a file it cannot read. |
| `CQ_BEHIND_TLS_PROXY` | Backend (`src/backend/security.go`) | unset | `1` declares that a trusted proxy terminates TLS and is the only client that can reach this port. Required, unless the TLS files are set, for a network-reachable server with a token. |
| `JUDGE_DEADLINE_SECONDS` | Backend (`src/backend/interview.go`, `main.go`) | `300` | Lower bound of the judge's whole-job budget, which is otherwise sized to the fixture. |
| `JUDGE_DEADLINE_MAX_SECONDS` | Backend (`src/backend/interview.go`) | `1800` | Upper bound of the fixture-sized judge budget. |
| `LLM_MAX_CALLS_PER_MINUTE` | Backend (`src/backend/llm.go`) | `30` | Rolling per-minute cap on provider calls. Candidate assistant calls may use at most 75 percent of it, rounded down but at least one; the rest is held for interviewer reviews, summaries, and pool generation. A throttled assistant call returns `429` and records nothing. |
| `CQ_INTERVIEWER_TOKEN` | Backend (`src/backend/security.go`) | unset | When set, interviewer actions and problem-bank changes require the `X-Interviewer-Token` header, and callers without it see a projected session. Unset means local practice mode. See [Access and Hardening](#access-and-hardening). |
| `CQ_DISABLE_TEMPORARY_LLM_KEYS` | Backend (`src/backend/interview_llm_setup.go`) | unset | `1` stops accepting and using temporary provider keys. Revocation remains available. |

`CQ_SANDBOX_SCOPE=volume` is a fallback for engines without volume subpath support. It
mounts the entire runtime volume, so a submission can read every other submission
directory that exists on the volume at that moment, and cross-submission isolation is
lost. The backend therefore refuses it whenever `CQ_INTERVIEWER_TOKEN` is set, and only
local practice mode may use it. No other value widens the mount. See
[the decision record](decisions/2026-12-12-interview-transport-isolation-and-quota.md).

### LLM Providers

Interview Mode uses one allowlisted provider and model for question pool generation,
candidate assistance, LLM interviewer review, and notes summary. Pick the pair on the
setup screen. A session created from a saved pool inherits its recorded pair. If an
explicit pair conflicts with the pool, session creation returns `409`. A pool with no
recorded provenance uses the explicit pair or the server default. An unavailable pinned
pair does not silently switch to another model.

The shared Chat Completions adapter uses OpenAI's `max_completion_tokens` when an output
cap is requested and does not send `temperature` to the supported GPT-6 models or
Google AI Studio models starting with Gemini 3.6. Other compatible providers retain
`max_tokens` for capped requests. If the model runs out of tokens without returning
text, the adapter reports a failure instead of recording an empty reply as a success.
Upstream HTTP errors expose the status, not the provider's raw response, which can
contain sensitive information.

Credentials normally come from the server environment. Authenticated interviewers can
also enter a temporary **Provider API key** in the pool form. This is not the **Interviewer
token**: the token grants permission to manage sessions and pools. Temporary keys require
that token plus HTTPS, a trusted TLS proxy, or a direct connection to a loopback-only
backend. A localhost Docker port mapping alone is not sufficient if the backend sees a
Docker bridge peer. An empty field uses the configured server credential.

| Variable | Default | Effect |
| --- | --- | --- |
| `LLM_PROVIDER` | `gemini` | One of `gemini`, `openai`, `openrouter`, `cloudflare`. Falls back to `gemini` when unset or unknown. |
| `LLM_MODEL` | first model of the provider | Must be one of that provider's allowlisted models, or the default is used. |
| `GEMINI_API_KEY` | none | Google AI Studio key. |
| `OPENAI_API_KEY` | none | OpenAI key. |
| `OPENROUTER_API_KEY` | none | OpenRouter key. |
| `CLOUDFLARE_API_TOKEN` | none | Workers AI token. |
| `CLOUDFLARE_ACCOUNT_ID` | none | Required in addition to the token for Workers AI. |

| Method | Path | Purpose |
| --- | --- | --- |
| `GET` | `/api/v1/llm/config` | Allowlist, default pair, and per-provider `configured` and `temporaryKeySupported` flags. `interviewerTokenRequired`, `interviewerAuthorized`, and `temporaryKeysAllowed` describe this caller's setup access. |
| `POST` | `/api/v1/interviews/{id}/llm` | Select a pair on an unpinned session, or submit `{provider, model, apiKey}` to attach or replace a temporary credential. It must match a pinned pair. |
| `DELETE` | `/api/v1/interviews/{id}/llm` | Revoke a temporary credential without switching to the server key. Only an authenticated interviewer may revoke it. |

Pool and session creation accept an optional `llm` object with `provider`, `model`, and
optional `apiKey`. Use the pair from the allowlist, and do not log bodies that can carry
a key. A plain interview can run without inference. Workers AI requires the operator to
configure `CLOUDFLARE_ACCOUNT_ID`, even if the interviewer supplies a token.

Pool generation uses a supplied key for that request only. If the interviewer starts the
session with that key, the backend holds it only in process memory, scoped to the session
and its pair. It expires at publication, revocation, restart, or eight hours after it was
attached, whichever comes first. The persisted session contains only the pair and its
nonsecret credential mode. After expiry or restart, use **Open an existing interview**
with its session ID if the page is no longer open, then **Save temporary key** to resume
inference. The service will not fall back to a server key. If a credential is missing or
revoked, an assistant call records no turn. Provider keys are not returned in responses,
stored in browser storage, included in evidence files, or written to logs.

To downgrade to a backend without temporary key support, first disable temporary key
use (`CQ_DISABLE_TEMPORARY_LLM_KEYS=1`) and take any active temporary-mode sessions
out of service. On the current build, run the backend with `--check-llm-rollback` against
the actual session directory. In Compose, that is `docker compose exec app /app/server
--check-llm-rollback`. Do not downgrade unless the check passes.

### Question Pools

A standard pool varies open-ended rounds. Creating a session with `poolId` draws a
distinct question for each eligible round and requires interviewer authorization when
configured. A question whose statement matches one already drawn, ignoring case and
spacing, is not drawn twice. Executable rounds keep their fixture-backed statement unless
the interviewer explicitly selects a verified coding pilot pool.

| Method | Path | Purpose |
| --- | --- | --- |
| `GET` | `/api/v1/interviews/pools` | List pools: id, label, count, generation time, provider and model. Requires the interviewer token when one is set. |
| `POST` | `/api/v1/interviews/pools` | Generate a pool from `company`, `role`, `level`, `count` (max 20), plus optional `interviewType`, `questionType`, `jobSummary`, and `llm`. Returns `201` with the pool. Requires the interviewer token when one is set. |
| `GET` | `/api/v1/interviews/pools/{id}` | Read one pool with its questions. Requires the interviewer token when one is set. |

Pools are stored as `data/interviews/pools/<id>.json`. A generation failure returns `502`
and stores nothing, so a partial pool can never be drawn from. A round that drew a question
records `drawnQuestionId` and `drawnQuestionTitle`; the session records `poolId` and
`poolLabel`.

```json
{
  "id": "7c2f...",
  "label": "Canva ML Engineer Senior",
  "request": { "company": "Canva", "role": "ML Engineer", "level": "Senior", "count": 4 },
  "questions": [
    { "id": "a1", "title": "Design a rate limiter", "statement": "...", "primitive": "design" }
  ],
  "provider": "gemini",
  "model": "gemini-2.5-flash",
  "generatedAt": "2026-12-11T22:10:00Z"
}
```

### Verified coding pilot

Generation and selection are off by default. In the local HTTPS profile, set the flag for the track you want to test:

| Track ID | Flag |
| --- | --- |
| `swe` | `CQ_VERIFIED_CODING_PILOT=1` |
| `mle` | `CQ_VERIFIED_CODING_PILOT_MLE=1` |
| `quant-research` | `CQ_VERIFIED_CODING_PILOT_QUANT_RESEARCH=1` |

`GET /api/v1/llm/config` reports per-track availability in `verifiedCodingPilotTracks`. `verifiedCodingPilotEnabled` remains the Software Engineering value for older clients.

A paired interviewer sends `questionType: "verified-coding-pilot"`, one of the track IDs as `interviewType`, `count: 1`, the usual company, role, and level, and the existing `llm` selection to the pool creation route. Omitting `interviewType` still selects Software Engineering. The server makes one bounded completion without web search. A rejected proposal does not create a pool.

The response and pool list identify this mode with `kind: "verified-coding-pilot"` and the matching `track`. A new session can select the pool only on that track. It replaces only the unaided coding round with a verified Python variant. ML Engineering's built-in softmax and Quant Research's built-in exponentially weighted moving mean (EWMA) keep their original fixtures and evaluators when no pilot pool is selected. The Quant Research variant uses exact matching for the scaled integer outputs.

The statement and public examples come from the independently verified contract. New pilot rounds include optional `publicExamples`, with `stdin` and `expectedStdout` strings
per example. Both interviewer and candidate views receive these public examples. Older
sessions omit the field. Private cases and their digest stay out of the API.

The session pins a versioned fixture digest on disk; missing, corrupt, or incomplete
fixtures leave the round unscored. Run uses only the input submitted from the editor,
including a public sample if loaded, and never uses grading fixtures. See the [local
smoke test](LOCAL_INTERVIEW_SETUP.md#try-the-verified-coding-pilot).

### Researched coding draft preview

`POST /api/v1/interviews/research-draft` requires an enabled, authenticated interviewer.
Send `requestId` (UUID), `track` (`swe`, `mle`, `quant-dev`, `quant-research`), `level`
(`junior`, `mid`, `senior`), and `llm` with a provider and model from `/api/v1/llm/config`.
Omit `llm.apiKey` to use the server credential. A temporary key follows the same
transport and authentication rules as pool generation.

The server makes one [Tavily basic search](https://docs.tavily.com/documentation/api-reference/endpoint/search),
using the server-only `TAVILY_API_KEY`, followed by one drafting completion using the
selected provider and model. Search sends only a fixed query built from track and level;
no candidate text, interview identifiers, or LLM credentials are sent to search.
`researchSearchConfigured` in `/api/v1/llm/config` reports the presence of search
configuration, not credential validity. Missing search configuration returns `503`.
The response contains `draft`, `sources`, provider/model metadata, and `practiceOnly: true`.
Links are taken from validated search results, not invented by the LLM. The draft includes a problem
statement, input and output formats, a public example, rubric, and proposed private
cases. The cases are unverified. No pool, session, or score is created by this route.

A matching successful request ID is replayed from memory for up to 15 minutes. An
in-flight or conflicting ID returns `409`. The preview is not written to disk. The
per-process research quota defaults to 10 requests per minute
(`CQ_RESEARCH_MAX_PER_MINUTE`); the authoring call also uses the existing LLM quota.
A search with no valid citations fails rather than returning an ungrounded draft.
Tavily credits and LLM inference are billed separately under the respective accounts.

---

## Access and Hardening

These controls live in `src/backend/security.go` and apply to the whole server, not just
interview mode. They exist so a clone-and-run instance on loopback stays frictionless
while anything reachable from the network is protected.

### Local browser pairing

For the default localhost HTTPS Docker startup, see the [local setup runbook](LOCAL_INTERVIEW_SETUP.md).
In pairing mode, `interviewerAccessMode` is `local-pairing` and `interviewerTokenRequired`
continues to mean interviewer authentication is required. `POST /api/v1/interviewer/pair`
exchanges a host-issued code for a process-local eight-hour interviewer session cookie;
`POST /api/v1/interviewer/sign-out` revokes it. Both require the configured HTTPS origin.
The pairing code is issued by the local control socket, never through HTTP. Before
pairing, a browser can grade a keyless practice round but cannot send paid LLM requests,
including assistant messages.

### Interviewer token

Set `CQ_INTERVIEWER_TOKEN` and send the same value in the `X-Interviewer-Token` header.
The server compares the header to the configured value in constant time on every guarded
request.

| Method | Path | Why it is guarded |
| --- | --- | --- |
| `POST` | `/api/v1/interviews/{id}/ratings` | The human rating outranks the LLM review, so only an interviewer may set it. |
| `POST` | `/api/v1/interviews/{id}/publish` | Publishing seals the report and the session. |
| `POST` | `/api/v1/interviews/{id}/llm` | Chooses the provider and model a session spends credit on. |
| `POST` | `/api/v1/interviews/pools` | Pool generation spends provider credit. |
| `GET` | `/api/v1/interviews/pools`, `/api/v1/interviews/pools/{id}` | A pool holds every candidate question for a role; reading it is reading the exam. |
| `POST` | `/api/v1/interviews/{id}/rounds/{rid}/llm-review` | The LLM review can become the effective score, and it spends provider credit. |
| `POST` | `/api/v1/interviews/{id}/rounds/{rid}/notes-summary` | Reviewer evidence, and it spends provider credit. |
| any but `GET` and `HEAD` | `/api/problems`, `/api/problems/*`, `/api/problem/*`, `/api/upload`, `/api/agent/*`, `/api/v1/agent/*` | These change or delete the shared problem bank, or spend provider credit. Reads stay open. |

The candidate's own browser calls the rest without a token: track listing, session
creation, reading a session, round `start`, `draft`, `run`, `finish`, assistant messages
and decisions, and `GET /api/v1/llm/config`.

#### What a caller without the token sees

With a token configured, responses are projected for a caller that does not send it:

1. A session omits each round's human `rating`, its `notesSummary` (probing guidance for
   the reviewer), its `privateFixture` reference, its `drawnQuestionId`, and the per-test
   `verdict.tests` list, and omits the session's `poolId` and `poolLabel`. The pass count
   stays. Per-test status and timing on private inputs would let a candidate probe the
   hidden tests, and a pool id would let them draw more questions from the bank.
2. `GET .../report` returns `403` until the session is published, then only the
   `candidateView`, never reviewer notes or the per-round breakdown.
3. The LLM review stays visible, because it is feedback for the candidate.

A missing or wrong header returns:

```http
HTTP/1.1 401 Unauthorized
Content-Type: application/json

{ "error": "interviewer token required" }
```

With `CQ_INTERVIEWER_TOKEN` unset or empty the server is in **local practice mode**: every
guarded action is allowed, and the startup log states that interviewer actions are
unauthenticated. Startup refuses that mode when the server is reachable from the network.

### Startup exposure rule

The server fails closed. `validateStartupSecurity` refuses to start when the server is
reachable from the network and no token is configured, because a candidate could
otherwise rate and publish their own interview. It also refuses a reachable server whose
token would travel over plain HTTP: set `CQ_TLS_CERT` and `CQ_TLS_KEY` to serve HTTPS, or
`CQ_BEHIND_TLS_PROXY=1` when a trusted proxy terminates TLS and is the only client that
can reach the port. A hostname bind such as `localhost` counts as loopback only if every
address it resolves to is loopback, so a remapped name cannot pass as local. See
[the decision record](decisions/2026-12-12-interview-transport-isolation-and-quota.md).

| `CQ_BIND` | `CQ_PUBLISHED_ADDR` | Token | Result |
| --- | --- | --- | --- |
| `127.0.0.1` (native default) | unset | unset | Boots in local practice mode. |
| `localhost` or any loopback IP | unset | unset | Boots in local practice mode. |
| `0.0.0.0` | `127.0.0.1:8080` (compose default) | unset | Boots; the published port is loopback only. |
| `0.0.0.0` | `[::1]:8080` | unset | Boots; the IPv6 loopback is accepted the same way. |
| `0.0.0.0` | `0.0.0.0:8080` | unset | Refuses to start. |
| `0.0.0.0` | `8080` (bare port) | unset | Refuses to start; a bare port publishes on every interface. |
| `0.0.0.0` | unset | unset | Refuses to start; this is a manual `docker run` with no publish spec. |
| loopback, or `0.0.0.0` published to loopback | as above | set | Boots. |
| reachable, as in the refusing rows | as above | set | Refuses to start unless `CQ_TLS_CERT` and `CQ_TLS_KEY` are set, or `CQ_BEHIND_TLS_PROXY=1`. |

In a container the server must bind `0.0.0.0` to be reachable through a published port,
so the in-container bind says nothing about real exposure. Compose therefore passes the
same spec it uses for the port mapping as `CQ_PUBLISHED_ADDR`:

```yaml
ports:
  - "${CQ_PUBLISH:-127.0.0.1:8080}:8080"
environment:
  CQ_BIND: "0.0.0.0"
  CQ_PUBLISHED_ADDR: "${CQ_PUBLISH:-127.0.0.1:8080}"
  CQ_INTERVIEWER_TOKEN: "${CQ_INTERVIEWER_TOKEN:-}"
```

The base Compose configuration (`make start-practice` with no overrides) boots on
loopback without a token. Publishing it with `CQ_PUBLISH=0.0.0.0:8080` or
`CQ_PUBLISH=8080` exposes it beyond loopback and requires `CQ_INTERVIEWER_TOKEN` and
HTTPS. The local pairing command, `make start`, uses a separate overlay and always
publishes HTTPS on `127.0.0.1:8443`.

### Static file root

`CQ_WEB_DIR` names the built frontend to serve. When it is unset the server tries
`./web`, `./dist`, `../frontend/dist`, and `src/frontend/dist` in that order and serves
the first one that validates. It never falls back to the working directory, which in a
native run is the repository root.

A candidate root is refused when it is not a directory, has no `index.html`, or contains
any of `.git`, `data`, `go.mod`, `interviews`, `private`, `sessions`, or `src`. Those
markers mean the directory is a project or data root, and serving one would expose
fixtures, sessions, and source. The compose stack sets `CQ_WEB_DIR=/app/web`.

When no root validates, the API still serves and every static path returns `404` with
`frontend not built`, so a missing build cannot silently expose something else.

Requests whose path has a dot-prefixed segment (`.env`, `.git/config`) or ends in `.map`
return `404` even when the file exists, so a stray dotfile or the original sources behind
a source map are never served. A path, or a directory's `index.html`, that resolves
through a symlink to outside the web root also returns `404`.

Every `/api/` response carries `Cache-Control: no-store`. Interviewer and candidate
responses share URLs, so a cache that kept one could hand reviewer data to a candidate.

### Request limits and timeouts

| Limit | Value | Applies to |
| --- | --- | --- |
| JSON body | 4 MiB | every path under `/api/` |
| Upload body | 33 MiB | `POST /api/upload` only |
| Draft body | 16 files of 1 MiB each, 16 MiB total | round `start`, `draft`, `run`, `finish` payloads |
| Rating and pool body | 64 KiB | `ratings`, `POST pools` |
| Session LLM and publish body | 16 KiB | `llm`, `publish` |
| Request header size | 1 MiB | every request |
| Concurrent executions | `MAX_CONCURRENT_EXECUTIONS`, default 10 | sandbox runs |

The 4 MiB cap is installed before any handler decodes the body, so it is the effective
ceiling even where a handler allows more: a round command over 4 MiB fails on the outer
cap first. An oversized JSON body is reported as `400` with the decoder's message; an
oversized upload fails multipart parsing and returns `400` with `Failed to parse form`.

`MAX_CONCURRENT_EXECUTIONS` bounds how many sandbox containers the backend starts at
once, so a burst of requests cannot exhaust the host. A run waits up to 30 seconds for a
free slot and then fails with `execution capacity exhausted; try again shortly`, which
surfaces as `500` on `/api/submit`, `/api/run`, and the round `run` and `finish` routes.
Compose leaves the variable unset, so the container uses the default of 10.

The HTTP server sets `ReadHeaderTimeout` 10s, `ReadTimeout` 60s, `WriteTimeout` 5 minutes,
`IdleTimeout` 120s, and `MaxHeaderBytes` 1 MiB. Writes are deliberately long because a
judged round or a provider call can take minutes.

### Unconfigured providers

`POST /api/v1/interviews/{id}/llm` without a temporary key returns `400` when the
selected provider has no server credentials:

```json
{ "error": "provider openai has no credentials configured (OPENAI_API_KEY)" }
```

An unknown provider or a model that does not belong to that provider returns `400`.
`GET /api/v1/llm/config` reports server credential availability as the `configured`
boolean, not as a guarantee that a provider accepts the key or serves the model.

### LLM environment in compose

Before this change the container received no provider variables, so every AI feature
reported a missing key under `make start`. Compose now passes the selection and every
credential through from the host environment:

```yaml
LLM_PROVIDER: "${LLM_PROVIDER:-}"
LLM_MODEL: "${LLM_MODEL:-}"
GEMINI_API_KEY: "${GEMINI_API_KEY:-}"
OPENAI_API_KEY: "${OPENAI_API_KEY:-}"
OPENROUTER_API_KEY: "${OPENROUTER_API_KEY:-}"
CLOUDFLARE_API_TOKEN: "${CLOUDFLARE_API_TOKEN:-}"
CLOUDFLARE_ACCOUNT_ID: "${CLOUDFLARE_ACCOUNT_ID:-}"
```

An unset key passes through as empty, which is exactly the unconfigured state described
above, so the provider reports itself unavailable instead of failing at call time. Export
the keys in the host shell before `make start`.

---

## Request/Response Formats

### Problem Structure

```go
type Problem struct {
    ID          string            `json:"ID"`
    Title       string            `json:"Title"`
    Statement   string            `json:"Statement"`
    Languages   []string          `json:"Languages"`
    Stub        map[string]string `json:"Stub"`
    Type        string            `json:"Type,omitempty"`        // "coding" or "system_design"
    DrawingData string            `json:"DrawingData,omitempty"`  // Excalidraw drawing data (JSON string)
}
```

### Submission Request

```go
type SubmitReq struct {
    ProblemID string            `json:"problemId"`
    Language  string            `json:"language"`
    Files     map[string]string `json:"files"`
}
```

### Execution Job

```go
type ExecJob struct {
    SubmissionID  string `json:"submission_id"`
    ProblemBundle string `json:"problem_bundle"`
    SubmissionDir string `json:"submission_dir"`
    Language      string `json:"language"`
}
```

### Execution Result

```json
{
  "verdict": "Accepted|Rejected|Error",
  "tests": [
    {
      "name": "01",
      "status": "AC|WA|RE|IE",
      "time_ms": 15,
      "message": "Error message if any"
    }
  ]
}
```

**Status Codes**:
- `AC`: Accepted (output matches)
- `WA`: Wrong Answer (output doesn't match)
- `RE`: Runtime Error (execution failed)
- `IE`: Internal Error (missing files, etc.)

---

## Code Execution

### Execution Flow

1. **Receive Submission**: Backend receives code and problem ID
2. **Create Submission Directory**: Temporary directory for user code
3. **Write Code Files**: Save user code to files
4. **Call Executor**: Send job JSON to Rust executor via stdin
5. **Receive Results**: Parse executor output JSON
6. **Return to Client**: Format and return results

### Executor Integration

The backend communicates with the Rust executor via JSON over stdin/stdout:

```go
job := ExecJob{
    SubmissionID:  subID,
    ProblemBundle: abs(pdir),
    SubmissionDir: abs(sdir),
    Language:      req.Language,
}

cmd := exec.Command(exe)
cmd.Stdin = strings.NewReader(string(jb))
out, err := cmd.Output()
```

### Language Support

The backend supports 14+ languages:
- **Compiled**: C, C++, Java, Kotlin, Scala, Go, Rust, Swift
- **Interpreted**: Python, Ruby, JavaScript, TypeScript
- **Scripting**: Bash, Shell
- **Database**: SQL

### Execution modes

The executor supports an ungraded `run` with caller-supplied stdin and `judge` against a problem bundle. Both use Docker. An executor infrastructure error does not produce a candidate verdict.

---

## Problem Management

### Problem Structure

Problems are stored in `data/problems/{id}/`:

```
{id}/
├── manifest.json          # Problem metadata
├── v1/
│   ├── public/           # Test cases
│   │   ├── 01.in
│   │   ├── 01.out
│   │   └── ...
│   ├── checker/          # Optional checker script
│   │   └── checker.py
│   └── sql/              # SQL-specific files
│       ├── database.db
│       └── ...
└── uploads/               # User-uploaded files
    └── ...
```

### Manifest Format

```json
{
  "ID": "problem-id",
  "Title": "Problem Title",
  "Statement": "Problem description...",
  "Languages": ["python", "cpp"],
  "Stub": {
    "python": "def solution():\n    pass",
    "cpp": "// TODO"
  }
}
```

### Test Case Management

Test cases are stored as pairs of `.in` and `.out` files:
- `01.in`: Input for test case 1
- `01.out`: Expected output for test case 1
- `02.in`, `02.out`: Test case 2, etc.

---

## File Upload System

### Upload Process

1. **Receive File**: Multipart form data
2. **Validate**: Check file type and size
3. **Create Directory**: `data/problems/{id}/uploads/`
4. **Save File**: Write file to disk
5. **Return Metadata**: File info to client

### Supported File Types

- CSV files (`.csv`)
- JSON files (`.json`)
- Text files (`.txt`)
- Excel files (`.xlsx`, `.xls`)
- Code files (`.py`, `.js`, `.java`, etc.)
- SQL files (`.sql`)

### File Size Limits

- Maximum: 32MB per file
- Configurable via `ParseMultipartForm(32 << 20)`

---

## Error Handling

### HTTP Status Codes

- `200 OK`: Success
- `400 Bad Request`: Invalid request format
- `404 Not Found`: Resource not found
- `405 Method Not Allowed`: Wrong HTTP method
- `500 Internal Server Error`: Server error

### Error Response Format

```json
{
  "error": "Error message"
}
```

### Common Errors

- **Problem Not Found**: 404 when problem ID doesn't exist
- **Invalid JSON**: 400 when request body is malformed
- **Execution Failed**: 500 when executor fails
- **File Upload Error**: 500 when file save fails

---

## Configuration

### Environment variables

Graded execution uses the Docker sandbox. See [sandbox setup and limits](SANDBOX.md) for the runtime configuration and the [LLM provider contract](#llm-providers) for optional AI configuration.

### Server Configuration

- **Bind and port**: `CQ_BIND` (default `127.0.0.1`) and `PORT` (default `8080`). The bind is also the value the startup exposure rule checks.
- **Data directory**: `CQ_DATA_DIR` (default `./data/problems`), resolved against the working directory.
- **Static directory**: `CQ_WEB_DIR`, with auto-detection when unset. It is never the working directory; see [Static file root](#static-file-root).
- **Runtime directory**: `CQ_RUNTIME_DIR`, the directory shared with the sandbox volume. Natively it falls back to a temporary directory.
- **Executor**: `CQ_EXECUTOR`; when unset the backend looks for `./release/executor`, `./bin/executor`, and `../../src/executor/target/release/executor`.

### Path Resolution

Paths are relative to the server's working directory unless an environment variable
overrides them:

- Data: `CQ_DATA_DIR`, default `./data/problems`.
- Static: `CQ_WEB_DIR`, otherwise the first valid built frontend among `./web`, `./dist`, `../frontend/dist`, `src/frontend/dist`.
- Runtime: `CQ_RUNTIME_DIR`, otherwise a temporary directory.

---

## Security Considerations

### Access control and request limits

- **Interviewer actions**: `ratings`, `publish`, the per-session `llm` route, `llm-review`, `notes-summary`, every pool route, and problem-bank changes require `X-Interviewer-Token` when `CQ_INTERVIEWER_TOKEN` is set. Callers without it see a projected session.
- **Exposure**: the server refuses to start without a token when it is reachable from the network, judged from `CQ_PUBLISHED_ADDR` inside a container.
- **Bodies**: 4 MiB for any `/api/` JSON request, 33 MiB for `POST /api/upload`.
- **Concurrency**: `MAX_CONCURRENT_EXECUTIONS` bounds concurrent sandbox runs.

The full rules, with the boot matrix, are in [Access and Hardening](#access-and-hardening).

### File Upload Security

- **Size Limits**: 32MB maximum
- **Path Validation**: Prevents directory traversal
- **File Type Checking**: Validates file extensions
- **Isolated Execution**: Code runs in sandboxed environment

### Code Execution Security

- **Sandboxing**: Docker containers with CPU, memory, and time limits and no network.
- **File system isolation**: Read-only root filesystem and job-scoped workspace. Private verified cases are delivered through stdin, not mounted.
- **Infrastructure failures**: A sandbox that fails to launch produces no candidate verdict. A frozen interview round records a grading error without an outcome score. Practice Run and Submit return an execution error.

---

## Performance Optimization

### Caching

- Problem manifests are loaded on-demand
- No caching currently (can be added for production)

### Concurrency

- Go's HTTP server handles concurrent requests
- Each request is handled in a separate goroutine
- File operations are synchronous (can be optimized)

### Resource Management

- Temporary directories cleaned up after execution
- File handles properly closed
- Memory-efficient JSON parsing

---

## Monitoring & Logging

### Logging

All operations are logged:
- Request received
- Execution started/completed
- Errors encountered
- File operations

### Log Levels

- **Info**: Normal operations
- **Error**: Failures and exceptions
- **Debug**: Detailed execution flow (can be enabled)

---

## API Reference

### Functions

#### `main()`
Initializes HTTP server and routes.

#### `listProblems(w, r)`
Lists all problems.

#### `getProblem(w, r)`
Gets a specific problem.

#### `submit(w, r)`
Handles code submission.

#### `runCode(w, r)`
Handles quick code execution.

#### `createProblem(w, r)`
Creates a new problem.

#### `uploadFile(w, r)`
Handles file uploads.

#### `generateQuestions(w, r)`
Generates AI questions.

---

## Testing

### Manual Testing

```bash
# List problems
curl http://localhost:8080/api/problems

# Get problem
curl http://localhost:8080/api/problem/float-mean

# Submit code
curl -X POST http://localhost:8080/api/submit \
  -H "Content-Type: application/json" \
  -d '{"problemId":"float-mean","language":"python","files":{"Main.py":"print(3.0)"}}'
```

### Integration Testing

The backend can be tested with the frontend or using curl/Postman.

---

## Troubleshooting

### Common Issues

**Issue**: Problems not loading
- **Cause**: Incorrect data directory path
- **Solution**: Check path resolution, verify `data/problems/` exists

**Issue**: Code execution fails
- **Cause**: Executor not found or not executable
- **Solution**: Verify executor binary exists and is executable

**Issue**: File upload fails
- **Cause**: Directory permissions or disk space
- **Solution**: Check directory permissions, verify disk space

---

## Future Enhancements

1. **API Versioning**: `/api/v1/`, `/api/v2/`
2. **Authentication**: User accounts and API keys
3. **Rate Limiting**: Prevent abuse
4. **Caching**: Redis for problem manifests
5. **WebSockets**: Real-time execution updates
6. **GraphQL**: Alternative API interface
7. **OpenAPI Spec**: Auto-generated API documentation

---

## Conclusion

The Backend API provides a robust, scalable foundation for the CeesarCode platform, handling everything from problem management to code execution with comprehensive error handling and security measures.

