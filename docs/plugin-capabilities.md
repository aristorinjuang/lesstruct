# Plugin Capabilities

> **Audience.** This is the **developer-facing** reference for the Lesstruct
> plugin capability manifest and host functions. It references source-tree
> paths (e.g. `internal/plugin/`).
>
> If you are a Lesstruct user who has installed the binary and wants to add
> host function calls to a plugin, use the **user-facing** snapshot bundled
> with the `lesstruct-plugin-development` skill at
> `skills/lesstruct-plugin-development/references/plugin-capabilities.md`. It
> covers the same contract (manifest schema, host functions, security
> model) but with no source-tree references.

Plugins can request access to host resources (HTTP, database, logging) by declaring them in a **capability manifest** file placed alongside the `.wasm` file.

## Quick Start

Create `<plugin-name>.manifest` next to `<plugin-name>.wasm` in the `plugins/` directory:

```toml
name = "my-enrichment-plugin"
version = "1.0.0"

[capabilities]
http = ["https://api.example.com/*"]
database = ["read:content", "write:content"]
```

If no `.manifest` file exists, the plugin gets **zero** host functions — same as before.

## Manifest Reference

| Field | Required | Description |
|-------|----------|-------------|
| `name` | Yes | Plugin name (must be non-empty) |
| `version` | Yes | Semantic version of the plugin (must be non-empty) |
| `max_memory_mb` | No | Per-plugin memory cap in MB, enforced as min(tenant limit, manifest value) when positive (default 64) |
| `capabilities.http` | No | List of allowed URL patterns |
| `capabilities.database` | No | List of allowed database permissions |
| `capabilities.rate_limit.requests_per_minute` | No | Reserved, parsed but not enforced |

### URL Patterns

URLs are matched using simple prefix matching. Use `*` as a suffix for wildcards:

```toml
http = [
    "https://api.example.com/*",         # Match all paths on api.example.com
    "https://jsonplaceholder.typicode.com/todos/1",  # Exact match only
]
```

- `https://api.example.com/*` matches `https://api.example.com/v1/data`, `https://api.example.com/foo/bar`, etc.
- Patterns are checked in order; the first match wins.
- The trailing `*` is the only wildcard supported. Regex patterns are not accepted.

### Database Permissions

Database permissions follow the format `<operation>:<table>`:

| Permission | Allows |
|-----------|--------|
| `read:content` | SELECT queries on the `content_items` table |
| `read:media` | SELECT queries on the `media_files` table |
| `read:users` | SELECT queries on the `users` table |
| `write:content` | INSERT/UPDATE/DELETE on the `content_items` table (including the `custom_fields` column) |
| `write:media` | INSERT/UPDATE/DELETE on the `media_files` table |
| `write:users` | INSERT/UPDATE/DELETE on the `users` table |

The host validates each SQL query to extract the target table name and checks it against the manifest.

#### Table Access Scope

Of the 11 tables in the Lesstruct database, only **three** are grantable to
plugins: `content_items` (normalised to `content`), `media_files`
(normalised to `media`), and `users`. The other eight tables —
`comments`, `blocked_emails`, `failed_login_attempts`, `verification_tokens`,
`password_reset_tokens`, `email_update_tokens`, `soft_deleted_content`, and
`api_keys` — are inaccessible to plugins by design. A plugin cannot query or
modify them via `db_query` or `db_exec`.

## Available Host Functions

### HTTP

| Function | Signature | Description |
|----------|-----------|-------------|
| `lesstruct.http_get` | `(url_ptr, url_len, headers_json_ptr, headers_json_len) -> result_offset` | Perform an HTTP GET request |
| `lesstruct.http_post` | `(url_ptr, url_len, headers_json_ptr, headers_json_len, body_ptr, body_len) -> result_offset` | Perform an HTTP POST request |

### Database

| Function | Signature | Description |
|----------|-----------|-------------|
| `lesstruct.db_query` | `(sql_ptr, sql_len, params_json_ptr, params_json_len) -> result_offset` | Execute a SELECT query |
| `lesstruct.db_exec` | `(sql_ptr, sql_len, params_json_ptr, params_json_len) -> result_offset` | Execute an INSERT/UPDATE/DELETE |

### Logging

| Function | Signature | Description |
|----------|-----------|-------------|
| `lesstruct.log_info` | `(message_ptr, message_len) -> void` | Log an informational message to the host |
| `lesstruct.log_error` | `(message_ptr, message_len) -> void` | Log an error message to the host |

Logging functions are always available when any manifest exists — no capability declaration needed.

## Result Format

All host functions return results as JSON at offset `4096` in WASM memory.

### Success

```json
{
    "status": 200,
    "body": "...",
    "headers": {"Content-Type": "application/json"}
}
```

### Error

