---
id: "2026-12-12-interview-transport-isolation-and-quota"
title: Interviewer token transport, sandbox isolation for real interviews, and an LLM reserve
status: accepted
paths:
  - src/backend/security.go
  - src/backend/llm.go
  - src/backend/main.go
  - docker-compose.yml
  - docs/BACKEND_API.md
invariants:
  - "A network-reachable server with CQ_INTERVIEWER_TOKEN set refuses to start unless CQ_TLS_CERT and CQ_TLS_KEY are set or CQ_BEHIND_TLS_PROXY=1"
  - "Startup refuses CQ_SANDBOX_SCOPE=volume whenever CQ_INTERVIEWER_TOKEN is set"
  - "Candidate assistant calls use at most candidateBudget(LLM_MAX_CALLS_PER_MINUTE), which is 75 percent rounded down and at least one"
  - "A throttled assistant call returns 429 and records no transcript turn"
---
# Interviewer token transport, sandbox isolation for real interviews, and an LLM reserve

* Date: 2026-12-12
* Status: accepted

## Context

A security review of the interview redesign found three gaps that configuration alone
allowed:

1. The interviewer token is a bearer credential sent in `X-Interviewer-Token`. A server
   reachable from the network served it over plain HTTP, so anyone on the path could copy
   and replay it, then rate, publish, and read every question pool.
2. `CQ_SANDBOX_SCOPE=volume` mounts the whole runtime volume into each sandbox. One
   candidate's container can then read another job's staged private inputs and checker
   expected outputs. It exists for container engines without volume subpath support.
3. The candidate's assistant shares the per-minute LLM budget with interviewer reviews,
   summaries, and pool generation. A busy candidate could starve the reviewer, and
   throttled calls were still recorded in the transcript.

## Decision

1. **A reachable server needs a TLS signal.** When the server is reachable from the
   network (judged from `CQ_BIND`, or from `CQ_PUBLISHED_ADDR` inside a container) and a
   token is set, startup refuses unless either `CQ_TLS_CERT` and `CQ_TLS_KEY` are set, in
   which case the backend serves HTTPS itself, or `CQ_BEHIND_TLS_PROXY=1` declares that a
   trusted proxy terminates TLS and is the only client that can reach the port. Loopback
   binds and loopback-published containers are unchanged.
2. **No shared sandbox volume for real interviews.** Startup refuses
   `CQ_SANDBOX_SCOPE=volume` whenever a token is set. Local practice mode, a single person
   on their own machine, may still use the fallback.
3. **A 25 percent reserve for interviewers.** Assistant calls may use at most 75 percent of
   `LLM_MAX_CALLS_PER_MINUTE`, rounded down so the reserve exists even at small budgets,
   but never fewer than one call so the assistant works with a budget of one. Reviews,
   summaries, and pool generation may use the whole budget. A throttled assistant call
   returns `429` and records nothing.

## Alternatives considered

* Warn about plain HTTP and document a proxy, refusing nothing: rejected, because a
  warning in a log does not stop a token from being sniffed.
* Require built-in TLS with no proxy opt-out: rejected, because most deployments
  terminate TLS at a proxy or load balancer, and forcing certificates into the app would
  push operators to disable the token instead.
* Remove the volume fallback entirely: rejected, because practice on an older engine is a
  legitimate single-user use with nothing to isolate.
* One shared LLM budget with only a 429: rejected, because it still lets a candidate
  exhaust the minute before an interviewer can review.
* A configurable reserve: deferred. A fixed share keeps configuration small; a variable
  can be added if operators need a different split.

## Consequences

* Exposing the app beyond loopback now takes a token plus a TLS decision. The refusal
  message names both ways out.
* `CQ_BEHIND_TLS_PROXY=1` is a trust declaration the server cannot verify. If the port is
  also reachable directly, the token can still leak; the docs say the proxy must be the
  only client.
* Real interviews need a container engine with volume subpath support.
* Candidates can see a `429` from the assistant at peak load, with a clear message.

## Revisit condition

Reopen if operators report a need for a different reserve split, or if a deployment
target cannot provide volume subpaths and still needs multi-candidate interviews, in
which case per-job volumes would replace the fallback rather than relaxing the refusal.
