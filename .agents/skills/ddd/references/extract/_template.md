# Lens template

Every file in `references/extract/` that is not `_generic.md`, `extract.md`, `language-detection.md`, or this template is a **language lens**: a lookup table from the neutral concepts of `extract.md` onto one language's idioms. A lens teaches the extractor *where to look* in that language — never how to write in it (that is `references/stacks/` in this skill).

## Shape (copy this structure exactly)

```markdown
# <Language> — extraction lens

Loaded when the project is <Language> (<detection signals>). Maps the neutral
concepts of extract.md onto <Language> idioms. Where-to-look hints only.

## Concept map

| Neutral concept (extract.md) | Where to look in <Language> | Notes / pitfalls |
|---|---|---|
| **Entry points** | ... | ... |
| **Module boundaries** | ... | ... |
| **Domain types** | ... | ... |
| **Identity** | ... | ... |
| **Transaction boundaries** | ... | ... |
| **Validation / invariants** | ... | ... |
| **State machines** | ... | ... |
| **Schema & migrations** | ... | ... |
| **Data access** | ... | ... |
| **Events / side effects** | ... | ... |
| **Integration points** | ... | ... |
| **Configuration** | ... | ... |
| **Tests** | ... | ... |
| **As-documented veins** | ... | ... |

## Reading the model shape

<How to tell rich vs anemic as-coded in this language: where behavior lives,
what a data bag looks like, what invariant enforcement looks like.>

## Pitfalls for extraction

<Language-specific traps: e.g. ORM entities that look like domain types but are
persistence shapes; generated code; framework magic that hides entry points.>
```

## Acceptance checklist

A lens is shippable only when **every** box checks:

- [ ] Header names the detection signals (same signals as `language-detection.md`).
- [ ] All 14 neutral concepts appear in the concept map — none omitted, none renamed.
- [ ] Every concept row gives a *concrete* where-to-look (a file pattern, annotation, keyword, or idiom) — never "look at the domain layer" generically.
- [ ] "Reading the model shape" distinguishes rich vs anemic **as coded in this language**.
- [ ] "Pitfalls" names at least two language/framework-specific extraction traps.
- [ ] No design advice: the file never tells the reader how code *should* be written, only where existing behaviour *is*. (Cross-reference the `ddd` skill's stack file for writing guidance instead of duplicating it.)
- [ ] Smoke-tested against a real (if small) codebase in the language, or explicitly labeled **best-effort — unvalidated** in the repo README's lens table.

## Naming

File name = lowercase language slug matching the repo-wide convention: `go.md`, `typescript.md`, `java.md`, `python.md`, `csharp.md`, `rust.md`, `php.md`, `cpp.md`. A new lens reuses the table above verbatim; only the cells change.
