# Coding Conventions: {{System name}}

> Recovered from the existing code by `/ddd extract` on {{date}}. **This is house style, not DDD** — it exists so anything you add (by hand or with an AI agent) adapts to this project instead of importing foreign style. If the code and this document disagree, the code wins; fix this document.

Based on evidence from: {{representative files/modules sampled}} · Status per section: as-coded (observed, consistent) unless noted.

## Overview

- **Stack:** {{language + framework, detected from build files}}
- **Layout:** {{source roots, layering actually observed}}
- **Build / run / test commands:** {{…}}

## Naming

- Types / files / functions / variables / tables & columns / routes / topics / branches / tests: {{patterns as observed, with examples}}

## Error handling

- How errors are represented, wrapped, and surfaced to callers/users: {{…}}
- Domain-style error types/messages: {{…}}

## Layout & layering

- Where new code goes for each concern (delivery / domain-ish logic / infrastructure): {{…}}
- Dependency rules actually observed (what may import what): {{…}}

## Dependency injection & wiring

- How collaborators are provided (constructor injection, service container, manual wiring): {{…}}

## Configuration & secrets

- Where config lives, how it's read/typed, how secrets are handled: {{…}}

## Data access

- ORM / query builder / raw SQL; transaction idiom; migration workflow: {{…}}

## API style (if applicable)

- Routes, versioning, request/response conventions, error payloads: {{…}}

## Testing

- Framework, naming, what's tested vs not, fixtures/factories, commands: {{…}}

## Tooling

- Lint / format / type-check commands, CI gates: {{…}}

## Don'ts (patterns this codebase consistently avoids)

- {{pattern — evidence: consistently absent / commented against / lint-enforced}}
- {{smell it clearly doesn't tolerate: …}}

## Known evidence gaps

- {{areas sampled thinly or where the observed style is inconsistent — e.g. "two modules disagree on error handling; orders/ follows A, billing/ follows B"}}
