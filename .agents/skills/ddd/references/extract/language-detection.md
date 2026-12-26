# Language detection

Load this in Phase 0 (Frame). Goal: identify the **backend** language(s) from evidence — build files, manifests, and layout — never by assumption. Detection tells you which lens to load (`references/extract/<lang>.md`); if no lens matches, the generic lens (`_generic.md`) still works.

## Signal table

| Language | Primary signals (build/manifest) | Common source roots | Backend framework hints |
|---|---|---|---|
| **Go** | `go.mod`, `go.sum`, `go.work` | `cmd/`, `internal/`, `pkg/` | stdlib `net/http`, chi, gin, echo, fiber; gRPC (`*.proto`) |
| **TypeScript / JavaScript** | `package.json`, `tsconfig.json` (TS), lockfiles (`package-lock.json`, `pnpm-lock.yaml`, `yarn.lock`) | `src/` | Express, Fastify, NestJS, Next.js API routes |
| **Java** | `pom.xml`, `build.gradle(.kts)`, `settings.gradle` | `src/main/java/` | Spring Boot, Quarkus, Jakarta EE |
| **Python** | `pyproject.toml`, `requirements.txt`, `Pipfile`, `setup.py` | `src/`, app package dir | Django, FastAPI, Flask |
| **C# / .NET** | `*.csproj`, `*.sln`, `global.json` | project dirs per `.csproj` | ASP.NET Core, minimal APIs |
| **Rust** | `Cargo.toml`, `Cargo.lock` | `src/`, crate dirs | Axum, Actix, Rocket; tonic (gRPC) |
| **PHP** | `composer.json`, `artisan` (Laravel) | `app/`, `src/` | Laravel, Symfony, plain PHP |
| **C++ / C** | `CMakeLists.txt`, `meson.build`, `BUILD`/`WORKSPACE`/`MODULE.bazel`, `conanfile.*`, `vcpkg.json` | `src/`, `include/` | Drogon, oat++, Crow; plain sockets |

## Detection procedure

1. **Scan the repo root, then one level of workspace nesting** (monorepos: `services/`, `apps/`, `packages/`). Record every manifest found, with paths.
2. **Classify each manifest as backend, frontend, tooling, or unknown:**
   - *Backend*: server entry point (`main`), HTTP/gRPC/queue listeners, DB clients, deployable via Dockerfile/Procfile/service manifests.
   - *Frontend*: browser bundle (`index.html`, Vite/React/Vue/Angular config, CSS pipelines) with no server listener of its own.
   - *Tooling*: build scripts, generators, dev scripts with no service entry point.
3. **One backend language** → load its lens. Done.
4. **Multiple backends** (polyglot monorepo / microservices in different languages) → ask the user which backend(s) to extract from. Default recommendation: the behaviour-heaviest one (most rules/state machines), or the one owning the feature being built. Note the others in `extraction-notes.md` as unextracted scope.
5. **Backend + frontend only** → extract from the backend; treat the frontend as *as-documented* evidence (UI copy, form labels, client validation often encode business vocabulary and rules the backend assumes).
6. **No manifest found** → fall back to source-extension census (count files per extension, excluding `vendor/`, `node_modules/`, `.git/`, generated trees). If still ambiguous, ask the user. If no lens matches the detected stack at all → use `_generic.md` and record the language in the notes for a future lens.

## Evidence rules

- A `Dockerfile` naming a base image (`golang:`, `node:`, `eclipse-temurin`, `python:`, `rust:`, `php:`, `mcr.microsoft.com/dotnet/`) is a strong tiebreaker when manifests are nested or generated.
- Vendored/generated code (`vendor/`, `node_modules/`, `third_party/`, `target/`, `bin/`, `obj/`) never counts toward detection.
- Mixed-language single services exist (e.g. C++ core with a Python binding layer). The *realization* language is the one where the business logic lives — when in doubt, ask, or pick the language of the behaviour-heaviest module from the Phase 1 ranking.
- Record the detection result, the signals that produced it, and the lens loaded in `extraction-notes.md` (Phase 0 section).
