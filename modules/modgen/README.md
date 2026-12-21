# modgen

AI module generator: validated Tier 1 Go module projects (`go.mod` + `module.go` + `README.md` plus domain/api/store/admin overlays) from a natural-language brief, powered by an OpenAI-compatible API. Generated projects pass the module-contract gate (slug grammar, file allowlist, Go parse, `kernel.Module` lifecycle shape, layer import policy, httpx envelope rule, migration hygiene) plus a generated-content scan; failures feed a bounded two-attempt repair loop over the original readable output before the project is refused. Staged projects are inert source under `modules-gen/`: Tier 1 modules link at compile time, so there is no runtime install — the download ships an `INSTALL.md` with the custom-edition wiring and rebuild steps.

- `domain/` — brief/project types, validation (slug grammar, file allowlist, size caps, surface vocabulary), envelope parser, orchestration service with the repair loop, validator.
- `infrastructure/` — OpenAI-compatible client + per-call grounded prompts (distilled module contract, host kernel pin).
- `store/` — filesystem store under `modules-gen/` with `project.json` manifests and stdlib zips.
- `api/` — browser handler: generate, revise, apply, unapply, list, download, delete.
- `admin/` — admin-shell manifest (Module Generator + Modules nav).

Revisions: `POST /api/v1/modgen/projects/{name}/revise` with a `feedback` list applies the owner's changes to a staged project through the same validation gate and repair loop, installing the result as a new revision. The displaced tree is kept under `modules-gen/.revisions/<name>/<number>/` (the last 10 snapshots are kept; `List` skips dot entries). Only the assistant's undo restores one as a new revision (there is no HTTP restore endpoint); revising a staged project never touches an applied checkout tree. The manifest gains optional `revision` (starts at 1; older manifests read as 1), `revisedAt`, and `feedback` (the last request) fields, exposed on list/get projections.
