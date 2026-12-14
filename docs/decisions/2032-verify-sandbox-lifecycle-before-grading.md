---
id: 2032
title: Verify sandbox lifecycle before grading
status: accepted
paths:
  - src/executor/src/docker_lifecycle.rs
  - src/executor/src/main.rs
  - docs/SANDBOX.md
invariants:
  - Never assign a candidate verdict from the Docker client exit status alone.
  - Inspect and remove only the daemon container ID recorded for this attempt outside the sandbox mounts.
  - Treat uncertain lifecycle or a failed trusted checker as unscored infrastructure failure.
---

# Verify sandbox lifecycle before grading

## Context

An attached `docker run` can fail before candidate code starts. Its exit codes overlap with valid program exit codes. The previous auto-removal policy discarded the daemon state before it could settle that ambiguity.

## Decision

Keep `docker run -i` and the existing isolation flags. Retain the container long enough to confirm its lifecycle by daemon ID, then explicitly remove it within the finalization budget. Verify both the attached status and the daemon's recorded exit before interpreting output. A candidate timeout needs daemon evidence of a running container before and at the cutoff. The Go API and scoring contract are unchanged: an executor infrastructure failure leaves the round unscored.

This supersedes the kill-by-name cleanup portion of [the original sandbox decision](2026-12-11-executor-sandbox.md), not its isolation model.

## Alternatives considered

- Interpret only exit codes 125, 126, and 127 as infrastructure failure. This misclassifies programs that exit with one of those codes and cannot confirm that other results came from candidate execution.
- Split container creation and attached start. This still needs state verification and changes the stdin attachment path. Retaining the current streaming behavior is simpler.

## Consequences

Successful attempts incur an inspect and explicit removal. Daemon outages or process termination can leave an owned container for reconciliation; [the sandbox guide](../SANDBOX.md#sandbox-lifecycle-and-grades) describes how to identify it. No schema or image migration is needed. If rolling back the executor, finish active sessions first and avoid scored grading on builds that still assign candidate runtime errors to launch failures.
