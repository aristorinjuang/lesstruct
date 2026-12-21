# Lesstruct API Reference (`/api/v1`)

Lesstruct exposes a versioned, API-key-authenticated REST API at `/api/v1` for creating, reading, updating, and deleting **Content** and **Media** — plus the commerce admin surface (catalog, orders, payments, invoice settings) on eCommerce builds, and media deletion. It is designed for programmatic consumers — [`lesstruct-cli`](cli.md), MCP servers (see [`lesstruct-mcp`](mcp.md)), AI agents (Claude Code, OpenCode, Hermes, …), and human integrators — and accepts Markdown as a first-class authoring format.

This reference documents the **implemented** surface. For the design intent, see `_bmad-output/planning-artifacts/architecture-ai-cli.md`.

## Overview

- **Base URL.** The API is served from the same origin as your Lesstruct server, under the `/api/v1` prefix. Example: `https://your-lesstruct.example/api/v1/content`.
- **Transport.** HTTPS in production. All request and response bodies are `application/json`, except media upload which is `multipart/form-data`.
- **Authentication.** Every `/api/v1` request carries an API key as a Bearer token (see [Authentication](#authentication)). `/api/v1` is **Bearer-only** — there is no cookie/JWT fallback.
- **Versioning.** The `v1` URL segment pins the contract. Breaking changes ship under a new version segment.
- **JSON conventions.** Keys are `camelCase`. Strings are UTF-8. Timestamps are ISO 8601 strings.

## Authentication

Requests authenticate with a personal API key in the `Authorization` header:

```http
Authorization: Bearer lesstruct_a1b2c3d4e5f6_<secret>
```

The key string has the format `lesstruct_<keyID>_<secret>`:

- `lesstruct_` — a recognizable prefix (like GitHub's `ghp_`), so keys are easy to detect in logs and scanners.
- `keyID` — 12 hex characters (e.g. `a1b2c3d4e5f6`). This is the public, safely-displayable identifier.
- `secret` — 32 hex characters (≥128 bits). It is stored only as a salted hash and is **never** logged.

### Creating keys

API keys are created in the admin panel under **Profile → API Keys** (this is a browser/JWT action, not part of `/api/v1`). When you create a key:

1. You give it a human-readable **name** (e.g. "Claude Code").
2. The **full key string** is shown **exactly once**, with a copy button and a "you won't see this again" warning. Save it immediately.
3. Thereafter, the key is displayed only as its prefix (`lesstruct_a1b2c3d4e5f6••••`).

You can **revoke** a key at any time from the same view; revoked keys immediately stop authenticating.

### Logging hygiene

Only the `keyID` is ever logged — the secret and the full key string are redacted in all log output. Integrators should apply the same redaction in their own logs.

### Authorization

A key acts **as the user who created it**. It inherits that user's role and permissions, and every operation is scoped to that user's own resources (you can only list/read your own content and media, unless your role is Admin). Lesstruct's existing role-based access control governs every request unchanged.

### Realms

`/api/v1` is Bearer API-key-only; browser admin routes accept the `lesstruct_jwt` HttpOnly session cookie (or a Bearer JWT for compatibility — a present header wins). Sending an API-key-shaped Bearer (`lesstruct_…`) to a browser-only route returns `401 JWT_REQUIRED` (use a cookie or JWT there) instead of the generic `INVALID_TOKEN` a malformed JWT returns. Shared admin paths — media list/get/delete and the commerce surface (catalog, orders, payments, invoice settings) — dispatch by credential instead: an API-key Bearer runs the agent chain, anything else the browser chain, with the same capability checks on both. `POST /api/auth/logout` ends the browser session: it bumps the account's `token_version` so previously issued cookies and Bearers stop validating, and clears the cookie with matching attributes.

### Browser sessions

Browser login is two-step with mandatory email MFA. `POST /api/auth/login` checks the password and returns an MFA challenge (`mfaRequired`, `challengeToken`, `emailHint`); it never issues a session. `POST /api/auth/mfa/verify` consumes the emailed 6-digit code and sets the `lesstruct_jwt` cookie (`HttpOnly`, `SameSite=Lax`, `Path=/`, `Secure` exactly on HTTPS, lifetime matching the token expiry) and a readable `lesstruct_auth` hint (same scope and expiry) alongside it so the theme can skip anonymous `/api/profile` probes — the response body carries only the user (`{data: {user: {id, username, role}}}`, no token). Both `mfa/verify` and `logout` require CSRF validation (same-origin requests pass automatically; cross-origin clients must send `Origin` and be allowlisted).

The cookie is sent automatically on same-origin `fetch` calls; cross-origin clients must use `credentials: 'include'` with an allowlisted origin (`Access-Control-Allow-Credentials` is set for allowlisted origins). Logout (`POST /api/auth/logout`, CSRF + session required) revokes **all** of the account's sessions at once by bumping `token_version` — every device is signed out, and previously issued cookies and Bearer JWTs stop validating. Programmatic (non-browser) clients must use API keys instead of the login endpoints: no login JSON response contains a token anymore.

## Conventions

### Response envelope

All responses use a uniform envelope with three optional top-level keys: `data`, `error`, and `meta`.

**Single resource** (create / get / update, and single media get):

```json
{
  "data": { "content": { "id": 7, "title": "Hello", "..." : "..." } }
}
```

**List** (content list, media list) — `data` is a **bare array**, not wrapped in an object:

```json
{
  "data": [ { "id": 7, "..." : "..." }, { "id": 6, "..." : "..." } ],
  "meta": { "pagination": { "nextCursor": "Ng", "hasMore": true } }
}
```

> **Watch the asymmetry.** A single content item is `{"data":{"content":{…}}}` (wrapped under `content`), but a list is `{"data":[…]}` (bare array). This is intentional and is the most common source of client bugs. Empty lists render as `"data":[]` (the key is always present).

**Error:**

```json
{
  "error": { "code": "VALIDATION_ERROR", "message": "title is required and must be between 1 and 200 characters" }
}
```

### Pagination

List endpoints use **cursor** (keyset) pagination, which is stable across inserts and deletes (unlike offset pagination).

| Parameter | Default | Range | Notes |
|---|---|---|---|
| `limit` | `50` | `1`–`100` | Missing/invalid/negative → `50`; over `100` → clamped to `100`. |
| `cursor` | _(omit)_ | opaque | Omit for the first page. Pass the `nextCursor` from the previous response. |

The cursor is an opaque, unpadded base64url token encoding the id of the last item on the current page. Do not construct or inspect it — treat it as opaque and echo it back. An invalid cursor returns `400 VALIDATION_ERROR "Invalid cursor"`.

The response includes `meta.pagination`:

- `nextCursor` — present **only** when `hasMore` is `true`. Pass it as the next request's `cursor`.
- `hasMore` — whether another page exists.

```bash
# First page
curl -H "Authorization: Bearer lesstruct_a1b2c3d4e5f6_<secret>" \
  "https://your-lesstruct.example/api/v1/content?limit=50"

# Next page (use the nextCursor from the previous response)
curl -H "Authorization: Bearer lesstruct_<...>" \
  "https://your-lesstruct.example/api/v1/content?limit=50&cursor=Ng"
```

Lists are **scoped to the caller's own resources** — an API key cannot enumerate another user's content or media (Admin-role keys excepted, per the role inheritance above).

### Visibility (no-enumeration model)

To avoid disclosing which resources exist, operations on a resource you don't own (and aren't an Admin for) return `404 NOT_FOUND` — **never** `403 FORBIDDEN`:

- **Drafts** are readable only by their owner.
- **Published** content is readable by any authenticated key.
- `GET`/`PUT`/`DELETE` on a resource you don't own → `404 NOT_FOUND` (existence is not disclosed).

## Roles

`GET /api/v1/roles` requires authentication and returns the registered role catalog **plus** the caller's own capabilities. The admin UI uses it to populate the role dropdown in user management and to gate navigation/forms — clients should derive UI decisions from `data.me`, never hardcode role names.

Response:

```json
{
  "data": {
    "roles": [
      {
        "name": "Admin",
        "allTypes": true,
        "publish": true,
        "media": true,
        "comments": true,
        "isAdmin": true
      },
      {
        "name": "Journalist",
        "postTypes": ["article"],
        "allTypes": false,
        "publish": true,
        "media": false,
        "comments": true,
        "isAdmin": false
      }
    ],
    "me": {
      "role": "Journalist",
      "postTypes": ["article"],
      "publish": true,
      "media": false,
      "comments": true,
      "isAdmin": false
    }
  },
  "error": null,
  "meta": { "timestamp": "..." }
}
```

- `data.roles[]` — every registered role (built-ins plus any `[[role]]` overrides/extensions). Fields: `name`, `postTypes` (omitted when `allTypes`), `allTypes`, `publish`, `media`, `comments`, `isAdmin`.
- `data.me` — the caller's capabilities: `role` (their role name), `postTypes` (post-type slugs they may manage; all types when Admin), `publish`, `media`, `comments`, `isAdmin`.
- When the instance was started without a role registry (legacy config), the endpoint returns `404 roles_unavailable` — fail closed, never an empty grant.
- The caller's capabilities also gate the other endpoints: the role-scoped `GET /api/v1/post_types` returns only the manageable types, and create/update/publish/delete on other types return `403 FORBIDDEN` (`ErrForbiddenPostType` / `ErrForbiddenPublish`).

## Post Types

Every registered type carries a `source` — where its definition came from: `builtin` (`post`/`page`/`media`/`comment`), `config` (from `config.toml`), `module` (registered by module code), or `runtime` (created at runtime and stored in the `post_types` table). Only runtime types can be changed or deleted at runtime; every other source is read-only through the write endpoints below. Runtime types are wired by the blog edition; on an edition without the runtime store (including commerce) the write endpoints answer `404 post_type_runtime_disabled`. Stored runtime types load after the config types at startup and win over a config type with the same slug.

`GET /api/v1/post_types` is dual-realm and role-scoped, and `POST /api/v1/post_types`, `PUT /api/v1/post_types/{slug}`, and `DELETE /api/v1/post_types/{slug}` are admin-only on **both** realms — the browser session and an Admin API key reach the same handlers (the MCP `post_type_create`/`post_type_update`/`post_type_delete` tools call them, and `post_type_update` reads the list to carry omitted fields forward). Bodies are strict-decoded (unknown fields refused; there is no `source` field — the server assigns `runtime`):

```json
{
  "name": "Recipe",
  "slug": "recipe",
  "description": "Cooked things",
  "supports": ["title", "content"],
  "fields": [
    {"name": "Price", "slug": "price", "type": "number", "required": true},
    {"name": "Category", "slug": "category", "type": "select", "options": ["Pastry", "Bread"]}
  ],
  "systemFields": [],
  "hidden": false
}
```

Field types are `text`, `textarea`, `number`, `date`, `datetime`, `email`, `url`, `select`, `checkbox`, `multiselect`, `list`, `gallery` (select/multiselect require `options`). Caps on runtime types: 30 custom types per site, 40 fields per type. The slug cannot change on update — the path names the type and the body replaces its definition. On update, omitted `fields`/`systemFields` keep the current lists — a rename-only body is safe for those two lists only; every other property is taken from the body as sent (omitted `description`, `name_id`, and `description_id` become empty, omitted `hidden` becomes false, and `supports` must be sent), so send the current values to keep them. Send an explicit empty list to remove all fields. Removing a field or changing its type is refused while content holds a value for it.

| Error | HTTP | Meaning |
|---|---|---|
| `post_type_runtime_disabled` | 404 | The edition did not wire the runtime store. |
| `post_type_not_found` | 404 | No type with that slug. |
| `INSUFFICIENT_PERMISSIONS` | 403 | Caller is not an administrator (or no resolver is attached). |
| `post_type_read_only` | 403 | The type is built-in, config, or module defined. |
| `post_type_exists` | 409 | Create with a slug that is already registered. |
| `post_type_has_content` | 409 | Delete (or field removal/retype) while content uses it; `error.details` carries `count` (and `field` for field refusals). |
| `post_type_referenced` | 409 | Delete while a `[[role]]` entry's `post_types` or `[reactions] post_types` still names the slug; `error.details` carries `slug` and the referring `references` — remove the reference from `config.toml` and restart first. |
| `post_type_changed` | 409 | Update raced another committed update: the definition changed since this update was read, so re-read the type and retry against the fresh definition. |
| `post_type_count_unavailable` | 503 | Counting the content (or field values) this change must guard failed — for example a very large type's scan timed out. Retry shortly. |
| `post_type_reserved` | 422 | Create with a built-in or platform-reserved slug. |
| `post_type_invalid` | 422 | Definition fails validation; `error.details.fields` lists each wrong field. |

Create answers `201` with the stored definition; update answers `200`; delete answers `204`. A created or changed type is visible in `GET /api/v1/post_types` and `GET /api/v1/public/post_types` immediately, without a restart.

## Content

The Content resource lets you publish posts, pages, and other content types over the API. Content is stored as canonical **Tiptap JSON**; you may submit Markdown and let the server convert it (see [Authoring in Markdown](#authoring-in-markdown)).

### Content object

```json
{
  "id": 7,
  "title": "Hello world",
  "slug": "hello-world",
  "body": "{\"type\":\"doc\",\"content\":[{\"type\":\"paragraph\",...}]}",
  "status": "published",
  "postType": "post",
  "language": "en",
  "tags": ["intro", "demo"],
  "customFields": { "subtitle": "My first post" },
  "author": "Ari",
  "createdAt": "2026-06-15T10:00:00Z",
  "updatedAt": "2026-06-15T10:00:00Z"
}
```

| Field | Type | Notes |
|---|---|---|
| `id` | int | Stable identifier. |
| `title` | string | 1–200 chars. |
| `slug` | string | URL slug. **Immutable via the agent API**: on create, any authenticated user may supply a custom slug (validated, unique per language); otherwise it is auto-generated from the title. The slug can never be changed via agent update — editing the title does not regenerate it (it is the public URL). The browser admin surface (`PUT /api/v1/content_items/{id}`) accepts a slug change while the item is a draft (409 `slug_immutable` once published). |
| `body` | string | The canonical content — a Tiptap JSON document string. |
| `status` | string | `"draft"` or `"published"`. |
| `postType` | string | Content type (e.g. `post`, `page`), from your configured post types. |
| `language` | string | Language code. Settable on create/update; must be in the server's configured `languages` list, else 400 `ErrInvalidLanguage`. |
| `tags` | string[] | Tags. Settable on create/update; normalized server-side (lowercased, trimmed, deduped, length-bounded) via `ValidateTags`. |
| `customFields` | object | TOML-defined, server-validated custom-field values. |
| `author` | string | Display name of the author. Read-only — derived from the API key's user. |
| `createdAt` / `updatedAt` | string | ISO 8601 timestamps. |

### Create content

```http
POST /api/v1/content
```

**Request body:**

```json
{
  "title": "Hello world",
  "body": "# Hello\n\nThis is my first post.",
  "format": "markdown",
  "postType": "post",
  "customFields": { "subtitle": "My first post" },
  "isPublished": true
}
```

| Field | Required | Notes |
|---|---|---|
| `title` | yes | 1–200 chars. |
| `body` | yes | The content. With `format: markdown` it is Markdown (converted server-side to Tiptap); with `format: tiptap` (the default) it must be a valid Tiptap JSON document string; with `format: html` it is raw HTML stored as-is (sanitized on write). |
| `format` | no | `"markdown"`, `"tiptap"`, or `"html"`. Defaults to `"tiptap"`. Matched case-insensitively after trimming leading/trailing whitespace. `"html"` stores raw HTML directly — no TipTap conversion. |
| `postType` | no | Content type. |
| `tags` | no | Array of tag strings. Server normalizes (trim, lowercase, dedupe, length-bound) via `ValidateTags`; an invalid tag returns 400 `VALIDATION_ERROR`. |
| `language` | no | Language code (e.g. `"en"`, `"id"`). Must be in the server's configured languages list (`config.toml` `[languages]`); an unknown code returns 400 `VALIDATION_ERROR` (`ErrInvalidLanguage`). |
| `slug` | no | A custom slug (lowercase letters, digits, hyphens, and dots; 1–200 chars; must not start or end with a dot and must not contain `..`; unique per language, else 400 `ErrSlugAlreadyExists`). Omit to auto-generate from the title. The slug is **immutable once the item is published** — see [Update content](#update-content). |
| `featuredImage` | no | Explicit featured image: an `http(s)` URL or a root-relative media path (`/uploads/...`). Wins over the body-derived image in public responses and og:image; empty keeps the fallback. Invalid shapes return 400 `VALIDATION_ERROR`. |
| `customFields` | no | Custom-field values, validated through the same path the admin uses. Array-type fields (`multiselect`, `list`, `gallery`) accept legacy single-string input (comma- / newline-separated) and canonicalize to JSON arrays on storage — see [configuration.md](configuration.md#field-rules). Admin-managed **system fields** (declared per post type) are rejected here with `400 VALIDATION_ERROR` — set them via [Set system fields](#set-system-fields). |
| `translationGroupId` | no | ID of an existing content item whose translation group this item joins. The server validates the ID exists; a miss returns 400 `ErrTranslationGroupNotFound`. |
| `isPublished` | no | `true` → `"published"`; `false`/omitted → `"draft"`. |

**Response** `200 OK`:

```json
{ "data": { "content": { "id": 7, "title": "Hello world", "slug": "hello-world", "..." : "..." } } }
```

> Create returns `200 OK` (not `201 Created`) by design — consistent with the other `/api/v1` success responses.

> Creating directly with `isPublished: true` runs the full publish pipeline: SEO metadata is auto-generated (when the SEO service is configured) and the `AfterPublish` plugin hook fires — equivalent to create + [`/publish`](#publish-content). Creating as a draft (the default) only fires `AfterCreate`.

Errors: `400 VALIDATION_ERROR` (bad/missing fields, invalid Tiptap, custom-field validation, or Markdown that converts to Tiptap the server rejects — see [Authoring in Markdown](#authoring-in-markdown)).

### Get content

```http
GET /api/v1/content/{id}
```

**Response** `200 OK`: `{"data":{"content":{…}}}`.

Returns `404 NOT_FOUND` if the content does not exist **or** you are not allowed to read it (a draft owned by someone else). Published content is readable by any authenticated key.

### List content

```http
GET /api/v1/content?limit=50&cursor=<cursor>&tag=foo&tag=bar&language=en&status=draft&post_type=post&author=alice&search=golang
```

Returns the caller's own content (drafts and published), newest-first, using [cursor pagination](#pagination). All filters AND together with the cursor; pass multiple `tag` values to AND-of-tags (the post must carry every tag).

Query parameters:

| Param        | Type                | Notes |
|--------------|---------------------|-------|
| `limit`      | int                 | Default 50, max 100. |
| `cursor`     | string              | Opaque token from a previous list call. |
| `tag`        | string (repeatable) | AND-of-tags — the post must carry every tag. |
| `language`   | string              | Filter by language code. |
| `status`     | `draft` \| `published` | Unknown values return `400 VALIDATION_ERROR`. |
| `post_type`  | string              | Filter by post type. |
| `author`     | string              | **Admin only.** Non-admins receive `403 FORBIDDEN`. |
| `search`     | string              | Title / meta-description substring (case-insensitive). Min length 2; shorter values are dropped. |

**Response** `200 OK`:

```json
{
  "data": [ { "id": 7, "..." : "..." }, { "id": 6, "..." : "..." } ],
  "meta": { "pagination": { "nextCursor": "Ng", "hasMore": true } }
}
```

### Update content

```http
PUT /api/v1/content/{id}
```

Accepts `title`, `body`, `format`, `postType`, `customFields`, `isPublished`, `tags`, `language`, and `featuredImage` (absent keeps the stored reference, `""` clears it). SEO metadata (`metaDescription`, `ogTitle`, `ogDescription`), `allowComments`, and `translationGroupId` are **preserved from the existing item** and cannot be changed via this endpoint — any values you send for them are ignored. The `slug` is **immutable via this endpoint** and never changes on update (editing the title does not regenerate it — it is the public URL); any `slug` you send here is ignored. `format: markdown` converts the body to Tiptap before storing. `format: html` stores raw HTML directly.

**Response** `200 OK`: `{"data":{"content":{…}}}` with the updated item.

Status transitions through this endpoint fire the plugin hooks: entering the published state fires `AfterPublish` (`hook_after_publish`), and leaving it (published → draft or any other status) fires `AfterUnpublish` (`hook_after_unpublish`). Non-status edits fire `BeforeSaveContent` as usual.

Returns `404 NOT_FOUND` if the item does not exist or you are not its owner (and not Admin) — existence is not disclosed (see [Visibility](#visibility-no-enumeration-model)). Errors: `400 VALIDATION_ERROR`.

### Delete content

```http
DELETE /api/v1/content/{id}
```

**Response** `204 No Content` (empty body) on success. A subsequent `GET` returns `404 NOT_FOUND`.

Deletion fires the `BeforeDeleteContent` plugin hook (`hook_before_delete`) **before** the row is removed, with the full content payload including plugin-managed system fields (`userId` is the content's author). A hook error aborts the delete and maps to `500 INTERNAL_SERVER_ERROR`; the hook's result is discarded.

The item's `content_aliases` rows are removed along with the content (before the content row itself), so legacy URLs never point at a deleted item; a later re-import re-points any pre-existing dangling alias onto the newly imported item.

Returns `404 NOT_FOUND` if the item does not exist or you are not its owner (and not Admin).

### Publish content

```http
POST /api/v1/content/{id}/publish
```

Standalone status-toggle verb. No request body. On the **draft → published** transition the server auto-generates SEO metadata (when the SEO service is configured) and fires the `AfterPublish` plugin hook. Publishing an already-published post is a **200 no-op**: the row is persisted unchanged, no hook fires, no SEO is regenerated.

**Response** `200 OK`: `{"data":{"content":{…}}}` with the item now in `status: "published"`.

Returns `404 NOT_FOUND` if the item does not exist or you are not its owner (and not Admin) — existence is not disclosed. Errors: `400 VALIDATION_ERROR` (bad id).

```bash
curl -X POST -H "Authorization: Bearer lesstruct_a1b2c3d4e5f6_<secret>" \
  "https://your-lesstruct.example/api/v1/content/7/publish"
```

### Unpublish content

```http
POST /api/v1/content/{id}/unpublish
```

Standalone status-toggle verb. No request body. Sets `status: "draft"`. On the **published → draft** transition the server fires the `AfterUnpublish` plugin hook (`hook_after_unpublish`); the `AfterPublish` hook is never fired here (it is wired to the draft → published edge only). Unpublishing an already-draft post is a **200 no-op**: no hook fires, the row is persisted unchanged.

**Response** `200 OK`: `{"data":{"content":{…}}}` with the item now in `status: "draft"`.

Returns `404 NOT_FOUND` if the item does not exist or you are not its owner (and not Admin). Errors: `400 VALIDATION_ERROR` (bad id).

```bash
curl -X POST -H "Authorization: Bearer lesstruct_a1b2c3d4e5f6_<secret>" \
  "https://your-lesstruct.example/api/v1/content/7/unpublish"
```

### Set system fields

```http
PUT /api/v1/content/{id}/system-fields
```

Sets the admin-managed **system fields** (e.g. `editorial_status`, `internal_notes` — declared per post type in `config.toml`) on a content item. **Admin only:** a non-Admin API key receives `403 FORBIDDEN`. This is the agent/Bearer-realm mirror of the admin panel's system-fields editor, so the CLI (`lesstruct-cli content system-fields <id> --field key=value …`) can set them with an Admin API key.

**Request body:**

```json
{ "systemFields": { "editorial_status": "published" } }
```

The server validates every key against the item's post-type system-field schema and every value's type — an unknown key returns `400 VALIDATION_ERROR` (`ErrUnknownSystemFieldKey`) and a value that fails the field schema returns `400 VALIDATION_ERROR` (`ErrSystemFieldValidation`).

**Response** `200 OK`: `{"data":{"content":{…}}}` with the updated item.

Returns `403 FORBIDDEN` if the key does not belong to an Admin. Returns `404 NOT_FOUND` if the item does not exist. Errors: `400 VALIDATION_ERROR`.

> System fields are **not** accepted inside `customFields` on [create](#create-content) or [update](#update-content) — they are rejected with a `400 VALIDATION_ERROR` naming the offending key. Use this endpoint instead.

> This endpoint also fires the `BeforeSaveContent` plugin hook (`hook_before_save`) with the merged content payload (including the admin-set values); the hook may adjust **system fields only**, and a hook error aborts the update (`500`). Regular custom-field changes returned by the hook are ignored.

> The authenticated admin is recorded as the item's `updatedBy` (audit), so the response's `updatedBy` is populated even for rows that were never edited since creation.

```bash
curl -X PUT -H "Authorization: Bearer lesstruct_a1b2c3d4e5f6_<secret>" \
  -H "Content-Type: application/json" \
  -d '{"systemFields":{"editorial_status":"published"}}' \
  "https://your-lesstruct.example/api/v1/content/7/system-fields"
```

## Media

Upload, retrieve, and list media (images). Media is deduplicated by content hash and stored with generated variants (e.g. WebP + thumbnails).

### Media object

```json
{
  "id": 12,
  "filename": "a1b2c3d4.webp",
  "originalFilename": "photo.jpg",
  "mimeType": "image/jpeg",
  "fileSize": 204800,
  "width": 1200,
  "height": 800,
  "altText": "A scenic mountain view",
  "isWebp": true,
  "hash": "a1b2c3d4e5f6...",
  "url": "/uploads/media/a1b2c3d4.webp",
  "variants": {
    "thumbnail": { "url": "/uploads/media/a1b2c3d4-200.webp", "width": 200 }
  },
  "createdAt": "2026-06-15T10:00:00Z",
  "updatedAt": "2026-06-15T10:00:00Z"
}
```

| Field | Type | Notes |
|---|---|---|
| `id` | int | Stable identifier. |
| `filename` / `originalFilename` | string | Stored / uploaded filename. |
| `mimeType` | string | Source MIME type (JPG/PNG/GIF/WebP). |
| `fileSize` | int | Bytes. |
| `width` / `height` | int | Pixel dimensions. |
| `altText` | string | Accessibility text. |
| `isWebp` | bool | Whether the primary stored file is WebP. (Note the key `isWebp`, not `isWebP`.) |
| `hash` | string | Content hash used for dedup. |
| `url` | string | URL to reference this media in content. Shape depends on the storage driver: **root-relative** with the default `local` driver (`/uploads/media/<file>` — resolves against the site origin) and **absolute** with the `s3` driver (`<STORAGE_S3_PUBLIC_BASE_URL>/<key>`). Both forms embed correctly in content bodies; render `<img src>` values as-is. |
| `variants` | object | Map of variant name → `{ "url", "width" }` (e.g. `thumbnail`). |
| `createdAt` / `updatedAt` | string | ISO 8601 timestamps. |

### Upload media

```http
POST /api/v1/media
Content-Type: multipart/form-data
```

The body is `multipart/form-data` with:

- **`file`** (required) — the image part (JPG, PNG, GIF, or WebP). A missing `file` part returns `400 VALIDATION_ERROR "file part is required"`.
- **`metadata`** — a JSON part: `{"altText":"A scenic mountain view"}`. A non-empty **`altText` is required** for accessibility. The part is optional only in the multipart sense: omitting it (or sending empty `altText`) causes the service to reject the upload with `400 VALIDATION_ERROR`. **Always send it.**

```bash
curl -H "Authorization: Bearer lesstruct_a1b2c3d4e5f6_<secret>" \
  -F "file=@photo.jpg" \
  -F 'metadata={"altText":"A scenic mountain view"}' \
  "https://your-lesstruct.example/api/v1/media"
```

**Response** `200 OK`: `{"data":{"media":{…}}}`.

| Status | Code | When |
|---|---|---|
| `200` | — | Uploaded; a new media item was created and stored. |
| `400` | `VALIDATION_ERROR` | Missing `file` part; unsupported/oversized file; empty `altText`. |
| `409` | `CONFLICT` | A file with the same content hash already exists. The upload is not stored; upload a different file or use the existing media's `url`. |
| `500` | `PRIVACY_SCAN_FAILED` (`privacy_scan_failed` in the browser realm) | SAM scan failed; the upload was rejected and nothing was stored. Only when `AI_SAM_API_KEY` is set. |
| `500` | `STORAGE_ERROR` (`storage_error` in the browser realm) | Storing the file or a thumbnail variant failed. `details` carries `{"category":"storage"}`. |
| `500` | `DATABASE_ERROR` (`database_error` in the browser realm) | Saving the media record failed. `details` carries `{"category":"database"}`. |
| `500` | `PROCESSING_ERROR` (`processing_error` in the browser realm) | Decoding, hashing, or transcoding the image failed. `details` carries `{"category":"processing"}`. |
| `500` | `INTERNAL_ERROR` (`internal_error` in the browser realm) | Anything else. The cause is logged server-side exactly once — media handlers never swallow it. |

> **Duplicate handling.** The API returns `409 CONFLICT` for a duplicate upload (rather than returning the existing item, as the admin panel does). This keeps the contract honest: the upload was not stored.

> **Privacy blurring.** When `AI_SAM_API_KEY` is set, the stored bytes are the blurred image: faces, plates, and nudity are blurred before hashing, so duplicates dedup on the blurred hash and variants inherit blurred pixels. Profile pictures keep faces visible. Imports and AI-generated images are not scanned in v1.

### Generate media (AI image)

```http
POST /api/v1/media/generate
Content-Type: application/json          # or multipart/form-data with references
```

Generates one image with the server's configured AI model (`AI_IMAGE_GENERATION_*`),
stores it in the caller's library, and returns the new media item. Generation can
take up to two minutes. The path is dual-realm: an API-key Bearer runs the agent
handler (`200` with `{"data":{"media":{…}}}`), anything else the browser admin
handler (`201` with the raw media object). Both realms accept the same body:

| Field | Type | Notes |
|---|---|---|
| `prompt` | string (required) | Image description, max 1000 characters. |
| `aspectRatio` | string | Ratio preset, e.g. `1:1`, `16:9`, `4:3`, `3:2`, `3:4`, `4:5`, `9:16` (any `W:H` within `1:3`–`3:1` is accepted). Maps to the model's closest native ratio; output is center-cropped only if the provider output misses the ratio. |
| `width` / `height` | int | Exact custom pixels, each `256`–`2048`, ratio within `1:3`–`3:1`. Generated at the closest native ratio, then center-cropped/resized to the exact size. |
| `og` | bool | Exact `1200×630` Open Graph preview. Mutually exclusive with `aspectRatio` and `width`/`height`. |
| `referenceMediaIds` | int[] | Existing library media reused as references (ownership-checked; admins may use any). Max 3 references total across ids and uploads. |
| `references` | file[] (multipart only) | New reference uploads (JPG/PNG/WebP, 10 MB each). |

Omitting every sizing field uses the server's configured default size. Errors:
`400 VALIDATION_ERROR` (agent) / `400 invalid_prompt|invalid_image_size|invalid_references|references_not_supported` (browser) for bad input, `503 NOT_CONFIGURED` / `503 not_configured` when AI image generation is not configured, `500 GENERATION_FAILED` / `500 generation_failed` when the provider fails.

```bash
curl -H "Authorization: Bearer lesstruct_a1b2c3d4e5f6_<secret>" \
  -H "Content-Type: application/json" \
  -d '{"prompt":"A sunset over the ocean","aspectRatio":"16:9"}' \
  "https://your-lesstruct.example/api/v1/media/generate"
```

### Get media

```http
GET /api/v1/media/{id}
```

**Response** `200 OK`: `{"data":{"media":{…}}}`.

Returns `404 NOT_FOUND` if the media does not exist or you are not its owner (and not Admin) — existence is not disclosed.

### Delete media

```http
DELETE /api/v1/media/{id}
```

Deletes a media item. Owners may delete their own media; deleting another
user's media requires the Admin role (`403 FORBIDDEN` otherwise, `404
NOT_FOUND` for a ghost id). Like the other co-owned media paths this is
dual-realm: an API-key Bearer runs the agent chain, anything else the
browser chain. **Response** `204 No Content` with an empty body.

### List media

```http
GET /api/v1/media?limit=50&cursor=<cursor>
```

Returns the caller's own media, newest-first, using [cursor pagination](#pagination). Same envelope as the [content list](#list-content): a bare `data` array plus `meta.pagination`.

> **Shared path note.** `GET /api/v1/media`, `GET /api/v1/media/{id}`, `DELETE /api/v1/media/{id}`, and `POST /api/v1/media/generate` are shared with the browser admin panel; the server dispatches to the agent handler when the request presents a `lesstruct_`-prefixed Bearer token, and to the browser handler otherwise. For agent clients this is transparent — always send the Bearer key. `POST /api/v1/media` (upload) is agent/Bearer-only. The browser admin handler speaks the **same contract**: `limit` (default `50`, clamped to `100`) plus `cursor`, returning the same bare-array list with `meta.pagination` — the admin media library pages through it with infinite scroll.

### Re-encode media library (one-time)

```http
POST /api/v1/media/reencode
```

Rewrites every stored original and variant in place at identical dimensions
(already-WebP files pass through sanitize-only; other formats transcode at
Quality 80) — same filenames, URLs,
and dimensions, so no content changes and no re-uploads. **Admin only:** unauthenticated requests
are rejected 401 by the credential middleware; a valid non-admin key gets
`403 INSUFFICIENT_PERMISSIONS` from the route guard (the handler additionally
requires an authenticated Admin principal) and nothing is rewritten. **One-time, operator-triggered use, never automatic:** lossy
re-encoding an already-q80 file loses a little quality per generation, so
run it once via `lesstruct-cli media
reencode` and do not wire it to login or startup.

**Response** `200 OK`: `{"data":{"processed":12,"skipped":0,"bytesBefore":123456,"bytesAfter":12345}}`.

| Field | Type | Notes |
|---|---|---|
| `processed` | int | Media records fully rewritten (every file succeeded). |
| `skipped` | int | Media records skipped after a per-file failure (the run continues). |
| `bytesBefore` / `bytesAfter` | int | Total stored bytes before/after for the processed records. |

## Comments

Create, list, delete, and moderate comments on a content item. The agent comment surface is **nested under the content namespace** (`/api/v1/content/{id}/comments`) so it is collision-free with the browser admin's `/api/v1/content_items/.../comments` and `/api/v1/comments` routes, and consistent with the rest of the agent surface (which keys everything by content id). New comments always start in the `pending` moderation status.

> **Comments can be disabled entirely.** With `[comments] enabled = false` in `config.toml`, **every** comment route in all three realms is unmounted — agent, public, and browser admin — and requests return `404`. `allowComments` is also forced to `false` on every content item, the admin UI hides all comment surfaces, and `POST /api/auth/register` returns `403 REGISTRATION_DISABLED`. See [configuration.md](configuration.md).

> **Browser-admin moderation queue.** The admin panel additionally exposes `GET /api/v1/comments/pending` (JWT + CSRF, **Admin only** — not part of the Bearer `/api/v1` agent surface). It returns every comment currently in the `pending` status across all content, each enriched with `contentId`, `contentTitle`, and `contentSlug` so the global moderation queue can link back to the originating post. The same response shape applies to the per-content admin route `GET /api/v1/content_items/{id}/comments`. All four moderation endpoints (pending list, per-content moderation view, status update, delete) enforce the `Admin` capability in-handler as well as at the router (`403 INSUFFICIENT_PERMISSIONS` otherwise).

> **Rendering comment text.** Comment text is validated on input (1–2000 chars, no HTML) and the built-in Go `html/template` theme auto-escapes it on output. It is, however, returned **verbatim** in the JSON API's `comment` field. Any consumer that renders it — a custom theme, or an agent frontend (React/Vue/Angular) — must HTML-escape it on output: never bind it with `v-html`, `[innerHTML]`, or `dangerouslySetInnerHTML`. The server's input validation is a first layer, not a guarantee that a downstream renderer is safe.

### Comment object

```json
{
  "id": 9,
  "comment": "Great post!",
  "author": "Alice",
  "username": "alice",
  "role": "admin",
  "status": "pending",
  "createdAt": "2026-06-23T12:00:00Z"
}
```

| Field | Type | Notes |
|---|---|---|
| `id` | int | Stable identifier. |
| `comment` | string | The comment text (1–2000 chars, no HTML). |
| `author` / `username` / `role` | string | Author display name / handle / role. Omitted when not applicable. |
| `status` | string | Moderation status: `pending`, `approved`, `rejected`, `spam`. |
| `createdAt` | string | ISO 8601 timestamp. |

### Create comment

```http
POST /api/v1/content/{id}/comments
Content-Type: application/json
```

```json
{ "comment": "Great post!" }
```

Creates a comment on content `{id}` attributed to the API-key-owning user, in the `pending` status. The content must be visible to the caller (published, owned, or Admin) and have comments enabled.

```bash
curl -X POST -H "Authorization: Bearer lesstruct_a1b2c3d4e5f6_<secret>" \
  -H "Content-Type: application/json" \
  -d '{"comment":"Great post!"}' \
  "https://your-lesstruct.example/api/v1/content/5/comments"
```

**Response** `200 OK`: `{"data":{"comment":{…}}}`.

| Status | Code | When |
|---|---|---|
| `200` | — | Created; the new comment is returned. |
| `400` | `VALIDATION_ERROR` | Empty/oversized comment text (1–2000 chars), HTML in the text, invalid content id, malformed body. |
| `403` | `FORBIDDEN` | Comments are disabled on this content (`allowComments=false`). |
| `404` | `NOT_FOUND` | Content does not exist, or is a draft the caller may not see (existence not disclosed). |

### List comments

```http
GET /api/v1/content/{id}/comments
```

Returns the comments on content `{id}`, scoped to content the caller may see (published, owned, or Admin). **What is returned depends on the key's role:** an Admin key gets the full moderation queue (every status, including `pending`/`rejected`/`spam`), while a non-Admin key gets only `approved` comments — mirroring the public `GET /api/v1/public/content_items/{slug}/comments`, so the pre-moderation queue is never exposed to a Commentator-level key. Comments-disabled content (`allowComments=false`) returns an empty list for non-Admin keys; an Admin key still sees the queue so it can moderate. Envelope is a bare `data` array (always present, even when empty):

```json
{ "data": [ { "id": 1, "comment": "ok", "status": "approved", "createdAt": "…" }, { "id": 2, "comment": "waiting", "status": "pending", "createdAt": "…" } ] }
```

> The `pending`/`rejected`/`spam` items in the example above are only visible to an Admin key.

| Status | Code | When |
|---|---|---|
| `200` | — | The comment list (possibly empty). |
| `400` | `VALIDATION_ERROR` | Invalid content id. |
| `404` | `NOT_FOUND` | Content does not exist or is not visible to the caller. |

### Delete comment

```http
DELETE /api/v1/content/{id}/comments/{commentId}
```

Deletes the comment. The path `{id}` must be the comment's actual content — a mismatch (the comment belongs to different content) returns `404` with no disclosure. An Admin key may delete any comment; any other key only its own, and a missing or someone else's comment also returns `404` (no disclosure).

**Response** `204 No Content` (empty body).

| Status | Code | When |
|---|---|---|
| `204` | — | Deleted. |
| `400` | `VALIDATION_ERROR` | Invalid content or comment id. |
| `404` | `NOT_FOUND` | Comment does not exist, is bound to different content, or is not yours (and you are not Admin). |

### Moderate comment (admin only)

```http
PUT /api/v1/content/{id}/comments/{commentId}/status
Content-Type: application/json
```

```json
{ "status": "approved" }
```

Sets a comment's moderation status. The path `{id}` must be the comment's actual content — a mismatch returns `404` with no disclosure. `status` must be a valid value (`pending`, `approved`, `rejected`, `spam`). **Admin only** — a non-admin key gets `403 FORBIDDEN`. The updated comment is returned.

```bash
curl -X PUT -H "Authorization: Bearer lesstruct_a1b2c3d4e5f6_<secret>" \
  -H "Content-Type: application/json" \
  -d '{"status":"approved"}' \
  "https://your-lesstruct.example/api/v1/content/5/comments/9/status"
```

**Response** `200 OK`: `{"data":{"comment":{…}}}`.

| Status | Code | When |
|---|---|---|
| `200` | — | Updated; the comment is returned with its new status. |
| `400` | `VALIDATION_ERROR` | Unknown `status`, invalid id, malformed body. |
| `403` | `FORBIDDEN` | Caller is not an Admin. |
| `404` | `NOT_FOUND` | Comment does not exist or is bound to different content. |

## Reactions

Claps and Read Later gestures on a content item. Public counts need no auth; viewer state and mutations need a signed-in reader (browser JWT+CSRF). Readers cannot clap their own posts (403 `SELF_CLAP_NOT_ALLOWED`). Each clap request adds 1–10 claps (`count` defaults to 1 when omitted; a JSON number outside 1–10 — including `0` — is rejected with `400 VALIDATION_ERROR`); `maxClaps` is the per-reader cap per post (default 20).

| Method and path | Realm | Purpose |
|---|---|---|
| `GET /api/v1/public/content_items/{slug}/reactions` | public | clap counts only (no `viewer`) |
| `GET /api/v1/content_items/{slug}/reactions` | browser | counts + `viewer` |
| `POST /api/v1/content_items/{slug}/claps` `{count}` | browser | add 1-10 claps (omitted `count` defaults to 1), returns the summary |
| `PUT /api/v1/content_items/{slug}/read-later` | browser | mark, returns the summary |
| `DELETE /api/v1/content_items/{slug}/read-later` | browser | unmark (idempotent), returns the summary |
| `GET /api/v1/my-read-later?limit&cursor` | browser | the reading list, newest first |

Summary shape (`viewer` only on authenticated endpoints; absent on the public route):

```json
{ "claps": 128, "clappers": 31, "maxClaps": 20,
  "viewer": { "claps": 3, "readLater": true } }
```

Reading-list items are newest first (`markedAt` ISO 8601, keyset cursor `nextCursor` with `hasMore`):

```json
{ "data": [{ "contentId": 5, "slug": "hello", "title": "Hello",
  "excerpt": "…", "imageUrl": "", "language": "en", "postType": "post",
  "markedAt": "2026-05-01T12:00:00Z" }],
  "meta": { "pagination": { "nextCursor": "…", "hasMore": true } } }
```

Error codes: `UNAUTHORIZED` 401, `CONTENT_NOT_FOUND` 404 (unknown slug, including malformed slugs), `VALIDATION_ERROR` 400, `REACTIONS_DISABLED` 403 (gesture off or post type not allowed), `SELF_CLAP_NOT_ALLOWED` 403. With `[reactions] enabled = false` or the module disabled via `[modules]`, the reaction routes are unmounted and answer 404.

## Errors

Errors use the envelope's `error` object: `{"error":{"code":"…","message":"…"}}`. (A `details` field is reserved on the object but is not currently populated by the `/api/v1` handlers.)

### Error catalog

| HTTP | Code | Meaning | Emitted by |
|---|---|---|---|
| `401` | `UNAUTHORIZED` | No / undecodable identity. | handler / middleware |
| `401` | `INVALID_API_KEY` | The key is malformed or unknown. | auth middleware |
| `401` | `REVOKED_KEY` | The key has been revoked. | auth middleware |
| `401` | `EXPIRED_KEY` | The key has expired. | auth middleware |
| `401` | `JWT_REQUIRED` | An API-key-shaped Bearer was sent to a JWT-only route; use a JWT. | auth middleware |
| `400` | `VALIDATION_ERROR` | Bad request body, invalid Tiptap, custom-field validation, invalid cursor, invalid id, missing `file` part, bad alt text, etc. | handler |
| `400` | `CONSENT_REQUIRED` | Checkout or registration arrived without the required terms/privacy acceptance while the `[legal]` gate is active. | checkout / auth handler |
| `404` | `NOT_FOUND` | Resource does not exist, or you don't own it (and aren't Admin) — existence is not disclosed. | handler |
| `403` | `FORBIDDEN` | Reserved for service-layer rejections. Not the response for resources you don't own — those return `404` (no-enumeration). Rarely emitted on the agent surface. | handler |
| `409` | `CONFLICT` | Duplicate media upload. | media handler |
| `429` | `RATE_LIMITED` | You have exceeded the per-key rate limit — or your IP spent its Bearer auth-failure budget (repeated invalid API keys). | rate-limit middleware |
| `500` | `INTERNAL_ERROR` | Unexpected server error. | handler |
| `500` | `PRIVACY_SCAN_FAILED` | SAM redaction scan failed; the upload was rejected and nothing was stored. The browser realm emits `privacy_scan_failed` for the same case. | media / profile-picture handler |

### No-enumeration

Resource existence is never disclosed: a request for a resource you don't own (and aren't Admin for) returns `404 NOT_FOUND`, not `403 FORBIDDEN`. Treat `404` on `GET`/`PUT`/`DELETE` as "not found **or** not yours".

## Authoring in Markdown

Set `format: "markdown"` on create/update to author content in Markdown. The server parses it with [goldmark](https://github.com/yuin/goldmark) (CommonMark plus the GFM table and strikethrough extensions) and converts it to canonical **Tiptap JSON**, which is what is stored. **Raw Markdown is never persisted.**

```bash
curl -X POST -H "Authorization: Bearer lesstruct_<...>" \
  -H "Content-Type: application/json" \
  -d '{"title":"Hello","body":"# Hello\n\n**Bold** and *italic*.","format":"markdown","isPublished":true}' \
  "https://your-lesstruct.example/api/v1/content"
```

### Supported Markdown

| Markdown | Result |
|---|---|
| `# H1` … `###### H6` | Headings (levels 1–6). |
| Plain text | Paragraphs. |
| `**bold**`, `__bold__` | Bold. |
| `*italic*`, `_italic_` | Italic. |
| `` `code` `` | Inline code. |
| ` ```lang … ``` ` (fenced) | Code block, with `language` from the info string. |
| Indented code | Code block (no language). |
| `---`, `***`, `___` | Horizontal rule. |
| `> quote` | Blockquote (nestable). |
| `- a` / `* a` / `+ a` | Bullet list. |
| `1. a` | Ordered list. |
| `![alt](url "title")` | Image (`src`/`alt`/`title`). |
| `[text](url "title")` | Link (`href`/`title`). |
| `<https://example.com>` | Autolink (→ link). |
| `~~strike~~` | Strikethrough. |
| GFM table (`\| a \| b \|` + `\|---\|` delimiter) | Table: first row → header cells, the rest → body cells; `:---`/`:---:`/`---:` set the column alignment. |
| Hard line break (`··\n` or `text\`) | Hard break. |

### Sanitized / not enabled

- **Raw HTML is sanitized.** Inline and block raw HTML is reduced to **safe plain text** (tags are stripped, visible text is kept) via [bluemonday](https://github.com/microcosm-cc/bluemonday). Raw HTML markup is never stored. Converting rich HTML formatting to Tiptap marks is out of scope — only the visible text survives.
- **Task lists** are not enabled. They render as plain text/paragraphs — no other pipeline leg (validator, renderer, editor) speaks `taskList`/`taskItem`, so converting them here alone would emit documents nothing can render.

### URL safety

The converted document must pass Lesstruct's Tiptap validator, which restricts URL schemes:

- **Link `href`** must be `http`, `https`, `mailto`, or empty.
- **Image `src`** must be `http`, `https`, or empty.

A link or image with another scheme (`javascript:`, `data:`, `file:`, …) causes the converted document to fail validation and the request returns `400 VALIDATION_ERROR`. This is intentional and applies site-wide (including admin-authored content). Use an `http(s)` URL or upload the media first (see [Images](#images)).

> Markdown is an **ingest format only**. It is always converted to Tiptap JSON before storage; you cannot retrieve the original Markdown. Round-trip (Tiptap → Markdown) is out of scope.

## Images

- **External images** — `![alt](https://cdn.example.com/img.png)` passes through unchanged; the `src` is stored as-is (subject to the `http(s)` scheme rule above).
- **Local media** — to embed an image you upload, first upload it via `POST /api/v1/media`, then reference the returned `url` in your Markdown. Root-relative `url` values (default `local` storage driver) are valid image targets — only *schemes other than* `http(s)` are rejected:

  ```bash
  # 1. Upload
  curl -H "Authorization: Bearer lesstruct_<...>" \
    -F "file=@photo.jpg" -F 'metadata={"altText":"..."}' \
    "https://your-lesstruct.example/api/v1/media"
  # → { "data": { "media": { "url": "/uploads/media/a1b2c3d4.webp", ... } } }
  #   (absolute https:// URL instead when STORAGE_DRIVER=s3)

  # 2. Reference the returned url
  ![A scenic view](/uploads/media/a1b2c3d4.webp)
  ```

## Rate limiting

`/api/v1` is rate-limited in three layers that share nothing but the `429 RATE_LIMITED` code. **Per API key** (attempt-based, for attribution and fairness, using the same token-bucket limiter as the rest of the API), **per IP** (attempt-based ceiling over the same budget, so rotating fake keyIDs buys no fresh budget), and **per IP on outcome** (the auth-failure budget: every `401` from the Bearer group — login-shape or key-shape, on any Bearer endpoint including both media GETs — spends one shared per-IP slot for a minute, no matter how often the presented key rotates). When a layer trips you receive `429 RATE_LIMITED`; outcome-based refusals carry a `Retry-After: 60` backoff hint. Browser/admin routes are rate-limited per IP.

If you hit the limit, wait and retry with backoff. Successes and non-401 responses never spend the outcome budget, so normal use — including polling with a valid key — is unaffected. `RATE_LIMIT_ENABLED=false` disables all three layers.

If you hit the limit, wait and retry with backoff. The limit is shared across all requests made with a given key.

## AI text generation

> Requires `AI_TEXT_GENERATION_API_KEY` (see [Configuration](../configuration.md)).

### Enhance / Generate

```
POST /api/v1/text/enhance
```

Enhance existing rich-text content or generate HTML/CSS from a natural-language prompt.

**Request body:**

| Field | Type | Required | Description |
|-------|------|----------|-------------|
| `content` | string | yes | For `tiptap`: TipTap JSON to enhance. For `html`: natural-language prompt describing what to generate. |
| `format` | string | no | `"tiptap"` (default) or `"html"`. |
| `existingHtml` | string | no | Existing HTML to refine (HTML format only). Sent alongside the prompt for iterative refinement. |

**Response:** `200 OK` with `{ "data": { "content": "...", "title": "...", "metaDescription": "..." } }`.

A caller without the `Publish` capability gets `403 INSUFFICIENT_PERMISSIONS`.

- `format=tiptap` → returns enhanced TipTap JSON in `content`, plus an AI-generated SEO `title` (max 60 characters, also suitable as the OG title) and `metaDescription` (max 160 characters).
- `format=html` → returns an HTML fragment with `<style>` block first. The AI surfaces the user's media library images as context. `title` and `metaDescription` are omitted. Note: creating or updating `format: html` content strips the `<style>` block for every author (inline `style=""` attributes are unaffected) — page CSS belongs in the theme.

### Translate

```
POST /api/v1/text/translate
```

Translate content between languages, along with its SEO title and meta description.

**Request body:**

| Field | Type | Required | Description |
|-------|------|----------|-------------|
| `content` | string | yes | Content to translate (TipTap JSON or HTML). |
| `sourceLang` | string | yes | Source language code (e.g. `"en"`). |
| `targetLang` | string | yes | Target language code (e.g. `"fr"`). |
| `format` | string | no | `"tiptap"` (default) or `"html"`. |
| `title` | string | no | Page title to translate (max 60 characters in the response). |
| `metaDescription` | string | no | Meta description to translate. When empty, the AI writes a fresh summary in the target language (max 160 characters). |

**Response:** `200 OK` with `{ "data": { "content": "...", "title": "...", "metaDescription": "..." } }`.

A caller without the `Publish` capability gets `403 INSUFFICIENT_PERMISSIONS`.

- `format=tiptap` → returns translated TipTap JSON in `content` preserving structure, plus translated `title` and `metaDescription`.
- `format=html` → returns translated HTML in `content` preserving tags, styles, and URLs — only visible text and `alt` attributes are translated — plus translated `title` and `metaDescription`.

## AI theme generation

> Requires `AI_THEMGEN_API_KEY` or `AI_TEXT_GENERATION_API_KEY` for generate and preview (see [Configuration](../configuration.md)). The `/api/health` feature flag is `themeGeneration`. Listing, downloading, activating, deactivating, deleting, and snapshotting installed themes need no AI key. Generate and the preview trio require the `Publish` capability; management requires `Admin` (`403 INSUFFICIENT_PERMISSIONS` otherwise).

### Generate

```
POST /api/v1/themegen/generate
```

Generate a theme from a natural-language brief. Validates and auto-installs as inactive. Stylesheet-only is the default; `templateOverrides: true` also generates `templates/*.html` page overrides, which are parse-tested and smoke-rendered with populated sample data before install.

**Request body:**

| Field | Type | Required | Description |
|-------|------|----------|-------------|
| `description` | string | yes | Natural-language brief (max 5,000 chars). |
| `style` | string | no | Preset: `""` (auto), `dark`, `light`, `minimal`, `playful`, `editorial`, `brutalist`. |
| `templateOverrides` | bool | no | Generate page templates too. Failures feed a repair loop of at most two attempts. |
| `edition` | string | no | `"blog"` or `"storefront"` (defaults to server edition). |

**Response:** `200 OK` with `{ "data": { "theme": { "name": "...", "edition": "...", "rationale": "...", "files": { "static/base.css": "...", "templates/index.html": "..." } }, "validation": { "valid": true, "findings": [] } } }`. Template files appear only for template-override generations.

Warnings (for example an external `url()` host) keep `valid: true` and surface in `validation.findings`. The admin panel no longer renders the report — it toasts the first error finding instead — but `validation.findings` stays in the contract for machine consumers (MCP/CLI). When the validation gate still fails after the repair loop, the API answers `500 generation_failed` and repeats the final findings in `error.details` (`{ "valid": false, "findings": [...] }`).

**Token usage:** `data.usage` carries `{ "promptTokens": N, "completionTokens": N, "reasoningTokens": N, "totalTokens": N }` summed over every model call of the run (completion includes reasoning) so hosts can meter it; the key is omitted when the provider reported no usage. On failure the same object rides in `error.details.usage` next to the findings. The Go client decodes it via `client.DataUsage`, `GenerationJob.Usage`, `APIError.Usage`, and `JobErrorInfo.Usage` (`pkg/apiv1`). If the model spends its whole output budget on reasoning and returns an empty completion — after one retry at twice the budget — the API answers `500 output_budget_exhausted` ("The model used its output budget on reasoning") instead of `generation_failed`. Each model call runs under its own time window derived from its token budget (budget ÷ 100 tokens/second by default, minimum 60 seconds); the job budget is the sum of those windows over every round the generator may make. A call that exceeds its window answers `504 generation_timeout` ("The model took too long") with the run's usage in `error.details.usage`, and is not retried.

#### Asynchronous generation

Send `Prefer: respond-async` to start the work as a background job instead of holding the request open:

```
POST /api/v1/themegen/generate
Prefer: respond-async
```

A valid brief answers `202` at once with `{ "data": { "jobId": "...", "state": "queued", "queue": { "running": 0, "waiting": 1 } } }`. Validation and auth errors keep their immediate codes and create no job. Without the header — or with `Prefer: wait` — the request waits and answers exactly as above, including the busy refusal when every slot is taken.

Poll the status endpoint (the newest job when no id is given):

```
GET /api/v1/themegen/generate/status/{jobId}
```

It answers `200` with `Cache-Control: no-store` and `{ "data": { "jobId": "...", "job": {...}, "queue": { "running": N, "waiting": N } } }`. The job object carries `kind` (`theme_generate`), `state` (`queued`, `running`, `succeeded`, `failed`), `createdAt`, `startedAt`, `finishedAt`, `budgetSeconds` (the generation budget: 5895 seconds by default, derived from the token budget), and — while running — `stage` (`drafting`, `validating`, `repairing`, `installing`) plus `attempt` (repairs completed before the current step; `0` on the first draft). On success `job.result` is exactly the `data` object of the `200` answer above. On failure `job.error` carries the `status`, `code`, `message` and `details` the waiting request would have answered with. An unknown, expired, or other-kind id answers `404 not_found` ("Generation job not found") — also after a server restart, which empties the in-memory store. Two jobs run at once and up to 8 may wait (`429 generation_queue_full` beyond that); a job that waits a full budget for a slot fails with `503 generation_timeout`. Waiting requests keep `429 generation_busy`. Finished jobs are kept for 24 hours (at most 32).

### Revise

```
POST /api/v1/themegen/themes/{name}/revise
```

Revise an installed theme from owner feedback. The model applies exactly the requested changes, keeps everything else (including the name), and the result passes the same validation gate and bounded repair loop as generation. The revised theme installs as a new revision; the displaced revision is kept under `.revisions/<name>/<number>/` in the themes directory (the last 10 are kept). There is no HTTP restore endpoint: only the assistant's undo of a revision proposal restores the previous revision. Revising the live (active or `THEME_DIR`) theme is refused with `409 theme_active` — deactivate first so the revision does not change the served site without an Activate step. Installed-theme list responses carry `revision` and `revisedAt` (older installs read as revision 1).

**Request body** (decoded strictly — unknown fields are refused):

| Field | Type | Required | Description |
|-------|------|----------|-------------|
| `feedback` | string[] | yes | 1–20 change requests, each 1–500 characters once trimmed. |

The job flow mirrors generation: like generate, revise waits by default and answers `200` (the 202 answer needs `Prefer: respond-async`, which answers with a `theme_revise` job the generate status endpoints above also answer for; `Prefer: wait` waits explicitly), and the `200` answer adds `"revision": <n>` next to `theme` and `validation`. An unknown theme answers `404 theme_not_found`, a bad feedback list answers `422 invalid_feedback` before any job starts, previous files too large to revise whole answer `422 revise_too_large`, a theme that was not generated here (a manually dropped or uploaded theme) answers `422 theme_not_generated`, and an unconfigured generator answers `503 generation_unavailable`. Like generate, revise requires the `Publish` capability and an AI key.

### List / Download / Activate / Deactivate / Delete

```
GET /api/v1/themegen/themes
GET /api/v1/themegen/themes/{name}/download
POST /api/v1/themegen/themes/{name}/activate
POST /api/v1/themegen/themes/deactivate
DELETE /api/v1/themegen/themes/{name}
```

List returns installed themes with active markers and edition. Download streams `<name>.zip` with `THEME_DIR` install steps. Activate validates, writes `[theme] active`, and hot-applies the theme (`requiresRestart: false`); without a reload-capable edition it keeps the restart hint (`requiresRestart: true`). A reload failure reverts the config write. Deactivate clears back to the embedded default, hot-applying the same way; delete refuses `409 theme_active` while active or while the theme is the live `THEME_DIR` target.

These seven endpoints are dual-realm: the browser admin panel drives them with a session cookie, and API clients drive the same paths with a Bearer admin API key (non-admin keys get `403 INSUFFICIENT_PERMISSIONS`). Only the preview trio below is browser-only — preview needs its per-browser signed cookie.

### Preview

```
POST /api/v1/themegen/themes/{name}/preview
GET /api/v1/themegen/preview
DELETE /api/v1/themegen/preview
```

Preview renders an installed theme on the real site for the requesting browser only, without changing anything server-side: the validated theme sets a signed `lesstruct_theme_preview` cookie (HttpOnly, 15-minute expiry) and the content site resolves that theme while the cookie is present and valid. Previewed responses carry `Cache-Control: no-store`. `THEME_DIR` still wins when set; theme `root/` files are not previewed. Stop preview clears the cookie. Get preview status reports the requesting browser's selection (`{ "data": { "preview": true, "theme": "..." } }`, or `{ "preview": false }` with no valid cookie) so the admin panel only offers Stop preview while one is active. Deleting the previewed theme clears its cookie in the same response.

### Snapshot

```
GET /api/v1/themegen/themes/{name}/snapshot
```

Renders the installed theme's homepage to a standalone HTML document with populated sample data, for the admin panel's snapshot frames. Dual-realm like the other management leaves: unknown or broken themes degrade to a placeholder document instead of an error, and missing render support answers `503 snapshot_unavailable`. Responses carry `Cache-Control: private, max-age=300`. The endpoint overrides the global anti-framing headers (`X-Frame-Options: SAMEORIGIN`, `frame-ancestors 'self'`, scripts forbidden) and additionally trusts the KaTeX CDN for `font-src` (the layouts already load its stylesheets from there); the frames themselves run `sandbox="allow-same-origin"` without scripts.

## AI plugin generation

> Requires `AI_PLUGGEN_API_KEY` or `AI_TEXT_GENERATION_API_KEY` for generate and build (see [Configuration](../configuration.md)). The `/api/health` feature flags are `pluginGeneration` and (for builds) `pluginBuild`. Listing, downloading, deleting, and reading installed-plugin status need no AI key. Generate/build require the `Publish` capability; management requires `Admin` (`403 INSUFFICIENT_PERMISSIONS` otherwise).

### Generate

```
POST /api/v1/plugingen/generate
```

Generate a WASM plugin project from a natural-language brief. Validates and installs as a source project under `plugins/src`. Language is `go` (TinyGo, WASI target) in v1.

**Request body:**

| Field | Type | Required | Description |
|-------|------|----------|-------------|
| `description` | string | yes | Natural-language brief (max 5,000 chars). |
| `language` | string | no | `"go"` (default). |
| `hooks` | string[] | yes | Hook suffixes to implement (e.g. `["before_save", "after_create"]`). |
| `capabilities` | string[] | no | Host functions needed (e.g. `["http_get", "log_info"]`). |
| `httpPatterns` | string[] | no | URL grants for `http_get`/`http_post` calls — exact URLs or a trailing-`*` prefix (e.g. `["https://api.example.com/*"]`). Calls without the matching grant are denied at runtime and fail validation. |
| `dbPermissions` | string[] | no | Table grants for `db_query` (`read:*`) / `db_exec` (`write:*`) calls (e.g. `["read:content"]`). Calls without the matching grant fail validation. |

**Response:** `200 OK` with `{ "data": { "project": { "name": "...", "language": "go", "hooks": [...], "capabilities": [...], "httpPatterns": [...], "dbPermissions": [...], "rationale": "...", "files": { "main.go": "...", "go.mod": "...", "README.md": "...", "build.sh": "...", "project.json": "..." } }, "validation": { "valid": true, "findings": [] } } }`.

> `go.mod` must be dependency-free: `require`/`replace` directives fail validation (builds run offline). Server-side builds accept only projects whose host calls are covered by grants.

Warnings keep `valid: true` and surface in `validation.findings`. When the validation gate still fails after the repair loop, the API answers `500 generation_failed` and repeats the final findings in `error.details` (`{ "valid": false, "findings": [...] }`). Compile the result with TinyGo (`tinygo build -o <name>.wasm -target=wasi main.go`) and drop the `.wasm` into `plugins/`.

**Token usage:** `data.usage` carries `{ "promptTokens": N, "completionTokens": N, "reasoningTokens": N, "totalTokens": N }` summed over every model call of the run (completion includes reasoning) so hosts can meter it; the key is omitted when the provider reported no usage. On failure the same object rides in `error.details.usage` next to the findings. The Go client decodes it via `client.DataUsage`, `GenerationJob.Usage`, `APIError.Usage`, and `JobErrorInfo.Usage` (`pkg/apiv1`). If the model spends its whole output budget on reasoning and returns an empty completion — after one retry at twice the budget — the API answers `500 output_budget_exhausted` ("The model used its output budget on reasoning") instead of `generation_failed`. Each model call runs under its own time window derived from its token budget (budget ÷ 100 tokens/second by default, minimum 60 seconds); the job budget is the sum of those windows over every round the generator may make. A call that exceeds its window answers `504 generation_timeout` ("The model took too long") with the run's usage in `error.details.usage`, and is not retried.

### Build

```
POST /api/v1/plugingen/projects/{name}/build
```

Compile an installed project on the server with TinyGo and install the `.wasm` plus the synthesized capability manifest into `plugins/`. Requires `PLUGIN_BUILD_ENABLED=true` and a TinyGo binary on the server (`TINYGO_PATH`); otherwise answers `503 build_unavailable`. A second server-wide build in flight answers `429 build_busy`; building over an installed plugin answers `409 plugin_exists`.

**Response:** `200 OK` with `{ "data": { "installed": true, "requiresRestart": false } }`. In `DEV_MODE` the watcher hot-reloads the plugin (`requiresRestart: false`); otherwise restart the server to apply it.

#### Asynchronous generation

Send `Prefer: respond-async` to start the work as a background job instead of holding the request open:

```
POST /api/v1/plugingen/generate
Prefer: respond-async
```

A valid brief answers `202` at once with `{ "data": { "jobId": "...", "state": "queued", "queue": { "running": 0, "waiting": 1 } } }`. Validation and auth errors keep their immediate codes and create no job. Without the header — or with `Prefer: wait` — the request waits and answers exactly as above, including the busy refusal when every slot is taken.

Poll the status endpoint (the newest job when no id is given):

```
GET /api/v1/plugingen/generate/status/{jobId}
```

It answers `200` with `Cache-Control: no-store` and `{ "data": { "jobId": "...", "job": {...}, "queue": { "running": N, "waiting": N } } }`. The job object carries `kind` (`plugin_generate`), `state` (`queued`, `running`, `succeeded`, `failed`), `createdAt`, `startedAt`, `finishedAt`, `budgetSeconds` (7860 for generation by default, derived from the token budget; the build budget for builds), and — while running — `stage` (`drafting`, `validating`, `repairing`, `installing`; builds report `compiling`, `installing`) plus `attempt` (repairs completed before the current step; `0` on the first draft). On success `job.result` is exactly the `data` object of the `200` answer above. On failure `job.error` carries the `status`, `code`, `message` and `details` the waiting request would have answered with. An unknown, expired, or other-kind id answers `404 not_found` ("Generation job not found") — also after a server restart, which empties the in-memory store. Generation: two run at once, up to 8 waiting (`429 generation_queue_full`, `503 generation_timeout` after a full-budget wait; waiting requests keep `429 generation_busy`). Build: one runs at a time, up to 4 waiting (`429 build_queue_full`, `503 build_timeout`; waiting requests keep `429 build_busy`). Build status is by id only: `GET /api/v1/plugingen/projects/{name}/build/status/{jobId}` (the name is ignored). Finished jobs are kept for 24 hours (at most 32 across generation and build).


### Revise

```
POST /api/v1/plugingen/projects/{name}/revise
```

Revise an installed plugin project from owner feedback. The model applies exactly the requested changes, keeps everything else (including the name and capability grants the revised files declare), and the result passes the same validation gate and bounded repair loop as generation. The revised project installs as a new revision (with a re-synthesized capability manifest sidecar); the displaced revision is kept under `.revisions/<name>/<number>/` beside the projects (the last 10 are kept). There is no HTTP restore endpoint: only the assistant's undo of a revision proposal restores the previous revision. Installed-project list responses carry `revision` and `revisedAt` (older installs read as revision 1).

**Request body** (decoded strictly — unknown fields are refused):

| Field | Type | Required | Description |
|-------|------|----------|-------------|
| `feedback` | string[] | yes | 1–20 change requests, each 1–500 characters once trimmed. |

The job flow mirrors generation: like generate, revise waits by default and answers `200` (the 202 answer needs `Prefer: respond-async`, which answers with a `plugin_revise` job the generate status endpoints above also answer for; `Prefer: wait` waits explicitly), and the `200` answer adds `"revision": <n>` next to `project` and `validation`. An unknown project answers `404 project_not_found`, a bad feedback list answers `422 invalid_feedback` before any job starts, previous files too large to revise whole answer `422 revise_too_large`, a revision that would change its hooks, capabilities, HTTP patterns or DB permissions answers `422 revise_grants_changed`, a project dir with no `project.json` manifest answers `422 project_not_generated`, and an unconfigured generator answers `503 generation_unavailable`. Like generate, revise requires the `Publish` capability and an AI key.

### List / Download / Delete / Status

```
GET /api/v1/plugingen/projects
GET /api/v1/plugingen/projects/{name}/download
DELETE /api/v1/plugingen/projects/{name}
GET /api/v1/plugins
```

List returns installed projects with language and hooks. Download streams `<name>.zip` with TinyGo build and install steps. Delete removes the project (no active-state guard — projects are inert source until compiled). Status returns the loaded `.wasm` plugins with their hook registrations (read-only inspection).

These six endpoints are dual-realm: the browser admin panel drives them with a session cookie, and API clients drive the same paths with a Bearer admin API key (non-admin keys get `403 INSUFFICIENT_PERMISSIONS`). Generate and build additionally require a configured AI key (`404` without one).

## AI module generation

> Requires `AI_MODGEN_API_KEY` or `AI_TEXT_GENERATION_API_KEY` for generate (see [Configuration](../configuration.md)). The `/api/health` feature flag is `moduleGeneration`. Listing, downloading, and deleting staged projects need no AI key; apply/unapply additionally require `MODULE_APPLY_ENABLED`. Generate requires the `Publish` capability; management (including apply/unapply) requires `Admin` (`403 INSUFFICIENT_PERMISSIONS` otherwise).

### Generate

```
POST /api/v1/modgen/generate
```

Generate a Tier 1 Go module project from a natural-language brief. Validates and stages as an inert source project under `modules-gen/`.

**Request body:**

| Field | Type | Required | Description |
|-------|------|----------|-------------|
| `description` | string | yes | Natural-language brief (max 5,000 chars). |
| `surfaces` | string[] | no | Kernel surfaces to implement (any of `routes`, `public_routes`, `migrations`, `posttypes`, `roles`, `themes`, `admin`); empty lets the model infer them from the brief. |

**Response:** `200 OK` with `{ "data": { "project": { "name": "...", "surfaces": [...], "rationale": "...", "files": { "go.mod": "...", "module.go": "...", "README.md": "...", "domain/types.go": "...", "api/handler.go": "..." } }, "validation": { "valid": true, "findings": [] } } }`.

> `go.mod` must require the host kernel version with no `replace` directives; `domain/` must import no transport, SQL, or `lesstruct/internal`; every `api/` handler must write through `kernel/httpx`; migrations must be idempotent with no cross-module foreign keys.

Warnings keep `valid: true` and surface in `validation.findings` — including unrequested surfaces the model added beyond the brief and the tier-guidance nudge when a hook-shaped brief fits a Tier 2 plugin better. When the validation gate still fails after the repair loop, the API answers `500 generation_failed` and repeats the final findings in `error.details` (`{ "valid": false, "findings": [...] }`). Tier 1 modules link at compile time: download the project, copy the tree into `modules/<name>/` in a source checkout, wire a custom edition, and rebuild — there is no runtime install.

**Token usage:** `data.usage` carries `{ "promptTokens": N, "completionTokens": N, "reasoningTokens": N, "totalTokens": N }` summed over every model call of the run (completion includes reasoning) so hosts can meter it; the key is omitted when the provider reported no usage. On failure the same object rides in `error.details.usage` next to the findings. The Go client decodes it via `client.DataUsage`, `GenerationJob.Usage`, `APIError.Usage`, and `JobErrorInfo.Usage` (`pkg/apiv1`). If the model spends its whole output budget on reasoning and returns an empty completion — after one retry at twice the budget — the API answers `500 output_budget_exhausted` ("The model used its output budget on reasoning") instead of `generation_failed`. Each model call runs under its own time window derived from its token budget (budget ÷ 100 tokens/second by default, minimum 60 seconds); the job budget is the sum of those windows over every round the generator may make. A call that exceeds its window answers `504 generation_timeout` ("The model took too long") with the run's usage in `error.details.usage`, and is not retried.

#### Asynchronous generation

Send `Prefer: respond-async` to start the work as a background job instead of holding the request open:

```
POST /api/v1/modgen/generate
Prefer: respond-async
```

A valid brief answers `202` at once with `{ "data": { "jobId": "...", "state": "queued", "queue": { "running": 0, "waiting": 1 } } }`. Validation and auth errors keep their immediate codes and create no job. Without the header — or with `Prefer: wait` — the request waits and answers exactly as above, including the busy refusal when every slot is taken.

Poll the status endpoint (the newest job when no id is given):

```
GET /api/v1/modgen/generate/status/{jobId}
```

It answers `200` with `Cache-Control: no-store` and `{ "data": { "jobId": "...", "job": {...}, "queue": { "running": N, "waiting": N } } }`. The job object carries `kind` (`module_generate`), `state` (`queued`, `running`, `succeeded`, `failed`), `createdAt`, `startedAt`, `finishedAt`, `budgetSeconds` (13755 by default, derived from the token budget), and — while running — `stage` (`drafting`, `validating`, `repairing`, `installing`) plus `attempt` (repairs completed before the current step; `0` on the first draft). On success `job.result` is exactly the `data` object of the `200` answer above. On failure `job.error` carries the `status`, `code`, `message` and `details` the waiting request would have answered with. An unknown, expired, or other-kind id answers `404 not_found` ("Generation job not found") — also after a server restart, which empties the in-memory store. Two jobs run at once and up to 8 may wait (`429 generation_queue_full` beyond that); a job that waits a full budget for a slot fails with `503 generation_timeout`. Waiting requests keep `429 generation_busy`. Finished jobs are kept for 24 hours (at most 8, because results are large).

### Revise

```
POST /api/v1/modgen/projects/{name}/revise
```

Revise an installed module project from owner feedback. The model applies exactly the requested changes, keeps everything else (including the name and declared surfaces), and the result passes the same validation gate and bounded repair loop as generation. The revised project installs as a new revision; the displaced revision is kept under `.revisions/<name>/<number>/` beside the staged projects (the last 10 are kept). There is no HTTP restore endpoint: only the assistant's undo of a revision proposal restores the previous revision. Staging a revision does not touch an applied checkout tree. Installed-project list responses carry `revision` and `revisedAt` (older installs read as revision 1).

**Request body** (decoded strictly — unknown fields are refused):

| Field | Type | Required | Description |
|-------|------|----------|-------------|
| `feedback` | string[] | yes | 1–20 change requests, each 1–500 characters once trimmed. |

The job flow mirrors generation: like generate, revise waits by default and answers `200` (the 202 answer needs `Prefer: respond-async`, which answers with a `module_revise` job the generate status endpoints above also answer for; `Prefer: wait` waits explicitly), and the `200` answer adds `"revision": <n>` next to `project` and `validation`. An unknown project answers `404 module_not_found`, a bad feedback list answers `422 invalid_feedback` before any job starts, previous files too large to revise whole answer `422 revise_too_large`, a revision that would change its declared surfaces answers `422 revise_surfaces_changed`, a project dir with no `project.json` manifest answers `422 project_not_generated`, and an unconfigured generator answers `503 generation_unavailable`. Like generate, revise requires the `Publish` capability and an AI key.

### List / Download / Delete

```
GET /api/v1/modgen/projects
GET /api/v1/modgen/projects/{name}/download
DELETE /api/v1/modgen/projects/{name}
```

List returns staged projects with surfaces, file counts, and the applied marker. Download streams `<name>.zip` with the `INSTALL.md` custom-edition wiring and rebuild steps. Delete removes the staged project (no active-state guard — staged projects are inert source) and reports `appliedInCheckout` when the module stays applied in the checkout.

These four endpoints are dual-realm: the browser admin panel drives them with a session cookie, and API clients drive the same paths with a Bearer admin API key (non-admin keys get `403 INSUFFICIENT_PERMISSIONS`). Generate additionally requires a configured AI key (`404` without one).

### Apply

```
POST /api/v1/modgen/projects/{name}/apply
```

Stage an installed project into the server's source checkout: the tree lands in `modules/<name>/`, `go.work` and `SUBMODULES` gain the registration, the machine-owned custom edition (`internal/editions/custom/`, regenerated from its `applied.json` registry) is rewritten, and the result is verified — module tests in the workspace, the isolated `GOWORK=off` check, and the custom-binary build. Requires `MODULE_APPLY_ENABLED=true` plus a Go toolchain and a source checkout at the apply root (`/api/health` reports `moduleApply`); without them the endpoint answers `503 apply_unavailable`.

**Request body** (optional): `{"replace": true, "confirm": true}` overwrites an applied tree the registry owns with the staged files and runs the full verification. Without both flags an owned collision answers `409 module_applied`.

**Response:** `200 OK` with `{ "data": { "project": { "name": "...", "surfaces": [...] }, "apply": { "applied": true, "verified": true, "steps": [{ "name": "tests", "passed": true, "skipped": false }], "appliedModules": [...], "requiresRestart": true } } }`.

Refusals: unknown projects answer `404`; already-applied modules answer `409 module_applied` (apply with `replace` confirmed to overwrite a registry-owned tree — hand-placed trees stay `409`); shared registry files carrying uncommitted operator changes answer `409 tree_dirty` (the rollback restores the tree for write failures). Staged-project deletion answers `200` with `appliedInCheckout: true` when the module stays applied in the checkout. Verification failures still answer `200` with `verified: false` and per-step outputs — the applied tree is kept for inspection. Rebuild `./cmd/lesstruct-custom` and deploy the binary yourself; the server can never hot-link new code.

### Unapply

```
POST /api/v1/modgen/projects/{name}/unapply
```

Remove an applied module from the source checkout: the registry entry and custom-edition wiring are regenerated without it, the `go.work`/`SUBMODULES` registrations are dropped, the module tree is deleted, and the custom binary rebuilds to verify. Requires the same apply-enabled checkout as apply; the request body must carry `{"confirm": true}` (`400 confirmation_required` otherwise). Unknown or never-applied modules answer `404 module_not_applied` — hand-placed trees are never removed. Tracked operator edits inside the tree refuse with `409 tree_dirty`. The tree is deleted last: write failures roll back, and a verification failure keeps the removal while reporting the build output.

**Request body:**

| Field | Type | Required | Description |
|-------|------|----------|-------------|
| `confirm` | bool | yes | Explicit confirmation (removal deletes the applied tree). |

**Response:** `200 OK` with `{ "data": { "unapply": { "removed": true, "verified": true, "steps": [{ "name": "build", "passed": true, "skipped": false }], "appliedModules": [...], "moduleDirRemoved": true } } }`. `moduleDirRemoved: false` marks the registry-only cleanup when the tree was already gone.

## AI voice dictation

> Requires `AI_SPEECH_TO_TEXT_API_KEY` **and** `AI_TEXT_GENERATION_API_KEY` (see [Configuration](../configuration.md)). The `/api/health` feature flag is `speechToText`.

### Transcribe

```
POST /api/v1/speech/transcribe
```

Transcribe a dictated recording and enhance the transcript into TipTap content. The browser records up to five minutes of mono 16-bit PCM WAV (16 or 24 kHz); anything else is rejected with `400 invalid_audio`.

**Request body** (`multipart/form-data`):

| Field | Type | Required | Description |
|-------|------|----------|-------------|
| `audio` | file | yes | WAV audio, mono 16-bit PCM at 16 or 24 kHz, max 10 MB (≈5 minutes). Larger uploads get `413 audio_too_large`. |
| `language` | string | no | Optional language hint for recognition (e.g. `"English"`, `"en"`). When omitted the provider auto-detects. Overlong values are ignored. |

**Response:** `200 OK` with `{ "data": { "transcript": "...", "content": "...", "title": "...", "metaDescription": "..." } }`.

- `transcript` → the raw transcription text.
- `content` → enhanced TipTap JSON, ready to insert into the editor: punctuation and capitalization restored, spoken cues ("heading two", "bullet list", ...) applied as structure.
- `title` (max 60 characters) and `metaDescription` (max 160 characters) → AI suggestions for empty fields.

**Errors:** `401 unauthorized`, `403 INSUFFICIENT_PERMISSIONS` (caller lacks the `Publish` capability), `400 invalid_request` (unparseable form), `400 invalid_audio`, `413 audio_too_large`, `400 invalid_content` (transcript too long), `502 transcription_failed` (provider failure, or no speech detected), `500 generation_failed` (enhancement failure).

## OpenAPI snippet

A machine-readable OpenAPI fragment for the Content create endpoint. A full OpenAPI specification is deferred to post-MVP; this snippet is suitable for agent tooling consumption.

```yaml
openapi: 3.0.3
info:
  title: Lesstruct API
  version: "1.0"
  description: >
    Versioned, API-key-authenticated Content and Media API.
    Auth: HTTP Bearer scheme with a `lesstruct_`-prefixed API key.
servers:
  - url: https://your-lesstruct.example
components:
  securitySchemes:
    apiKey:
      type: http
      scheme: bearer
      description: "Authorization: Bearer lesstruct_<keyID>_<secret>"
  schemas:
    Content:
      type: object
      description: "A content item (see Content object above for the full field set)."
      properties:
        id: { type: integer }
        title: { type: string }
        slug: { type: string }
        body: { type: string, description: "Canonical Tiptap JSON document string." }
        status: { type: string, enum: [draft, published] }
  responses:
    Error:
      description: Error
      content:
        application/json:
          schema:
            type: object
            properties:
              error:
                type: object
                properties:
                  code: { type: string }
                  message: { type: string }
security:
  - apiKey: []
paths:
  /api/v1/content:
    post:
      summary: Create content
      requestBody:
        required: true
        content:
          application/json:
            schema:
              type: object
              required: [title, body]
              properties:
                title: { type: string, minLength: 1, maxLength: 200 }
                body: { type: string, description: "Tiptap JSON (format=tiptap), Markdown (format=markdown), or raw HTML (format=html)" }
                format: { type: string, enum: [markdown, tiptap, html], default: tiptap, description: "Server matches case-insensitively after trimming whitespace. 'html' stores raw HTML directly." }
                postType: { type: string }
                slug: { type: string, description: "Create-only. A custom slug (validated, unique per language); omit to auto-generate from the title. Immutable after creation." }
                customFields: { type: object, additionalProperties: true }
                isPublished: { type: boolean, default: false }
      responses:
        "200":
          description: Created
          content:
            application/json:
              schema:
                type: object
                properties:
                  data:
                    type: object
                    properties:
                      content: { $ref: "#/components/schemas/Content" }
        "400": { $ref: "#/components/responses/Error" }
        "401": { $ref: "#/components/responses/Error" }
        "429": { $ref: "#/components/responses/Error" }
```

The same pattern extends to the remaining `/api/v1/content[/{id}]`, `/api/v1/media`, and `/api/v1/content/{id}/comments[/{commentId}[/status]]` operations described above. A complete OpenAPI document will be generated in a follow-up.

## Public SEO endpoints (no auth)

These are unauthenticated, served at the site root (not under `/api/v1`) so crawlers find them at their canonical paths:

```http
GET /sitemap.xml
```

Returns the [sitemaps.org](https://www.sitemaps.org/protocol.html) XML `<urlset>` of every published content item with a public page — `post`, `page`, and any custom post type (e.g. `tutorial`, `showcase`). Each `<loc>` is the item's root URL (`/<slug>`, where the public site serves it). The homepage is the first entry. `Content-Type: application/xml`. (A JSON shape is also available at `GET /api/v1/sitemap` for programmatic callers.)

In **headless mode** (`[headless] enabled = true`) this endpoint returns `404` — there is no server-rendered site to crawl. The JSON sitemap (`GET /api/v1/sitemap`) is unaffected.

Translated pages declare their language variants: each `<url>` in a translation group carries `<xhtml:link rel="alternate" hreflang="…" href="…"/>` entries for every published translation (including itself), so search engines can serve the right locale. Pages with no published translations emit no `hreflang`.

```http
GET /robots.txt
```

Returns a permissive `robots.txt` that allows all crawlers, disallows `/admin`, and points at the sitemap: `Sitemap: <site URL>/sitemap.xml`. In **headless mode** it returns `Disallow: /` with no sitemap reference — there is no public content to crawl.

## Public content endpoints (no auth)

Lesstruct also exposes a family of **unauthenticated** JSON endpoints under `/api/v1/public/*` for content delivery, search, post-type discovery, and published-author listings. These exist *outside* the Bearer API documented above — no API key, no `Authorization` header, rate-limited by the public per-IP bucket (`RATE_LIMIT_PUBLIC_PER_MINUTE`, default 60).

> **Envelope divergence from the Bearer API.** The public endpoints use a slightly different response shape than the Bearer `/api/v1` surface above. Where the Bearer API emits `meta.pagination` (cursor) and `UPPER_SNAKE` error codes, the public endpoints emit `meta: {"timestamp": "…"}` only (no pagination metadata — use `limit`/`offset`) and `lower_snake` error codes. Mirror this exactly when writing a client.

```http
GET /api/v1/public/authors
```

Returns the users who have published at least one content item, with **only safe, public fields** — never email, role, or status. Custom and system fields that are allowlisted with the `"expose"` operation in the `[[public_field]]` config are included in the `publicFields` map (see [Public custom-field query](#public-custom-field-query) below). With no `cf_*` or `sort_by` parameter, results are ordered by published-content count (desc) then username (asc), so the first entries are the most active contributors — useful for author directories and "most active" widgets. When `sort_by=cf:<field>` is supplied, the order is driven by that custom-field's numeric value instead (see [Public custom-field query](#public-custom-field-query) below).

**Query parameters:**

| Parameter | Default | Range | Notes |
|---|---|---|---|
| `limit` | `100` | `1`–`100` | Missing/invalid/negative → `100`; over `100` → clamped to `100`. |
| `offset` | `0` | `≥ 0` | Standard offset pagination (use `limit` + `offset` to page through). |
| `cf_<field>` | *(unset)* | string | Exact-match filter on a user custom field (e.g. `cf_tier=gold`). Allowlisted via `[[public_field resource="user"]]`. |
| `cf_<field>_min` | *(unset)* | numeric | Inclusive lower-bound filter on a numeric user custom field (e.g. `cf_points_min=10`). |
| `cf_<field>_max` | *(unset)* | numeric | Inclusive upper-bound filter on a numeric user custom field. |
| `sort_by` | *(unset)* | `cf:<field>` | Sort by a user custom field. The `cf:` prefix is required; bare field names are rejected with `400 invalid_sort`. |
| `order` | `desc` | `asc` \| `desc` | Sort direction. Defaults to `desc` when omitted — the natural choice for "top N" rankings. |

**Response** (`200`):

```json
{
  "data": [
    {
      "username": "johndoe",
      "displayName": "John Doe",
      "avatarURL": "/uploads/profile_pictures/abc.jpg",
      "profileURL": "http://your-lesstruct.example/authors/johndoe",
      "contentCount": 42,
      "postTypes": ["article", "event"],
      "publicFields": {
        "tier_point": 500,
        "current_point": 3200,
        "stars": 4
      }
    }
  ],
  "error": null,
  "meta": { "timestamp": "2026-07-12T09:30:00Z" }
}
```

| Field | Description |
|---|---|
| `username` | Author username. |
| `displayName` | `users.name`, falling back to `username` when name is unset. |
| `avatarURL` | Profile-picture URL — root-relative with the default `local` storage driver (`/uploads/profile_pictures/<file>`), absolute with `s3`; empty string when the author has no picture. |
| `profileURL` | Absolute URL of the server-rendered author page (`<baseURL>/authors/<username>`), which renders profile custom and exposed system fields server-side. |
| `contentCount` | Number of published content items by the author. |
| `postTypes` | Distinct post types the author publishes under. Always a non-nil array (renders `[]` when single-type). |
| `publicFields` | Map of custom/system field slugs and their raw values. Only fields that are allowlisted with the `"expose"` operation in `[[public_field]]` are included. The key is omitted entirely when no field has been opted in (backward-compatible default). |

An empty result returns `"data": []`. On a server failure the endpoint returns `500` with `{"error":{"code":"internal_error","message":"Failed to list published authors"}}`.

**Related public endpoints** (same envelope, same rate-limit bucket): `GET /api/v1/public/content_items`, `GET /api/v1/public/content_items/{slug}`, `GET /api/v1/public/content_items/{slug}/reactions`, `GET /api/v1/public/authors/{username}`, `GET /api/v1/public/authors/{username}/content_items`, `GET /api/v1/public/content_items/{slug}/comments`, `GET /api/v1/public/post_types`, `GET /api/v1/public/search`, `GET /api/v1/public/archive`.

---

```http
GET /api/v1/public/authors/{username}
```

Returns a single published author's public profile, using the same response shape as the list endpoint above. Returns `404` when the author has no published content or the username does not exist.

**Path parameter:**

| Parameter | Description |
|---|---|
| `username` | The username of the author to fetch. |

**Response** (`200`): Same as `GET /api/v1/public/authors` but a single object in `data` instead of an array. The same `publicFields` map is populated when `"expose"`-allowlisted fields are configured.

```json
{
  "data": {
    "username": "johndoe",
    "displayName": "John Doe",
    "avatarURL": "/uploads/profile_pictures/abc.jpg",
    "profileURL": "http://your-lesstruct.example/authors/johndoe",
    "contentCount": 42,
    "postTypes": ["article", "event"],
    "publicFields": {
      "tier_point": 500,
      "stars": 4
    }
  },
  "error": null,
  "meta": { "timestamp": "2026-07-12T09:30:00Z" }
}
```

**Error codes:** `404 author_not_found`, `400 invalid_username`, `500 internal_error`.

---

```http
GET /api/v1/public/content_items
```

Returns published content items. With no `cf_*` or `sort_by` parameter, results are newest first. When `sort_by=cf:<field>` is supplied, results are ordered by that custom-field's numeric value instead (see [Public custom-field query](#public-custom-field-query) below). Each item includes all content fields plus a `featuredImage` URL when the item has an image in its body. Useful for sidebar widgets, "latest posts" lists, and external app rendering.

**Query parameters:**

| Parameter | Default | Notes |
|---|---|---|
| `limit` | 100 | Max items returned (clamped to 1–1000). |
| `offset` | 0 | Pagination offset. |
| `post_type` | *(all types)* | Restrict to a single post type (e.g. `article`). |
| `cf_<field>` | *(unset)* | Exact-match filter on a content custom field (e.g. `cf_category=News`). Allowlisted via `[[public_field resource="content"]]`; entries can be post-type-scoped. |
| `cf_<field>_min` | *(unset)* | Inclusive lower-bound filter on a numeric content custom field (e.g. `cf_price_min=5`). |
| `cf_<field>_max` | *(unset)* | Inclusive upper-bound filter on a numeric content custom field. |
| `sort_by` | *(unset)* | `cf:<field>` to sort by a content custom field. The `cf:` prefix is required. |
| `order` | `desc` | `asc` \| `desc`. Sort direction. |

**Response** (`200`):

```json
{
  "data": [
    {
      "id": 1,
      "title": "Article Title",
      "slug": "article-title",
      "postType": "article",
      "featuredImage": "http://your-lesstruct.example/uploads/abc123_thumb.webp",
      "createdAt": "2026-07-15T10:00:00Z"
    }
  ],
  "error": null,
  "meta": { "timestamp": "2026-07-15T10:00:00Z" }
}
```

| Field | Description |
|---|---|
| `featuredImage` | Absolute thumbnail URL — the explicit `featuredImage` when set, otherwise derived from the item's media record / body image; omitted when neither exists. |

An empty result returns `"data": []`. On a server failure the endpoint returns `500` with `{"error":{"code":"internal_error","message":"An internal error occurred"}}`.

---

```http
GET /api/v1/public/search
```

Searches published content by title and meta description (case-insensitive substring, `LIKE`-escaped). The search spans every registered, non-hidden post type — a product catalog with the blog hidden searches products and pages, not just posts. Results are newest first.

**Query parameters:**

| Parameter | Default | Notes |
|---|---|---|
| `q` | *(required)* | Search string. Shorter than 2 characters (after trimming) returns an empty result set. |
| `limit` | 10 | Max items returned (clamped to 1–100). |

**Response** (`200`):

```json
{
  "data": [
    {
      "slug": "lesstruct-tee",
      "title": "Lesstruct Tee",
      "metaDescription": "The official Lesstruct t-shirt",
      "postType": "product"
    }
  ],
  "error": null,
  "meta": { "timestamp": "2026-07-15T10:00:00Z" }
}
```

| Field | Description |
|---|---|
| `slug` | Content slug — resolves to `/{slug}/` on the content site. |
| `title` | Content title. |
| `metaDescription` | SEO meta description (derived from the body when not set explicitly). |
| `postType` | The content's post type, so themes can label or route mixed-type results. |

An empty result returns `"data": []`. On a server failure the endpoint returns `500` with `{"error":{"code":"internal_error","message":"An internal error occurred"}}`.

---

```http
GET /api/v1/public/catalog/products/{slug}
```

Returns the commerce data of a published product: pricing in integer minor units, stock posture, and the variant matrix. Served by the eCommerce edition's catalog module (other editions return 404 — the route does not exist). The slug must resolve to a **published** product; drafts, unknown slugs, and items without catalog data all return `404 NOT_FOUND` (no existence disclosure). Translated slugs resolve through the translation group: a translation without its own catalog record serves the group root's record, while a translation that carries its own record keeps it.

**Response** (`200`):

```json
{
  "data": {
    "contentId": 42,
    "sku": "TSHIRT",
    "currency": "IDR",
    "price": 299000,
    "salePrice": 249000,
    "inStock": true,
    "lowStock": false,
    "stock": 7,
    "options": { "size": ["S", "M", "L"] },
    "variants": [
      { "id": 1, "options": { "size": "S" }, "sku": "TSHIRT-S", "price": 249000, "inStock": true },
      { "id": 2, "options": { "size": "M" }, "sku": "TSHIRT-M", "price": 279000, "inStock": true, "imageUrl": "/uploads/media/m.webp" }
    ]
  },
  "error": null,
  "meta": { "timestamp": "2026-07-15T10:00:00Z" }
}
```

| Field | Description |
|---|---|
| `price` | Regular price, integer minor units (whole rupiah for IDR). |
| `salePrice` | Optional sale price; when set it becomes the effective product price. |
| `inStock` | Always `true` for inventory-untracked products; tracked products need positive stock. |
| `lowStock` | `true` when tracked stock has reached the configured `lowStockThreshold`; omitted otherwise. |
| `options` | The variant axes and their allowed values. |
| `variants[].price` | Effective price: the variant's override, else the sale price, else the regular price. |

Admin commerce data is managed via `GET/PUT /api/v1/catalog/products/{contentID}` (admin capability; `400 VALIDATION_ERROR` on invalid prices, options, or variant matrices). The admin GET/PUT wire shape is camelCase (`contentId`, `salePrice`, `trackInventory`, `productContentId`, `updatedAt`) mirroring the PUT body.

---

```http
POST /api/v1/public/cart
```

Mints a cart token with an empty cart. Served by the eCommerce edition's cart module (other editions return 404 — the route does not exist). The token rides the response body **and** the `X-Cart-Token` header; clients present it on every subsequent cart call. No authentication required.

**Response** (`200`):

```json
{
  "data": {
    "token": "mYH7...",
    "cart": { "id": 11, "currency": "IDR", "subtotal": 0, "itemCount": 0, "lines": [] }
  },
  "error": null,
  "meta": { "timestamp": "2026-07-15T10:00:00Z" }
}
```

---

```http
GET /api/v1/public/cart
```

Returns the live-priced cart for the presented token: resolved lines with effective unit prices, subtotal (integer minor units), item count, and display currency. Each line also carries the live product identity — `title`, `slug`, and `imageUrl` — resolved from the content service, so themes can render the cart without a second catalog fetch; fields are omitted when the product no longer resolves. Lines whose product or variant no longer resolves stay in the cart marked `available: false` and are excluded from totals.

The token rides the `X-Cart-Token` header, falling back to a `token` field in a JSON body for headerless clients. Missing, unknown, or empty tokens return `401 INVALID_CART_TOKEN` — never a persistence leak.

```json
{
  "data": {
    "id": 11,
    "currency": "IDR",
    "subtotal": 847000,
    "itemCount": 3,
    "lines": [
      { "id": 5, "productContentId": 7, "sku": "TSHIRT-S", "title": "Lesstruct Tshirt", "slug": "tshirt", "imageUrl": "/uploads/media/ee5596044963e8f6.webp", "quantity": 2, "unitPrice": 299000, "lineTotal": 598000, "inStock": true, "available": true }
    ]
  },
  "error": null,
  "meta": { "timestamp": "2026-07-15T10:00:00Z" }
}
```

---

```http
POST /api/v1/public/cart/items
```

Resolves the sellable line and merges it into the cart: the same product and variant add up, capped at 99 per line.

**Request body:**

```json
{ "productContentId": 7, "variantId": 3, "quantity": 1 }
```

`variantId` is optional (absent means the base product). Out-of-stock demand is refused with `409 OUT_OF_STOCK`; unknown products or variants with `404 NOT_FOUND`; quantities outside 1–99 with `400 VALIDATION_ERROR`. The response is the refreshed cart, shaped like `GET /api/v1/public/cart`.

---

```http
PATCH /api/v1/public/cart/items/{itemId}
```

Replaces a line's quantity (1–99), re-checking the catalog posture: unknown lines return `404 NOT_FOUND`, out-of-stock demand `409 OUT_OF_STOCK`. The response is the refreshed cart.

---

```http
DELETE /api/v1/public/cart/items/{itemId}
```

Drops one line; unknown lines are a no-op. The response is the refreshed cart.

---

```http
DELETE /api/v1/public/cart
```

Empties and removes the cart; the token cannot be reused afterwards. Responds `{"data":{"deleted":true}}`.

---

## Orders (eCommerce edition)

Orders snapshot the cart at checkout: every line freezes the product
reference, SKU, title, unit price, and quantity, and the order carries the
guest contact, the shipping address, the display currency, and the integer
minor-unit subtotal — plus an admin-set shipping line (`shippingMinor`,
also integer minor units, zero until an admin weighs the parcel). The
payable total (`totalMinor`) is always subtotal + shipping, derived at
read, never stored twice. Everything below is served by the orders module
(other editions 404 — the routes do not exist). The display order number
(`ORD-000042`) is derived from the row ID and never stored, so there is no
mutable counter to collide.

> **Shared path note.** The admin paths below are dual-realm: the server
> dispatches by credential — an API-key Bearer runs the agent chain,
> anything else the browser chain (JWT + CSRF) — with the same capability
> checks on both. Agent clients (CLI, MCP servers) use them exactly as
> documented here; only admin keys pass the gate (`403
> INSUFFICIENT_PERMISSIONS` otherwise).

The status lifecycle is: `pending → paid | cancelled | expired`,
`paid → packed | cancelled | refunded`, `packed → shipped | cancelled | refunded`,
`shipped → delivered | refunded`, `delivered → refunded`. `cancelled`,
`refunded`, and `expired` are closed — no outgoing moves. A successful
move emails the customer (best-effort: a mail failure never fails the
transition).

`paid` is reachable only through payment confirmation — the payments
module's verified proof (admin verify) or the gateway webhook — never
through this transition surface: `{"status": "paid"}` answers
`409 INVALID_TRANSITION` by contract, so no surface can mint a payment.
A cancellation or refund of an order that still holds its goods restocks
line for line; shipment and delivery end the unwind.

```json
{
  "data": {
    "id": 42,
    "orderNumber": "ORD-000042",
    "status": "pending",
    "customerEmail": "customer@example.com",
    "customerName": "Customer Name",
    "customerPhone": "+62 812 000 000",
    "shipTo": {
      "street": "Jl. Example No. 1",
      "city": "Jakarta",
      "province": "DKI Jakarta",
      "postalCode": "10110"
    },
    "currency": "IDR",
    "subtotal": 598000,
    "shippingMinor": 15000,
    "totalMinor": 613000,
    "items": [
      {
        "id": 97,
        "productContentId": 7,
        "variantId": 3,
        "sku": "TSHIRT-S-RED",
        "title": "T-Shirt",
        "unitPrice": 299000,
        "quantity": 2,
        "lineTotal": 598000
      }
    ],
    "itemCount": 1,
    "manualPayee": {
      "bank": "BCA",
      "account": "1234567890",
      "name": "PT Lesstruct Demo"
    },
    "consent": {
      "acceptedAt": "2026-10-18T10:00:00Z",
      "terms": {
        "page": "terms-of-service",
        "pageId": 11,
        "slug": "terms-of-service",
        "language": "en",
        "updatedAt": "2026-09-30T08:00:00Z"
      },
      "privacy": {
        "page": "privacy-policy",
        "pageId": 12,
        "slug": "privacy-policy",
        "language": "en",
        "updatedAt": "2026-09-30T08:00:00Z"
      }
    },
    "createdAt": "2026-10-18T10:00:00Z",
    "updatedAt": "2026-10-18T10:00:00Z"
  },
  "error": null,
  "meta": { "timestamp": "2026-10-18T10:00:00Z" }
}
```

List reads leave `items` an empty array and carry the read-time `itemCount`
aggregate; only the detail and tracking reads fill `items`. `customerPhone`
is omitted when absent, as is `items[].variantId` on lines checked out from
the base product. `trackingToken` appears only on the checkout response —
the one moment the caller receives the order's guest key; later reads never
return it (lookups must present it). `manualPayee` appears only on pending
guest tracking reads
when `[payments.manual]` is configured — absent means no payee section.
`consent` appears only when the checkout carried an affirmative act: it
records when the acceptance happened (`acceptedAt`) and the exact revision
accepted for each document — `page`, `pageId`, `slug`, `language`, and
`updatedAt`. Orders placed while no consent gate is active carry no
`consent` object.

```http
POST /api/v1/public/checkout
```

Consumes the presented cart into a `pending` order. The cart token rides
the `X-Cart-Token` header, falling back to a `token` field in a JSON body
for headerless clients. No authentication required. Decoding is capped at
a 1 MB body — the public router rate-limits requests, not bytes, and this
read is anonymous.

**Request body:**

```json
{
  "email": "customer@example.com",
  "name": "Customer Name",
  "phone": "+62 812 000 000",
  "shipTo": {
    "street": "Jl. Example No. 1",
    "city": "Jakarta",
    "province": "DKI Jakarta",
    "postalCode": "10110"
  },
  "consentAccepted": true
}
```

`email`, `name`, and the full `shipTo` are required (guest checkout);
`phone` is optional. When the `[legal]` checkout consent gate is active
(see [configuration.md](configuration.md)), an affirmative
`consentAccepted: true` is required — otherwise the checkout answers
`400 CONSENT_REQUIRED` regardless of the client, so the browser checkbox
is advisory. The acceptance is recorded on the order (`consent` above)
against the resolved terms-of-service and privacy-policy revisions. The
cart's live posture is enforced before the cart is claimed: an empty cart
is `409 EMPTY_CART`, a line's product or variant vanished from the
catalog `409 LINE_UNAVAILABLE`, demand beyond stock `409 OUT_OF_STOCK`.
The claim itself is the atomic delete of the cart — a double submit or a
parallel checkout on one token loses that delete and reads
`409 CART_UNAVAILABLE`, so exactly one order can ever be born per token;
the losing claimant sees no order. Contact violations
(`VALIDATION_ERROR`), invalid or oversized bodies are `400`. Success
returns the snapshotted `pending` order (shape above) and the cart is
gone — its token never resolves again.

```http
GET /api/v1/public/orders/{orderNumber}?email=<address>&token=<tracking-token>
```

Guest tracking: the order whose derived number **and** the registered
customer email **and** the per-order tracking token all match the request.
The token is a 128-bit random secret minted at checkout — it rides the
checkout response (`trackingToken`) exactly once and the confirmation
email's "Track your order" link, and only its SHA-256 hash is stored.
Sequential order numbers and knowable emails are deliberately not enough.
Any mismatch — unknown number, wrong email, missing or wrong token — is a
non-committal `404 NOT_FOUND`. Orders placed before the token existed are
untrackable through the guest gate (they have no token to present).

```http
GET /api/v1/orders?status=<status>&cursor=<cursor>
```

Admin list, newest first, `items` empty on each row. Requires the admin
capability (`403 INSUFFICIENT_PERMISSIONS` otherwise).

**Query parameters:**

| Parameter | Default | Notes |
|---|---|---|
| `status` | *(all statuses)* | One lifecycle status (`pending`, `paid`, …); unknown values are `400 VALIDATION_ERROR`. |
| `cursor` | *(first page)* | Keyset cursor from `meta.pagination.nextCursor`; malformed values are `400 VALIDATION_ERROR`. |
| `limit` | server default | Max rows per page. |

**Response `200`** — `data` is the array and `meta.pagination` carries
`nextCursor` (omitted on the last page) and `hasMore`:

```json
{
  "data": [{ "id": 42, "orderNumber": "ORD-000042", "status": "pending", "items": [] }],
  "error": null,
  "meta": { "timestamp": "2026-10-18T10:00:00Z", "pagination": { "nextCursor": "42", "hasMore": true } }
}
```

```http
GET /api/v1/orders/{orderID}
```

One order with its full item snapshot. Unknown IDs are `404 NOT_FOUND`;
non-numeric ones `400 VALIDATION_ERROR`. Requires the admin capability.

```http
POST /api/v1/orders/{orderID}/status
```

One lifecycle move — `{"status": "cancelled"}`, `{"status": "shipped"}`,
`{"status": "refunded"}`, … — against the transition map above, never
`"paid"`: payment confirmation is the payments module's proof-gated path
(see below), so this surface answers `409 INVALID_TRANSITION` for it by
contract. Illegal moves are `409 INVALID_TRANSITION`; the resulting order
is the response body. Non-numeric IDs `400 VALIDATION_ERROR`, unknown
orders `404 NOT_FOUND`, unknown target statuses `400 VALIDATION_ERROR`,
oversized bodies (1 MB, mirroring the checkout cap) `400 VALIDATION_ERROR`.
Requires the admin capability.

```http
POST /api/v1/orders/{orderID}/shipping
```

Replaces the shipping line (`{"amount": 15000}`, integer minor units) and
returns the refreshed order with its recomputed `totalMinor`. Only a
`pending` order can carry shipping — settled, expired, or cancelled orders
answer `409 INVALID_TRANSITION`, negative amounts `400 VALIDATION_ERROR`.
No email rides the write: the customer learns the full total when the
payment proof records it. Requires the admin capability.

```http
GET /api/v1/orders/{orderID}/invoice
```

Streams the order's invoice PDF (`Content-Type: application/pdf`,
downloaded inline as `INV-000042.pdf`): frozen lines, the shipping line,
and the display-only tax breakdown at the configured PPN rate beside an
unchanged total (omitted entirely at rate 0). The document derives on demand from the stored record —
nothing is persisted — so it always reflects the current order. Unknown
orders are `404 NOT_FOUND`; non-numeric IDs `400 VALIDATION_ERROR`. A
module without a renderer answers `503 INVOICE_UNAVAILABLE`. Requires the
admin capability.

```http
GET /api/v1/orders/invoice-settings
```

The live `[invoice]` block — the seller identity and PPN rate every invoice
renders with:

```json
{
  "data": {
    "sellerName": "PT Lesstruct Demo",
    "sellerAddress": "Jl. Example No. 1, Jakarta",
    "sellerTaxId": "01.234.567.8-901.234",
    "taxRate": 12
  },
  "error": null,
  "meta": { "timestamp": "2026-10-18T10:00:00Z" }
}
```

Requires the admin capability. A module wired without a settings store
answers `503 INVOICE_SETTINGS_UNAVAILABLE`.

```http
PUT /api/v1/orders/invoice-settings
```

Validates and saves the block, then adopts it for the next rendered
invoice — no restart. The body carries all four fields;
`taxRate` is **required** and must be a percentage between 0 and 100
(an explicit `0` is valid for sellers charging no PPN):

```json
{
  "sellerName": "PT Lesstruct Demo",
  "sellerAddress": "Jl. Example No. 1, Jakarta",
  "sellerTaxId": "01.234.567.8-901.234",
  "taxRate": 12
}
```

A missing/non-finite/out-of-range rate is `400 VALIDATION_ERROR`; a
malformed body `400 INVALID_REQUEST`. The write rewrites only the
`[invoice]` table of `config.toml` (atomic temp-file + rename, every other
line preserved) — a failed write answers `500 INTERNAL_ERROR` and leaves
the running settings untouched. Returns the saved block. Requires the
admin capability.

---

## Payments (eCommerce edition)

Payment records carry the proof text, the method that produced it, the
verification status, and the amount snapshot taken with the submission —
integer minor units, so a later price edit can never rewrite a proof.
Resubmission after a rejection inserts a new row; history is append-only.
Everything below is served by the payments module (other editions 404 —
the routes do not exist).

> **Shared path note.** The admin paths below are dual-realm like the
> orders surface above: an API-key Bearer runs the agent chain, anything
> else the browser chain, with the same capability checks on both.

```json
{
  "data": {
    "id": 7,
    "orderId": 42,
    "method": "manual",
    "status": "pending",
    "reference": "BR-12345",
    "amount": 522500,
    "verifiedBy": "",
    "createdAt": "2026-10-18T10:00:00Z",
    "updatedAt": "2026-10-18T10:00:00Z"
  },
  "error": null,
  "meta": { "timestamp": "2026-10-18T10:00:00Z" }
}
```

`status` is one of `pending`, `verified`, `rejected`. `verifiedBy` carries
the deciding administrator (or `midtrans` for gateway-settled records) and
is omitted while pending. The offered methods adopt from the `[payments]`
config block — `manual` is the bank-transfer proof flow, `midtrans` the
Snap hosted checkout (present only when the environment carries
`MIDTRANS_SERVER_KEY`).

```http
GET /api/v1/public/payments/methods
```

The offered methods in configuration order, never merged from
submissions: `{"data": {"methods": ["manual", "midtrans"]}}`. No
authentication required.

```http
POST /api/v1/public/orders/{orderNumber}/payments
```

Records one manual transfer proof for a guest, gated on the order number,
the registered customer email, **and** the per-order tracking token — the
same gate as guest tracking, so lookups never enumerate: any mismatch is a
non-committal `404 NOT_FOUND`. No authentication required. Bodies cap at
1 MB.

```json
{
  "email": "shopper@example.com",
  "token": "the-tracking-token",
  "method": "manual",
  "reference": "BR-12345"
}
```

The reference is stored verbatim (trimmed); blank or over-500-rune
references are `400 VALIDATION_ERROR`, unoffered methods
`400 VALIDATION_ERROR`, and an order that is no longer `pending` (already
settled, expired, cancelled) `409 ORDER_NOT_PAYABLE`. Success returns the
persisted record (shape above); the customer receives a received-email
(best-effort). The expected amount snapshots from the order.

```http
POST /api/v1/public/orders/{orderNumber}/payments/session
```

Mints a hosted checkout session for a payable order, gated on the number,
email, and tracking token like the proof submission:
`{"email": "...", "token": "..."}` →
`{"data": {"token": "...", "redirectUrl": "..."}}`. A store without a
gateway driver answers `503 GATEWAY_UNAVAILABLE`; settled orders
`409 ORDER_NOT_PAYABLE`. The session expiry mirrors the orders
`[orders] pending_expiry` window, and the mint carries a finish callback
pointing back at the order tracking view (`/orders/track?order=…&email=…&t=…`),
so the buyer lands on their rendered paid order instead of the gateway
default. An upstream gateway failure (bad server key, Midtrans down)
answers `502 GATEWAY_UPSTREAM`.

```http
POST /api/v1/public/payments/midtrans/webhook
```

The gateway's event receiver. The SHA-512 server-key checksum over the
order id, notification status code, gross-amount string, and server key
is verified on the raw wire strings — a forged event answers
`403 SIGNATURE_INVALID`, an unparseable or order-disagreeing amount
`400 AMOUNT_MISMATCH`. Settlements (`settlement`; `capture` folds only
with an accepted fraud verdict — a `challenge` acknowledges `200` and
waits for the follow-up event) confirm the
order through the payment-gated path — the inventory claim, the
idempotent settle, and the flip arbitration live orders-side — then
record a self-verifying row deduplicated on the transaction reference; a
stock shortfall answers `409 OUT_OF_STOCK` and the order stays pending
for fulfillment. Refunds (`refund`, `partial_refund`) transition the
order refunded through the lifecycle (restock is the orders service's
call: goods the customer received are not reclaimed). Unknown statuses
and already-refunded orders acknowledge `200` so the gateway stops
retrying.

```http
GET /api/v1/payments?status=<status>&cursor=<cursor>
```

Admin list, newest first. Requires the admin capability
(`403 INSUFFICIENT_PERMISSIONS` otherwise). Query parameters match the
orders list: `status` (one of the verification statuses; unknown values
`400 VALIDATION_ERROR`), `cursor` (keyset token; malformed values
`400 VALIDATION_ERROR`), `limit`. The pagination metadata rides
`meta.pagination` (`nextCursor`, `hasMore`).

`?orderId=<id>` narrows the read to one order's payment history, newest
first, unpaginated (histories are a handful of proofs): the status and
cursor filters do not apply, and the pagination metadata answers empty.
Malformed ids are `400 VALIDATION_ERROR`.

```http
GET /api/v1/payments/{paymentID}
```

One record with its order context — the number, the order status the
decision depends on, and the payable total the proof amount answers to.
A stale proof (recorded before shipping was set) shows its amount
against the current total:

```json
{
  "data": {
    "id": 7,
    "orderId": 42,
    "method": "manual",
    "status": "pending",
    "reference": "BR-12345",
    "amount": 522500,
    "order": {
      "orderNumber": "ORD-000042",
      "status": "pending",
      "totalMinor": 537500
    }
  }
}
```

Unknown IDs are `404 NOT_FOUND`; non-numeric ones
`400 VALIDATION_ERROR`. Requires the admin capability.

```http
POST /api/v1/payments/{paymentID}/verify
```

Decides a pending proof for the positive: the order flips to paid
through the payment-gated path (stock claimed; a shortfall answers
`409 OUT_OF_STOCK` while the order waits for fulfillment; an order that
left pending — paid through the gateway, expired, cancelled — answers
`409 ORDER_NOT_PAYABLE`, so a paid order can never gain a second verified
record), and the record carries
the deciding administrator. Already-decided records answer
`409 PAYMENT_NOT_PENDING`. Requires the admin capability.

```http
POST /api/v1/payments/{paymentID}/reject
```

Decides a pending proof for the negative: the order stays pending — the
customer may correct and resubmit — and the record carries the
rejection. An order that already left pending answers
`409 ORDER_NOT_PAYABLE` instead (no rejection email goes out for a paid
order). Already-decided records `409 PAYMENT_NOT_PENDING`. Requires
the admin capability.

---

```http
GET /api/v1/public/archive
```

Returns published-content counts grouped by year and month, newest first — for building archive widgets (e.g. a sidebar "Arsip" list with month names and post counts). Each entry includes a `url` pointing to the matching listing page with `?year=` and `?month=` params so the user can browse that month's posts.

**Query parameters:**

| Parameter | Default | Notes |
|---|---|---|
| `post_type` | *(all types)* | Restrict to a single post type (e.g. `article`). When omitted, counts span every post type. |
| `language` | *(all languages)* | Restrict to a single language code. |

**Response** (`200`):

```json
{
  "data": [
    { "year": 2026, "month": 7, "count": 12, "url": "http://your-lesstruct.example/article?year=2026&month=7" },
    { "year": 2026, "month": 6, "count": 8, "url": "http://your-lesstruct.example/article?year=2026&month=6" }
  ],
  "error": null,
  "meta": { "timestamp": "2026-07-14T10:00:00Z" }
}
```

| Field | Description |
|---|---|
| `year` | 4-digit year. |
| `month` | 1–12 month number. |
| `count` | Number of published items in that month (and post type / language if filtered). |
| `url` | Absolute URL of the listing page for that month. When `post_type` is set, points to `/<post_type>?year=…&month=…`; otherwise points to `/?year=…&month=…`. |

An empty result returns `"data": []`. On a server failure the endpoint returns `500` with `{"error":{"code":"internal_error","message":"Failed to list published archive"}}`.

---

## Users (admin, agent realm)

The registration queue and account lifecycle over the agent realm, so the CLI (and other API-key clients) can triage registrations and moderate accounts without a browser session. Like export/ssg, these paths are **agent-only**: they require an API key belonging to an **Admin** role (`403 INSUFFICIENT_PERMISSIONS` otherwise). The same handlers serve the browser admin UI under `/api/admin/users` (JWT + CSRF) — both realms share the services and the mail side-effects. Account creation and role changes stay browser-only (admin panel).

```http
GET /api/v1/users?status=<status>&limit=<n>&offset=<n>
```

Users list, newest first. `status` filters (`pending`, `verified`, `suspended`, `soft_deleted`; unknown values are `400 INVALID_STATUS`); `limit` defaults to 100 and caps at 1000; `offset` defaults to 0. The response is a flat list: `data[]` carries the user projections (`id`, `username`, `name`, `email`, `status`, `role`, `createdAt`) and `meta` the count/total block (same envelope shape as every other list endpoint).

```http
GET /api/v1/users/pending
```

The registration queue: pending users newest first, each with its email-verification state. Approve only verified rows when the store requires admin approval: approving an unverified address then answers `409 EMAIL_NOT_VERIFIED` (with open registration, approval activates the account directly). A non-pending user answers `400 INVALID_USER_STATUS`.

```http
POST /api/v1/users/{id}/approve
```

Approves a pending registration (no body). The account activates immediately; best-effort emails notify the registrant.

```http
POST /api/v1/users/{id}/reject
```

Rejects a pending registration. Requires the confirmation body `{"confirmed": true}` — without it (or with `false`) the call answers `400 CONFIRMATION_REQUIRED` and nothing happens. The rejection deletes the user row: there is no rejected status to audit later. A rejection email goes out best-effort.

```http
POST /api/v1/users/{id}/mark-spam
```

Marks a registration as spam and blocks the address. Same confirmation-body contract as reject, and likewise deletes the user row (the email stays blocked; nothing remains to audit).

```http
POST /api/v1/users/{id}/suspend
```

Suspends an account. An optional `{"reason": "..."}` body is emailed to the user best-effort. Settled states refuse with `409`.

```http
POST /api/v1/users/{id}/unsuspend
```

Lifts a suspension (no body).

```http
POST /api/v1/users/{id}/soft-delete
```

Soft-deletes an account. Requires the confirmation body (`{"confirmed": true, "reason": "..."}` — reason optional); without confirmation the call answers `400 CONFIRMATION_REQUIRED`.

Unknown IDs read `404 USER_NOT_FOUND`; non-numeric ones `400 INVALID_USER_ID`.

---

## Public custom-field query

`GET /api/v1/public/content_items` and `GET /api/v1/public/authors` accept four custom-field parameter shapes that let theme authors build dynamic regions client-side:

| Parameter shape | Operation | Example |
|---|---|---|
| `cf_<field>=<value>` | equality filter (works best on string fields) | `cf_category=News` |
| `cf_<field>_min=<n>` | inclusive numeric lower bound | `cf_points_min=10` |
| `cf_<field>_max=<n>` | inclusive numeric upper bound | `cf_price_max=20` |
| `sort_by=cf:<field>&order=<asc|desc>` | numeric sort (non-numeric values sort as 0) | `sort_by=cf:points&order=desc` |

Multiple filters AND together. `sort_by` and the cf filters are independent — both can be supplied, and either can be omitted.

> **Admin-managed system fields** (declared under `[[post_type.system_fields]]` or
> `[user_fields].system_fields` in `config.toml`) are also queryable via `cf_*` and
> `sort_by=cf:*`, since they are stored in the same `custom_fields` JSON column as
> regular custom fields. A field like `total_point` declared under
> `[user_fields].system_fields` can be sorted on the public authors endpoint with
> `sort_by=cf:total_point&order=desc` — the only requirement is a `[[public_field]]`
> allowlist entry with `resource = "user"`.

### The `[[public_field]]` allowlist

Every `cf_*` and `sort_by=cf:*` parameter is **rejected by default** with `400 field_not_queryable`. The site operator must opt fields in by adding one or more `[[public_field]]` blocks to `config.toml`:

```toml
# Allow sorting users by their numeric "points" system field.
[[public_field]]
resource   = "user"
field      = "points"
operations = ["sort"]

# Include the user's tier_point value in the author response body
# and also allow sorting by it.
[[public_field]]
resource   = "user"
field      = "tier_point"
operations = ["sort", "expose"]

# Allow filtering and sorting articles by "views", scoped to the article post type.
[[public_field]]
resource   = "content"
field      = "views"
post_type  = "article"
operations = ["sort", "filter"]
```

The `"expose"` operation additionally includes the field's value in the public response body (in the `publicFields` map on the `authors` endpoint). Without it, fields can only be used for sort/filter queries (the original behaviour). Currently only the `"user"` resource supports the `"expose"` operation.

See [`docs/configuration.md`](configuration.md#public_field) for the full schema. Admin endpoints (e.g. `GET /api/v1/content_items`) are **not** gated — they remain unrestricted for operator-side tooling.

### Numeric safety

`cf_<field>_min`, `cf_<field>_max`, and `sort_by=cf:<field>` all cast the field value to a number before comparing or ordering. Non-numeric values are treated as `0`:

- SQLite: silent cast via `CAST(json_extract(...) AS REAL)`.
- PostgreSQL: a `CASE WHEN … ~ '^-?[0-9]+(\.[0-9]+)?$'` wrapper casts matching values and falls back to `0` for the rest, so a single bad row does not poison the query.
- MySQL: equivalent `CASE WHEN … REGEXP …` wrapper.

`cf_<field>=<value>` (equality) does no cast — it compares the raw JSON value against the literal string the caller sent. This is the right shape for string fields like `category` or `tier`, but it does **not** match when the JSON value is a number and the URL param is its string form (so `cf_points=87` will not match `{"points":87}` — use `cf_points_min=87&cf_points_max=87` instead, or store the value as a string).

### Error catalog (public query)

| HTTP | `error.code` | When |
|---|---|---|
| `400` | `field_not_queryable` | The referenced field is not in the `[[public_field]]` allowlist (or the allowlist is empty / the registry was not wired in `internal/app`). The message tells the operator to add an entry to `config.toml`. |
| `400` | `invalid_sort` | `sort_by` is non-empty but is not of the form `cf:<field>`, or `<field>` does not match `^[a-z][a-z0-9_]*$`, or `order` is not one of `asc`/`desc`/empty. |
| `400` | `invalid_filter_field` / `invalid_filter_operator` / `invalid_filter_value` | The cf filter failed domain-level validation (empty field, unknown operator, empty value). |
| `500` | `internal_error` | Repository failure. |

## WordPress import (`/api/v1/wordpress/import`)

The WordPress import endpoint is also available in the agent (Bearer API key) realm, so the `lesstruct-cli` and programmatic callers can trigger and track imports without a browser session.

### Start an import

`POST /api/v1/wordpress/import` — multipart/form-data with a `file` part (the WXR XML) and an optional `skipMedia` form field.

**Auth:** API key belonging to an **Admin** role (non-admin keys get `403 INSUFFICIENT_PERMISSIONS`).

**Request**

```
POST /api/v1/wordpress/import
Authorization: Bearer lesstruct_a1b2c3d4e5f6_<secret>
Content-Type: multipart/form-data; boundary=----boundary

------boundary
Content-Disposition: form-data; name="file"; filename="export.xml"

<WXR XML content>
------boundary
Content-Disposition: form-data; name="skipMedia"

true
------boundary--
```

The `skipMedia` field is optional — when set to `"true"` the server skips downloading inline images and featured images during import (content is imported with original WordPress URLs hotlinked).

**Response** (`202 Accepted`):

```json
{
  "data": {
    "jobId": "a1b2c3d4e5f6a7b8c9d0e1f2a3b4c5d6",
    "state": "running"
  },
  "error": null
}
```

### Track import progress

`GET /api/v1/wordpress/import/status/{jobId}` — poll for the current state of an import job. When `{jobId}` is omitted, returns the most recent job (if any).

**Auth:** API key belonging to an **Admin** role (same as the import endpoint).

**Response** (`200 OK`):

```json
{
  "data": {
    "jobId": "a1b2c3d4e5f6a7b8c9d0e1f2a3b4c5d6",
    "job": {
      "state": "running",
      "imported": 42,
      "skipped": 0,
      "usersImported": 3,
      "total": 150,
      "startedAt": "2026-07-26T10:00:00Z"
    }
  },
  "error": null
}
```

`state` is one of `"running"`, `"done"`, or `"failed"`. When `total` is zero the import is still in its initialisation phase (parsing the WXR). When `state` is `"done"` or `"failed"`, `finishedAt` is also populated.

## Hugo import (`/api/v1/hugo/import`)

The Hugo import is available in both realms: the browser **admin** realm at `POST /api/admin/hugo/import` (JWT + CSRF, used by the admin UI under *Import → Hugo*) and the agent (Bearer API key) realm at `POST /api/v1/hugo/import` (used by `lesstruct-cli import hugo`). Both realms share the same handler and in-memory job store, so a CLI-started job is visible in the admin UI and vice versa. The flow mirrors the WordPress importer: upload a `.tar.gz` archive (containing at least a `content/` directory; `static/` is optional), receive a job ID, then poll the status endpoint.

### Start an import

`POST /api/v1/hugo/import` — multipart/form-data with a `file` part (a `.tar.gz` or `.tgz` archive of the Hugo project) and an optional `skipMedia` form field.

**Auth:** API key belonging to an **Admin** role (non-admin keys get `403 INSUFFICIENT_PERMISSIONS`).

**Request**

```
POST /api/v1/hugo/import
Authorization: Bearer lesstruct_a1b2c3d4e5f6_<secret>
Content-Type: multipart/form-data; boundary=----boundary

------boundary
Content-Disposition: form-data; name="file"; filename="hugo-site.tar.gz"

<tar.gz archive content>
------boundary
Content-Disposition: form-data; name="skipMedia"

true
------boundary--
```

The archive must contain a `content/` directory at its root with the Hugo posts (HTML or Markdown files with YAML frontmatter). Archives built with default GNU tar flags (`tar -czf site.tar.gz .` — including the leading `./` root entry) are accepted. A `static/` directory is optional — images referenced by the content (local `static/` files or remote `https://` URLs) are downloaded and re-uploaded as Lesstruct media (already-WebP input is re-encoded at Quality 80, with metadata chunks stripped; other formats are transcoded; SHA-256 dedup), with body `<img src>` paths rewritten and the first frontmatter `images:` entry prepended as a featured image — unless the rewritten body's first image is already that same image, in which case the prepend is skipped so the cover is never duplicated (a featured image that fails to migrate is not prepended either). References that resolve to files under the archive's `static/` dir (links, iframe demos, stylesheets, images that could not be migrated, and all image references under `skipMedia`) are rewritten to `/static/<path>` — the documented convention that operators mirror their Hugo `static/` into the theme's `static/`. Migration failures and references left unresolved are surfaced in the job's `errors` list as `warning:` entries — each exactly once across the import — including missing static files; content permalinks and aliases are not warned about. The `skipMedia` field is optional — when set to `"true"` the server skips media migration and images stay linked to their original paths or `/static/<path>` URLs.

The importer also reads the site's `hugo.toml` / `config.toml` for `baseURL` and `defaultContentLanguage`, preserves the frontmatter `date` as the content's publish date, and skips items whose slug already exists (idempotent re-runs).

**Response** (`202 Accepted`):

```json
{
  "data": {
    "jobId": "a1b2c3d4e5f6a7b8c9d0e1f2a3b4c5d6",
    "state": "running"
  },
  "error": null
}
```

### Track import progress

`GET /api/v1/hugo/import/status/{jobId}` — poll for the current state of an import job. When `{jobId}` is omitted, returns the most recent job (if any).

**Auth:** API key belonging to an **Admin** role (same as the import endpoint).

**Response** (`200 OK`):

```json
{
  "data": {
    "jobId": "a1b2c3d4e5f6a7b8c9d0e1f2a3b4c5d6",
    "job": {
      "state": "running",
      "imported": 42,
      "skipped": 0,
      "total": 150,
      "startedAt": "2026-07-26T10:00:00Z"
    }
  },
  "error": null
}
```

`state` is one of `"running"`, `"done"`, or `"failed"`. When `state` is `"done"` or `"failed"`, `finishedAt` is also populated and `errors` (if any) lists per-item issues (capped at 1000).

## Content export (`/api/v1/export`)

Download all content as a Hugo-compatible source archive. Available in both realms: the browser **admin** realm at `GET /api/admin/export` (JWT + CSRF, used by the admin UI under *Export*) and the agent (Bearer API key) realm at `GET /api/v1/export` (used by `lesstruct-cli export`).

`GET /api/v1/export` — streams a `tar.gz` archive of every content item as Hugo source files with bundled media.

**Auth:** API key belonging to an **Admin** role (non-admin keys get `403 INSUFFICIENT_PERMISSIONS`).

**Request**

```
GET /api/v1/export
Authorization: Bearer lesstruct_a1b2c3d4e5f6_<secret>
```

**Response** (`200 OK`) — binary stream:

- `Content-Type: application/gzip`
- `Content-Disposition: attachment; filename="lesstruct-export-<timestamp>.tar.gz"`

Archive layout:

```
content/                     Hugo-compatible source files
  <postType>/<slug>.<language>.html
static/uploads/media/        Bundled media files
```

Each content item becomes a `<postType>/<slug>.<language>.html` file with YAML frontmatter (`title`, `date`, `description`, `tags`, `url`, `language`, `aliases`, `draft`, `lastmod`, custom fields). Bodies render to HTML before export — including markdown-authored rows, which are stored as tiptap JSON (the `format` column records the authoring format, not the stored shape). Referenced media files are bundled under `static/uploads/media/` with the HTML `src` attributes unchanged — Hugo serves `static/` at site root, matching Lesstruct's own `/uploads/media/` path.

## Static site generation (`/api/v1/ssg`)

Generate a fully static HTML site from all published content. Available in both realms: the browser **admin** realm at `GET /api/admin/ssg` (JWT + CSRF, used by the admin UI under *Export*) and the agent (Bearer API key) realm at `GET /api/v1/ssg` (used by `lesstruct-cli ssg`).

`GET /api/v1/ssg` — renders the full site (homepage and pagination, content pages with AMP variants, post type listings, author and tag pages, static assets, media, sitemap, robots.txt, a `404.html` not-found page, and an RSS 2.0 feed of recent posts at `index.xml`) from the same data layer as the live site, and streams the result as a `tar.gz`.

**Auth:** API key belonging to an **Admin** role (non-admin keys get `403 INSUFFICIENT_PERMISSIONS`).

**Request**

```
GET /api/v1/ssg
Authorization: Bearer lesstruct_a1b2c3d4e5f6_<secret>
```

**Response** (`200 OK`) — binary stream:

- `Content-Type: application/gzip`
- `Content-Disposition: attachment; filename="lesstruct-site-<timestamp>.tar.gz"`

Archive layout:

```
index.html                    Homepage
page/2/index.html, …          Pagination
<slug>/index.html             Content pages
<slug>/amp/index.html         AMP variants
<post-type>/index.html        Post type listings
authors/<username>/index.html Author pages
tags/<tag>/index.html         Tag pages
static/                       Static assets (active theme's static/ overlaid on the referenced subset of the embedded defaults — plus the two core stylesheets)
uploads/media/                Media files
sitemap.xml, robots.txt       SEO files (alias redirect pages are excluded from the sitemap)
404.html                      Not-found page (theme error template)
index.xml                     RSS 2.0 feed of the 20 most recent posts
<alias>[/index.html]          Meta-refresh redirect page per published content alias (.html aliases become flat files; aliases shadowing emitted pages or reserved root files are skipped)
<root-file>                   Files from the theme's optional root/ directory, at the archive root (e.g. webpushr-sw.js)
```

All page URLs in the export — sitemap entries, RSS feed item links, AMP canonical links, and alias redirect targets — use the trailing-slash directory form (`/<slug>/`) matching the `<slug>/index.html` layout so they address the page rather than a flat alias stub. Hosts serving the export should resolve clean URLs to directory indexes before flat `.html` files; on hosts that prefer the flat file (e.g., AWS Amplify / S3 + CloudFront), a slash-less target resolves back to the stub itself and self-loops.

## Admin extensions (`/api/admin/extensions`)

Aggregates every registered feature module's admin-shell extensions (navigation entries, settings sections, editor extensions) into versioned JSON. This is the frozen manifest contract: the admin SPA renders navigation from these declarations, and any manifest change must update the conformance pin, never the shell.

`GET /api/admin/extensions` — browser **admin** realm only (JWT + CSRF, Admin role).

**Auth:** Admin role (non-admin callers get `403 INSUFFICIENT_PERMISSIONS`; anonymous callers get `401`).

**Request**

```
GET /api/admin/extensions
```

**Response** (`200 OK`) — legacy envelope with versioned payload:

```json
{
  "data": {
    "version": 1,
    "modules": [
      {
        "name": "media",
        "menuEntries": [{"label": "Media", "path": "/media", "icon": "photo"}],
        "settingsSections": [],
        "editorExtensions": []
      }
    ]
  },
  "error": null,
  "meta": {"timestamp": "2026-09-29T12:00:00Z"}
}
```

- `version` — payload version. A shell must not render unknown major versions; bump on any breaking shape change.
- `modules` — every registered `AdminExtensionProvider` in registry name order. Empty collections serialize as `[]`, never `null`.


## Assistant (`/api/v1/assistant`)

> Requires a chat key (`AI_ASSISTANT_API_KEY` or `AI_TEXT_GENERATION_API_KEY`)
> and `ASSISTANT_ENABLED` unset/false-free; otherwise the module is unwired
> and these routes answer `404`. `/api/health` reports `"assistant": true`
> when live. Browser realm only (JWT + CSRF), and **admin role only** —
> the module enforces it through its role seam, so a custom role configured
> as admin counts. The API-key realm is deliberately not opened.

Conversations are private to their owner. A send stores the owner message
plus a pending assistant message and enqueues an `assistant_turn` job
(`202`); `Prefer: wait` runs the turn inline. Confirming a proposal
enqueues `assistant_apply` the same way. The owner text cap is 8,000
characters, one active turn per conversation, sends limited to
`ASSISTANT_SENDS_PER_MINUTE` per user (default 10). Error codes are
lowercase-snake browser codes: `conversation_not_found`,
`message_not_found`, `message_too_long`, `turn_in_progress`,
`proposal_not_found`, `proposal_not_pending`, `stale_proposal`,
`theme_active`, `daily_token_limit`, `invalid_request`, `rate_limited`, `unauthorized`,
`forbidden`. (`model_unavailable` is a failed message's `errorCode`, not
an HTTP error code.)

| Method and path | Does |
|---|---|
| `GET /api/v1/assistant` | Status: enabled, limits, today's token use, pending proposals (active conversations only), whether a site brief exists. |
| `GET /api/v1/assistant/conversations` | List the caller's conversations, newest first. Each row carries `running` (a turn or apply is running) and `pending` (a proposal is waiting) flags for the history. |
| `POST /api/v1/assistant/conversations` | Start one. Body `{"title?": "…"}`. Answers `201`. |
| `GET /api/v1/assistant/conversations/{id}` | Messages, proposals, and the last event seq. Returns the newest 200 messages with `hasMore`; `?before=<messageId>` returns the page ending before that message. |
| `PATCH /api/v1/assistant/conversations/{id}` | Rename or archive. Body `{"title?": "…", "status?": "active|archived"}`. |
| `DELETE /api/v1/assistant/conversations/{id}` | Delete it with its messages, proposals, and events. |
| `POST /api/v1/assistant/conversations/{id}/messages` | Send. Body `{"text": "…", "context?": "…", "clientMessageId?": "…"}`. `202` with the job id, or the full turn with `Prefer: wait`. A repeated `clientMessageId` returns the earlier turn. |
| `GET /api/v1/assistant/conversations/{id}/messages?after=<seq>` | Polling fallback: the newest 200 messages with `hasMore` (as `GET /conversations/{id}`), events past the seq, plus `lastSeq`. |
| `GET /api/v1/assistant/conversations/{id}/events` | SSE stream: `hello` (last seq), replay after `Last-Event-ID` or `?after=`, live events (`message.upserted`, `message.delta`, `message.updated`, `trace.added`, `proposal.upserted`, `conversation.updated`, `error`), a comment heartbeat every 15s; closes after 10 minutes (resume by seq). Sets `X-Accel-Buffering: no` and clears the write deadline. |
| `POST /api/v1/assistant/messages/{id}/stop` | Stop a running turn; the message becomes `stopped` with its partial text. |
| `GET /api/v1/assistant/proposals?state=&conversationId=` | Polling fallback for proposals (state is a comma list). |
| `GET /api/v1/assistant/proposals/{id}` | One proposal. |
| `POST /api/v1/assistant/proposals/{id}/confirm` | Apply it. `202` with the job id, or the outcome with `Prefer: wait`. A stale fingerprint answers `409 stale_proposal`. |
| `POST /api/v1/assistant/proposals/{id}/reject` | Dismiss it. |
| `POST /api/v1/assistant/proposals/{id}/follow-up` | One-click follow-up. Body `{"action": "activate|undo|retry"}`; the click is the confirmation. Activate/undo record an applied `followup`/`undo` proposal. `retry` re-applies: `202` with `{proposal, jobId}`, or the outcome with `Prefer: wait`. |
| `GET /api/v1/assistant/site-brief` | Read the site brief (`{"exists": bool, "brief": {...}}`). |
| `PUT /api/v1/assistant/site-brief` | Replace the site brief. Body fields: `business`, `audience`, `tone`, `look`, `mustHave`, `avoid`. An empty body (`{}`) clears the brief and answers `exists: false`. |
