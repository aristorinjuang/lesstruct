# Extraction methodology

Load this for every run of the `extract` entry point (`/ddd extract`). This document is **100% language-neutral**: it speaks only in neutral concepts (entry points, module boundaries, transaction boundaries, schema, validation, state machines, integration points, tests). A language lens (`references/extract/<lang>.md`) maps those concepts onto a specific stack's idioms; the neutral concepts never change.

Extraction recovers the **as-is** model from an existing codebase. It is groundwork for collaborative modeling — it does not replace Event Storming with experts (`ddd` Discover stage). What you produce is evidence-backed hypotheses, validated as far as available evidence allows.

---

## Evidence discipline (applies to every phase)

**Three layers of truth — keep them distinct everywhere:**

| Layer | Source | What it proves |
|---|---|---|
| **As-coded** | The code itself (`file:line`) | What the code *does*. Silent on whether the code *is* the business. |
| **As-documented** | READMEs, docs, tests, commit history, API docs/schema, DB comments, UI copy, tickets/ADRs | Corroborating evidence for or against the as-coded reading. |
| **As-practiced** | Domain experts only | The real business. Unknown until validated. |

**Status marking.** Every model element and glossary term carries one status, flowing in order:

```
as-coded  →  as-documented  →  ✅ validated | ❌ corrected | 🗑 rejected
                                ❓ needs expert  (terminal when no expert exists)
```

**Confidence.** Every finding also carries a confidence — **high** (multiple independent as-coded signals agree), **medium** (one signal, or signals partially agree), **low** (single weak signal / naming-only). Confidence is about the *reading of the code*, never about business truth. Never present a low-confidence item as a fact.

