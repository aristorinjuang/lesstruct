# modules/media

Official Lesstruct module: the media library — uploads, listing, AI image
generation, and thumbnail variants.

## Layout (module template)

```
module.go            # kernel.Module + Migrator (single registry-facing file)
migrations/          # {sqlite,postgresql,mysql}/000001_media.{up,down}.sql (embed)
api/                 # browser handlers (legacy envelope) + mocks
api/agent/           # Bearer-realm handlers (UPPER_SNAKE envelope) + dto + mocks
domain/              # service, processor, image providers, thumbnail (3.2d)
store/               # single-source repository on kernel.Dialect (3.2c)
admin/               # admin-shell manifest (media library entry)
testutil/            # kernel fixture for module tests
```

## Handlers

Both auth realms are served from this module: `api.MediaHandler` (browser
JWT/CSRF, legacy `error:null` envelope) and `api/agent.MediaHandler`
(Bearer API key, UPPER_SNAKE envelope). Cursor pagination is shared via
`kernel/httpx`. Core mounts the handlers explicitly — the surface spans
three body-limit groups plus the dual-auth dispatch, which a single
`RouteProvider` call cannot express — through structural
`MediaBrowserHandler`/`MediaAgentHandler` interfaces in `routes.go`, so
routes stay module-agnostic and paths never drift.

## Provenance marks on generated images

AI Act Article 50 requires generated images to carry a machine-readable
mark. Finding (2026-12): the configured providers return PNG bytes
carrying no usable XMP packet (Gemini marks pixels invisibly instead),
and the old pipeline stripped what metadata there was — so nothing
reached the library at all. Two mechanisms now cover the mark:

- **Preservation, rebuilt allowlist-only.** A source packet (WebP
  chunk, PNG tEXt/iTXt/zTXt, JPEG APP1) is never kept whole: only its
  AI provenance nodes survive — an `iptc:DigitalSourceType` whose
  value is `trainedAlgorithmicMedia` (or a composite built with one)
  and whole C2PA-namespace elements — rebuilt into a fresh minimal
  packet. The field name alone proves nothing: current editors write
  `digitalCapture` packets carrying GPS and creator history on
  ordinary photos, and those are stripped whole like EXIF/ICC. The
  rebuilt packet rides every re-encode (ConvertToWebP, Resize
  thumbnails, crops) and the VP8X XMP feature bit is set so strict
  readers see it.
- **Stamping.** `GenerateFromBytes` (the generation path) stamps its
  own minimal `trainedAlgorithmicMedia` packet when conversion
  produced none, so generated images are marked regardless of what
  the provider embedded.

A C2PA manifest itself is deliberately not carried: it binds to the
original asset bytes, so after a transcode it would fail verification
rather than prove provenance — only its XMP references survive.

## Migrations

Each module versions independently in its own `schema_migrations_<module>`
table (see `internal/database/modules.go`), so modules install and upgrade
without touching the core sequence. Module migrations must stay idempotent
(`CREATE TABLE IF NOT EXISTS`): pre-module installs already carry tables
extracted from the core sequence.
