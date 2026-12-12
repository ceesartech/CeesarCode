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
             --read-only
             --cap-drop=ALL
             --security-opt=no-new-privileges
             --memory / --memory-swap   (MAX_MEMORY_MB)
             --pids-limit=128
             --cpus=1
             tmpfs /tmp (64m)
             -v ceesarcode-runtime:/runtime   (the only writable path)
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
| No network | `--network=none` | `executor/src/main.rs` `docker_argv` |
| Read-only root filesystem | `--read-only` + `tmpfs /tmp` | same |
| Memory cap | `--memory` and `--memory-swap` | same |
| Process cap (fork bombs) | `--pids-limit=128` | same |
| CPU cap | `--cpus=1` | same |
| No privilege escalation | `--cap-drop=ALL --security-opt=no-new-privileges` | same |
| Wall-clock timeout | watchdog kills the container by name | `run_container` |
| Output flood | stdout/stderr capped at 64 KiB, rest drained | `read_capped` |
| Path escape | `submission_dir` must resolve inside the runtime volume | `validate_under_runtime` |
| Answer leakage | expected `.out` files never enter the sandbox | `stage_inputs` |
| Concurrent limits | one container per test case, sequential | `judge_mode` |

The timeout is enforced by killing the **container**, not just the Docker client, so a
submission cannot outlive its budget. `EXECUTION_TIMEOUT_SECONDS` and `MAX_MEMORY_MB`
are read by the backend and passed in the job.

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
make verify-sandbox     # every language toolchain present in the sandbox image
make test               # executor and backend unit tests
```

Unit tests cover the argv construction (so a flag cannot silently disappear), path
escape rejection, output truncation, container-name sanitization, and the SQL fixture
layout. They do not start a container, so they pass without a Docker daemon.

An end-to-end check requires a running Docker daemon:

```bash
make start
# submit a program that loops forever, then confirm it is killed:
curl -s localhost:8080/api/run -d '{"language":"python","files":{"Main.py":"while True: pass"}}'
# expect a time-limit response within EXECUTION_TIMEOUT_SECONDS, not a hang
```

## Known limits

- The sandbox is a container, not a microVM. Use a dedicated host.
- The app container holds the Docker socket. Do not add endpoints that let a request
  influence which image or flags are used; the image and flags are fixed in code.
- Language toolchains share one image, so the image is large (multi-GB). This is the
  deliberate trade for a single clone-and-run build.
