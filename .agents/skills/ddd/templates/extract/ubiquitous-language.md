# Ubiquitous Language — {{System / Bounded Context}}

> **Recovered from code by `/ddd extract`** — every term carries its **provenance** (where it was found) and **status** (`as-coded` → `as-documented` → `✅ validated` / `❌ corrected` / `🗑 rejected` / `❓ needs expert`). Terms are *candidates* until validated with experts; the forged language belongs to the `ddd` skill's Discover stage. One term = one meaning within its bounded context.

| Term | Definition (in the domain's words, as evidenced) | Provenance (where found) | Bounded context | Status | Confidence |
|---|---|---|---|---|---|
| e.g. Order | A confirmed request to purchase items, distinct from a Cart. | `Order` type, `orders` table, `POST /orders` | Sales | as-coded | high |
| e.g. Cart | A transient, editable collection of items not yet ordered. | `Cart` type, session store | Sales | ❓ needs expert | medium |
|   |   |   |   |   |   |

## Disambiguation notes
Terms that sound similar but mean different things here vs another context (e.g., "Product" in Catalog ≠ "Product" in Inventory). Record the distinction so the boundary stays clean. **A term changing meaning across a boundary is the primary bounded-context signal** — list every such term here.
