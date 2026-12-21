# modules/posttypes-basic

Official Lesstruct module: the `post` + `page` content types and the
post-type registry host.

## Layout (module template)

```
module.go            # kernel.Module + capabilities (single registry-facing file)
api/                 # HTTP handlers + legacy envelope (delivery layer)
domain/              # registry service, entities, validation (moved from internal/domain/posttype)
store/               # SQL adapter persisting runtime-managed types
migrations/          # post_types table, one directory per driver
admin/               # admin-shell manifest (Post Types page entry)
testutil/            # kernel fixture for module tests
```

## Where a definition comes from

Every registered type carries a `Source`: `builtin` (post/page/media/comment),
`config` (loaded from `config.toml`), `module` (registered by module code),
or `runtime` (created through the API, the admin page, the assistant, or
the MCP tools).

Runtime types are the only ones that can change at runtime:

- `Create`, `Update`, and `Delete` on the domain service persist through
  the `PostTypeRepository` port first and only then touch the registry,
  so a failed save never leaves a phantom type. Without a repository
  (the default) the service is the plain in-memory registry and the
  write methods refuse with `ErrPostTypeRuntimeDisabled`.
- At startup the edition loads the stored rows after the config types,
  so a stored type **wins over a config type with the same slug**;
  built-in and reserved slugs are never taken from storage.
- Guards: reserved and built-in slugs cannot be created, duplicates
  refuse, 30 custom types and 40 fields per type are the caps, deleting
  (or removing/retyping a field) refuses while content still uses it.

## Capabilities

- `ContentTypeProvider` — declares `post` + `page` (protected) plus custom
  types (unprotected). The `media`/`comment` placeholders stay out: the
  media and comments modules claim those slugs when they land.
- `RouteProvider` — `GET /roles`, `GET /user_fields`
  (admin-gated via the injected resolver).
- `DualAuthProvider` — `GET /api/v1/post_types` (the role-scoped list),
  `POST /api/v1/post_types`, `PUT /api/v1/post_types/{slug}`,
  `DELETE /api/v1/post_types/{slug}`: on both realms (browser JWT+CSRF
  and API-key agents), writes admin-only, so the panel, the MCP tools,
  and scripts share one validated surface.
- `PublicRouteProvider` — `GET /post_types` (anonymous).
- `AdminExtensionProvider` — the Post Types page entry (`/post-types`).
- `Migrator` — the `post_types` table (`schema_migrations_posttypes_basic`),
  idempotent `CREATE TABLE IF NOT EXISTS` on every driver. No foreign
  key to `content_items`: the slug is indexed by the content side.

## Transfers

`GET /roles` and `GET /user_fields` are served here only until the users
module lands, which takes them over unchanged.