```json
{
    "error": "url_not_allowed",
    "message": "URL \"https://evil.com\" not in capability manifest http allowlist"
}
```

> **Offset collision.** All four data host functions (`http_get`,
> `http_post`, `db_query`, `db_exec`) write their result to the same fixed
> offset (`4096`). If your plugin calls `http_get` and then `db_query`
> before reading the first result, the second overwrites the first. Read
> each result before invoking the next host function.

## Security Model

| Concern | Mechanism |
|---------|-----------|
| URL allowlisting | Each HTTP call is checked against the manifest's `http` patterns before the request is made, and every redirect hop is re-checked (capped at 10 hops) |
| Table-level DB access | SQL queries are parsed to extract the target table, then checked against `database` permissions. Queries with comments or multiple statements are rejected, and `db_query` truncates at 1000 rows |
| Response size limit | HTTP response bodies are capped at 1MB |
| Request timeout | HTTP requests have a 10-second timeout (set once at startup); DB queries use the parent request context; every WASM call has a per-runtime execution limit (default 30s, `MaxExecutionTime`) surfacing as `ErrResourceLimitsExceeded` |
| Memory limit | Per-runtime `MaxMemoryBytes` (default 64 MB) is enforced via wazero `WithMemoryLimitPages`; per-plugin `max_memory_mb` further caps a plugin to the minimum of the tenant limit and its manifest value when positive; exceeding guests fail to grow or instantiate |
| Call serialization | Hook calls on one plugin instance serialize on a per-plugin mutex around the shared 64KB buffer, with a copy on read so results never alias WASM memory |
| Memory isolation | Plugins remain in the WASM sandbox; host functions only write results to controlled offsets |
| Audit logging | Only **denied** host function calls are logged at the host level. Successful calls produce no log line. Use `log_info` from your plugin to record what you did. |

> The single-table substring check is fine for plugins the operator has read. It is not a boundary for plugins nobody has read: joins and UNION pass with only the first table's permission, and subqueries are unchecked. Restrict untrusted plugins at the database level (for example a read-only role) rather than relying on this check alone.

### SQL Parser Limitations

The host uses a hand-rolled substring parser to extract the target table
from each query. The parser looks for the first occurrence of `FROM`,
`INSERT INTO`, `UPDATE`, or `DELETE FROM` and reads the first identifier
after it. Queries containing `--`, `/*`, `*/`, or a second statement are
rejected before the table check, and `db_query` stops after 1000 rows. `#`
comments are not rejected (they are only special on MySQL). MySQL
deployments should additionally enforce a read-only role for untrusted
plugins.

The parser still does **not** handle:

- Common Table Expressions (`WITH ... SELECT`).
- Subqueries (the outer table alone is checked).
- Joins (only the first `FROM` table is checked).
- UNION (only the table before UNION is checked).
- Quoted identifiers.

Write a single explicit `SELECT`/`INSERT`/`UPDATE`/`DELETE` statement per
host function call.

## Example: HTTP Enrichment Plugin

A plugin that calls `lesstruct.http_get` to enrich a content item during
`before_save`:

```go
//go:wasmimport lesstruct http_get
func httpGet(urlPtr, urlLen, headersPtr, headersLen uint32) uint32

//export hook_before_save
func hookBeforeSave(offset uint32, length uint32) uint32 {
    url := "https://api.example.com/items/lookup"
    // Write url to WASM memory, call httpGet, read result from offset 4096...
    // Parse JSON, extract a value, set it in customFields, write back to resultBuf.
    return uint32(uintptr(unsafe.Pointer(&resultBuf[0])))
}
```

Manifest:

```toml
name = "http-enrich"
version = "1.0.0"

[capabilities]
http = ["https://api.example.com/*"]
```

> **Note.** The Lesstruct SDK does not currently ship a `//go:wasmimport`
> declaration for `http_get` (or any other host function). The declarations
> are bundled with the `lesstruct-plugin-development` skill at
> `references/host-function-imports.go.txt` — copy that block into your
> `main.go` to use the host functions.

## Example: Database Plugin

A plugin that reads content metadata during a `before_save` hook:

```go
//go:wasmimport lesstruct db_query
func dbQuery(
    sqlPtr, sqlLen uint32,
    paramsPtr, paramsLen uint32,
) uint32

//export hook_before_save
func hookBeforeSave(offset uint32, length uint32) uint32 {
    sql := "SELECT COUNT(*) FROM content_items WHERE post_type = ?"
    params := `["product"]`

    // Write SQL and params to WASM memory, call dbQuery, read result from offset 4096...
    resultOffset := dbQuery(sqlPtr, sqlLen, paramsPtr, paramsLen)
    // Parse JSON result from resultOffset...
}
```

Manifest:

```toml
name = "db-plugin"
version = "1.0.0"

[capabilities]
database = ["read:content"]
```
