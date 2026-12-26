# Rust — extraction lens

Loaded when the project is Rust (`Cargo.toml`, `Cargo.lock`). Maps the neutral concepts of `extract.md` onto Rust idioms. Where-to-look hints only — writing guidance lives in the `ddd` skill's Rust stack file.

## Concept map

| Neutral concept | Where to look in Rust | Notes / pitfalls |
|---|---|---|
| **Entry points** | `fn main` in `src/main.rs` / `src/bin/*.rs`; Axum `Router::new().route(...)`, Actix `#[get]`/`web::scope`, Rocket routes; tonic gRPC services (`*.proto`); CLI (clap `Parser` structs); worker loops (`tokio::spawn`, consumer tasks) | Router builder calls give the delivery map — harvest `.route("…", post(handler))` lines first. |
| **Module boundaries** | Crate layout (workspace members), `mod` tree (`src/order/`), feature folders | `mod` ≠ context (language-first rule). A single-crate `src/` with domain files mixed with infra is a mud signal. |
| **Domain types** | Structs/enums named for business nouns; `serde` payload structs (DTOs); newtype wrappers (`struct OrderId(String)`) | `serde` structs at the edge are contracts, not domain types — follow what handlers convert them into. Enums encoding lifecycle state are strong domain evidence. |
| **Identity** | Newtype wrappers (`struct OrderId(Uuid)`), `uuid::Uuid` fields, `#[derive(…)]` primary-key-ish fields in ORM models (sqlx `FromRow`, sea-orm `Model`) | Newtype IDs = strong root evidence. Bare `Uuid` everywhere = weaker. |
| **Transaction boundaries** | sqlx `pool.begin()`, sea-orm `txn`, diesel `conn.transaction(\|conn\| …)`, explicit `BEGIN` | Closure/block scope of the tx as coded = grouping evidence (what loads/saves together). |
| **Validation / invariants** | Associated constructor functions returning `Result<Self, DomainError>` (`Order::place(...) -> Result<…>`); `try_from` impls; guard `match`es returning `Err(...)`; `debug_assert` (weaker — debug only, note it) | `Result`-returning constructors that reject invalid state are the Rust invariant idiom — harvest their error variants; each variant is usually a named business rule. |
| **State machines** | Enums (`enum OrderStatus { Placed, Confirmed }`); `match self.status { … }` transition guards; typestate patterns (`struct Order<S: State>` — strong rich signal); `machine` crates | Transitions encoded in the type system (typestate) or in guarded `&mut self` methods = rich-as-coded; status field + external `match` = anemic-as-coded. |
| **Schema & migrations** | `migrations/*.sql` (sqlx), diesel migrations (`migrations/*/up.sql`), sea-orm migration crates; schema comments in SQL | SQL migrations are usually the cleanest vocabulary + CHECK/FK evidence. Read early — Rust ORMs vary wildly in how much schema lives in code vs SQL. |
| **Data access** | Repository traits (`trait OrderRepository` — defined where consumed), sqlx query macros (`sqlx::query!` — SQL in source!), sea-orm `Entity`/`QuerySelect`, diesel `table!` macros | sqlx inline SQL strings are operations-as-coded — harvest query text and names. `table!` macro definitions double as schema evidence. |
| **Events / side effects** | `tokio::sync::mpsc` channels after mutations, `broadcast` channels, pub/sub crates, outbox tables, webhook tasks | Channels doing work after a state change are event-*ish* as coded — record mechanism + payload type names; don't relabel plumbing as domain events. |
| **Integration points** | `reqwest` calls, tonic clients, Kafka (`rdkafka`) producers/consumers, `lapin` (RabbitMQ), topic string literals | Topic strings, URL paths, request struct field names = published-language evidence, verbatim. |
| **Configuration** | `figment`/`config` crates, `std::env::var` reads, `Env` structs with typed fields, `.env.example` | Typed config structs = tunables inventory. |
| **Tests** | `#[cfg(test)] mod tests` inline modules, `tests/` integration dir, `#[test]` fn names (`rejects_order_when_stock_is_zero`) | Inline test modules sit *next to* the rules — often the crispest as-documented spec in Rust. |
| **As-documented veins** | Rustdoc comments (`///`, `//!`) on domain modules/types, `serde(rename)` wire names, OpenAPI (utoipa) annotations, README examples | Module-level `//!` docs in domain modules are frequently written business definitions. `rename` attributes give wire vocabulary. |

## Reading the model shape

- **Rich as-coded:** private fields + validated associated constructors returning `Result`; command methods `pub fn confirm(&mut self) -> Result<…, E>` with guards; typestate or enum state machines enforced on `self`; domain errors as enums with business-named variants; newtype IDs.
- **Anemic as-coded:** public-field structs (`pub struct Order { pub id: Uuid, pub status: String, … }`) mirroring tables; free functions in `service` modules taking `&Order`/`&mut Order` and mutating fields directly; validation only in handler-layer request structs; status as bare `String`.
- **Enum-state middle:** a status enum + free-function transitions is *structured anemic* — rules exist but live off the type. Record precisely where transition validity is decided.

## Pitfalls for extraction

1. **Ownership/borrowing hides the flow.** `&mut self` methods, `take()`/`mem::replace`, and typestate consumption (`fn confirm(self) -> Order<Confirmed>`) mean state changes may *move* values rather than mutate in place — trace ownership to reconstruct operations; don't miss transitions that consume `self`.
2. **`pub` fields everywhere** in legacy Rust services — check whether fields are public-by-design (DTOs) or public-by-neglect (domain structs). Only the latter is shape evidence.
3. **Macro-generated code** (serde derives are fine; diesel `table!`, axum macros, tonic stubs are generated) — extract from macro *inputs* (the `table!` definition, the `.proto`), not expanded output.
4. **Error enum archaeology:** `thiserror` enums with variants like `InsufficientStock` are named business rules — collect the full variant list per module; it's often the single richest invariant source.
