# AI Theme Generation

> **Scope.** This page is the how-to for generating themes: the admin panel
> flow, the CLI, and the MCP tools. Endpoint semantics live in
> [api-reference.md](api-reference.md); theme internals (CSS tokens,
> template contract, static assets) live in
> [theme-development.md](theme-development.md).

Describe a theme in plain language; Lesstruct builds it, validates it, and
installs it. Generation grounds every theme on your edition's real sources,
so the result already speaks your site's design language.

## Requirements

- An AI key: `AI_THEMGEN_API_KEY` (or the shared `AI_TEXT_GENERATION_API_KEY`
  fallback) plus model/base-URL settings — see
  [configuration.md](configuration.md). Without a key the admin sidebar hides
  the Theme Generator entry and the generator answers
  `503 generation_unavailable`.
- An **admin** account. Since v1.5 every theme endpoint requires admin on
  both the browser panel and the API — a non-admin key or session gets
  `403`.
- `/api/health` reports `"themeGeneration": true` when the feature is live.

## Generate in the admin panel

Open **Theme Generator** (`/admin/theme-generator`) and write a brief —
"a dark editorial theme with serif headings" is plenty. Pick a style preset
or leave `auto`; tick **Generate page templates** to also generate
`templates/*.html` overrides (stylesheet-only is the default). Generation
runs in the background (server budget derived from its token budget):
the panel shows the current step — drafting, validating, repairing,
installing — and the elapsed time, and the page can be left; a chip in
the header tracks the job, the tab title counts it, and the result is
waiting when you return (it survives a reload too). Every completed run
returns its token usage (`data.usage`: prompt, completion, and reasoning
tokens summed over every model call) for metering; see
[configuration.md](configuration.md) for the reasoning-effort and
output-budget settings. Each model call gets its own time window derived
from its token budget (budget ÷ 100 tokens/second by default, minimum 60
seconds), so a doubled-budget retry is never starved by the time the first
attempt took; the job budget is the sum of those windows (5895 seconds by
default — three rounds: the generation and two repairs). Hosts embedding
the generator can replace the total with `WithGenerateTimeout`.

Every result passes the same gate the engine itself uses: file contract and
CSS parse always (including `css-style-close`, which rejects `</style` in
stylesheets), plus template parse and smoke renders of every page with
sample data when templates are present. Generated output additionally passes
a content scan — no `<script>` elements, inline event handlers (the scan
tokenizes markup as real HTML, so `<svg/onload=…>` counts), `javascript:`
URLs (entity-decoded, so `java&#115;cript:` counts), raw-text wrappers
(`xmp`/`noembed`/`noframes`/`noscript`/`plaintext`, whose contents browsers
parse as markup), or tag/attribute names assembled from template output;
no `root/` files either. Manual themes skip this scan. A failing theme goes
back to the model with its findings (at most two repair attempts); a
still-failing theme is refused and the panel toasts the reason, e.g.
`Generation failed: static/style.css has unbalanced braces`.

A generated theme auto-installs as **inactive**. Its card shows a snapshot
of the rendered homepage; download the `.zip` for a manual `THEME_DIR`
install, preview it, or activate it in place.

## Activate, deactivate, delete

`/admin/themes` lists every installed theme. **Activate** validates the
theme, writes `[theme] active`, and hot-applies it — no restart; a failed
reload reverts the config write. **Deactivate** falls back to the embedded
theme. The active theme and the live `THEME_DIR` target cannot be deleted
(the target lists as active instead). Resolution precedence: `THEME_DIR`
wins, then the activated theme, otherwise the embedded default.

## Preview and snapshots

**Preview** opens the installed theme on the real content site for your
browser only: a signed cookie (valid 15 minutes, `HttpOnly`) dispatches you
to a cached preview stack while visitors keep the active theme. Stop it from
the toolbar or wait it out; deleting the previewed theme stops it too.
Preview needs the production admin (same origin as the site); with the dev
server open `/` on the Go server instead.

