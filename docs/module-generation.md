# AI Module Generation

> **Scope.** This page is the how-to for generating modules: the admin panel
> flow, the CLI, and the MCP tools. Endpoint semantics live in
> [api-reference.md](api-reference.md); module internals (the kernel
> lifecycle, layers, seams) live in
> [module-development.md](module-development.md).

Describe a module in plain language; Lesstruct builds it, validates it, and
stages it as an inert source project. Generation grounds every module on the
distilled kernel contract, so the result already speaks the host's module
language.

Tier 1 modules link at compile time — there is no runtime install. A staged
project is inert source: copy the tree into a source checkout, wire a custom
edition, and rebuild. The download ships an `INSTALL.md` with the exact
steps.

## Requirements

- An AI key: `AI_MODGEN_API_KEY` (or the shared `AI_TEXT_GENERATION_API_KEY`
  fallback) plus model/base-URL settings — see
  [configuration.md](configuration.md). Without a key the admin sidebar hides
  the Module Generator entry and the `/api/v1/modgen/*` routes stay
  unmounted (`404`); with a key but no generation service the endpoints
  answer `503 generation_unavailable`.
- An **admin** account. Every module endpoint requires admin on
  both the browser panel and the API — a non-admin key or session gets
  `403`.
- `/api/health` reports `"moduleGeneration": true` when the feature is live.

## Generate in the admin panel

Open **Module Generator** (`/admin/module-generator`) and write a brief —
"forum threads with moderation" is plenty. Pick the kernel surfaces the
module should implement (`routes`, `public_routes`, `migrations`,
`posttypes`, `roles`, `themes`, `admin`) — or leave them empty and let the
model infer them from the brief. Generation runs in the background (server
budget derived from its token budget): the panel shows the current step — drafting,
validating, repairing, installing — and elapsed time, the page can be
left, and a header chip tracks the job until the result lands. Every
completed run returns its token usage (`data.usage`: prompt, completion,
and reasoning tokens summed over every model call) for metering; see
[configuration.md](configuration.md) for the reasoning-effort and
output-budget settings. Each model call gets its own time window derived
from its token budget (budget ÷ 100 tokens/second by default, minimum 60
seconds), so a doubled-budget retry is never starved by the time the first
attempt took; the job budget is the sum of those windows (13755 seconds by
default — seven rounds, because a malformed generation re-asks through
the repair path and each repair can re-ask once). Hosts embedding the
generator can replace the total with `WithGenerateTimeout`.

Every result passes the same gate the host trusts: the file contract
(`go.mod` + `module.go` + `README.md` plus the domain/api/store/admin
overlays), Go parse, the `kernel.Module` lifecycle shape (including the
`WithLogger` + `WithDB` adoption options), the layer import policy (no
`lesstruct/internal` anywhere, no transport or SQL inside `domain/`, every
`api/` handler through `kernel/httpx`, no `cgo`, `os/exec`, `unsafe`,
`syscall`, `plugin`, or `net/*` imports anywhere — `net/http` for handler
constants, `net/url` for link building, and `net/http/httptest` in api/store
`_test.go` files excepted (refused inside `domain/`, so handler tests live in
`api/`)), `go.mod` hygiene (no
`replace`, kernel required at the host version, no unreviewed third-party
dependencies), and migration hygiene (allowlisted statements only —
idempotent creates, no cross-module foreign keys, no data writes) — plus a
generated-content scan (no `javascript:` URLs, no `go:linkname`). Generated
modules root `Migrations()` at `migrations/`
(`fs.Sub(migrationsFS, "migrations")`), so the runner sees bare driver dirs;
the runner also accepts an unrooted `Migrations()` filesystem whose driver
dirs sit under `migrations/<driver>/`. Hosts that
run unreviewed modules in their own process can layer the opt-in hosted
policy on the same gate (`NewHostedPolicyValidator`): it forbids
host-environment imports (`os`, `reflect`, `go/*`, …) and disk/network calls
outside the `WithDB` handle (`net/http.Get`, `sql.Open`, `filepath.Walk`,
template `ParseFiles`, the chi `Profiler`, …). Only `_test.go` files are
exempt from the call blocks; `testutil/` keeps the testing-import exemption.
Dot imports of watched packages are refused, as are the chi `middleware`
package (it links `net/http/pprof`) and the test-dependency family outside
test scope — both go beyond Cloud's verbatim list and are called out in the
release notes when they change.

