# Set up local Docker interviews in the browser

Status: implemented

## Problem

The original `make start` created the shared sandbox runtime, but its HTTP browser endpoint could not accept temporary provider keys through Docker. The Go-only loopback shortcut allows LLM calls but does not provide fixture grading. Local users need both in one app without putting provider keys or an interviewer token in the start command.

## Requirements

1. `make start` provisions the existing app and sandbox together and presents a fixed, loopback-only HTTPS origin. Use a localhost certificate with explicit one-time browser or operating-system trust setup. Never silently modify trust or tell a user to bypass a certificate warning. Store private TLS material outside the repo with restricted permissions; mount only the active HTTPS certificate and leaf key read-only. Keep the CA signing key outside the container. Use HTTPS health checks with hostname and certificate verification.
2. A local host operator can run a separate Make target with no secret arguments to mint a random one-time setup code. The target calls a control channel available only from the trusted app container, not through an HTTP route. Show the code only on the operator's terminal. Do not put it in URLs, command arguments, environment variables, files, or logs. Replace old codes when issuing a new one. A code expires after five minutes, has a bounded number of guesses, and is consumed atomically on first use.
3. The browser submits the code at that exact HTTPS origin. Successful pairing creates a short-lived, revocable interviewer session through a `Secure`, `HttpOnly`, `SameSite=Strict` cookie with no domain attribute. State-changing requests must also pass exact-origin checks. Neither a first visitor nor an unauthenticated localhost request can mint a code, acquire interviewer privileges, spend provider credit, or read private pools. Never treat a plain HTTP Docker bridge connection as browser loopback.
4. After pairing, reuse the masked provider key field. A temporary key stays in browser memory before submission and in backend memory only for its authorized request or interview session. Do not persist either key or pairing secret to browser storage. Keep existing expiry, provider/model pinning and revocation semantics. Signing out or restarting unpairs the browser; the operator can issue a fresh code without changing interview data.
5. Keep existing manually managed HTTPS and token deployments supported. Keep an explicit keyless practice path for users who need only grading. Require the same job-scoped runtime isolation as token-protected interviews; reject a whole-runtime sandbox mount. Do not mount the control socket, TLS or credentials into the candidate sandbox. The same Compose deployment must support all tracks; explain image size and make the optional ML sandbox build discoverable from the local setup rather than failing a modeling round without guidance.

## Non-goals

1. No public signup, hosted identity service, secret-bearing Make arguments, or implicit trust of forwarded HTTP headers. Local pairing does not enable remote interviewer administration.
2. No change to fixture grading, sandbox capabilities, existing stored questions, or model selection.

## Acceptance checks

- [ ] On a clean checkout with Docker running, `make start` brings up the app and shared sandbox and prints the localhost HTTPS URL plus one-time trust instructions. Verify container health and browser navigation with a trusted certificate, without insecure flags.
- [ ] The host mints a code; the browser pairs, temporarily uses a synthetic provider credential, and grades a fixture-backed round in the same instance. No credential or setup code appears in command arguments, logs, HTTP URLs, storage, or sandbox mounts.
- [ ] Auth tests cover a first visitor, wrong origin, bad code, replay or racing claims, expiry, code replacement, sign-out, restart, and plain HTTP. Manual HTTPS/token flows and the keyless grading path remain supported.
- [ ] `make verify` passes. A real Compose/browser smoke test covers setup, health, authentication, provider-key entry, and a sandbox verdict. No default cutover until it passes.

## Affected components

`Makefile`, Docker Compose health checks and mounts, Go TLS and interview authentication, the browser's interviewer access panel, and the local operator runbook. The app container remains trusted; candidate containers retain the existing boundary.

## Rollout and rollback

The operator confirmed browser pairing, provider-key entry, and a fixture-backed grading verdict in the same opt-in Docker instance. `make start` now delegates to that same local HTTPS target. Use `make start-practice` to return to the base HTTP configuration without deleting interview data. The manually managed TLS path remains available. Remove trust for the local CA if it is no longer needed.
