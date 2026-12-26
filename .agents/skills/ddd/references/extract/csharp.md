# C# / .NET — extraction lens

Loaded when the project is C#/.NET (`*.csproj`, `*.sln`, `global.json`). Maps the neutral concepts of `extract.md` onto C# idioms. Where-to-look hints only — writing guidance lives in the `ddd` skill's C# stack file.

## Concept map

| Neutral concept | Where to look in C#/.NET | Notes / pitfalls |
|---|---|---|
| **Entry points** | `Program.cs` (minimal hosting, `app.MapGet/MapPost`); controllers (`[ApiController]`, `[Route]`, `[HttpPost]`); gRPC services (`*.proto` + `*Service : XBase`); `BackgroundService`/`IHostedService` workers; Hangfire/Quartz jobs | Minimal-API route mappings and controller attributes together give the delivery map — harvest both forms. |
| **Module boundaries** | Solution projects (`*.csproj` per project), folders/namespaces (`Orders.Domain`), vertical slices (`Features/PlaceOrder/`) | One-project-per-layer (Api/Application/Domain/Infrastructure) is an architecture hint, not context evidence. Vertical slices often *are* context-shaped — test with the language rule. |
| **Domain types** | Classes named for business nouns; `record` request/response types; EF Core entity classes; MediatR request/handler pairs (`PlaceOrderCommand`/`PlaceOrderHandler`) | MediatR handlers are operations-as-coded: the **command names** are a ready-made ubiquitous-language vein. EF entities are persistence shapes — check behaviour. |
| **Identity** | `Guid`/`long` `Id` properties; strongly-typed ID wrappers (`OrderId` class/struct, `record OrderId(Guid Value)`); `[Key]` attributes | Strongly-typed IDs are strong root evidence; bare `Guid Id` everywhere is weaker (anemic-leaning). |
| **Transaction boundaries** | `TransactionScope`, EF `SaveChanges`/`SaveChangesAsync` (implicit unit of work), explicit `BeginTransactionAsync` blocks, `DbContext` lifetime scope | One `SaveChanges` call usually = one as-coded consistency group. Handler bodies between load and save define the grouping. |
| **Validation / invariants** | Constructor/private-setter guards (`if (quantity <= 0) throw new …`); FluentValidation validators (`RuleFor(x => x.Quantity).GreaterThan(0)`); DataAnnotations (`[Required]`, `[Range]`); factory methods (`Order.Place(...)`) | FluentValidation rules at handlers = edge validation; guards inside the class = invariants as coded. Where each rule lives is the shape evidence. |
| **State machines** | Enums (`OrderStatus`), switch expressions on status, guarded transition methods (`Confirm()`, `Cancel(reason)`), `stateless` FSM libs | Transition methods on the class = rich signal; status checks scattered in handlers = anemic signal. |
| **Schema & migrations** | EF Core migrations (`Migrations/*.cs` + `ModelSnapshot`), `DbContext.OnModelCreating` fluent mappings, raw SQL scripts | EF migrations + fluent config (`HasColumnName`, `HasCheckConstraint`, indexes) are prime vocabulary/invariant evidence. Read the snapshot config, not just the Up() methods. |
| **Data access** | `DbContext`/`DbSet<T>` usage, repository-pattern classes if present (`IOrderRepository`), Dapper queries | Many .NET codebases use `DbContext` directly in handlers — record that shape honestly; don't infer repositories that don't exist. |
| **Events / side effects** | MediatR `INotification`/`IPublish` (`_mediator.Publish(...)`), `AddDomainEvent` collections on aggregates, EF `SaveChanges` interceptors, outbox tables, MassTransit consumers/producers | Mapper/interceptor wiring (which dispatches events on save) is the hidden-wiring trap — find where notifications actually fire. |
| **Integration points** | `HttpClient` typed clients (`IOrderApiClient`), Refit interfaces (`[Get(\"/orders/{id}\")]`), MassTransit endpoints, webhook controllers, SDK calls (Stripe etc.) | Refit/HttpClient interface signatures are published-language contracts — record verbatim. |
| **Configuration** | `appsettings.json`, `IOptions<T>`/`IConfiguration` reads, environment-specific appsettings | Options classes double as tunables inventories. |
| **Tests** | `*Tests.cs`, `[Fact]`/`[Theory]` method names (`PlaceOrder_WithZeroStock_Throws`), AutoFixture builders | xUnit test names are conventionally rule statements — an executable spec inventory. |
| **As-documented veins** | XML doc comments (`/// <summary>`) on public members, Swashbuckle OpenAPI annotations, README examples, EF comments (`HasComment`) | XML docs on domain classes are frequently the only written definitions. |

## Reading the model shape

- **Rich as-coded:** classes with private setters + encapsulated collections (`private readonly List<OrderLine> _lines`), static factories validating invariants, command methods appending to a domain-events list, `record` value objects with synthesized equality, repository interfaces in the domain with EF adapters in infrastructure.
- **Anemic as-coded:** `public class Order { public Guid Id {get; set;} … }` POCO bags (often EF entities doing double duty); MediatR handlers containing *all* logic (load entity → mutate properties → `SaveChanges`); validation only in FluentValidation at the handler edge. The handler-is-the-domain pattern is extremely common in MediatR codebases — name it as transaction scripts, not as aggregates.
- **Records caveat:** `record` = value semantics. A `record` used as an entity is value-equality as-coded — note it.

## Pitfalls for extraction

1. **EF entity = domain type fallacy.** The class the ORM maps is a persistence shape until behaviour proves otherwise. Check for invariant-enforcing methods before labeling anything "aggregate (explicit)".
2. **MediatR hides the flow.** Commands/handlers/notifications scatter one business operation across files — reconstruct per operation by following handler → publish → notification handlers. The command name is your thread.
3. **Where events fire.** `INotification` handlers invoked via publishing vs `SaveChanges` interceptors vs manual dispatch after save produce different consistency stories as coded — trace the actual dispatch point and record it.
4. **Generated code:** EF migrations designer files (`*.Designer.cs`, snapshot), NSwag/OpenAPI clients, gRPC stubs (`*.g.cs`) — read sources (fluent config, `.proto`, specs), not generated output.
