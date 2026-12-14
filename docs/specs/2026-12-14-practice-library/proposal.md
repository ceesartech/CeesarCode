# Make Browse Practice Problems a learner-first library

Status: implemented; browser smoke test pending

## Problem

Browse opens a blank editor with a problem sidebar instead of a library. Problem rows are not keyboard links. Catalog failures can show a false empty state. Several seed prompts look graded even though their tests cannot validate the task.

## Requirements

1. At `#practice`, render a responsive, keyless catalog. Use labeled search and title sort, a result count, and native links to existing `#problem=<id>` bookmarks. Distinguish loading, failure with Retry, missing problem, empty catalog, and no search results. Keep the original problem editor and provide a return to Browse.
2. Keep authoring tools separate from learner actions and behind the existing interviewer access check where configured. Move bulk cleanup and deletion out of the learner presentation; no API permission changes. Remove duplicate browser navigation controls and the misleading Type sort from the learner flow.
3. Identify ungraded seed entries using the existing optional problem `Type`: `system_design` is ungraded, `draft` is excluded from the learner catalog and available via its existing bookmark or authoring. Missing type and `coding` keep the existing graded behavior. Preserve IDs, files, and existing API responses; exclude the unsupported seed entries from grading even on a direct submit. Do not delete any problems or tests.
4. Mark the embedding pipeline, feature store, and model-serving latency prompts as ungraded system design. Mark Detect Unnecessary Layers, Predict Image Quality, and Iris Classification as drafts until they have executable specifications and meaningful tests. Do not change interview pools, scoring, or the pilot.

## Acceptance checks

- [x] `home-navigation.test.mjs` covers search, title ordering, accessible links, coding/design labels, draft exclusion, and distinct empty, no-match, loading and failure states.
- [x] `TestSeedProblemTypesAndCatalogListing` and `TestSubmitGuardNonGradedAndBackwardCompatible` confirm seed classes, reject non-graded and malformed-manifest submissions before execution, and keep legacy coding submissions working.
- [ ] In the browser, Browse opens the catalog, keyboard navigation works, a coding bookmark still opens the original editor, and ungraded design does not offer coding submission. Browsing works without a key; learners do not see delete and bulk cleanup.
- [x] `make verify` passed after review fixes.

## Affected components

The practice route composition, a small catalog component, the existing problem manifest `Type` field, practice submit validation, and practice documentation.

## Risks

An existing draft bookmark must not become a not-found error. A non-graded label alone must not let an old client invoke judging on a placeholder fixture. Do not add a new network or credential dependency for browsing.

## Rollout and rollback

Rebuild the local app between interviews. Keep all IDs and files in place. The catalog can be reverted independently of the type classification and submit guard; do not re-enable grading for drafts with placeholder tests.
