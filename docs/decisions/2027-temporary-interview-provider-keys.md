---
id: "2027"
title: Keep temporary interview provider keys in process memory
status: accepted
paths:
  - src/backend/interview.go
  - src/backend/interview_llm_setup.go
  - src/backend/llm.go
  - src/backend/main.go
  - src/backend/pools.go
  - src/backend/security.go
  - src/frontend/src/interviewApi.js
  - src/frontend/src/components/InterviewSession.jsx
  - docker-compose.yml
  - docs/BACKEND_API.md
invariants:
  - "A temporary key may be submitted only by an authenticated interviewer over HTTPS, a declared trusted TLS proxy, or a direct loopback connection to a loopback-only deployment"
  - "Pool generation uses a submitted key for the request only; no provider key is persisted or returned"
  - "A session key is scoped to its pinned provider and model, expires after eight hours, and is removed on revoke, publish, or restart"
  - "An unavailable temporary credential cannot fall back to a server credential or record a candidate turn"
---
# 2027. Keep temporary interview provider keys in process memory

* Date: 2026-12-12
* Status: accepted

## Context

An interviewer may want to generate a pool and run a single interview using their own
provider credential rather than the server's. Candidates still need assistance during
eligible rounds, so a credential entered by an interviewer cannot live solely in their
browser. The transport and quota boundaries in the
[interview transport decision](2026-12-12-interview-transport-isolation-and-quota.md)
still apply.

## Decision

Accept a key in authenticated JSON commands, use it at fixed provider endpoints, and
never include it in persisted or response types. Hold keys for up to 1,024 concurrent
sessions in bounded server memory. Use a credential generation to reject stale results
and cancel in-flight requests on revocation, expiry or replacement. The session stores
only the allowlisted pair and nonsecret credential mode.

## Alternatives considered

- Request-only keys for the pool do not support candidate assistance without a server key.
- An encrypted database or shared credential service would add persistence and operational
  complexity to a temporary, single-instance workflow.

## Consequences

- The interviewer must re-enter the key after a restart. Session data and completed
  evidence remain available, but inference fails closed until re-entry.
- Disable request-body recording and process dumps for deployments that accept keys. If
  TLS is terminated upstream, only the trusted proxy should reach the backend.
- Before rolling back to a version without temporary-mode support, set
  `CQ_DISABLE_TEMPORARY_LLM_KEYS=1` and run the current backend's
  `--check-llm-rollback` check. The check rejects active temporary-mode sessions because
  the older process would ignore the mode and could use a server key.

## Revisit condition

Revisit if a deployment needs to distribute one interview across multiple backend
processes or needs credential continuity across restarts.
