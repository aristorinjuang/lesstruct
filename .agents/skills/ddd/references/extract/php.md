# PHP — extraction lens

Loaded when the project is PHP (`composer.json`; Laravel `artisan`, Symfony `bin/console`). Maps the neutral concepts of `extract.md` onto PHP idioms. Where-to-look hints only — writing guidance lives in the `ddd` skill's PHP stack file.

## Concept map

| Neutral concept | Where to look in PHP | Notes / pitfalls |
|---|---|---|
| **Entry points** | Laravel `routes/api.php`/`web.php` + `app/Http/Controllers/`; Symfony controllers (`#[Route]` attributes) + `config/routes*`; plain-PHP `public/*.php` scripts; console commands (`artisan` list, Symfony `#[AsCommand]`, `app/Console/Commands/`); queue job classes (`app/Jobs/`) | Route files are the delivery map — harvest all of them first, including `Route::resource` expansions. |
| **Module boundaries** | Laravel: `app/` subfolders, packages in `composer.json`; Symfony: bundles/`src/` namespaces; monorepo `packages/` | Laravel's default `app/Models|Http|Services` split is a *technical* layering, rarely a context boundary — language-first rule applies with force. |
| **Domain types** | Classes named for business nouns anywhere under `app/`/`src/`; Eloquent models (`app/Models/*.php` extends `Model`); Doctrine entities (`#[ORM\Entity]`) | Eloquent/Doctrine classes are persistence shapes until behaviour proves otherwise (see pitfalls). FormRequest DTOs are edge contracts. |
| **Identity** | `$primaryKey` / `#[ORM\Id]` fields; `route model binding` params; UUID traits (`HasUuids`); strong-ID value classes if any | Bare auto-increment/`uuid` keys are the norm — weaker root evidence; dedicated ID classes are rare and strong. |
| **Transaction boundaries** | `DB::transaction(function () { … })` (Laravel), Doctrine `EntityManager->wrapInTransaction`, explicit `beginTransaction/commit` | Closure scope as coded = grouping evidence. Eloquent's implicit per-save transactions group *nothing* — a lone `->save()` is not a consistency boundary. |
| **Validation / invariants** | Laravel FormRequest `rules()` arrays, `$request->validate([...])`, `Validator::make`; model `booted()`/`saving` hooks; Doctrine lifecycle callbacks; constructor guards + `throw new DomainException`/custom exceptions | FormRequest rules = edge validation (record placement). Custom exception *classes* with business names (`InsufficientStockException`) are named rules — collect them. |
| **State machines** | Status string constants/columns; `match ($status)` blocks; transition methods on models; spatie/laravel-model-states state classes (`app/States/`) | spatie state classes (`OrderState` hierarchy with `transitionTo` rules) are explicit state-machine evidence — read the transition definitions. Bare status strings switched in controllers = anemic signal. |
| **Schema & migrations** | Laravel migrations (`database/migrations/*.php` — `Schema::create` with column names/types), Doctrine migrations (`migrations/Version*.php`), raw SQL dumps | Laravel migration column definitions (names, enums, defaults, indexes, foreign keys) are prime vocabulary/invariant evidence — read before the models. |
| **Data access** | Eloquent queries (`Order::where(…)->…`), repositories if any (`app/Repositories/`), Doctrine `EntityRepository` methods, query-builder chains, scopes (`scopeActive`) | Scope and repository method names (`ordersForCustomer`, `activeOrders`) are vocabulary. Direct Eloquent everywhere = no repository layer — record honestly. |
| **Events / side effects** | Laravel events/listeners (`app/Events`, `app/Listeners`, `Event::listen`), model observers (`app/Observers/`, `#[ObservedBy]`), Doctrine event listeners/subscribers, queued jobs dispatched after mutation | Observers are the classic hidden side-effect: `OrderObserver::saved` doing real work *is* an event handler as coded — trace every observer. |
| **Integration points** | `Http::` facade calls (Laravel), Guzzle clients, SDK wrappers, webhook controllers (signature checks), queue/topic publishes, `notify`/notification classes | `Http::baseUrl(…)->post('/orders', …)` paths + payload keys are published-language evidence, verbatim. |
| **Configuration** | `config/*.php` files (Laravel), `.env.example`, Symfony `config/packages/*.yaml`, `env()` reads | `config/*.php` return arrays often name business tunables in keys/defaults. |
| **Tests** | `tests/` (PHPUnit/Pest), `*Test.php`, test method names (`test_rejects_order_when_stock_is_zero`), factories (`database/factories/`) | Pest/PHPUnit names are executable rule statements; factory definitions reveal assumed invariants (what a "valid" object looks like). |
| **As-documented veins** | PHPDoc blocks on classes/methods, OpenAPI attributes (L5-Swagger/`#[OA\…]`), README API examples, migration `->comment()` strings | PHPDoc on models/observers is often the only written definition of lifecycle behaviour. |

## Reading the model shape

- **Rich as-coded:** behaviour methods on the model/domain class (`$order->place($items)`, `->confirm()`) that guard and mutate, throwing named domain exceptions; private/protected state with accessors (Symfony/Doctrine style); spatie state classes enforcing transitions; domain services that *coordinate* model methods rather than replace them.
- **Anemic as-coded:** Eloquent/Doctrine models as pure column bags (often `protected $guarded = []` in Laravel — everything mass-assignable, nothing enforced); fat controllers and `*Service` classes doing all logic with `$model->field = x; $model->save()`; validation only in FormRequests; business side effects **hidden in observers/hooks** (record them — they're usually where the real "model" lives in legacy Laravel).
- **The Laravel special case:** the *observer + FormRequest + controller* trio often *is* the as-coded model, spread across three files. Reconstruct it as one picture, labeled honestly.

## Pitfalls for extraction

1. **Magic everywhere:** Eloquent magic getters/setters, dynamic scopes, and `__call` proxies mean the code you *see* is not the code that *runs*. Grep for `__get/__set/__call`, observers, global scopes, and boot methods before concluding any behaviour is absent.
2. **Mass assignment hides invariants:** `$guarded = []` + `$request->all()` flows mean validation (if any) is the only gate — trace where input becomes a model before crediting the model with rules.
3. **Generated/vendor code:** `vendor/` is off-limits for vocabulary; Laravel package internals likewise. Extract only from `app/`, `src/`, `routes/`, `database/`, `tests/`.
4. **Livewire/Inertia/display layers** (when present) encode rules in components — treat component validation as as-documented/as-coded delivery evidence, not domain behaviour, unless nothing else exists.
