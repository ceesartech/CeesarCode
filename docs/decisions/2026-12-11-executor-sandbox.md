# 2026-12-11: Docker sandbox, single clone-and-run entrypoint

## Status

Accepted.

## Context

CeesarCode compiles and runs untrusted candidate code. Before this change it did so with
a bare `Command::new` on the host, with:

- no container, namespace, seccomp, cgroup, or chroot;
- no execution timeout (`EXECUTION_TIMEOUT_SECONDS` was parsed and never read);
- no memory or output cap;
- two divergent implementations of the same per-language runners (Rust and Go);
- a SQL "judge" that returned the query text as its own output and accepted it;
- documentation claiming Docker and Firecracker sandboxing, and an `EXECUTOR_MODE`
  variable that no code ever branched on;
- no authentication, bound to all interfaces, so the above was remote code execution
  for anyone who could reach the port.

It also could not be reproduced from a clean clone: `go.sum` and `package-lock.json`
were gitignored, and CI masked this by running `go mod tidy` and had `npm ci` with no
lockfile to consume.

## Decision

1. **Every submission runs in a throwaway Docker container.** The executor is the only
   component that talks to the Docker socket. Sandbox containers get no network, a
   read-only root filesystem, all capabilities dropped, a memory cap, a pid cap, and one
   writable volume.
2. **The timeout kills the container by name**, not just the client, so a submission
   cannot outlive its budget. Output is capped at 64 KiB and drained.
3. **One execution path.** The Go duplicate runners are deleted; `/api/run` and
   `/api/submit` both go through the executor, in `run` and `judge` modes.
4. **SQL is real.** SQLite runs inside the sandbox and stdout is compared to the expected
   output.
5. **Paths from requests are untrusted.** A single `safeJoin` refuses any result outside
   its base. The double-URL-decode in `deleteProblem` is removed.
6. **Loopback by default.** The server binds `127.0.0.1` unless `CQ_BIND` says otherwise;
   Compose publishes to `127.0.0.1` only.
7. **One entrypoint.** `make start` builds the sandbox image and starts the stack. Only
   Docker is required on the host.
8. **Lockfiles are committed.** `go.sum`, `package-lock.json`, and `Cargo.lock` are no
   longer ignored, and build artifacts are untracked.

## Consequences

- The sandbox is a container, not a microVM. A kernel escape reaches the host, so the
  deployment target should be a dedicated machine. Documented in `docs/SANDBOX.md`.
- The app container holds the Docker socket and is therefore root-equivalent on the host.
  It runs only CeesarCode code. Image and flags are fixed in source, never taken from a
  request.
- The sandbox image carries every toolchain and is multi-GB. Accepted to keep one build
  and one entrypoint.
- The three-environment (dev/gamma/prod) story collapses to one Compose stack. The
  fictional `EXECUTOR_MODE` knob is gone.
- The stack needs a Docker daemon on the host. That is the price of OS independence.

## Alternatives rejected

- **Firecracker microVMs**: stronger isolation, but needs KVM, a kernel image, and root
  networking setup, which breaks clone-and-run on a laptop.
- **Keep native execution for dev**: reintroduces an unsandboxed path and the OS-specific
  drift the executor already suffered (`/opt/homebrew/bin/python3` hardcoded).
- **gVisor**: stronger than runc and simpler than Firecracker, but an extra runtime
  dependency for a local tool. Worth revisiting if this is ever multi-tenant.