The hosted policy is a filter, not a sandbox. It does not restrict what the
handed `WithDB` handle can do (a privileged database role can read server
files or run commands through SQL), CPU or memory use, panics, exfiltration
through the module's own responses, or test-scope code executing on the
builder. The method-name fallback over-blocks: a module defining its own
`ParseFiles` or `ParseGlob` is refused with a template message — rename the
method. Treat generated modules as unreviewed until read. The gate
runs again when a staged project is applied, so only validated bytes reach
the checkout. A malformed model response is re-asked once; a failing
project goes back to the model with its findings (at most two repair
attempts); a still-failing project is refused and the panel toasts the
reason, e.g.
`Generation failed: api/ handlers must write through kernel/httpx`.
The repair prompt's size budget is counted in runes, not bytes, so
multibyte file contents consume it by character count.

A generated project auto-stages as **source** under `modules-gen/`. It is
inert until installed — download the `.zip` and follow the `INSTALL.md`
inside:

```bash
unzip forum.zip
cp -r forum <lesstruct-checkout>/modules/
# go.work: add `use ./modules/forum`
# Makefile SUBMODULES: append `modules/forum`
# internal/editions/custom/: append the module to core.Candidates
cd <lesstruct-checkout> && go test ./modules/forum/... && go build .
```

## List, download, apply, delete

`/admin/modules` lists every staged project with its surfaces, file count,
and applied marker. **Download** streams the `.zip` with the `INSTALL.md`
steps. **Delete** removes the project directory. The browser form only: a brief
without surfaces lets the model choose them, and surfaces it adds beyond
the brief surface as warnings in the validation report.

**Apply to checkout** (visible only when `/api/health` reports
`moduleApply: true` — see [configuration.md](configuration.md)) stages the
project into the server's source checkout and verifies it: the tree lands in
`modules/<name>/`, `go.work` and `SUBMODULES` gain the registration, the
machine-owned custom edition is regenerated from its `applied.json`
registry, and module tests plus the custom-binary build run. Applying
executes the generated module's code on the host (its tests run as the
server user with the server's network access) and then links it into the
custom binary: enable applies only on machines you operate, for modules
whose generated source you have read. Verification failures keep the
applied tree and toast the failing steps; refusals (dirty shared files,
already-applied modules) toast the reason. Either way, rebuild
`./cmd/lesstruct-custom` and deploy the binary yourself — the server can
never hot-link new code.

**Remove from checkout** (applied cards only, behind a confirm dialog)
reverses an apply: the registry entry and custom-edition wiring are
regenerated without the module, its `go.work`/`SUBMODULES` registrations
are dropped, the module tree is deleted, and the custom binary rebuilds to
verify. Tracked operator edits inside the tree refuse the removal (`409
tree_dirty` — commit or revert them first); the staged copy is untouched
and re-apply restores the module. Verification failures keep the removal and
report the build output. Deleting a staged copy whose module is still
applied warns that the applied tree survives in the checkout.

**Replace** an applied module by applying with `replace` confirmed: the
owned tree is overwritten with the staged files and the full verification
runs. Hand-placed trees (present without a registry entry) are never
overwritten — `409 module_applied` either way.

A hook-shaped brief with no surfaces ("uppercase titles on save") earns a
tier-guidance warning: a Tier 2 WASM plugin may fit better than a Tier 1
module — see [plugin-generation.md](plugin-generation.md).

## From the terminal

The same surface is available to agents and scripts via `lesstruct-cli
module` (admin API key):

```bash
lesstruct-cli module generate --description "Forum threads" --surfaces routes,migrations
lesstruct-cli module list
lesstruct-cli module download forum --output-dir /path/to/projects
lesstruct-cli module apply forum
lesstruct-cli module unapply forum --confirm
lesstruct-cli module delete forum
```

Generation failures print the first error finding; `--output json` emits the
raw payload including the full validation report and file map. See
[cli.md](cli.md) for flags and exit codes.

## From MCP

