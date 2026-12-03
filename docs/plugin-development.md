# Plugin Development Guide

> **Audience.** This is the **developer-facing** reference for Lesstruct
> plugin development. It references source-tree paths (e.g. `internal/plugin/`,
> `pkg/sdk/`).
>
> If you are a Lesstruct user who has installed the binary and wants to write
> a plugin against your installation, use the **user-facing** snapshot bundled
> with the `lesstruct-plugin-development` skill at
> `skills/lesstruct-plugin-development/references/plugin-development.md`. It
> covers the same contract (hooks, memory protocol, host functions, build
> instructions) but with no source-tree references.

Lesstruct supports WebAssembly (WASM) plugins that extend functionality through hooks. Plugins are compiled from Go, Rust, C/C++, or any language that targets WASI.

## How Plugins Work

1. Compile your plugin to a `.wasm` file targeting the WASI runtime.
2. Place the `.wasm` file (plus its `.manifest` sidecar when it imports host functions) in the `plugins/` directory.
3. Lesstruct discovers and loads the plugin at startup.
4. The plugin system calls exported hook functions at the appropriate lifecycle points.

> **See also:** [Plugin Capabilities](plugin-capabilities.md) — host functions for HTTP, database, and logging. If your plugin needs to call external APIs or query the database, add a capability manifest.

The `plugins/` directory is the relative path `plugins/` from the Lesstruct working directory (composition root, `internal/app`). It is not configurable via env or flag.

## Plugin Capabilities (Host Functions)

Plugins that need access to host resources (HTTP, database, logging) declare their requirements in a **capability manifest** — a TOML file placed alongside the `.wasm` file.

### Manifest File

Create `<plugin-name>.manifest` next to `<plugin-name>.wasm`:

```toml
name = "my-enrichment-plugin"
version = "1.0.0"

[capabilities]
http = ["https://api.example.com/*"]
database = ["read:content"]
```

If no `.manifest` file exists, the loader provides no host functions at
all: a plugin that imports none loads hooks-only, but a plugin that
imports `lesstruct.*` without its sidecar fails to load with
`plugin load failed` naming the missing file. Copy both files together.

### Available Host Functions

| Function | Import Path | Description |
|----------|-------------|-------------|
| `lesstruct.http_get` | `lesstruct.http_get` | HTTP GET request (URL allowlist checked) |
| `lesstruct.http_post` | `lesstruct.http_post` | HTTP POST request (URL allowlist checked) |
| `lesstruct.db_query` | `lesstruct.db_query` | Execute SELECT query (table access checked) |
| `lesstruct.db_exec` | `lesstruct.db_exec` | Execute INSERT/UPDATE/DELETE (table access checked) |
| `lesstruct.log_info` | `lesstruct.log_info` | Log info message to host |
| `lesstruct.log_error` | `lesstruct.log_error` | Log error message to host |

The full reference lives in [Plugin Capabilities](plugin-capabilities.md).

### Host Function Import (Go/TinyGo)

Unlike hooks (which use `//export`), host functions use `//go:wasmimport`:

```go
//go:wasmimport lesstruct http_get
func httpGet(urlPtr, urlLen uint32, headersPtr, headersLen uint32) uint32

//go:wasmimport lesstruct log_info
func logInfo(msgPtr, msgLen uint32)
```

> **Note.** The Lesstruct SDK (`pkg/sdk/hostfunctions.go`) currently ships
> only the constant names for these host functions. It does **not** ship the
> `//go:wasmimport` declarations themselves. Plugin authors write their own
> bindings, or use the `references/host-function-imports.go.txt` block
> bundled with the `lesstruct-plugin-development` skill.

## Hook System

### Available Hooks

The host invokes five hooks today:

| Hook | WASM Export Name | Description |
|------|------------------|-------------|
| BeforeSaveContent | `hook_before_save` | Called before content is saved (create, update, or admin system-fields update) |
| AfterCreateContent | `hook_after_create` | Called after content is created |
| AfterPublishContent | `hook_after_publish` | Called after content is published |
| BeforeDeleteContent | `hook_before_delete` | Called before content is deleted (admin or owner path) |
| AfterUnpublishContent | `hook_after_unpublish` | Called after content leaves the published state (published → draft/archived/other, via unpublish or update) |

One additional hook is defined in the host registry but is **not currently invoked** by any production code path. If your plugin exports only this one, the plugin will load successfully but the hook will never fire:

| Hook | WASM Export Name | Status |
|------|------------------|--------|
| OnPluginLoaded | `hook_on_plugin_loaded` | Defined, not invoked |

Do not rely on `hook_on_plugin_loaded` for production
behaviour. Use one of the five invoked hooks instead.

### Failure Mode

