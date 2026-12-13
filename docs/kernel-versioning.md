# Kernel versioning

The kernel (`kernel/`, Go module `github.com/aristorinjuang/lesstruct/kernel`) is versioned independently from the main module. Tags follow the subdirectory-module convention: `kernel/vX.Y.Z`.

## Semver rules

- **Major**: removing or changing the meaning of any exported symbol; adding a method to an exported interface (every implementer breaks); changing a capability contract or envelope shape.
- **Minor**: new exported symbols, new capabilities, new optional interface methods on structs (never on interfaces consumed by third parties).
- **Patch**: documentation, internal refactors, test changes.

The interface-method trap is the reason this file exists: Go interfaces are
implemented structurally, so **adding a method to `kernel.Module`-style
interfaces is a breaking change**. Prefer new narrow interfaces over
widening existing ones.

## Stability classes

- **Contracts** (`Module`, `Kernel`, capability/provider interfaces, `Principal`, registry semantics, `Prune`): strict semver. Errors are values — new sentinel errors are minor; changing an existing error's meaning is major.
- **Published-language libraries** (`httpx`, `jobs`, `content`, `customfield`, `database` Driver/Dialect, `storage`, `seo`, `sanitize`, `tiptap`, `i18n`, `posttype`, `capability`, `conformance`): semver with deprecation notices. Behavior-preserving additions are minor.
- **Minimalism rule**: nothing enters the kernel without a module needing it. Dead contracts are removed before a major tag (as in v1.0.0: the event bus and four unused provider interfaces), never deprecated in place.

## Deprecation flow

1. Mark deprecated in a minor release with a `Deprecated:` doc comment naming the replacement.
2. Remove no earlier than the next major release.
3. The main module and all first-party modules migrate off deprecated symbols before the major tag.

## Module contract

The generated-module contract is what Lesstruct Cloud's builder compiles
against: the modgen validator rules and rule codes, the file allowlist, the
`New`/`WithLogger`/`WithDB` constructor convention, and the `pkg/modulehost`
migration table naming. Its pins live in
`modules/modgen/domain/contract_test.go` (golden rule-code list, exported
names, constructor names, reserved names) plus the `pkg/modulehost` table
tests — the diff of those files between tags is the contract diff, no
hand-kept change log.

- Additive changes (a new rule, a new reserved name) ship in any minor and
  are listed under a `Module contract` release-notes heading, because a new
  rule can refuse modules generated earlier.
- Changes that alter or remove an existing part never ship in a patch
  release. Give two weeks' heads-up before the minor that carries one: open
  a tracking issue or PR labelled `module-contract` at least 14 days before
  the release and link it from the notes; the `Module-Contract:` footer lands
  when the change is proposed, the behavior when the minor ships. An urgent
  fix that cannot wait still ships as a minor (never a patch) with the footer
  and the heading.
- Every contract change, additive included, carries a `Module-Contract:`
  footer on one physical line (see `AGENTS.md` under Git);
  `git log --grep='^Module-Contract:'` finds them. The `Module contract`
  heading is written by hand into the GitHub release notes at release time —
  `release.yml` publishes assets only, so the heading is authored, not
  generated. Removing an exported symbol still follows the Semver rules
  above (major with deprecation); the footer process governs rule changes,
  which never remove exported symbols.
- The default validator never changes behavior without the pins changing
  first: a new rule fails `TestContractRuleCodes` until it is listed. The
  patch refusal above applies once pins exist in the previous tag; the
  release that debuts the pins (v1.9.0) is exempt by construction. The
  release walkthrough in [module development](module-development.md#releasing-first-party)
  runs the contract-diff commands as part of `make release`.

## Tag scheme

- The root module tags separately (`vX.Y.Z` at the repo root). The kernel
  (`kernel/vX.Y.Z`) and every first-party module (`modules/<name>/vX.Y.Z`)
  ship exactly one tag per release, **aligned with the root tag** — all tags
  land on the same commit (`v1.0.0` + `kernel/v1.0.0` landed together, and so
  does every release since).
- Every `go.mod` requires its Lesstruct siblings at the release tag, and no
  published `go.mod` carries a filesystem `replace` (the proxy rejects such
  modules, which is what broke `go install …@latest` before `v1.1.1`). Local
  checkouts resolve siblings through the committed `go.work` workspace
  instead — see [module development](module-development.md#releasing-first-party)
  and `make release`.

## Admin API versioning

`GET /api/admin/extensions` serves the versioned manifest aggregation
(`ExtensionsVersion`, currently 1):

- Bump the version **only on a breaking shape change** (renamed/removed
  fields, changed types). A future shell must not render unknown majors.
- Additive JSON fields never bump — decoders ignore unknown fields.
- Empty collections serialize as `[]`, never null; the golden JSON test in
  the adminpanel module pins the exact wire shape.
- Module authors validate manifests with
  `AdminExtensionManifest.Validate()` and prove the provider contract with
  the `kernel/conformance` fixture (`CheckAdminExtension` for testify
  harnesses, `ValidateAdminExtension` in error form otherwise).
