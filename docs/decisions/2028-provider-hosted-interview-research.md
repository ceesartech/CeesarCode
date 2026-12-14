---
id: "2028"
title: Use provider-hosted search for researched interview drafts
status: superseded
paths:
  - src/backend/interview_research*.go
  - src/backend/llm.go
  - src/frontend/src/components/ResearchQuestionDraft.jsx
invariants:
  - "Research uses only the selected, explicitly supported model's hosted web search, never a second search credential or a silent provider switch"
  - "Only fixed track and seniority enter the pilot's search prompt; candidate data, interview content, and credentials do not"
  - "The app requires provider search annotations for citations and does not fetch model-selected URLs"
  - "Research results are untrusted authoring input; preview cases cannot award an automated score"
---
# Use provider-hosted search for researched interview drafts

Superseded by [ADR 2030: separate interview search from inference](2030-independent-interview-search.md).

## Context

Live web evidence can help a model write original and relevant interview questions. The operator prefers the selected LLM to handle search without provisioning another vendor key. Our existing provider adapters do not all support hosted tools.

## Decision

Use the selected provider's hosted search only for explicitly supported models. Start with OpenAI GPT-6.2 Astra through the Responses API and require a completed hosted search with attributed sources. Send the evidence as untrusted input to a separate, bounded completion using the same provider and model. Return a practice-only preview. Leave the existing pool API and grading unchanged.

## Alternatives considered

- A separate server-side search API would offer model parity but require independent vendor credentials and quotas.
- Scraping arbitrary links would put content retrieval and enforcement on the app. Do not reuse the legacy HTML search path in the pilot.

## Consequences

A model without verified hosted search can still use existing question pools but does not gain research automatically. Hosted search and inference may cost money, so require authentication and bound both. Add adapters only after verifying tool support, citation and display requirements, and failure behavior. Keep private drafts out of persisted pools until the API and verification gate are designed for them.