When a hook returns an error, the request fails. The content service maps
the error to a 500 response and the content is not saved (for `before_save`
and `before_delete`) or the error is logged (for `after_create` /
`after_publish` / `after_unpublish`, whose results are not stored). There is
no automatic rollback of prior hooks in a chain.

## System Fields

System fields are special custom field values managed by plugins. They are defined in the post type TOML schema with the `system = true` flag and stored alongside regular custom fields in the `customFields` JSON map.

### Hook Data Format

When `before_save`, `before_delete`, or `after_create` hooks execute, the host sends a JSON object with eight fields:

```json
{
  "contentId": 0,
  "userId": 42,
  "title": "My Product",
  "content": "...",
  "tags": ["featured", "sale"],
  "status": "draft",
  "postType": "product",
  "customFields": {
    "price": 29.99,
    "internal_sku": "SKU-001",
    "sync_status": "synced"
  }
}
```

Field notes:

- `contentId` is `0` on create, the existing content's ID on update, delete, or system-fields update.
- `userId` is the authenticated user performing the action on create/update; on delete and system-fields updates it is the content **author** (`existing.UserID`), not the acting admin.
- `status` is one of `draft`, `published`, `archived`, or a custom value.
- `postType` is `post`, `page`, or a custom type.
- `customFields` contains both regular custom fields and system fields.

### Deleting Content

`before_delete` fires after authorization but before the row is removed, with
the full payload — including plugin-managed system field values, which are
unrecoverable once the row is gone. The hook's **result is discarded** (a
deletion has nothing to write back); only the error matters: returning an
error aborts the delete, exactly like `before_save`. Use it to decrement
counters, recompute aggregates, or clean up cross-references.

### Unpublishing Content

`after_unpublish` fires after the row is persisted whenever content **leaves
the published state** — via the unpublish endpoint (`POST
/api/v1/content/{id}/unpublish`) or a status change through the Update
endpoint (published → draft, archived, or any other status). It is the mirror
of `after_publish` (which fires when content enters the published state) and
is notification-style: the result is discarded and an error only logs.
Unpublishing an already-draft item is a no-op and fires nothing.

### Reading System Fields

In a `before_save` hook, read system field values from `customFields` in the JSON input:

```go
//export hook_before_save
func hookBeforeSave(offset uint32, length uint32) uint32 {
    input := unsafe.Slice((*byte)(unsafe.Pointer(uintptr(offset))), length)

    var data map[string]any
    json.Unmarshal(input, &data)

    if cf, ok := data["customFields"].(map[string]any); ok {
        if sku, ok := cf["internal_sku"].(string); ok {
            // Read existing system field value: "SKU-001"
            _ = sku
        }
    }

    // Return the (possibly modified) data
    modified, _ := json.Marshal(data)
    copy(resultBuf[:], modified)
    return uint32(uintptr(unsafe.Pointer(&resultBuf[0])))
}
```

### Writing System Fields

A plugin can set or modify system field values in `customFields`. The host validates plugin-set system field values against their schema definition (type, required, options, min/max). Validation runs in the content service **after** the hook returns — the hook itself does not see validation errors.

> If the plugin writes an invalid system field value, the API call fails with a 500 and the content is not saved. The hook does not receive the validation error; the error is mapped to the API caller.

```go
//export hook_before_save
func hookBeforeSave(offset uint32, length uint32) uint32 {
    input := unsafe.Slice((*byte)(unsafe.Pointer(uintptr(offset))), length)

    var data map[string]any
    json.Unmarshal(input, &data)

    cf, ok := data["customFields"].(map[string]any)
    if !ok {
        cf = make(map[string]any)
        data["customFields"] = cf
    }

    cf["internal_sku"] = "SKU-002"
    cf["sync_status"] = "pending"

    modified, _ := json.Marshal(data)
    copy(resultBuf[:], modified)
    return uint32(uintptr(unsafe.Pointer(&resultBuf[0])))
}
```

### What the Host Reads Back from the Result

The host reads back the `title` and `customFields` keys from the hook's
result. Other keys (`content`, `tags`, `status`, `postType`, `userId`,
`contentId`, etc.) are ignored, so a plugin that needs to influence the
saved item must write `title` and/or `customFields` and return a JSON
object containing them. A missing `title` key leaves the request title
unchanged; a present `title` replaces it and is re-validated exactly like
a user-submitted title (required, at most 200 runes, no HTML) — an
invalid hook-set title aborts the save with an error. The create slug is
derived from the request title before the hook runs, so a hook-modified
title does not regenerate an auto-generated slug.

### Title Transformation Example

