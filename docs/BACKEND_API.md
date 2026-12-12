# Backend API - Comprehensive Documentation

## Overview

The CeesarCode backend is a Go-based REST API server that handles problem management, code execution, file uploads, and AI question generation. It serves as the central hub connecting the frontend UI with the code executor and file system.

## Table of Contents

- [Architecture](#architecture)
- [API Endpoints](#api-endpoints)
- [Interview Mode](#interview-mode)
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
Submits code for evaluation against all test cases.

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
read and write, and there is no authentication, tenancy, or candidate-to-operator split.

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
| `POST` | `/api/v1/interviews/{id}/rounds/{rid}/finish` | Freezes the latest draft, archives it, and judges it. |
| `POST` | `/api/v1/interviews/{id}/rounds/{rid}/assistant/messages` | Sends one message to the instrumented assistant and records both turns. |
| `POST` | `/api/v1/interviews/{id}/rounds/{rid}/assistant/decisions` | Records an `applied` or `rejected` decision on one assistant turn. |
| `POST` | `/api/v1/interviews/{id}/ratings` | Records the interviewer's 0-4 dimensions for one round. |
| `GET` | `/api/v1/interviews/{id}/report` | Builds the weighted report from stored evidence. |
| `POST` | `/api/v1/interviews/{id}/publish` | Marks the session published and returns the report. |

`GET /api/v1/interviews/tracks` returns `{"tracks": [{id, title, description,
totalMinutes, rounds: [{id, title, primitive, durationMinutes, weight, aiPolicy,
language}]}]}`, with tracks sorted by id. Round `statement`, `rubric`, `problemId`,
`privateFixture`, and `evaluator` are only revealed once a session exists.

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

**Request**: the same draft payload as `draft`. The draft is applied and saved before the
sandbox runs; a request that is rejected with `400` saves nothing.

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
stdout is the candidate's own output, never the expected output. `run` stages inputs from
`data/problems/{problemId}/v1` when the round sets `problemId` and that directory exists,
and otherwise from the round's private fixture; in both cases only `.in` inputs are
staged, so expected `.out` files never enter the sandbox.

#### `POST /api/v1/interviews/{id}/rounds/{rid}/finish`

**Request**: the same draft payload as `draft`, or `{}` to freeze what is already saved.

**Response**: `{"session": <session>, "round": <round>}` with the round frozen:
```json
{
  "status": "frozen",
  "frozenAt": "2025-03-11T09:34:58Z",
  "artifactHash": "9f2c1b7a4d05c8e61a7f4b3d2c9e0a85b6d1f7c3e2a9b4d8c5e6f7a1b2c3d4e5",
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
  "remainingSeconds": 0
}
```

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
| `verdict` | `InterviewVerdict` | Redacted judge result, absent until judged. | server |
| `rating` | `InterviewRating` | Interviewer evidence, absent until rated. | server |
| `outcome` | float64 | Pass fraction from the judge, set when the round is frozen. | server |
| `integrityFlags` | `[]string` | Server-recorded anomalies, for example `judge-error`. | server |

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

1. `start` stamps `startedAt` and `deadline` on the first call only. A repeat `start` on an
   active round returns the session unchanged and never moves the deadline.
2. `remainingSeconds` is recomputed from the stored `deadline` on every read, clamped at
   0. Only an `active` round with a deadline reports a positive value; `pending` and
   `frozen` rounds report 0. A reload or a server restart cannot reset the clock.
3. The deadline is not self-enforcing. A round past its deadline stays `active` with
   `remainingSeconds: 0` until `finish` is called, and neither `draft` nor `run` checks the
   deadline. Enforcement is the operator's job.
4. `finish` is idempotent. The first call applies the request draft, freezes the round,
   archives the files and `notes.md` under `sessions/{id}/rounds/{rid}/artifact/`, sets
   `artifactHash`, judges the frozen artifact, and returns. A second call returns `200`
   with the same `artifactHash` and `frozenAt` and does not judge again.
5. `finish` after the deadline still freezes the last saved draft, because there is no
   deadline check on the path. What gets frozen is the stored draft plus anything in the
   finish body.
6. A frozen round rejects further `draft` calls with `409` and further `start` calls with
   `409`.
7. `publish` is idempotent: `status` and `publishedAt` are written once, and every call
   returns the report.
8. Every session handler holds one global mutex, so a `finish` racing the deadline cannot
   produce two artifacts.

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
  verdict absent, so the round stays pending instead of scoring 0.
- `total` is `sum(roundScore * weight) / sum(weight)` over complete rounds only.

### Error Codes

Errors always use the shared body shape:

```json
{ "error": "message" }
```

| Status | Condition | Example body |
| --- | --- | --- |
| `400` | Body is not valid JSON, or exceeds 64 KiB (16 MiB for round commands). | `{"error": "bad request: unexpected EOF"}` |
| `400` | Track id does not exist. | `{"error": "unknown track: astronaut"}` |
| `400` | Draft file name is not a base name (path traversal). | `{"error": "invalid file name: ../escape.py"}` |
| `400` | More than 16 draft files, or one file over 1 MiB. | `{"error": "too many files"}` |
| `400` | `run` on a round whose `primitive` is neither `code` nor `modeling`. | `{"error": "this round has no executable step"}` |
| `400` | `run` with no files, or with no resolvable bundle. | `{"error": "no files to run"}` |
| `400` | Rating dimension is unknown or outside 0 to 4. | `{"error": "dimension out of range (0-4): reasoning"}` |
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
| `CQ_SANDBOX_SCOPE` | Executor (`src/executor/src/main.rs`) | `job` | `job` mounts only the current submission directory at `/runtime` through a volume subpath. `volume` (or any other value) mounts the whole runtime volume at `/runtime`. |

`CQ_SANDBOX_SCOPE=volume` is a fallback for engines without volume subpath support. It
mounts the entire runtime volume, so a submission can read every other submission
directory that exists on the volume at that moment, and cross-submission isolation is
lost. Keep the default `job` for interview use.

### LLM Providers

The AI features share one allowlisted provider and model. Keys come from the environment
only; no response ever contains any part of a key.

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
| `GET` | `/api/v1/llm/config` | Allowlist, current default, and a per-provider `configured` boolean. |
| `POST` | `/api/v1/interviews/{id}/llm` | Per-session provider and model override. Both must be allowlisted. |

### Question Pools

A pool is a stored set of generated questions. Creating a session with `poolId` draws a
distinct question for every round that is **not** judged against fixtures. Executable
rounds keep their fixture-backed statement, because a generated question has no test
cases, and drawing one would create a round that can never be scored.

| Method | Path | Purpose |
| --- | --- | --- |
| `GET` | `/api/v1/interviews/pools` | List pools: id, label, count, generation time, provider and model. |
| `POST` | `/api/v1/interviews/pools` | Generate a pool from `company`, `role`, `level`, `count` (max 20), plus optional `interviewType`, `questionType`, `jobSummary`. Returns `201` with the pool. |
| `GET` | `/api/v1/interviews/pools/{id}` | Read one pool with its questions. |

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

### Execution Modes

- **Docker Mode**: Runs code in Docker containers (default)
- **Firecracker Mode**: Runs code in microVMs (production)
- **Stub Mode**: Demo mode without sandboxing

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

### Environment Variables

```bash
# Executor mode
EXECUTOR_MODE=docker|firecracker|stub

# AI API keys
GEMINI_API_KEY=your_key
OPENAI_API_KEY=your_key
ANTHROPIC_API_KEY=your_key

# Firecracker (if using)
FC_KERNEL=/path/to/vmlinux
FC_ROOTFS=/path/to/rootfs.ext4
```

### Server Configuration

- **Port**: 8080 (hardcoded, can be made configurable)
- **Data Directory**: `../../dist/data/problems` (relative to binary)
- **Static Directory**: `./` (current directory)

### Path Resolution

The backend uses relative paths that resolve based on execution location:
- Development: `src/backend/main.go` → `../../dist/data/problems`
- Production: `dist/server` → `./data/problems`

---

## Security Considerations

### File Upload Security

- **Size Limits**: 32MB maximum
- **Path Validation**: Prevents directory traversal
- **File Type Checking**: Validates file extensions
- **Isolated Execution**: Code runs in sandboxed environment

### Code Execution Security

- **Sandboxing**: Docker containers or Firecracker VMs
- **Resource Limits**: CPU, memory, and time limits
- **Network Isolation**: No network access in sandbox
- **File System Isolation**: Read-only problem files, write-only workspace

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

