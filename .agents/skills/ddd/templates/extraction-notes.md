# Extraction Notes: {{System name}}

> Evidence log for `/ddd extract`, written **incrementally** (phase by phase), never in one dump at the end. This is the working paper behind every final artifact — when a final artifact says something, the evidence for it lives here. Source code is never modified by extraction.

- **Extracted:** {{date}} · **Language detected:** {{language + signals}} · **Lens loaded:** {{stacks/<lang>.md | _generic.md}} · **PlantUML renderer:** {{found: … | none}}
- **Domain experts:** {{none | names/how reachable}} → validation strategy: {{Branch A questionnaire | Branch B triangulation}}
- **Feature in mind (optional):** {{…}}
- **As-documented sources provided:** {{READMEs, wikis, tickets, ADRs, …}}

## Status & confidence key

- **Status:** `as-coded` → `as-documented` → `✅ validated` | `❌ corrected` | `🗑 rejected` | `❓ needs expert`
- **Confidence (reading of the code):** high (multiple agreeing signals) · medium (one signal) · low (weak/naming-only)
- A **divergence between layers is a hotspot** — record both evidences, don't pick a winner.

## Phase 0 — Frame
- **Detection signals:** {{build files/manifests found, paths}}
- **Backend classification:** {{language(s); polyglot? which backend(s) in scope, others noted as unextracted}}
- **Output folder:** {{docs/ | agreed alternative}}
- **PlantUML renderer:** {{found: command/plugin | none — .puml ships as text}}
- **Domain experts:** {{none | who/how reachable}} → validation branch: {{A questionnaire | B triangulation}}
- **As-documented sources:** {{pointers: wikis, tickets, ADRs, docs}}
- **Feature in mind (optional):** {{…}} → prioritizes Phase 4 drilling; never skips the gate
- **Scope agreed:** {{…}}

## Phase 1 — Inventory

### Module / layer map
| Module / package | Layer (delivery / domain / infrastructure / shared) | Responsibility (as coded) | Behavior-heavy? |
|---|---|---|---|
| … | … | … | … |

### Data stores & schema
- {{store, tables/schemas, where migrations live}}

### Integrations & entry points
- {{outbound clients, webhooks, brokers/topics, routes, CLI, jobs}}

### Behavior-heavy ranking (reading plan)
1. {{module}} — why heavy: {{rule density, branching, state machines}}
2. …

### Cheap sniff
- Verdict: {{likely CRUD | likely purely technical | likely has a domain}} — evidence: {{…}}
- Checkpoint: {{scope confirmed | adjusted: …}}

## Phase 2 — Strategic archaeology

### Ubiquitous-language candidates
| Term (as found) | Where found (file:line / schema / route / test) | layer | status | confidence |
|---|---|---|---|---|
| … | … | as-coded | as-coded | … |

### Bounded-context candidates
| Candidate context | Language evidence (term meaning shift) | Module evidence (secondary) | Status | Confidence |
|---|---|---|---|---|
| … | … | … | … | … |

> "One monolith = one context, likely mud" is a valid finding. Do not fabricate contexts to match the folder tree.

### Integration seeds (context-map raw material)
| From → To | Mechanism as coded (sync call / async topic / shared table / translation) | Evidence | Status | Confidence |
|---|---|---|---|---|
| … | … | … | … | … |

### Subdomain hypotheses
| Slice | Hypothesis (Core/Supporting/Generic) | Evidence | Status |
|---|---|---|---|
| … | … | … | as-coded |

### Hotspots (layer divergences)
- **H1** — code says {{…}} ({{file:line}}); docs/tests say {{…}} ({{source}}). → Phase 6 question.

## Phase 3 — Gate (as-implemented)

| Dimension | Evidence | Reading |
|---|---|---|
| Subdomain type | {{vocabulary richness, centrality, as-documented}} | Core/Supporting/Generic |
| Behavioral complexity | {{invariants, state machines, rule density}} | high/medium/low |
| Strategic value | *(business judgment — hypothesis)* {{…}} | high/medium/low |
| Volatility | *(git-history proxy)* {{churn in behavior-heavy modules}} | … |

- **Worthiness verdict:** {{Full DDD | Light DDD | No DDD}} (as-implemented) — caveat checked: {{unwritten-rules question asked?}}
- **Current shape:** {{anemic | rich | mixed}} — evidence: {{…}}
- **What this means for the feature you're about to build:** {{…}}
- Checkpoint: {{confirmed | adjusted: …}}

## Phase 4 — Tactical archaeology (per prioritized context)

### {{Context name}}
| Element (as coded) | Kind as coded (data bag / type with behaviour / …) | Invariants found & where | Status | Confidence | Evidence |
|---|---|---|---|---|---|
| … | … | … | … | … | file:line |

- Aggregate candidates (inferred, with invariant evidence — or "none found"): {{…}}
- State machines (as coded): {{…}}
- Events / side effects (as coded; domain vs technical labeled): {{…}}
- Transactions as coded: {{…}}

## Phase 5 — Conventions (summary; detail in conventions.md)

- Naming / errors / layout / DI / config / data access / API / tests / tooling / don'ts: {{pointers to conventions.md sections}}

## Phase 6 — Validation

### Grill rounds (evidence-grounded)
- ❓ Q1 — {{question grounded in file:line}} → answer: {{…}} → status change: {{…}}
- …

### Expert questionnaire (Branch A) / future-expert questions (Branch B)
- {{file: docs/expert-questionnaire.md | list below, sorted by business risk × likelihood-of-being-wrong}}
1. …

### Status changes applied
| Element | Was | Now | Via |
|---|---|---|---|
| … | as-coded | ✅ validated / ❌ corrected / ❓ needs expert | {{expert answer / doc / test}} |

## Unconfirmed hypotheses (carried, not blocking)

- {{item}} — why unconfirmed: {{no expert answer available}} — evidence: {{file:line}} — next step: {{ask <role>}}

## Phase 7 — Artifacts written

- [ ] `extraction-notes.md` (this file) · [ ] `conventions.md` · [ ] `domain-context.md` · [ ] `ubiquitous-language.md`
- [ ] `context-map.puml` (+ rendered: {{yes/no}}) · [ ] `bounded-context-{{name}}.md` · [ ] `class-diagram-{{name}}.puml` (+ rendered: {{yes/no}})
- [ ] `expert-questionnaire.md` (Branch A only)
