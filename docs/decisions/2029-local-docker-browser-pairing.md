---
id: "2029"
title: Pair local Docker interviewers over HTTPS
status: accepted
paths:
  - Makefile
  - docker-compose.yml
  - docker-compose.local-https.yml
  - src/backend/local_pairing.go
  - src/backend/security.go
  - src/backend/interview_llm_setup.go
  - src/frontend/src/interviewApi.js
invariants:
  - "Host control, not localhost reachability or first arrival, authorizes issuance of a short-lived pairing code"
  - "Pairing and browser credential submission require true, trusted HTTPS"
  - "Local pairing preserves job-scoped sandbox isolation and never passes its control channel or secrets to candidate containers"
  - "No provider key or interviewer credential is passed as a Make argument or persisted in browser storage"
---
# Pair local Docker interviewers over HTTPS

## Context

Compose provides the sandbox runtime required for fixture grading. Its default HTTP loopback publication does not make the app container's connection direct loopback, so the app correctly rejects browser-submitted temporary keys. The operator wants one Compose-based app and prefers entering keys in the browser over passing credentials to Make.

## Decision

Use trusted localhost HTTPS and a one-time code issued through a host-controlled channel. Exchange it for a short-lived interviewer cookie. Make this the default `make start` path after the operator confirms browser pairing, provider-key entry, and a fixture-backed verdict together in Docker. Keep `make start-practice` for keyless HTTP and preserve the manually managed HTTPS and token flow.

## Alternatives considered

- A Make argument or an environment variable as the ordinary user path is less convenient and risks secret exposure through history or process inspection.
- Trusting the first browser to arrive on localhost would grant interviewer privileges without proving control of the Docker host.
- Allowing keys over plain HTTP from a Docker peer would weaken the existing transport policy.

## Consequences

Local certificate trust must be established explicitly once. The host terminal must be present for initial pairing and re-pairing, but it does not handle provider keys. Both startup commands use the same Compose project and stored interview data. See the [local setup runbook](../LOCAL_INTERVIEW_SETUP.md).
