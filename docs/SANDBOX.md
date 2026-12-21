# Sandbox model

CeesarCode compiles and runs untrusted code. This document describes the isolation
boundary, what it does and does not protect against, and how to verify it.

## Trust boundary

```
host
 └── app container          (backend + executor + built frontend)
      ├── mounts /var/run/docker.sock   <-- trusted: can start containers
      └── starts, per submission:
           sandbox container             <-- untrusted: runs candidate code
             --network=none
             --log-driver=none
             --read-only
             --cap-drop=ALL
             --security-opt=no-new-privileges
             --memory / --memory-swap   (MAX_MEMORY_MB)
             --pids-limit=128
             --cpus=1
             tmpfs /tmp (64m)
             job-scoped runtime volume at /runtime (read-only for private cases)
             --mount .../data readonly at /data   (modeling rounds only)

           checker container            <-- trusted checker, separate run
             same flags as above
             --mount .../<subid>.checker readonly at /check
             no /runtime and no /data
```

The **app container is trusted**. It holds the Docker socket, so anything that can run
code inside it is already root-equivalent on the host. It runs only CeesarCode's own
backend and executor.

The **sandbox container is untrusted**. It has no network, no capabilities, a read-only
root filesystem, and a single writable volume containing only that submission. It never
receives the Docker socket.

This is the standard runner pattern (the same shape GitHub Actions and GitLab runners
use). It is not a microVM. A kernel exploit that escapes the container escapes to the
host, which is why the recommended deployment is a dedicated machine, not a shared one.

## What is enforced

| Control | Mechanism | Where |
| --- | --- | --- |
| No network | `--network=none` | `src/executor/src/main.rs`, `docker_argv` |
| No persisted container logs | `--log-driver=none` | same |
| Read-only root filesystem | `--read-only` + `tmpfs /tmp` | same |
| Memory cap | `--memory` and `--memory-swap` | same |
| Process cap (fork bombs) | `--pids-limit=128` | same |
| CPU cap | `--cpus=1` | same |
| No privilege escalation | `--cap-drop=ALL --security-opt=no-new-privileges` | same |
| Wall-clock timeout | Stop waiting for the attached client and force-remove the owned container within the cleanup budget | `src/executor/src/docker_lifecycle.rs`, `run_container` |
| Output flood | stdout/stderr capped at 64 KiB, rest drained | `read_capped` |
| Path escape | `submission_dir` must resolve inside the runtime volume | `validate_under_runtime` |
| Answer leakage | expected `.out` files never enter the candidate container | `stage_inputs`, `run_checker` |
| Checker isolation | the checker, expected output, and actual output live in a sibling `<subid>.checker` directory mounted read-only at `/check` into the checker container only | `sibling_dir`, `run_checker` |
| Cross-submission reads | the mount is scoped to this job via `volume-subpath`; only the exact value `CQ_SANDBOX_SCOPE=volume` widens it | `SandboxSpec`, `resolve_scope` |
| Dataset tampering | the staged dataset is a sibling `<subid>.dataset` directory mounted `readonly` at `/data`, with no writable alias | `docker_argv` |
| Concurrent limits | one container per test case, run sequentially | `judge_mode` |
| Deterministic numerics | `OMP`/`OPENBLAS`/`MKL`/`NUMEXPR` pinned to 1, `PYTHONHASHSEED=0` | `docker_argv` |

On timeout, the executor stops the Docker client and asks the daemon to force-remove the sandbox. `EXECUTION_TIMEOUT_SECONDS` and `MAX_MEMORY_MB` are read by the backend and passed in the job.

## Mount scope

The runtime volume is shared by every submission, so what gets mounted matters as much as
the container flags.

`CQ_SANDBOX_SCOPE` has two recognised values:

| Value | Effect |
| --- | --- |
| `job` (default) | `--mount type=volume,source=<volume>,target=/runtime,volume-subpath=<subid>` so the container sees only this submission. |
| `volume` | `-v <volume>:/runtime`, the whole volume, which restores cross-submission reads. |

Only the exact string `volume` widens the mount. Any other value, including `VOLUME`,
`vol`, and an empty string, logs `unrecognised CQ_SANDBOX_SCOPE` and behaves as `job`, so
a typo cannot silently remove the isolation. `volume` exists only for container engines
without volume subpath support.

## Checker isolation

A metric or benchmark round is graded by the problem's trusted checker, which reads the
private expected output. It never runs next to the candidate:

1. The executor copies `<bundle>/checker/checker.py` into a fresh sibling directory,
   `<runtime>/<subid>.checker`, created with `create_dir` so a leftover directory is an
   error rather than a stale reuse.
2. After the candidate container exits, it writes `expected.out` and `actual.out` into
   that same directory.
3. It starts a second container whose only volume mount is
   `type=volume,source=<volume>,target=/check,volume-subpath=<subid>.checker,readonly`,
   with working directory `/check` and no `/runtime` and no `/data`.
