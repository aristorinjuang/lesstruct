# Python — extraction lens

Loaded when the project is Python (`pyproject.toml`, `requirements.txt`, `Pipfile`, `setup.py`). Maps the neutral concepts of `extract.md` onto Python idioms. Where-to-look hints only — writing guidance lives in the `ddd` skill's Python stack file.

## Concept map

| Neutral concept | Where to look in Python | Notes / pitfalls |
|---|---|---|
| **Entry points** | `if __name__ == "__main__"` blocks, `main()` functions; FastAPI/Flask/Django route decorators (`@app.get`, `@router.post`, `urlpatterns`); Celery tasks (`@app.task`); Click/Typer commands; consumer scripts | Framework route tables give you the delivery map fast — harvest decorators/`urlpatterns` before bodies. |
| **Module boundaries** | Package tree (`src/<pkg>/`); Django apps (`INSTALLED_APPS` entries); import seams | Django app ≈ feature is a hint only. A single-package Django project with `models.py`/`views.py` monoliths is a mud signal. |
| **Domain types** | Classes named for business nouns; `@dataclass`es; Pydantic `BaseModel`s; SQLAlchemy mapped classes; Django models | Pydantic models are usually *contracts* (edge), SQLAlchemy/Django models are *persistence shapes* — check for behaviour before labeling either "domain type". |
| **Identity** | `id` fields; `Mapped[int]`/`UUID` primary keys; `NewType`/typed wrappers for IDs; UUID fields | NewType-branded IDs are root evidence; bare `int` ids everywhere suggest anemic-as-coded. |
| **Transaction boundaries** | SQLAlchemy `session.begin()`/context-manager blocks; Django `transaction.atomic()`; explicit `conn.transaction()` | The `with session.begin():` block scope as coded is the grouping evidence. |
| **Validation / invariants** | Pydantic `field_validator`/`model_validator`, `__post_init__` guards in dataclasses, `assert`/explicit `raise ValueError("…")` in constructors & methods, Django model `clean()`/`CHECK` constraints, DB `CheckConstraint` | Error-message strings ("quantity must be positive") are named rules — collect them verbatim. Edge-only Pydantic validation ≠ invariants on the model. |
| **State machines** | `Enum`/`StrEnum` status types; `match`/`if-elif` chains on status; `django-autotransitions`/FSM libs; transition guard methods | Transition methods on the class = rich signal; status-switching in service functions = anemic signal. |
| **Schema & migrations** | Alembic (`alembic/versions/*.py`), Django migrations (`migrations/0001_*.py`), SQLAlchemy `create_all`/DDL | Migration files (especially Alembic `op.create_table` + constraints) are top vocabulary/invariant evidence. Read early. |
| **Data access** | SQLAlchemy repositories/`Select` queries, Django managers/querysets, raw SQL strings, `*_repository.py` | Query method names and raw SQL strings often encode operations verbatim. No repository layer is common — record the actual shape. |
| **Events / side effects** | Django signals (`@receiver(post_save)`), custom event buses/dispatchers, Celery `apply_async` calls, published messages, outbox rows | Signals are the classic hidden-side-effect trap: a `post_save` receiver *is* an event handler as coded — record the wiring explicitly. |
| **Integration points** | `httpx`/`requests` calls, SDK clients (boto3, stripe), Kafka/producer libs, webhook views (signature checks), gRPC stubs (`*_pb2.py` generated — read `.proto`) | URL paths, topic strings, and external payload keys are published-language evidence. |
| **Configuration** | `os.environ` reads, `pydantic-settings` classes, Django `settings.py`, `.env.example` | Settings classes double as tunables inventories (limits/thresholds named in business terms). |
| **Tests** | `tests/` mirror packages, `test_*.py`, pytest function names (`test_rejects_order_when_stock_is_zero`), fixtures/factories | Pytest names are executable rule statements — frequently the crispest as-documented evidence in Python codebases. |
| **As-documented veins** | Docstrings (module/class/function), FastAPI `description=`/`summary=` args, OpenAPI tags, README examples | Google/NumPy-style docstrings on domain modules are often the *only* written business definitions. |

## Reading the model shape

- **Rich as-coded:** `@dataclass(eq=False)` entities with `_private` state mutated only through methods; `__post_init__` invariant guards; classmethod factories; frozen dataclasses for value objects; `Protocol` repositories with infrastructure adapters.
- **Anemic as-coded:** SQLAlchemy/Django models as pure column bags (sometimes `@dataclass` with all-public fields, no methods); `services.py`/`utils.py` functions taking model instances and mutating attributes directly; validation only in Pydantic schemas at the edge or in `clean()` nobody calls.
- **Django special case:** Fat models (`save()` overridden with rules) are rich-ish but persistence-coupled; managers with queryset logic are data access, not domain behaviour. Record the coupling; don't launder it.

## Pitfalls for extraction

1. **Duck typing hides the model.** There may be no class at all — dicts flowing through functions with string keys (`order["status"] = "CONFIRMED"`). Extract from dict keys, status strings, and function names; confidence will be lower, and that's honest.
2. **Signals & monkey-patching** wire behaviour invisibly — grep for `@receiver`, `signals.py`, `post_save`/`pre_save` before concluding anything about side effects.
3. **Pydantic ≠ domain.** A richly-validated Pydantic schema at the edge plus a lawless dict inside is anemic-as-coded with a polite front door. Judge by where rules live at *mutation* time, not at parse time.
4. **`utils.py`/`helpers.py` dumping grounds** — business rules hiding in nominally-utility modules are common; grep them for business vocabulary and `raise` statements.
