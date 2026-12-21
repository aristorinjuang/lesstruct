# The Lesstruct Assistant

> **Audience.** Site owners and administrators using the admin panel.
> The assistant lives in the panel: a floating button on every page and
> a full page at `/assistant`. It only appears when a chat model is
> configured for the site and you are signed in as an administrator
> (see [configuration.md](configuration.md) for the `AI_ASSISTANT_*`
> settings).

You are talking to an AI: it can be wrong, and nothing changes without
your confirmation.

## Talking to the assistant

The dashboard shows a one-time **Meet the assistant** card until
you open the assistant for the first time or dismiss the card; its
**Open** button opens the panel.

Write what you want in plain language — "make the header smaller",
"write a welcome post", "set up my site". The assistant looks at your
site first (themes, content, comments) and answers in
plain text. A small expandable line under each reply ("Looked at 2
things") shows which lookups it ran.

From a comment's actions, **Reply with assistant** opens the panel
with that comment as context and the reply request already written;
sending it starts a turn that drafts the reply as a proposal, like
every other change.

On wide screens **Ctrl/⌘+K** opens the panel from any page (and
**Esc** closes it). On wide screens **Enter** sends and
**Shift+Enter** adds a line; on
phones the send button sends. While the assistant is working that
button becomes a stop button. Messages you start typing are kept per
conversation, even if you close the panel, and a message sent while
offline is queued on this device and sent when the connection
returns — including after you reopen the conversation or reload
the page.

## Proposals: nothing changes without your confirmation

When the assistant wants to change something — generate or activate a
theme, revise a generated theme, plugin, or module, generate a plugin
or module, create a draft, post a comment reply, moderate a comment,
update the site brief, create/change/delete a post type — it does
**not** do it. It shows a proposal card instead:

- a one-sentence summary of what will happen,
- the change set (`+` created, `~` changed, `−` removed),
- a preview (the theme preview, a draft's first lines, the comment
  being answered and the reply),
- how long it takes and whether it uses AI,
- for high-risk changes (a public comment reply, deleting a post type),
  a red line stating the consequence. A post type proposal lists every
  field with its type; a delete is refused while posts use the type.

The primary button is named after the action ("Create", "Activate",
"Post reply"). **Edit request** lets you ask for a change to the plan
instead of confirming it; **Dismiss** drops it. Confirming re-checks
that the site has not changed since the proposal was prepared — if it
has, the card turns amber ("Things changed since I suggested this")
and nothing runs. A theme that is live right now cannot be revised —
activate another theme first. Applied plugin and module cards link
to their Plugins and Modules pages for the build or apply step.

Long work (a theme generation, for example) runs in the background.
You can close the panel and come back later; the floating button
pulses while work runs and badges while a change waits for you.
Applied cards offer the next step as a one-click follow-up ("Activate"
on a generated theme), a link ("Open editor", "View site"), and
**Undo** when the change can be reversed. Every click is recorded
with who made it.

## The site brief

On a new site the assistant first asks what the site is about. Your
answer becomes the **site brief** — business, audience, tone, look,
must-haves, and things to avoid — stored once per site and editable
from the card at the top of your first conversation ("Edit" saves
directly; "Clear" asks you to tap it a second time to confirm).
When the assistant itself suggests a brief change in chat, that
suggestion is a proposal you confirm, like every other change.
The brief shapes every later suggestion so they fit your site.
(The greeting itself is written by the panel in every empty
brief-less thread, not stored by the server after the first
conversation.)

## For embedders: wiring and metering

A host that embeds Lesstruct composes the assistant from
`pkg/assistantwire` alone (`NewCatalog` over `assistantwire.Deps`, plus
`NewAssistantJobs`); see
[module-development.md](module-development.md#wiring-the-assistant-from-pkgassistantwire).
The jobs adapter attaches a usage recorder to every turn and apply
job's context and hands the job's total provider-reported token usage
to an optional `UsageSink` (`WithUsageSink`) when the job ends —
success and failure alike — so a host meters assistant work (including
generators an apply drives, which receive the job's context) from the
provider's count instead of an estimate. Core's own edition leaves the
sink unset.

## Reliability

Everything is stored on the server, so a conversation started in the
panel continues on the full page, after a refresh, and on another
device. Long threads open on the newest 200 messages; scrolling to
the top loads earlier pages. Archived conversations are hidden from the history by
default; turn on the **Archived** toggle in the history filter to
find them again and bring one back with **Unarchive**. If the
live stream drops, the panel reconnects on its own and resumes
where it left off; if that fails repeatedly it switches to
polling and keeps working. A banner at the top of the thread
summarises anything that finished while you were away. If you
close the panel while work is running, the panel asks once whether
it may send a browser notification when that work finishes in a
hidden tab; the **Notify me when work finishes** switch in the
panel turns those notices off.
