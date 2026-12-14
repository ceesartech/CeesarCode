# Make interview feedback and practice navigation clearer

Status: approved

## Changes

1. In an interview, describe Run as execution, not grading. Identify output as stale after input or code changes. Show saved or unsaved state while editing, then render the server's frozen submission rather than the local draft. An explicit empty notes save clears persisted notes; omission retains them.
2. Render the candidate-safe published round scores and distinguish automated grading, AI feedback, and interviewer rating. Do not change the scoring policy, publish behavior, or candidate access.
3. Lead interview setup with track choice and the built-in question path. Make track and round controls keyboard accessible, move optional pairing and pool settings into a secondary area, and keep the round's start explicit. Provide Copy Session ID and warn on exit during an active round without changing the clock.
4. After the interview pass, inspect the clicked-through practice workspace. Make statements readable, distinguish editing coding from ungraded design, and retain bookmarks, the existing editor, and the architecture canvas. Add All types, Coding, and System Design to the practice library, combined with search and sort. Untyped problems stay Coding; drafts stay out of the learner view.

## Non-goals

No track expansion, provider spending or selection changes, new public data, auth or grading policy changes, session IDs in URLs, dependencies, or fixture deletion.

## Acceptance checks

- [x] Targeted tests cover run output, the frozen snapshot, published candidate rows, and omitted versus empty notes.
- [x] Component tests cover keyboard-friendly track and round controls, copy results, and the active-exit confirmation.
- [x] Practice tests cover type plus search/sort, draft exclusion, and readable, safe statements.
- [x] `make verify` passes.
- [ ] Browser smoke test: create a built-in session, cancel Back during an active round, and open coding and design problems on desktop and a narrow viewport. The final pass was blocked by the sandbox refusing Chrome's singleton socket.

## Rollback

Revert the UI changes independently. Empty-note handling is backward-compatible for requests that omit notes. No data migration or runtime deployment is required for verification.