4. The directory is removed when the job ends.

Because the sibling directory is outside the submission directory and is never mounted
into the candidate container, a submission cannot read the expected output, cannot
replace `checker.py`, and cannot pre-plant a file the checker would trust.

A checker that crashes, times out, or prints something other than JSON is reported as an
infrastructure error (`status: "IE"`, verdict `Error`), not as a wrong answer, so a broken
fixture does not silently become a failed candidate.

## Resource profiles

Limits are selected by a server-owned profile name, never by request input. An unknown
name falls back to `standard` rather than failing open to an unbounded container.

| Profile | Timeout | Memory | CPUs | PIDs | Image |
| --- | ---: | ---: | ---: | ---: | --- |
| `standard` | `EXECUTION_TIMEOUT_SECONDS` (10) | `MAX_MEMORY_MB` (256) | 1 | 128 | `ceesarcode/sandbox:latest` |
| `modeling` | 60s | 2048 MB | 2 | 256 | `ceesarcode/sandbox-ml:latest` |
| `benchmark` | 15s | 512 MB | 1 | 128 | `ceesarcode/sandbox:latest` |

Interview round templates select a profile with `sandboxProfile`. `just sandbox-ml`
builds the ML image, which layers the pinned scientific Python stack on the base image.

## Local memory sizing

For one local practice or interview session, start with **4 GiB allocated to Docker Desktop** and **8 GiB of host RAM**. For a modeling round or a scientific image build, start with **6 to 8 GiB for Docker** and prefer **16 GiB of host RAM**. These are planning estimates, not measured minimums. Cold builds and other running containers may need more. The browser, including the optional Pyodide notebook, uses host memory outside Docker. The application's AI providers run inference remotely.

The current Compose defaults cap a single standard sandbox at **256 MiB**, a benchmark sandbox at **512 MiB**, and a modeling sandbox at **2 GiB**. These are limits, not reservations or estimates of idle app usage. A job runs cases sequentially. The app defaults to **10 concurrent executions**; if all ten hit their caps at once, the sandboxes alone can use **2.5 GiB** for standard, **5 GiB** for benchmark, or **20 GiB** for modeling. Allow extra memory for the app, Docker, and builds. On a shared or memory-constrained Docker host, set `MAX_CONCURRENT_EXECUTIONS` in the `app` service environment using a Compose override; the base Compose file does not pass through a host-side assignment of that variable.

To measure your setup, run `docker stats --no-stream` with CeesarCode idle, then run `docker stats` in a second terminal while submitting a representative solution. Watch the app and the short-lived `cq-` sandbox containers. Docker Desktop's memory allocation is separate from container usage, and these snapshots can miss brief peaks.

## Evaluators

How a submission is compared to expected output is chosen by the `evaluator` field:

| Evaluator | Behaviour |
| --- | --- |
| `exact` | Trimmed string equality. |
| `numeric` | Every token must parse as a float and match within `1e-4` relative or absolute. A different token count is a failure, and a non-finite value (`nan`, `inf`) never matches, so a submission cannot pass by printing `nan`. |
| `metric` | Runs the problem's trusted checker after the submission exits and reads its JSON verdict. |
| `benchmark` | Same checker protocol, used for latency and memory bands. |

