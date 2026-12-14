---
id: "2030"
title: Separate interview search from inference
status: accepted
paths:
  - src/backend/interview_research*.go
  - src/backend/llm.go
  - src/frontend/src/components/ResearchQuestionDraft.jsx
  - docker-compose.yml
invariants:
  - "A new research preview makes at most one Tavily basic search and one completion using the selected allowlisted LLM"
  - "Only fixed track and level shape the search query; the Tavily credential never reaches the LLM or the browser"
  - "Only allowlisted HTTPS search results may become citations; the app never fetches those links"
  - "A missing or unusable search result fails explicitly and does not produce an ungrounded draft"
---
# Separate interview search from inference

## Context

The initial preview required OpenAI GPT-6.2 Astra to do both hosted search and drafting. That requires a specific model and consumes inference budget before it writes the question. The operator wants affordable models to work without search-tool support.

## Decision

Use the fixed Tavily Search API with basic depth and generated answers disabled. Set `TAVILY_API_KEY` for the server only. Validate and bound the results before including excerpts as untrusted data in one completion from the selected LLM. Preserve interviewer authentication, search and inference quotas, and the practice-only preview boundary. This supersedes [ADR 2028](2028-provider-hosted-interview-research.md).

## Alternatives

- The provider-hosted tool avoids a second credential but constrains model choice and consumes inference budget for search.
- The existing DuckDuckGo HTML scraper avoids a search account but has a brittle HTML contract and lacks the bounded structured source handling this feature needs. Do not silently fall back to it.

## Consequences

Tavily credits are separate from the LLM's tokens. With no Tavily key, ordinary generation and grading still work. Future search adapters must meet the same query, source, and cost boundaries.