**Hotspots.** A divergence between layers (code says X, docs say Y; tests encode a rule the code doesn't enforce; two modules use the same word for different things) is recorded as a **hotspot** — with both evidences — and carried into validation. Do not resolve it by picking the layer you prefer.

**Incremental notes.** Update `templates/extraction-notes.md` → `docs/extraction-notes.md` (or the agreed location) *as you go*, phase by phase. Findings lost to context pressure are the classic failure of long extractions. Source code is **never** modified; notes are the only writes until Phase 7.

---

## §0 Frame

Before reading deeply:

1. **Detect the backend language(s)** — follow `references/extract/language-detection.md`. Never assume. Load the matching lens, or `_generic.md` if no lens matches. Polyglot repo (e.g. Go backend + JS frontend)? Ask which is the backend; extract from that one.
2. **Locate the output folder.** Default `docs/`. No `docs/` and no obvious equivalent → ask the user before writing anything.
3. **Check for a PlantUML renderer** (`plantuml` on PATH, `plantuml.jar`, a VS Code/CI plugin, or a project script). Record the result — Phase 7 renders only if present; the `.puml` text is written either way (it is just text, diffs cleanly, and renders elsewhere later).
4. **Ask whether domain experts exist** — who they are, how to reach them. The answer selects the Phase 6 validation strategy. "None" is a valid, common answer — it is not a blocker.
5. **Ask what as-documented evidence exists** — wikis, tickets, ADRs, onboarding docs, API references. Collect pointers; these feed the as-documented layer.
6. **Ask if a feature is in mind** (optional). If yes, record it — it prioritizes tactical drilling in Phase 4. It never skips the gate.

Record all of Phase 0 in `extraction-notes.md`.

---

## §1 Inventory

Goal: a map of *where to look*, cheaply. Don't read everything.

- **Modules & layers.** Identify delivery (handlers/controllers/routes), domain (business rules), infrastructure (DB, brokers, external clients), and shared/kernel code. Map the package/module layout.
- **Data stores & schema.** Databases, tables/schemas, migrations. The schema is usually the strongest single language-evidence source — read it early.
- **Integrations.** Outbound clients, inbound webhooks, message brokers, queues/topics, third-party SDKs. Each is a context-boundary seed.
- **Entry points.** HTTP routes, CLI commands, scheduled jobs, consumers.
- **Rank behavior-heavy modules.** Where do rules, branching, and state transitions concentrate? Those modules get deep-read in Phases 2–4; the rest gets skimmed.

### The cheap sniff

End Inventory with a classification attempt:

| Smell | Early verdict |
|---|---|
| CRUD handlers over tables, thin validation, no state machines, no business vocabulary beyond entity names | Likely **plain CRUD** |
| CLI/tooling, SDK, pipeline, formatter, framework internals — consumers are developers, not a business | Likely **purely technical** |
| Rich validation, state machines, pricing/eligibility/approval rules, business jargon encoded in identifiers | Likely **has a domain** |

**Checkpoint:** present the inventory map + sniff + proposed reading plan, and get confirmation before deep reading. If the sniff says CRUD/technical, propose stopping early (still produce `conventions.md` + a system summary — a new hire adding a feature needs those regardless).

---

## §2 Strategic archaeology

Extract, with evidence and confidence for each:

- **Ubiquitous-language candidates.** Exported/public types, table & column names, route paths, queue topics, enum values, error messages, validation messages, test names, UI copy. The richest veins are usually: schema → error/validation messages → test names → identifiers.
- **Bounded-context candidates.** The **language criterion is primary**: a place where a term changes meaning (e.g. "Product" = catalog listing vs warehouse stock) is ≥2 contexts. **Module boundaries are secondary evidence only** — a folder split is a hint, never a context by itself. Cluster events/commands and things that change together. **Do not fabricate contexts** to match the folder tree; "one monolith = one context, likely mud" is an honest, common finding. Prefer fewer, well-bounded contexts over many tiny ones.
- **Integrations.** Every outbound call, webhook, broker topic, and shared table crossing a candidate boundary — these seed the context map relationships. Note the *mechanism* (sync call / async event / shared DB / translation layer) but do not yet force a pattern name; patterns are assigned in Phase 7, and only on evidence.
- **Subdomain hypotheses.** Core / Supporting / Generic guesses per candidate context, with the evidence that suggests them (rule density, vocabulary richness, centrality). Hypotheses — a business judgment from code, flagged as such.

**Checkpoint:** confirm the context candidates with the user before any tactical drilling. Drilling into the wrong contexts wastes the most expensive phase.

---

## §3 The gate — from code evidence

This is the same worthiness gate as the `ddd` skill, but answered **from code evidence**, and it decides which artifacts exist at all. Score four dimensions:

| Dimension | Code evidence | Signal |
|---|---|---|
| **Subdomain type** | Vocabulary richness, rule density, centrality of the module to the system's purpose; as-documented evidence (product docs, pitch, wikis) | Core = differentiating business capability; Supporting = necessary, not differentiating; Generic = commodity (auth, CRUD admin, reporting) |
| **Behavioral complexity** | Count/assess invariants, validation rules, state machines, branching business logic | Many invariants & workflows = high; plain create/read/update/delete on rows = low |
| **Strategic value** | **Business judgment — hypothesis only.** Code can suggest centrality; only the business knows value | High / medium / low |
| **Volatility** | Git history: churn rate and commit-message themes in the behavior-heavy modules (proxy — a commit is not a business change, but sustained churn in rule-dense modules is the best available signal) | Frequent change rewards a supple model |

### Decision

- **Core + complex + high value (+ volatile)** → **Full DDD**.
- **Supporting, or moderate complexity** → **Light DDD**.
- **Generic / simple CRUD / low complexity / low value** → **No DDD**. No context map, no class diagrams. Produce only `extraction-notes.md`, `conventions.md`, and a short system summary (what it is, what it does, key flows) in `domain-context.md`.

**Label the verdict `as-implemented`.** The gate classifies the business *as coded*, not the business *as practiced*. Two failure directions, both recorded explicitly:

- **False positive:** rich-looking code that serves a generic/technical purpose — guarded by the subdomain evidence, not by rule density alone.
- **False negative:** plain-looking CRUD that hides unwritten business rules (the rules live in people's heads, spreadsheets, or manual processes around the system). A "No DDD" verdict **must carry the caveat** and a Phase 6 question: *"Confirm with the business that no unwritten rules exist before accepting this."*

When uncertain, **default lighter and say so** (strategic value is the dimension most likely to be wrong from code alone).

### The two-part verdict

State both halves explicitly:

1. **Worthiness** (business): Full / Light / No — with per-dimension evidence.
2. **Current shape** (code): anemic (data bags + procedural services, invariants scattered) vs rich (behavior + invariants on the models as coded) vs mixed — with the scan evidence.

End with **"what this means for the feature you're about to build"** — e.g. *"This warrants Full DDD and is currently anemic: build your feature in house style, and let it be the first rich model in context X."* That sentence is what a new hire actually needs.

**Checkpoint:** the user confirms the gate outcome before Phase 4 spends effort on diagrams.

### Artifact matrix per outcome

| Outcome | `extraction-notes.md` | `conventions.md` | `domain-context.md` | `ubiquitous-language.md` | `context-map.puml` | `bounded-context-<ctx>.md` | `class-diagram-<ctx>.puml` |
|---|---|---|---|---|---|---|---|
| **No DDD** | ✓ | ✓ | ✓ (system summary only) | — | — | — | — |
| **Light DDD** | ✓ | ✓ | ✓ | ✓ | only if ≥2 contexts | key context(s) only | key context(s) only |
| **Full DDD** | ✓ | ✓ | ✓ | ✓ | ✓ | prioritized contexts | prioritized contexts |

---

## §4 Tactical archaeology

Full/Light only. Drill into contexts in priority order: **Core first**; if the user named a feature in Phase 0, its context first regardless. Stop at the agreed set — do not boil the ocean on a large legacy repo.

Per context, extract the **as-coded** tactical picture:

- **Aggregate candidates** — what loads/saves together, what must be consistent in one transaction, transaction boundaries in code. On rich code these may be explicit; on anemic code they are *inferred candidates*, marked as such with the invariant evidence. **A data bag that enforces nothing is never drawn as an aggregate root** — Vernon's rules require invariant enforcement, and the as-coded notation (`templates/extract/class-diagram.puml`) exists precisely to avoid lying in design notation.
- **Entities vs value objects (as coded).** Identity-bearing vs value-equal; mutated in place vs replaced. Record the *observed* shape, not the desired one.
- **Invariants.** Validation on construction, unique constraints, status state machines, guard conditions, database CHECK/FK constraints. Each with `file:line` (or migration line).
- **Domain events (as coded).** Past-tense domain facts in code: published messages, outbox rows, hooks/callbacks, status-transition side effects. Distinguish *domain* events (business-meaningful) from *technical* notifications (cache invalidation, audit writes) — record both, labeled.
- **Repositories / data access.** How aggregates-as-coded are loaded and saved; where transactions actually begin/commit.
- **Commands.** The operations that change state, named as found.

If the evidence shows an anemic model, say so plainly and describe the structure neutrally (types, fields, service functions, transaction scripts). "No aggregates found — behavior lives in services" is a finding, not a failure.

---

## §5 Conventions

Independently of the gate, extract the house style that agents and new hires must match:

- Naming (types, files, functions, tables, branches, tests)
- Error handling (how errors are represented, wrapped, surfaced)
- Package/module layout and layering rules actually observed
- Dependency injection / wiring style
- Configuration & secrets handling
- Data-access patterns (ORM, query builder, raw SQL)
- API style (routes, versioning, request/response shapes)
- Testing style (framework, naming, what's tested, fixtures)
- Tooling (lint/format/type-check commands, CI gates)
- A **"don't do"** list: patterns the codebase consistently avoids, and smells it clearly doesn't tolerate

Write into `templates/conventions.md` → `docs/conventions.md`. Label it clearly: *coding conventions are not DDD* — this artifact exists so generated code adapts to the project instead of importing foreign style.

---

## §6 Validate

The validation strategy was selected in Phase 0 by the experts question. Both branches share the same grill-style rounds.

**Grill rounds (both branches).** Ask in rounds — the whole frontier (every question whose prerequisites are settled) in one round, numbered, each with a recommendation ("yes" accepts it), then wait:

```
❓ **Q1** - **<title>**: I found <X> at <file:line> — as-coded it means <reading>.
            Is that a real business concept, or an implementation detail?
➡️ <recommended answer>
```

Facts from the environment are your job (look them up); decisions and business truth are the user's. When the user genuinely doesn't know, record an unconfirmed hypothesis — **never block**. Move on; the item ships marked `❓ needs expert`.

### Branch A — experts available

1. **Generate the expert questionnaire first** (before grill rounds with the user, if the user is not themselves the expert): plain business language, **no DDD vocabulary** (no "aggregate", "bounded context", "ubiquitous language" — ask "when a customer cancels, what has to happen?"). Every hypothesis becomes a question an expert can answer yes/no/correctly. Include the hotspots and divergences — those are the highest-value questions.
2. Relay answers back (the user collects them, or the expert answers in-session). Mark elements `✅ validated` / `❌ corrected` / `🗑 rejected` and update artifacts. Corrections rewrite the reading, not just the label.
3. The questionnaire doubles as the new hire's onboarding interview script — hand it over as a standalone file (`docs/expert-questionnaire.md`) regardless of session outcome.

### Branch B — no experts available

1. **Triangulate** every element against the as-documented layer: docs, tests (executable spec — often the strongest corroboration available), commit messages, schema comments, UI copy.
2. Elements corroborated by ≥1 independent as-documented source → `as-documented`. Everything else stays `as-coded` / `❓ needs expert`.
3. Compile **"questions for a future domain expert"** — the unvalidated items sorted by (business risk × confidence-inversion): the items most likely to be wrong *and* most damaging if wrong go first. Include the gate caveat question (unwritten rules) if the gate said No DDD.

**Checkpoint:** confirm with the user which items remain unvalidated and that the final statuses reflect reality before Phase 7 writes finals.

---

## §7 Write

Assemble finals from the incremental notes, per the §3 artifact matrix:

- `docs/extraction-notes.md` — the evidence log (as written incrementally; now complete, including hotspots and unconfirmed hypotheses).
- `docs/conventions.md` — Phase 5 output.
- `docs/domain-context.md` — from `templates/extract/domain-context.md`: problem/system summary, scenarios *as coded*, subdomain classification, gate verdict (as-implemented, with caveat), contexts, integrations. For No DDD this is a **short system summary only**.
- `docs/ubiquitous-language.md` — from `templates/extract/ubiquitous-language.md`, with **provenance** (where each term was found) and **status** per term.
- `docs/context-map.puml` — from `templates/extract/context-map.puml` (as-is: include `<<mud>>` where the evidence says mud; draw Separate Ways as no line). Full DDD always; Light only with ≥2 contexts.
- Per prioritized context: `docs/bounded-context-<name>.md` and `docs/class-diagram-<name>.puml` — the **as-coded** class-diagram variant (neutral stereotypes, explicit-vs-inferred legend, invariant evidence). Never the `ddd` skill's design notation on unvalidated inference.

Render `.puml` files **only if** a renderer was found in Phase 0, next to the `.puml` sources (same folder). If none, leave the text files and say so — they render in any PlantUML frontend later.

Every artifact states, in its header: *recovered as-is from code on <date>; statuses reflect validation state; feed into the `ddd` skill for the to-be model.* Close with the handoff to `ddd` (Gate → Discover/Event Storming → Model → Audit).