```go
//export hook_before_save
func hookBeforeSave(offset uint32, length uint32) uint32 {
    input := unsafe.Slice((*byte)(unsafe.Pointer(uintptr(offset))), length)

    var data map[string]any
    json.Unmarshal(input, &data)

    if title, ok := data["title"].(string); ok {
        data["title"] = strings.ToUpper(title)
    }

    modified, _ := json.Marshal(data)
    copy(resultBuf[:], modified)
    return uint32(uintptr(unsafe.Pointer(&resultBuf[0])))
}
```

### Important Notes

- System field values are only preserved when set through `before_save` hooks. User-submitted system field values are stripped for security.
- `after_create` and `after_publish` hooks can read but should not write system fields — their results are not stored (notification-style hooks).
- If no plugin handles a `before_save` hook, system fields are stripped as usual and content creation proceeds normally.
- The admin system-fields endpoints (`PUT /api/admin/content/{id}/system-fields` and the agent mirror `PUT /api/v1/content/{id}/system-fields`) also fire `before_save`, with the merged content payload (`contentId` and the author's `userId`). The hook may adjust **system fields only** on this path — changes to regular custom fields in the result are ignored, keeping the endpoint's system-fields-only contract. A hook error aborts the update, and plugin-set system field values are validated exactly as on create/update.

## Memory Protocol

### Hook Functions vs Host Functions

- **Hooks** use `//export` — the plugin exports them, the host calls them. Data flows via `(offset, length) -> resultOffset` at offset `65536` (64KB).
- **Host functions** use `//go:wasmimport` — the host exports them, the plugin calls them. The plugin manages offsets. The host writes results to a fixed offset of `4096`. See [Plugin Capabilities](plugin-capabilities.md).

### Hook Function Signature

Every hook function must follow this signature:

```
(offset: uint32, length: uint32) -> resultOffset: uint32
```

### Data Flow

1. The host writes input data to WASM linear memory at offset `65536` (64KB).
2. The host calls the hook function with `(65536, dataLength)`.
3. The plugin reads input from `(offset, offset+length)`.
4. The plugin writes the result to WASM memory.
5. The plugin returns the offset where the result starts.
6. The host reads the result from the returned offset.

If the plugin returns `0` (or empty bytes), the host treats the result as
"no change" and uses the original input.

### Variable-Length Results

If the result length differs from the input length, export `__hook_result_len`:

```
(inputLen: uint32) -> resultLen: uint32
```

The export is **optional**. If it is missing, the host assumes the result
length equals the input length.

### Data Format

All data passed through hooks is JSON-encoded bytes (UTF-8).

### Required Exports

Every plugin `.wasm` file must export:

- `memory` — Linear memory (auto-exported by most compilers).
- One or more `hook_*` functions from the [Available Hooks](#available-hooks) table.
- Optional: `__hook_result_len` (only when result length differs from input length).

## Development vs Production Mode

- **Production** (default): Plugins are loaded once at startup. To reload, restart the server.
- **Development** (`DEV_MODE=true`): Plugins are hot-reloaded when `.wasm` files change via filesystem watcher.

> **`DEV_MODE` is shared with the admin SPA.** Toggling the same env var to
> enable plugin hot-reload also enables admin-panel HMR. If you want
> production plugin loading but dev admin HMR, set `DEV_MODE=false`; if you
> want plugin hot-reload, the admin panel will also be in dev mode.

The watcher is non-recursive: subdirectories of `plugins/` are not watched.
It debounces filesystem events by 150 ms and reloads only the affected
`.wasm` files. On reload, the host unregisters the plugin's old hooks and
re-runs discovery.

## Go / TinyGo Guide

### Prerequisites

- Go 1.20+
- [TinyGo](https://tinygo.org/getting-started/install/) 0.28+

### Project Setup

```go
// go.mod
module example.com/my-plugin

go 1.21
```

```go
package main

import "unsafe"

var resultBuf [4096]byte

//export hook_on_plugin_loaded
func hookOnPluginLoaded(offset uint32, length uint32) uint32 {
	input := unsafe.Slice((*byte)(unsafe.Pointer(uintptr(offset))), length)
	// Process input, write result to resultBuf
	return uint32(uintptr(unsafe.Pointer(&resultBuf[0])))
}

func main() {}
```

> **Note.** `hook_on_plugin_loaded` is **not currently invoked** by the host. Use `hook_before_save` or one of the other invoked hooks when authoring a plugin that needs to run.

### Build

```bash
tinygo build -o plugin.wasm -target=wasi main.go
```

### TinyGo Notes

- Use `-target=wasi` (not `wasm32-wasi`).
- Export functions with `//export function_name` directive (no space after `//`).
- `unsafe` package is needed for WASM memory operations.
- No standard library networking or file I/O in WASI sandbox.

## Rust Guide

### Prerequisites

- Rust 1.70+
- `wasm32-wasip1` target

### Install Target

```bash
rustup target add wasm32-wasip1
```

### Project Setup

```toml
# Cargo.toml
[package]
name = "lesstruct-plugin"
version = "0.1.0"
edition = "2021"

[lib]
crate-type = ["cdylib"]
```

```rust
// src/lib.rs
static mut RESULT_BUF: [u8; 4096] = [0; 4096];

#[no_mangle]
pub extern "C" fn hook_before_save(offset: u32, length: u32) -> u32 {
    let memory = unsafe {
        std::slice::from_raw_parts(offset as *const u8, length as usize)
    };
    // Process memory, write result to RESULT_BUF
    unsafe { RESULT_BUF.as_mut_ptr() as u32 }
}
```

### Build

```bash
cargo build --release --target wasm32-wasip1
# Output: target/wasm32-wasip1/release/lesstruct_plugin.wasm
```

> **No official Rust examples ship in the Lesstruct repo today.** The
> memory protocol described above applies directly. Validate your
> `.wasm` with `wasm-tools validate plugin.wasm` before deploying.

## C/C++ Guide

### Prerequisites

- Clang or GCC with WASI support
- [WASI SDK](https://github.com/WebAssembly/wasi-sdk) (recommended)

### Project Setup

```c
// plugin.c
#include <stdint.h>
#include <string.h>

static uint8_t result_buf[4096];

__attribute__((export_name("hook_before_save")))
uint32_t hook_before_save(uint32_t offset, uint32_t length) {
    uint8_t *input = (uint8_t *)offset;

    const char *response = "{\"customFields\":{\"price\":0}}";
    memcpy(result_buf, response, strlen(response));

    return (uint32_t)result_buf;
}
```

### Build

```bash
# With WASI SDK
/opt/wasi-sdk/bin/clang --sysroot=/opt/wasi-sdk/share/wasi-sysroot \
    -O2 -o plugin.wasm plugin.c

# With clang and WASI target
clang --target=wasm32-wasi -o plugin.wasm plugin.c
```

> **No official C/C++ examples ship in the Lesstruct repo today.** The
> memory protocol described above applies directly. Validate your
> `.wasm` with `wasm-tools validate plugin.wasm` before deploying.

## Testing Plugins

1. Compile the plugin to `.wasm`.
2. Copy the `.wasm` file to the `plugins/` directory.
3. Restart Lesstruct (or use `DEV_MODE=true` for hot-reload).
4. Observe behaviour in the application logs.

For a manual smoke test per hook, see the `references/plugin-checklist.md`
file bundled with the `lesstruct-plugin-development` skill.

If you observe `on_plugin_loaded` not firing at all, you have hit a hook that
is defined but not currently invoked. See the [Available Hooks](#available-hooks)
section above.

## Embedding the Plugin Host

Programs that import Lesstruct as a library can run the same WASM host
scoped to one tenant, without a `plugins/` directory, via
`pkg/pluginhost`:

```go
sys, err := pluginhost.NewSystem(
    ctx,
    pluginhost.RuntimeConfig{
        MaxMemoryBytes:   64 * 1024 * 1024,
        MaxExecutionTime: 5 * time.Second,
        CompilationCache: cache, // optional wazero cache shared across tenants
    },
    pluginhost.HostConfig{
        HTTPClient: httpClient, // nil = safe 10s-timeout default
        DB:         dbExecutor, // nil = no database functions exported
    },
    []pluginhost.PluginSource{
        {Name: "enrich", Wasm: wasmBytes, Manifest: manifest},
    },
    pluginhost.HookOptions{
        FailureMode: pluginhost.LogAndContinue, // never fail the save
        Priority:    pluginhost.DefaultPriority,
    },
)
```

- `PluginSource.Wasm` plus parsed `Manifest` come from storage; `Manifest`
  is `nil` for hooks-only guests. `FilePath` is empty for bytes-loaded
  plugins.
- `HookData`/`HookResult` carry the `before_save` JSON contract with the
  same tags the content service uses, so they cannot drift.
- `Execute(ctx, HookBeforeSave, payload)` runs the chain; `HasHook`,
  `Plugins`, and `Close` manage lifetime. One `System` is one tenant:
  create on first use, `Close` on eviction. Each plugin gets its own
  runtime (one host-module name per runtime), sharing only the optional
  `CompilationCache`.
- Limits are enforced: memory via `WithMemoryLimitPages`, time via
  `ExecuteFunc` timeout (`ErrResourceLimitsExceeded`), HTTP redirects
  re-checked per hop, SQL comments/multi-statements rejected with a
  1000-row cap, and hook calls serialized per plugin instance.
