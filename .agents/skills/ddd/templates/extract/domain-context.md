# Domain Context: {{System / Bounded Context name}}

> **Recovered as-is from code by `/ddd extract` on {{date}}** — evidence and validation status per element live in `extraction-notes.md`. This describes the system *as coded*, not necessarily the business *as practiced*. Feed into this skill's default lifecycle to forge the to-be model with experts. Edit freely — living document.

## Extraction provenance
- **Language detected / lens:** {{…}} · **Experts consulted:** {{none | …}} · **Validation:** {{Branch A questionnaire | Branch B triangulation}}
- **Status key:** `as-coded` → `as-documented` → `✅ validated` / `❌ corrected` / `🗑 rejected` / `❓ needs expert`. Unmarked = as-coded.

## Problem statement
What problem does this system/context solve, and for whom? One or two paragraphs in the domain's own language, **as evidenced by the code and docs** (mark anything not corroborated beyond the code as a hypothesis).

## Domain vision
A short, evocative statement of the intended model and why it matters to the business. (What makes this a Core / Supporting / Generic subdomain?) — as-implemented reading; confirm with experts.

## Key scenarios (as coded)
The most important workflows **as implemented**, as numbered steps, each with its evidence (`file:line`).
1. ...
2. ...

## Subdomain classification (as-implemented gate)
- Type: Core | Supporting | Generic — evidence: {{…}}
- DDD posture: Full DDD | Light DDD | **No DDD** (plain CRUD / purely technical)
- Current shape: {{anemic | rich | mixed}} — evidence: {{…}}
- **Caveat:** this classifies the business *as coded*. Plain-looking code can hide unwritten business rules; the "No DDD" verdict must be confirmed with the business (see `extraction-notes.md`).
- **What this means for the feature you're about to build:** {{…}}

## System summary (No DDD outcome — replaces everything below)
When the gate says **No DDD**, the artifact set for this file is: provenance + problem statement + this summary + the caveat above. Delete Bounded contexts / Aggregate candidates / Integrations and trim Related artifacts to extraction-notes + conventions. Summary content: what the system is, what it does (key flows as coded, with evidence), and why no context map or class diagrams were produced.

*Service topology is a to-be design artifact of the `ddd` skill, not produced by extraction.*

## Bounded contexts (as recovered)
| Context | Responsibility (as coded) | Subdomain type | Status |
|---|---|---|---|
| ... | ... | Core/Supporting/Generic | as-coded / as-documented / ✅ / ❓ |

## Aggregate candidates (as coded — inferred unless marked explicit)
- **{{Aggregate candidate}}** — invariant evidence (or "none found"); key commands as coded; events/side effects observed. Explicit = behaviour + invariants live on the type in code; inferred = grouping suggested by transactions/schema only.

## Integrations (context map summary)
- {{Context A}} → {{Context B}}: mechanism as coded (sync call / async topic / shared table) — context-map pattern assigned only on evidence (ACL / Customer–Supplier / OHS+Published Language / Conformist / Separate Ways / …)

## Related artifacts
- [Extraction notes](extraction-notes.md) — evidence log behind everything above
- [Coding conventions](conventions.md) — house style (not DDD)
- [Ubiquitous language](ubiquitous-language.md)
- [Context map](context-map.puml) — Full DDD, or Light with ≥2 contexts
- Per-context canvas: `bounded-context-{{name}}.md`
- Per-context class diagram (as-coded): `class-diagram-{{name}}.puml`
