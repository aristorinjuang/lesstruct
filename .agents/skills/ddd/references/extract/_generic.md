# Generic lens (fallback)

The default extraction lens when no language-specific lens matches the detected stack — or when the stack is unfamiliar. Everything here is heuristic: it finds the neutral concepts of `extract.md` in *any* language without idiomatic hints. Prefer a language lens when one exists; use this when it doesn't. Loaded automatically in Phase 0 when detection finds no matching lens.

## How to find each neutral concept

| Neutral concept | Where to look (any language) |
|---|---|
| **Entry points / delivery** | `main` functions/modules; route registrations; CLI command tables; scheduled-job definitions; queue consumers. Follow them inward: delivery usually names the business operations the system offers. |
| **Module boundaries** | Top-level directories under the source root; build-file modules/packages; import graph seams (many imports one way, few the other = a real boundary). |
| **Domain types** | Structs/classes/records named for business nouns; schema tables and their ORM/model counterparts; request/response payload types at the delivery edge. |
| **Identity** | Primary-key columns; `id` fields on domain types; single-value wrapper types around key types. A type referenced everywhere by its id is a root-shaped thing; a type only ever held inside another is owned-shaped. |
| **Transaction boundaries** | Explicit transaction/commit blocks; ORM session/unit-of-work scopes; `BEGIN`/`COMMIT` in SQL strings; framework transaction annotations/decorators. Whatever loads and saves inside one scope is grouped as coded — that grouping is your aggregate-candidate evidence. |
| **Validation / invariants** | Constructors/factories that reject invalid input; guard clauses and early returns in mutating operations; named error types/messages for rule violations; schema CHECK/UNIQUE/FK constraints. Error-message strings are usually named business rules — collect them verbatim. Note *where* each rule lives: on the type (rich signal) vs at the delivery edge only (anemic signal). |
| **State machines** | Status/type fields and their enums/literal sets; `switch`/`match`/if-chains on status; transition-guard conditions. Map allowed transitions from the guards, not from the value list alone. |
| **Schema & migrations** | Migration files/directories; DDL scripts; ORM schema declarations. Table/column names, CHECK constraints, indexes, and foreign keys are usually the strongest vocabulary + invariant evidence — read them early. |
| **Data access** | Repository-like classes/modules if any; otherwise direct ORM/query calls in services or handlers; raw SQL strings. Query and method names often encode business operations verbatim. Record the actual shape — do not invent a repository layer that isn't there. |
| **Events / side effects** | Published messages (broker/topic names), outbox tables, hooks/callbacks/listeners registered around mutations, jobs dispatched after a state change. Distinguish business-fact events from technical notifications (cache invalidation, audit writes) and label both. |
| **Integration points** | Outbound HTTP/RPC clients, SDK wrappers, webhook receivers (look for signature verification), queue producers/consumers. Route paths, topic strings, and external payload field names are published-language evidence — record verbatim. |
| **Configuration** | Env-var reads, typed config/settings classes or files, `.env` templates. Config field names/defaults often encode business tunables (limits, thresholds) — rules evidence, not just plumbing. |
| **Tests** | Test files/directories mirroring the source; test case names (they are usually rule statements: "rejects X when Y"); fixture/factory definitions. Read tests as as-documented evidence — often the crispest available spec. |
| **As-documented veins** | Doc comments on exported/public items; API specs (OpenAPI/GraphQL/protobuf sources); README/docs examples; schema comments; UI copy and form labels. These corroborate (or contradict) the as-coded reading — divergences are hotspots. |

## Reading the model shape

- **Rich as-coded:** behaviour and invariant checks live *on* the business types — validated constructors/factories, command-style methods that guard then mutate, private state with accessors. Services (if any) coordinate: load, call domain methods, persist.
- **Anemic as-coded:** business types are data bags (fields/properties only, often mirroring table columns); all rules live in service/handler functions that read and mutate those bags; validation only at the delivery edge; invariants absent or scattered. Record this plainly — "no aggregates found, behaviour lives in services" is a finding, not a failure.

## Pitfalls for extraction

1. **Generated code is not evidence.** Generated clients, ORM/migration output, parser/stub trees, and vendored dependencies look deceptively domain-shaped. Extract vocabulary from their *sources* (specs, schemas, hand-written files), never from generated files.
2. **Framework magic hides wiring.** Decorators/annotations, middleware, signal/hook registries, and dependency-injection containers wire entry points, transactions, and side effects invisibly. Grep for registration sites before concluding any behaviour or boundary is absent.
3. **Edge contracts are not domain types.** Request/response DTOs, schemas, and wire formats describe the boundary, not necessarily the model. Follow what the code converts them into before labeling anything a domain type.
4. **Delivery code often *is* the domain (as coded).** In legacy systems the rules frequently live inline in handlers/controllers between parsing input and touching the database. There may be no domain layer to find — extract the rules from where they actually are, labeled as-coded.
