# TypeScript — extraction lens

Loaded when the project is TypeScript/JavaScript (`package.json` + `tsconfig.json`, lockfiles, `src/`). Maps the neutral concepts of `extract.md` onto TS/JS idioms. Where-to-look hints only — writing guidance lives in the `ddd` skill's TypeScript stack file.

## Concept map

| Neutral concept | Where to look in TS/JS | Notes / pitfalls |
|---|---|---|
| **Entry points** | `src/index.ts`/`main.ts`/`server.ts`; framework wiring (Express `app.get/post`, Fastify routes, NestJS `@Controller`/`@Get`, Next.js `app/api/**/route.ts`); CLI bins (`bin` in package.json); cron/queue workers | NestJS decorators *are* the delivery map — harvest them before reading implementations. |
| **Module boundaries** | `src/` feature folders (`src/orders/`); NestJS modules (`*.module.ts`); monorepo workspaces (`pnpm-workspace.yaml`, `turbo.json`) | Folder ≈ feature is a hint only (language-first rule). A shared `shared/`/`common/` folder is usually a mud signal, not a context. |
| **Domain types** | Classes/interfaces named for business nouns; Zod schemas (`z.object({...})`); DTO classes with validation decorators; Prisma/Drizzle schema models | A Zod schema at the edge is an *input contract*, not the domain type — check what the domain code does with the parsed value. Prisma models are persistence shapes (see pitfalls). |
| **Identity** | `id: string` fields; branded types (`type OrderId = string & { __brand: 'OrderId' }`); `@db.Uuid`/`@id` in Prisma; `ObjectId` (Mongo) | Branded types are strong root-shaped evidence; bare `string` ids everywhere suggest an anemic-as-coded reading. |
| **Transaction boundaries** | Prisma `$transaction`, Drizzle `db.transaction`, TypeORM `Transaction` decorator/`manager.transaction`, explicit `BEGIN`/`COMMIT` | The callback scope as coded is the grouping evidence — whatever loads/saves inside is one as-coded consistency group. |
| **Validation / invariants** | Zod `.refine(...)`/`.superRefine`, class-validator decorators (`@IsPositive`, custom `@Matches`), constructor guards (`if (qty <= 0) throw`), `assert` helpers | Edge validation (Zod/decorators) ≠ invariants on the model. Record *where* each rule lives — that placement is the anemic/rich evidence. |
| **State machines** | String union types (`type OrderStatus = 'placed' \| 'confirmed'`); enums; `switch (status)` blocks; XState machines (`createMachine`) | Read the transition *guards*, not just the union members — allowed transitions are the finding. |
| **Schema & migrations** | Prisma `schema.prisma` + `prisma/migrations/**`; Drizzle schema files + migration SQL; TypeORM entities + migrations; raw `.sql` | Prisma/Drizzle schema comments (`///`) and `@@map`/`@map` names are vocabulary evidence. CHECK constraints in SQL are invariants. |
| **Data access** | Prisma client calls (`prisma.order.findUnique`), repositories abstractions if any, `*.repository.ts` | Legacy TS often has *no* repository layer — direct ORM calls in services/handlers. Record the actual shape; don't invent repositories. |
| **Events / side effects** | EventEmitter/EventBus `emit(...)`, dispatched domain events (`INotification` in MediatR-style setups), outbox tables, webhook processors, BullMQ/SQS job producers | Distinguish business-fact events from technical notifications (cache busting, analytics pings). Payload type names are vocabulary. |
| **Integration points** | `fetch`/axios calls to other services, gRPC stubs (`*.proto`), Kafka/NATS/RabbitMQ producers-consumers, Stripe/payment SDK calls, webhook route handlers | Method names on external DTOs and topic strings are published-language evidence — record verbatim. |
| **Configuration** | `process.env` reads, `@nestjs/config` schemas, `dotenv` templates (`.env.example`), `config/` modules | Config schemas (Zod env parsing) double as a tunables/rules inventory. |
| **Tests** | `*.test.ts`/`*.spec.ts` (Jest/Vitest), `describe/it` names, factories/fixtures | Test titles are executable-spec gold: "rejects order when stock is zero" is a rule statement. Read as as-documented. |
| **As-documented veins** | OpenAPI decorators (`@ApiProperty`), JSDoc/TSDoc comments, README API examples, GraphQL schemas (`*.graphql`) | GraphQL type/field names are frequently the richest ubiquitous-language vein in TS codebases. |

## Reading the model shape

- **Rich as-coded:** classes with `private` fields, validating static factories/constructor guards, command methods that mutate and throw domain errors; entities compared by id. Branded ID types.
- **Anemic as-coded:** plain interfaces/types mirroring DB rows; all rules in `*.service.ts` functions mutating those objects; setters everywhere or none (mutable object literals passed around); validation only via Zod/decorators at the edge.
- **ORM-shaped middle:** TypeORM entities with methods are *often* rich-ish but coupled to persistence decorators — record the coupling, don't launder it into "aggregate root" language.

## Pitfalls for extraction

1. **Prisma/Drizzle models are persistence shapes.** A `model Order` in `schema.prisma` mirroring a table is not automatically a domain type — check for behaviour before labeling.
2. **DTO/schema sprawl:** request DTO, response DTO, Zod schema, Prisma model, and domain class may all describe "Order" differently. Harvest the *differences* — they are hotspots (which shape carries the rules?).
3. **`any`/`unknown` holes:** untyped payloads at integration edges hide vocabulary. Note them as evidence gaps (lowers confidence), don't guess the shapes.
4. **Generated clients** (OpenAPI generators, tRPC routers, GraphQL codegen output) — read the schema/spec source, not the generated types.
