# Java — extraction lens

Loaded when the project is Java (`pom.xml`, `build.gradle(.kts)`, `src/main/java/`). Vernon's own territory. Maps the neutral concepts of `extract.md` onto Java idioms. Where-to-look hints only — writing guidance lives in the `ddd` skill's Java stack file.

## Concept map

| Neutral concept | Where to look in Java | Notes / pitfalls |
|---|---|---|
| **Entry points** | Spring `@RestController`/`@Controller` + `@GetMapping` etc.; JAX-RS `@Path` resources; `main` classes; `@Scheduled` jobs; `@KafkaListener`/`@RabbitListener`/`@JmsListener` consumers; CLI runners (`CommandLineRunner`) | Annotation scans give you the full delivery map without reading bodies — harvest first. |
| **Module boundaries** | Maven modules (`<modules>`), Gradle subprojects (`include(...)`), packages (`com.acme.orders`); Spring `@SpringBootApplication` scan roots | Package-per-feature is a hint only (language-first rule). One giant `com.acme` package with everything inside is a mud signal. |
| **Domain types** | Classes named for business nouns; JPA `@Entity` classes; DTO/record request-response types (`record XxxRequest(...)`) | JPA entities are persistence-coupled shapes by default — behaviour on them is evidence only if it enforces rules (see pitfalls). |
| **Identity** | `@Id` fields; `@GeneratedValue`; typed ID classes/value objects; `UUID`/`Long` key fields | A dedicated ID type (e.g. `OrderId` class/record) is strong root evidence; bare `Long` everywhere suggests anemic-as-coded. |
| **Transaction boundaries** | `@Transactional` annotations (class/method placement matters!), `TransactionTemplate`, `EntityManager` flush/commit points | `@Transactional` on the *controller* usually means transactions scripts in services — record the placement; it is prime shape evidence. |
| **Validation / invariants** | Bean Validation (`@NotNull`, `@Positive`, custom `@Constraint` validators); constructor/factory guards (`Objects.requireNonNull`, explicit `if … throw new IllegalStateException`); DB constraints | Edge-only Bean Validation ≠ model invariants. Custom validators with business messages are named rules — collect them. |
| **State machines** | Enums of statuses; `switch (status)` blocks; Spring State Machine configs; guarded transition methods (`confirm()`, `cancel(reason)`) | Transition methods *on the entity* are the rich signal; transition logic in services switching on status is the anemic one. |
| **Schema & migrations** | Flyway (`db/migration/V*.sql`), Liquibase (`changelog*.xml`/YAML), JPA `@Table`/`@Column` mappings, `schema.sql` | Flyway SQL is usually the cleanest vocabulary + CHECK/FK invariant evidence in Java shops. Read it early. |
| **Data access** | Spring Data `JpaRepository`/`CrudRepository` interfaces; MyBatis mapper XMLs (`*Mapper.xml`); JdbcTemplate repositories; `*Repository.java` by hand | MyBatis XML statement ids are often verbatim business operations. Repository method names (`findByCustomerIdAndStatus`) are vocabulary. |
| **Events / side effects** | `ApplicationEventPublisher.publishEvent`, `@EventListener`/`@TransactionalEventListener`, domain-event classes collected on aggregates, Kafka producers, outbox tables | `@TransactionalEventListener(AFTER_COMMIT)` vs plain `@EventListener` tells you the as-coded consistency story — record which. |
| **Integration points** | `@FeignClient` interfaces, `RestTemplate`/`WebClient` calls, gRPC stubs, JMS/Kafka producers, webhook controllers (no standard annotation — look for signature-verifying controllers) | Feign interface signatures are a published-language contract — record verbatim, including DTO field names. |
| **Configuration** | `application.yml`/`application.properties`, `@ConfigurationProperties` classes, profiles | `@ConfigurationProperties` field names + defaults often encode business tunables (limits, thresholds). |
| **Tests** | `src/test/java`, `*Test.java`, `@Test` method names, Testcontainers setups, fixtures/builders | Test method names in Java shops are conventionally descriptive ("shouldRejectOrderWhenStockIsZero") — an executable rule inventory. |
| **As-documented veins** | Javadoc on public APIs, OpenAPI/Springdoc annotations (`@Operation`, `@Schema`), README curl examples, DB comments in migrations | Springdoc `@Schema(description=…)` strings are frequently the only written business definitions. |

## Reading the model shape

- **Rich as-coded:** entities with private state, factory methods (`Order.place(...)`), command methods enforcing invariants and registering events (Vernon `AggregateRoot` base or equivalent), repositories as domain interfaces with infrastructure adapters.
- **Anemic as-coded:** JPA entities that are pure getter/setter bags (sometimes Lombok `@Data` — a near-certain smell marker); `@Service` classes containing all logic, loading entities, mutating via setters, calling `repository.save`; `@Transactional` smeared on controllers/services.
- **Mixed (common in real Java estates):** rich islands inside an anemic sea. Report per-context shape, not one global label.

## Pitfalls for extraction

1. **Lombok `@Data`/`@Getter/@Setter`** hides the bag-of-data shape — the annotations *are* the finding; don't be misled by the absence of visible getters.
2. **JPA relationships ≠ ownership.** `@OneToMany(cascade=ALL, orphanRemoval=true)` is decent ownership evidence; a plain `@ManyToOne` to a "root" of another area is a reference (possibly by object, violating identity-only rules *as coded* — record it, don't fix it in the model).
3. **Framework-generated proxies** (transactions, events, security) don't appear in code — `@Transactional`/`@EventListener` placement is how you infer them; state the inference and its confidence.
4. **`record` DTOs vs classes:** records at the edge are contracts; a `record` used as a domain entity would be value-semantics as-coded — note it rather than relabeling.
