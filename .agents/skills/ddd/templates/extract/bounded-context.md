# Bounded Context: {{Name}} (as recovered)

> **As-is canvas recovered by `/ddd extract`** — statuses (`as-coded` → `as-documented` → `✅ validated` / `❓ needs expert`) and evidence (`file:line`) are in `extraction-notes.md`. "Aggregate" below means *as-coded shape*; on anemic code expect "none explicit — candidates inferred from {transactions/schema}" instead. Do not read design intent into unvalidated rows.

## Responsibility (as coded)
What this context appears to be for — and what it is **not** for (its boundary). Language evidence for the boundary (terms that change meaning here): {{…}}.

## Subdomain type (as-implemented)
Core | Supporting | Generic — and DDD posture (Full / Light / No DDD) from the gate, with its caveat.

## Ubiquitous language (local terms, as found)
Key terms and their meaning *within this context*, with provenance + status. (See `ubiquitous-language.md`.)

## Aggregates / candidates (as coded)
| Candidate | Kind as coded (explicit root / inferred / none) | Invariant evidence | Commands (as coded) | Events / side effects (as coded) | Status |
|---|---|---|---|---|---|
| ... | ... | ... | ... | ... | ... |

## Entities & value objects (as coded shapes)
- Identity-bearing types: ...
- Value-equal types: ...
- Data bags / persistence shapes (labeled as such): ...

## Dependencies (context map relationships)
- Upstream: {{context}} via {{ACL / Conformist / …}}
- Downstream: {{context}} via {{Customer–Supplier / OHS+Published Language / …}}

## Notes / hotspots
Open questions, pain points, decisions to revisit.
