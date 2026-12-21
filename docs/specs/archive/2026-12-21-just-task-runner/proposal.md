# Replace Make with Just

Status: done

## Requirements

1. Replace the root Makefile with a justfile. Keep the command names with the new `just` prefix and list recipes when no command is supplied. No Make shim.
2. Preserve Docker startup behavior: practice checks the Engine before building, clears deployment and credential settings, uses only base Compose, and waits for health. Interviews still use the HTTPS overlay and require a terminal to issue pairing codes.
3. Keep the offline format, lint, compile, test, and frontend build gate under `just verify`. Update current operating instructions and document the distinction between sandbox limits and host memory estimates.

## Non-goals

Docker image or service behavior changes, a CI overhaul, altering sandbox limits or execution slots, and a measured minimum Docker Desktop allocation.

## Acceptance checks

- [x] `just` lists the existing recipe names and aliases, and the root Makefile is absent.
- [x] `node --test scripts/start-practice.test.mjs` passed all six simulated startup, TLS path, and terminal checks without contacting Docker.
- [x] `just verify` exited 0; the README's local memory sizing link matches the heading in the sandbox guide.

## Risk and rollback

Existing callers must change `make <command>` to `just <command>`. The practice preflight is a separate fail-closed step inside startup; it must not be possible to skip it with dependency flags. Reverting the task runner and its docs is sufficient to roll back. Neither version requires a data migration.
