# ddd — Domain-Driven Design, end-to-end

[![skills.sh](https://skills.sh/b/aristorinjuang/ddd-agent-skill)](https://skills.sh/aristorinjuang/ddd-agent-skill)

An [Agent Skill](https://agentskills.io/) that implements Domain-Driven Design end-to-end — and, just as importantly, decides **whether a project warrants DDD at all** before writing a single aggregate.

It follows Vernon's *Implementing Domain-Driven Design* as collaborative modeling: it asks probing questions, proposes a model, and iterates with you rather than dumping artifacts.

## When to use

**Default lifecycle** — designing a new system or modeling a domain; running Event Storming and carving bounded contexts; deriving microservice boundaries from a context map; designing aggregates, entities, value objects, domain events, repositories; refactoring an existing (anemic) codebase toward DDD; auditing code against a domain model.

**`extract` entry point** (`/ddd extract`) — you inherited a legacy project (built by hand, handed over, undocumented) and need AI agents — or yourself — to add a feature that fits; you're a new hire assigned to an unfamiliar system and must understand it before building; you want to know whether an existing project is DDD-compatible, and what its contexts are if so.

## Install

```bash
npx skills add aristorinjuang/ddd-agent-skill
```

Works with any Agent Skills-compatible agent (Claude Code, Cursor, Codex, Copilot, Windsurf, Gemini, OpenCode, Cline, Amp, Goose, and others).

## Entry points

The skill has two entry points; pick one per session:

- **Default lifecycle** — the staged workflow below.
- **`extract`** — invoked explicitly as `/ddd extract [feature]`. Extraction is **user-directed only**: the skill instructs the agent never to start a whole-repo scan on its own initiative (scanning is expensive), only when you ask. It recovers the **as-is** model from code; the default lifecycle then forges the **to-be** model on top of it.

## How the default lifecycle works

A staged workflow that won't skip the worthiness gate:

1. **Assess** — greenfield vs brownfield, detect stack and anemic/rich model.
2. **Gate** — classify the subdomain (Core / Supporting / Generic) and recommend **Full DDD**, **Light DDD**, or **plain CRUD** (it will tell you plainly when DDD is overkill).
3. **Discover** (strategic) — Event Storming, ubiquitous language, context map, optional service topology.
4. **Model** (tactical) — aggregates, entities, value objects, domain events, repositories; one implementation-ready class diagram per bounded context.
5. **Implement** — idiomatic DDD code adapted to the detected stack.
6. **Audit** (optional) — score existing code against a domain model.

## How `extract` works

Language-agnostic: it **detects the backend language first**, loads a per-language lens (or a generic fallback), then extracts. Running it is deliberate and user-triggered only.

0. **Frame** — detect backend language(s); locate `docs/`; check for a PlantUML renderer; **ask whether domain experts exist** (decides validation strategy); collect as-documented evidence; note any feature you plan to build.
1. **Inventory** — map modules, layers, data stores/schema, integrations, entry points; rank behavior-heavy modules; a cheap "is this obviously CRUD/technical?" sniff. *Checkpoint: scope.*
2. **Strategic archaeology** — ubiquitous-language candidates, bounded-context candidates (**language-first**: a term changing meaning is the primary signal, folders are secondary), integrations, subdomain hypotheses. *Checkpoint: contexts.*
3. **Gate (as-implemented)** — Full / Light / **No DDD** from code evidence, plus current shape (anemic vs rich) and what it means for your feature. No DDD → no context map, no class diagrams — but you still get conventions + a system summary. *Checkpoint: verdict.*
4. **Tactical archaeology** — per prioritized context (Core first, or your feature's context): as-coded aggregates/candidates, invariants, state machines, events. On anemic code there are no invented aggregates — structure is drawn neutrally.
5. **Conventions** — the house style (naming, errors, layout, DI, testing, tooling, don'ts) agents must match when adding features. Not DDD — labeled so.
6. **Validate** — with experts: a jargon-free expert questionnaire in plain business language. Without experts: triangulate against docs/tests/commits and compile "questions for a future domain expert". Every element carries status (`as-coded` → `as-documented` → validated / ❓ needs expert) and evidence (`file:line`). *Checkpoint: open items.*
7. **Write** — artifacts per the gate outcome into `docs/` (Markdown + PlantUML side by side; rendered when a renderer is present). Source code is never modified; notes are written incrementally throughout.

**Guardrail:** code is a hypothesis source, not ground truth — not all code implements its real business. Divergences between code, docs, and practice are recorded as hotspots, never smoothed over.

## Skill structure

```
SKILL.md                      workflow + frontmatter (name, description); two entry points
references/
  assess.md                   detection, the DDD-worthiness gate, audit scorecard
  strategic-design.md         subdomains, bounded contexts, context mapping, event storming
  tactical-patterns.md        aggregates, entities, value objects, events, repositories, factories
  implement.md                detect & adapt codegen
  stacks/                     per-language implementation guidance (TS, Py, Go, Rust, Java, C#, PHP, C++)
  extract/                    extract entry point: methodology, language detection, lenses
    extract.md                language-neutral methodology: phases, evidence discipline, gate, validation
    language-detection.md     backend-language detection; polyglot handling
    _generic.md               fallback lens (no idiomatic hints needed)
    _template.md              lens shape + acceptance checklist
    go · typescript · java · python · csharp · rust · php · cpp .md
templates/
  domain-context.md  ubiquitous-language.md  context-map.puml  service-topology.puml
  bounded-context.md  class-diagram.puml     sequence-diagram.puml
  extraction-notes.md  conventions.md
  extract/                    as-is variants used by the extract entry point
    domain-context.md  ubiquitous-language.md  context-map.puml
    bounded-context.md  class-diagram.puml (as-coded)
```

### Extraction lens validation status

| Lens | Status |
|---|---|
| `_generic.md` | Complete fallback lens (all 14 concepts, heuristic by design — no idiom hints to validate) |
| `go.md` | **Best-effort — unvalidated against a real legacy project yet.** First real-world run is the acceptance test; refine from what it misses. |
| `typescript.md`, `java.md`, `python.md`, `csharp.md`, `rust.md`, `php.md`, `cpp.md` | Best-effort — written to the `_template.md` acceptance checklist; not yet smoke-tested against real codebases. Treat their hints as starting points, verify against the repo in front of you. |

## License

MIT © Aristo Rinjuang