**Snapshots** need no action: every theme card — and the just-generated
theme — frames a sandboxed snapshot of that theme's homepage, rendered
server-side with sample content at a fixed 1366×768 viewport, so the layout
matches an HD-class laptop at any card width. An unknown or broken theme
shows a placeholder instead of breaking the listing.

## From the terminal

The same surface is available to agents and scripts via `lesstruct-cli
theme` (admin API key):

```bash
lesstruct-cli theme generate --description "A dark editorial theme" --style dark
lesstruct-cli theme generate --description "Magazine layout" --template-overrides
lesstruct-cli theme list
lesstruct-cli theme download midnight-serif --output-dir /path/to/themes
lesstruct-cli theme activate midnight-serif
lesstruct-cli theme deactivate
lesstruct-cli theme delete paper-light
```

Generation failures print the first error finding; `--output json` emits the
raw payload including the full validation report and file map. See
[cli.md](cli.md) for flags and exit codes.

## From MCP

Six tools, all admin only: `theme_generate` (returns name, rationale,
validation, and file paths — contents stay out of the payload so hosts do
not truncate them), `theme_revise` (applies owner feedback to an installed
theme as a new revision via `POST /api/v1/themegen/themes/{name}/revise`),
`theme_list`, `theme_activate`, `theme_deactivate`, and
`theme_delete` (requires `confirm: true`). Gate failures surface the first
error finding as the tool error. The tools poll the asynchronous job
until it ends, so a tool call lasts minutes — past some hosts' per-turn
limits (see [mcp.md](mcp.md)). Preview and download stay out — preview is
a per-browser cookie, downloads are binary. See [mcp.md](mcp.md) for the
tool catalog.

## Troubleshooting

- `503 generation_unavailable` — no AI key configured; check
  [configuration.md](configuration.md).
- `429 generation_busy` — two generations already running server-wide
  (waiting requests only); wait and retry. Asynchronous requests queue
  instead: `429 generation_queue_full` when 8 jobs are already waiting,
  and a job that waits a full budget for a slot fails with
  `503 generation_timeout`.
- `404 not_found` from a status poll — the server restarted and the job
  record is gone; generate again.
- `500 generation_failed` — the gate still failed after two repairs; the
  response `details` (CLI `--output json`, MCP error text) carry the final
  findings.
- `422 revise_too_large` — a revision refuses before any model call when
  a previous file exceeds 16,000 runes or the previous files exceed
  about 200,000 runes in total (feedback and prompt framing included), because the prompt could
  not carry them whole; regenerate the theme instead.
- `500 output_budget_exhausted` — the model used its whole output budget
  on reasoning and returned no content (the server already retried once
  at twice the `AI_THEMGEN_MAX_COMPLETION_TOKENS` budget — 65536 by
  default). Set `AI_THEMGEN_REASONING_EFFORT=minimal` (default `low`),
  raise the token budget when the provider allows it, or switch models.
  The failed run's token usage rides in `error.details.usage`. If the
  provider instead answers 400 naming `reasoning_effort` or
  `max_completion_tokens`, set `AI_THEMGEN_REASONING_EFFORT=off` (or lower
  the token budget) — some providers reject fields they do not support.
- `504 generation_timeout` — a model call exceeded its time window
  (derived from its token budget) and was abandoned without a retry; the
  run's token usage rides in `error.details.usage`. Lower
  `AI_THEMGEN_MAX_COMPLETION_TOKENS` when the provider allows less, or
  switch to a faster model. (A job that waits a full budget for a free
  slot also answers `generation_timeout`, with `503`.)
- `403` — non-admin account or key; theme endpoints require admin.
- Snapshot frames show the login page — you are on the dev admin server
  (different origin); open the site on the Go server instead.

## See also

- [api-reference.md](api-reference.md) — the `/api/v1/themegen` contract.
- [cli.md](cli.md) — the `theme` command group.
- [mcp.md](mcp.md) — the `theme_*` tools.
- [theme-development.md](theme-development.md) — building and overriding
  themes by hand.
