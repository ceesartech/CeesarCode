# Choose an interview model and use a temporary provider key

Status: proposed

## Problem

Question pool generation uses the server's default provider and model. The interviewer cannot choose the session pair until after creating the interview and cannot enter a provider API key on the pool form.

## Requirements

1. Show a provider and model picker before pool generation and session creation. Validate pairs against the server allowlist. A session drawn from a pool uses the pool's recorded pair unless the pool predates that metadata. Do not silently switch pairs when the selection becomes unavailable. The assistant, LLM review and notes summary use the session pair.
2. Add a masked, optional LLM provider API key input separate from the interviewer token. Blank uses server configuration. Accept a supplied key only from an authenticated interviewer on the existing secure deployment or loopback boundary. Send it only in a same-origin request body that does not follow redirects. Do not persist it in browser storage, session files, pool files, reports, events or logs, or return it in a response. Use fixed provider endpoints. Workers AI continues to use the operator-configured account ID.
3. A key submitted for generation lasts only for that request. The interviewer can reuse the typed key when creating one session. The server holds the session key in bounded process memory until publication, explicit revocation, restart or eight hours after attachment, whichever comes first. Clear the setup field on successful session creation or when leaving setup or changing provider. Persist only the nonsecret pair and credential mode. On expiry or restart, the interviewer can re-enter a key for that pair. A missing or revoked key must not fall back to a server credential or leave an assistant turn. A response from an expired or replaced key cannot overwrite current evidence.
4. Existing server-configured and no-key practice flows stay usable. The candidate cannot attach or inspect keys. Credential use does not bypass interviewer authorization, the candidate assist window, rate limits or request deduplication. Human ratings and notes remain separate from LLM feedback.

## Non-goals

1. No credential vault, provider account management, model catalog expansion or new infrastructure.
2. No generated fixture-based programming tasks. The existing ML Engineering and Quant fixtures keep their reproducible tests.
3. No durable provider key or shared key cache across backend processes.

## Acceptance checks

- [x] `make verify` and `go test -race ./...` (from `src/backend`) pass. The gate includes the Rust suite and frontend API tests; the Go race run reported `ok ceesarcode`.
- [x] Backend tests prove the same selected pair reaches pool generation, candidate assistant, LLM review and notes summary, and unsupported or conflicting pairs are rejected before inference. See `TestPoolGenerationRequestOnlyTempKeyAndScrubbing`, `TestSessionPinningPoolConflictAndLegacyCompat` and `TestSessionTempKeyWorkflowsRotateRevokeRestartPublishAndStale`.
- [x] Backend tests cover key echoes, persistence and the authentication and transport boundaries. A synthetic-key localhost router smoke also verified that the key was absent from session files and candidate output.
- [x] Backend tests cover session reuse, revocation, expiry and restart with no fallback, and pool generation with no server retention. The localhost smoke checked revocation and downgrade refusal.
- [ ] In a browser, confirm the masked key input, the server-configured path, and a generated pool starting with the expected pair. Do not put real keys in test artifacts.
- [x] Guard displayed pool results and access checks by interviewer token edit revision. The frontend regression delays a pool response while the token is edited away from and back to its original value, then verifies the old response is stale while a fresh request is allowed. Editing the token or rechecking access also clears cached session key readiness until the server confirms its current state.

## Affected components

Interview setup and model controls, versioned pool and session API requests, shared Go provider adapter and session persistence, and the operator and API documentation.

## Risks

A leaked key could incur provider charges. Restrict key submissions to the existing authenticated operator boundary, strip keys from output and errors, and bound all inference calls. A process restart deliberately loses temporary credentials; the recording and usability of already generated pools and interview evidence are independent of credentials.

## Rollout and rollback

Deploy on one backend process. Existing sessions and pools remain readable. Disable new temporary credentials and remove temporary-mode sessions from active service before rolling back to a build that does not recognize the temporary credential mode; that older build would otherwise use the server key.
