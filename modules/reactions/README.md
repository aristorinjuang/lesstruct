# modules/reactions

Official Lesstruct module: reader gestures on every post — Clap (repeatable
applause, capped per reader per post, with a public count) and Read Later (a
private, one-per-post mark feeding a personal reading list).

## Layout (module template)

```
module.go            # kernel.Module + Migrator + RouteProvider + PublicRouteProvider
migrations/          # {sqlite,postgresql,mysql}/000001_reactions.{up,down}.sql (embed)
api/                 # browser + public handlers (kernel httpx envelope) + dto
domain/              # service, entities, validation, repository interfaces
domain/mocks/        # ReactionRepository testify mock (via make mock)
store/               # single-source repository on kernel.Dialect
admin/               # admin-shell manifest (read-later entry)
testutil/            # kernel fixture for module tests
```

## Handlers

Both browser and public surfaces are served from this module via
`RouteProvider` (authenticated `/api/v1/...`) and `PublicRouteProvider`
(anonymous `/api/v1/public/...`). No `routes.go` or `HandlerSet` change is
needed: core discovers both interfaces through the module registry.

## Migrations

Each module versions independently in its own `schema_migrations_<module>`
table (see `internal/database/modules.go`), so modules install and upgrade
without touching the core sequence. Module migrations stay idempotent
(`CREATE TABLE IF NOT EXISTS`).