The checker lives at `<bundle>/checker/checker.py` and is invoked as
`python3 /check/checker.py --expected /check/expected.out --actual /check/actual.out`,
printing `{"ok": bool, "score": float, "message": str, "flags": [str]}`. It runs in its
own short-lived container because it reads the private expected output; see
[Checker isolation](#checker-isolation).

## Datasets

A modeling round may set `datasetDir`. The executor copies that tree into a sibling
directory, `<runtime>/<subid>.dataset`, and mounts it read-only:

```
--mount type=volume,source=<volume>,target=/data,volume-subpath=<subid>.dataset,readonly
```

Two things follow from that layout. The candidate can read the dataset at `/data` and
cannot write to it, and there is no writable alias for it under the submission directory,
so the older `/runtime/dataset` path no longer exists. The copy is per job, so a tampered
copy has no effect on grading: the private holdout is staged fresh for each judge run.
The directory is removed when the job ends.

## Container logging

Every sandbox and checker container runs with `--log-driver=none`. Without it the daemon
keeps stdout and stderr per container, and a submission that floods output would grow the
daemon's log store without bound, outside the 64 KiB cap the executor applies to what it
reads. The executor still reads both streams itself, so a judged round keeps the output
it needs while the daemon keeps nothing.

## Whole-job deadline

Judging starts one container per test case, so a per-case timeout alone cannot bound a
job. The backend sends `deadline_seconds` with every job, and the executor enforces it.
For judging, the backend sizes it to the fixture (every case's full limit plus container
overhead, between `JUDGE_DEADLINE_SECONDS` and `JUDGE_DEADLINE_MAX_SECONDS`, 300 and 1800
by default), so a correct solution is not cut short by a long suite. A run gets its
timeout plus 15 seconds.

1. the clock starts when the job starts, and 5 seconds (`DEADLINE_CLEANUP_MARGIN`) are
   held back so container removal finishes inside the budget;
2. each case's container timeout is the smaller of its own limit and what remains of the
   budget after the margin (`case_timeout`);
3. when too little remains to start a case, no further containers start: every remaining
   case is reported as `IE` with the message `Job deadline exceeded; test case not run`,
   and the verdict is `Error`. Cases that did run are cleaned up as usual;
4. a case confirmed running by Docker before and at its own cutoff can be classified as a real time limit (`TLE`, `Rejected`). A case killed early because the whole-job budget shortened its limit is `IE` (`timed_out_outcome`). An ambiguous launch or attach timeout is also an infrastructure error.

Cases cut short by the budget say nothing about the candidate's code, so they are
infrastructure errors: the backend flags the round for an interviewer instead of scoring
them.

The overall verdict only ever gets worse, in the order `Accepted`, `Rejected`,
`Time Limit Exceeded`, `Error` (`worse_verdict`). An infrastructure `Error`, such as a
missing expected output, is therefore never replaced by a later time limit or wrong
answer, and the backend refuses to score any result containing an `IE` case.

### Sandbox lifecycle and grades

The Docker client's exit code alone is not a candidate result. The executor uses a private container-ID file outside the sandbox mounts and checks the daemon's state. To grade a completed process, the container must have started and finished without a daemon error, and its exit code must match the attached client. A confirmed exit such as 125, 126, or 127 is a normal candidate runtime error. Missing or contradictory state, an unstarted container, or failed cleanup leaves the attempt unscored. A checker must also exit successfully and return complete output before its verdict is used.

The executor explicitly removes the owned container and its anonymous volumes after inspection, using a shared finalization budget. It never removes a container based only on a name if the ID was not recorded. If the executor dies or the daemon is unavailable, check the app logs for the recorded attempt name or container ID, verify ownership, and reconcile any leftover on the Docker host. Do not prune unrelated workloads or delete the named runtime volume.

A job JSON without `deadline_seconds`, or with `0`, has no whole-job deadline. The
backend's process watchdog fires 30 seconds after the deadline, and only matters if the
Docker client itself wedges.

## Answer leakage

Expected outputs stay in the executor process. Only `.in` inputs (and, for SQL, the
schema or a prebuilt database) are staged into the submission directory. A submission
that could read `01.out` would simply print it.

## SQL

SQL problems run against a real SQLite database inside the sandbox:

1. The executor stages either `schema.sql` (applied first) or a prebuilt `.db` as
   `db.sqlite` into the submission directory.
2. It runs `sqlite3 -batch db.sqlite < Main.sql`.
3. stdout is compared to the expected `.out`.

SQL problems may keep their fixtures under `v1/public` or `v1/sql/public`; the executor
accepts both.

## Verifying it

```bash
just verify-sandbox     # every language toolchain present in the sandbox image
just verify-ml          # the scientific Python stack in the ML image
just test               # executor and backend unit tests
```

Unit tests cover the argv construction (so a flag cannot silently disappear), path
escape rejection, output truncation, container-name sanitization, the SQL fixture
layout, numeric tolerance including non-finite rejection, job-scoped mounts, the
read-only dataset mount with no writable alias, the checker-only `/check` mount, the
`CQ_SANDBOX_SCOPE` value handling, and BLAS thread pinning. They do not start a
container, so they pass without a Docker daemon.

`just verify` also exercises the lifecycle with a fake Docker client, including a missing or unstarted container, inconsistent state, confirmed reserved-code exits, bounded timeouts, and checker failures. For a live happy-path check on a running daemon, follow [local practice setup](LOCAL_PRACTICE_SETUP.md). Use an isolated local stack for any launch-failure smoke test, not an active interview or a shared daemon.

## Known limits

- The sandbox is a container, not a microVM. Use a dedicated host.
- The app container holds the Docker socket. Do not add endpoints that let a request
  influence which image or flags are used; the image and flags are fixed in code.
- Language toolchains share one image, so the image is large (multi-GB). This is the
  deliberate trade for a single clone-and-run build.
- `CQ_SANDBOX_SCOPE=volume` restores the older whole-volume mount for Docker versions
  without `volume-subpath`. It also restores cross-submission reads, so the backend
  refuses to start with it while `CQ_INTERVIEWER_TOKEN` is set; only local practice mode
  may use it. Only that exact value does it; any other value behaves as `job`. See
  [the decision record](decisions/2026-12-12-interview-transport-isolation-and-quota.md).
- The ML image is optional and adds several GB. Only rounds with `sandboxProfile:
  "modeling"` need it; building it is not required to run practice mode.