Six tools, all admin only: `module_generate` (returns name, rationale,
validation, surfaces, and file paths — contents stay out of the payload so
hosts do not truncate them), `module_revise` (applies owner feedback to an
installed project as a new revision via
`POST /api/v1/modgen/projects/{name}/revise`), `module_projects`, `module_apply` (minutes-long;
needs an apply-enabled server — stages the project and reports
verification), `module_unapply` (requires `confirm: true`), and
`module_delete` (requires `confirm: true`). Gate failures surface the first
error finding as the tool error. The generate tool polls the asynchronous
job until it ends, so a tool call lasts minutes — past some hosts'
per-turn limits (see [mcp.md](mcp.md)). Download stays out — downloads
are binary.
See [mcp.md](mcp.md) for the tool catalog.

## Troubleshooting

- `503 generation_unavailable` — the surface is mounted but generation has
  no AI key configured; check [configuration.md](configuration.md). (With
  no key at all the routes stay unmounted and answer `404`.)
- `429 generation_busy` — two generations already running server-wide
  (waiting requests only); wait and retry. Asynchronous requests queue
  instead: `429 generation_queue_full` when 8 jobs already wait, and a
  job that waits the full budget fails with `503 generation_timeout`.
- `409 module_exists` — a project with the same name is already staged;
  delete it (or pick another brief) to regenerate.
- `500 generation_failed` — the gate still failed after two repairs (a
  malformed model response is re-asked once before that); the response
  `details` (CLI `--output json`, MCP error text) carry the final
  findings.
- `422 revise_too_large` — a revision refuses before any model call when
  a previous file exceeds 16,000 runes or the previous files exceed
  about 200,000 runes in total (feedback and prompt framing included), because the prompt could
  not carry them whole; generate a new module instead.
- `500 output_budget_exhausted` — the model used its whole output budget
  on reasoning and returned no content (the server already retried once
  at twice the `AI_MODGEN_MAX_COMPLETION_TOKENS` budget — 65536 by
  default). Set `AI_MODGEN_REASONING_EFFORT=minimal` (default `low`),
  raise the token budget when the provider allows it, or switch models.
  The failed run's token usage rides in `error.details.usage`. If the
  provider instead answers 400 naming `reasoning_effort` or
  `max_completion_tokens`, set `AI_MODGEN_REASONING_EFFORT=off` (or lower
  the token budget) — some providers reject fields they do not support.
- `504 generation_timeout` — a model call exceeded its time window
  (derived from its token budget) and was abandoned without a retry; the
  run's token usage rides in `error.details.usage`. Lower
  `AI_MODGEN_MAX_COMPLETION_TOKENS` when the provider allows less, or
  switch to a faster model. (A job that waits a full budget for a free
  slot also answers `generation_timeout`, with `503`.)
- `400 invalid_surfaces` — a surface is outside the known vocabulary
  (`routes`, `public_routes`, `migrations`, `posttypes`, `roles`,
  `themes`, `admin`).
- `503 apply_unavailable` — applies are not enabled (`MODULE_APPLY_ENABLED`)
  or the host cannot honor them (no Go toolchain, no source checkout).
- `503 apply_not_checkout` — the server does not run from a source checkout
  (binary deployments can never apply).
- `409 module_applied` — the module is already in the checkout's modules
  tree. Apply with `replace` confirmed to overwrite a registry-owned tree;
  hand-placed trees are never overwritten.
- `404 module_not_applied` — unapply for a module the checkout registry
  does not hold.
- `400 confirmation_required` — unapply (or any destructive call) without
  its explicit confirmation.
- `409 tree_dirty` — shared registry files carry uncommitted operator
  changes (or a machine-owned path holds hand-written files).
- `500 apply_failed` — a write or unexpected failure mid-apply; the tree was
  rolled back and the error text says which step failed. (Verification
  failures are *not* this: they answer `200` with `verified: false` and
  keep the applied tree.)
- `403` — non-admin account or key; module endpoints require admin.

## See also

- [api-reference.md](api-reference.md) — the `/api/v1/modgen` contract.
- [cli.md](cli.md) — the `module` command group.
- [mcp.md](mcp.md) — the `module_*` tools.
- [module-development.md](module-development.md) — writing and wiring
  modules by hand.
