# Assistant

An admin-only conversational assistant for the blog edition: the owner
writes what they want in plain language, the assistant looks at the site,
and **proposes** changes. Nothing changes on the site until the owner
confirms — a confirm, a one-click follow-up, or an undo click is the only
way a change tool runs, and every run is recorded with who clicked.

## What it owns

- **Conversations** (`assistant_conversations`), **messages**
  (`assistant_messages`), **proposals** (`assistant_proposals`), the stored
  event stream (`assistant_events`), and the one-row **site brief**
  (`assistant_site_brief`) — module-owned tables, no foreign keys across
  module boundaries.
- **Turns**: one active turn per conversation, run as `assistant_turn`
  background jobs; read tools loop back to the model up to
  `ASSISTANT_MAX_READ_ROUNDS`, a change tool ends the turn as a proposal.
  Owner sends are deduped by `client_message_id` and refused past the
  daily token cap.
- **Proposals**: `proposed → applying → applied | failed`, plus `rejected`
  and `undone`. Confirm re-checks the plan fingerprint against present
  state (`409 stale_proposal` on mismatch). Applied proposals carry an
  undo payload and optional one-click follow-ups (activate a generated
  theme, undo, retry a failure).
- **Events**: stored per conversation with a monotonic `seq` (advanced
  transactionally on the conversation row). The SSE stream replays after
  `Last-Event-ID`/`?after=`, follows the in-memory hub live, heartbeats,
  and closes after 10 minutes; polling endpoints mirror it.
- `DeleteByUserID` removes a user's data. It implements
  `kernel.UserCleaner`: the users module's account deletion calls every
  registered cleaner after the account's own rows are gone, and the
  edition registers this service, so erasing an account erases the
  deleted owner's conversations too.

## Seams

The module never imports `lesstruct/internal` or sibling modules at
runtime; the blog edition adapts platform services to narrow ports:

| Port (tools) | Backed by |
|---|---|
| `SitePort` | the assistant repository (brief) + edition facts (active theme, post types) |
| `ThemePort` | `themegen` service + config activation + edition reloader (transactional activate) |
| `ContentPort` | the content service (drafts are never auto-published) |
| `CommentPort` | the comments service (assistant replies are approved so they are public) |
| `PostTypePort` | the posttypes-basic registry service + the edition content counter (only runtime-created types change; deletes refuse while content exists) |

Domain ports the service orchestrates: `Repository` (SQL store),
`TurnRunner` (the `agent` loop over a streaming `Model`), `Catalog` (the
`tools` registry), and `Publisher` (the API hub). Hosts can gate sends and
confirms with `WithHooks` (`AllowTurn`/`AllowConfirm`); Core leaves them
nil.

## Tools

Read: `site.summary`, `site.get_brief`, `theme.list`, `theme.get`,
`plugin.list`, `plugin.get`, `module.list`, `module.get`,
`content.search`, `content.get`, `comment.list`, `posttype.list`,
`posttype.get`.
Change: `site.update_brief` (low), `theme.generate` (medium),
`theme.activate` (low), `theme.revise` (medium), `plugin.generate`
(medium), `plugin.revise` (medium), `module.generate` (medium),
`module.revise` (medium), `content.create_draft` (low), `comment.reply`
(high), `comment.moderate` (medium), `posttype.create` (low),
`posttype.update` (medium), `posttype.delete` (high). Every change
tool splits into Plan/Fingerprint/Apply/Undo.

- The `*.revise` tools pin their fingerprint to the artifact's current
  revision (`theme:<name>:rev<n>` and siblings), install the revision
  through the owning generator, and undo by restoring the planned
  revision. A revised theme offers the Activate follow-up; plugin and
  module outcomes link to the Plugins/Modules pages because the
  assistant never builds or applies generated code.

- `theme.generate` planning refuses a theme name that already exists
  ("theme … already exists"), so a proposal never targets an installed
  theme; the fingerprint pins that exists/new marker.
- `theme.activate` validates the theme name at plan time and again at
  apply time, and its fingerprint pins the currently active theme, so
  a stale activation cannot run against a changed live theme.
- Undoing a generated theme while it is live answers
  `409 theme_active` ("Activate another theme first") instead of
  deleting the live theme.

## Configuration

Env-driven, like the other AI settings (see `docs/configuration.md`):
`AI_ASSISTANT_API_KEY`/`_BASE_URL`/`_MODEL`/`_REASONING_EFFORT`/
`_MAX_COMPLETION_TOKENS` fall back to the text-generation values;
`ASSISTANT_ENABLED`, `ASSISTANT_MAX_READ_ROUNDS`,
`ASSISTANT_MAX_CONTEXT_MESSAGES`, `ASSISTANT_DAILY_TOKENS`,
`ASSISTANT_MAX_CONVERSATIONS_PER_USER`, `ASSISTANT_SENDS_PER_MINUTE`.
With no resolving key the blog edition does not wire the module:
`/api/health` reports `"assistant": false` and the routes answer `404`.
Disable any time with `[modules] disabled = ["assistant"]`.

## Testing

- `testutil/scripted.go` — `ScriptedModel`, a queue of scripted streaming
  answers (chunked, failing, or blocking) recording every request.
- `testutil/fakemodel` — the same scripted answers behind an
  OpenAI-compatible HTTP server (`-scenario`, `-addr`) for live checks of
  the streaming client without a provider key.
- No real AI calls in tests: the model is always scripted or a local
  `httptest` server.
