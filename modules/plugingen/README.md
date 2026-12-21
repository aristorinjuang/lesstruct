# plugingen

AI plugin generator: validated WASM plugin projects (`main.go` + `go.mod` + manifest sibling) from a natural-language brief, powered by an OpenAI-compatible API. Generated projects pass the file-contract gate plus Go parse and host-function policy, plus a generated-content scan; failures feed a bounded two-attempt repair loop over the original readable output before the project is refused.

- `domain/` — brief/project types, validation (slug grammar, allowlist, size caps, hook/capability vocab), envelope parser, orchestration service with the repair loop, validator.
- `infrastructure/` — OpenAI-compatible client + per-call grounded prompts (distilled SDK contract + hook payload example).
- `store/` — filesystem store under `plugins/src` with `project.json` manifests and stdlib zips.
- `api/` — browser handler: generate, revise, list, download, delete, status.
- `admin/` — admin-shell manifest (Plugin Generator + Plugins nav).

Revisions: `POST /api/v1/plugingen/projects/{name}/revise` with a `feedback` list applies the owner's changes to an installed project through the same validation gate and repair loop, installing the result as a new revision (the capability manifest sidecar is re-synthesized). The displaced tree is kept under `plugins/src/.revisions/<name>/<number>/` (the last 10 snapshots are kept; `List` skips dot entries). Only the assistant's undo restores one as a new revision; there is no HTTP restore endpoint. The manifest gains optional `revision` (starts at 1; older manifests read as 1), `revisedAt`, and `feedback` (the last request) fields, exposed on list/get projections.
