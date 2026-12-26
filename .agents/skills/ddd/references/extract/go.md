# Go — extraction lens

Loaded when the project is Go (`go.mod`, `go.sum`, `go.work`). Maps the neutral concepts of `extract.md` onto Go idioms. Where-to-look hints only — how to *write* Go DDD lives in the `ddd` skill's Go stack file.

## Concept map

| Neutral concept | Where to look in Go | Notes / pitfalls |
|---|---|---|
| **Entry points** | `cmd/*/main.go` (one per binary); `net/http` handler registrations (`http.HandleFunc`, router `GET/POST`); gRPC server registrations; cobra/urfave CLI commands; `robfig/cron`/ticker jobs; queue consumer loops | Handlers often contain the *real* business flow in legacy Go — read them, don't assume they're thin. |
| **Module boundaries** | `internal/` vs `pkg/`; one package per concept (`internal/order/`); `go.work` workspaces; `services/` in monorepos | Go packages are *compilation* units, not contexts — apply the language-first rule; a package split is a hint only. |
| **Domain types** | Exported structs in domain-ish packages (`internal/domain`, `internal/order`); struct fields + JSON tags; protobuf message types (`*.proto` compiled output is generated — read the `.proto`) | GORM/sqlc model structs are *persistence shapes*, not necessarily domain types — check whether behavior (methods) lives on them or elsewhere. |
| **Identity** | `ID string` fields; typed aliases (`type OrderID string`); DB primary keys in migrations; UUID/ULID fields | A bare `string` id referenced everywhere is still root-shaped evidence; a typed alias is stronger. |
| **Transaction boundaries** | `db.BeginTx`, GORM `Transaction(func(tx *gorm.DB) error)`, `sqlx`/`sqlc` explicit tx; unit-of-work wrappers | The tx scope *as coded* is your aggregate-candidate evidence — whatever loads/saves inside one tx is grouped as coded, rightly or wrongly. |
| **Validation / invariants** | Constructor functions (`NewOrder(...)` returning `(*Order, error)`); guard returns early in methods; sentinel errors (`var ErrOrderClosed = errors.New(...)`) declared at package level | Sentinel errors are a gold mine: each one usually *is* a named business rule. Collect them all. |
| **State machines** | Typed int/string constants (`type OrderStatus int; const (StatusPlaced …)`); `switch` on status fields; transition guards (`if o.status != StatusPlaced { return Err… }`) | Map the allowed transitions from the guards, not from the constant list alone. |
| **Schema & migrations** | `golang-migrate` (`migrations/*.up.sql`), `goose` (`*.sql` with `+goose Up`), Atlas, GORM `AutoMigrate` | Migrations are usually the strongest vocabulary evidence (table/column names, CHECK constraints, indexes = invariants). Read them before the Go code. |
| **Data access** | `database/sql`, GORM, sqlc (`queries/*.sql` + generated `*.sql.go` — read the `.sql`), `ent` schemas | sqlc query names are often verbatim business operations — harvest them. |
| **Events / side effects** | Published messages (broker client `Publish` calls); outbox tables; hook/callback fields; goroutine/channel fan-out after a mutation; `context.AfterFunc`, event-emitter libs | Channels/goroutines doing work after a state change are event-*ish* patterns — record as observed mechanism, not as "domain events" unless the payload is a business fact. |
| **Integration points** | HTTP clients (`http.Client` calls to other services), gRPC client stubs, Kafka/NATS/RabbitMQ/SQS topics, webhook handlers, SDK wrappers | Topic names and external DTO fields are published-language evidence — record verbatim. |
| **Configuration** | `os.Getenv`, envconfig/viper/mapstructure structs, `flag` packages, `.env` templates | Config struct fields often name business tunables (thresholds, limits) — they are rule evidence, not just plumbing. |
| **Tests** | `*_test.go` alongside code; table-driven tests (`tests := []struct{…}`) | Test case names and table rows are an executable spec of rules — often richer than the code's own comments. Read them as as-documented evidence. |
| **As-documented veins** | JSON tags (`json:"order_id"`), `db:`/`gorm:` tags, protobuf field names, OpenAPI specs, exported doc comments | Tags are where the *integration* vocabulary lives; doc comments on exported identifiers are frequently the only written business definitions. |

## Reading the model shape

- **Rich as-coded:** behavior on the struct — methods with pointer receivers (`func (o *Order) Confirm() error`) that guard and mutate; constructors (`NewX`) that reject invalid state; unexported fields with exported accessors. Interfaces defined near their *consumers* (idiomatic Go) that the domain types satisfy.
- **Anemic as-coded:** plain structs with only exported fields (especially GORM-tagged twins of the schema); all rules in `service.go`/`handler.go` functions taking those structs as parameters; validation only at the handler edge; "repositories" that are just SQL helpers. Struct embedding of an `AggregateRoot`-like base is a (rare) strong rich signal.
- `context.Context` plumbing through every signature is infrastructure noise, not domain signal — ignore it when judging shape.

## Pitfalls for extraction

1. **Generated code** (`*.pb.go`, sqlc `*.sql.go`, ent generated trees, mocks) — never extract vocabulary from generated files; read their sources (`.proto`, `.sql`, schemas) instead.
2. **Handler-heavy legacy Go:** many inherited Go services put *all* logic in handlers with raw SQL inline. The "domain" then lives between `r.ParseForm` and `db.Exec` — extract it from there, labeled as-coded, and expect the gate's complexity evidence to come from handlers + migrations, not from a domain package that may not exist.
3. **Interface at consumer:** a `Repository` interface living in the *service* package (not the domain package) is idiomatic Go, not a layering smell — record where it is before judging shape.
4. **Money as `float64`** and **status as raw `string`** are common legacy shapes — record them as-coded; don't silently "improve" them into value objects/enums in the model.
