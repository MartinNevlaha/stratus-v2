---
name: governance-db
description: "Query project ADRs and architecture documents via the stratus MCP `retrieve` tool. Use before making plan/review/gate decisions that depend on a recorded decision."
context: fork
---

# GovernanceDb Skill

Query project governance context through the stratus MCP `retrieve` tool.

Use this when your task depends on an architecture decision, a design standard, or a
quality criterion that may be documented outside the current file. Claude Code already
loads `.claude/rules/`, skills, agents and `CLAUDE.md` into the session, so they are not
in GovernanceDb; read them from the context you have. A rule scoped with `paths:` loads only
once a matching file is read, so when a rule you need is not in context, read it from
`.claude/rules/` directly.

## Goal

Find governing constraints before making a verdict.

Use GovernanceDb to avoid:
- Inventing standards that already exist
- Missing ADR constraints that change implementation choices
- Reviewing against generic best practices when project-specific rules exist

## What Is in GovernanceDb

Depending on project indexing, GovernanceDb includes:
- ADRs in `docs/decisions/`
- Architecture documents: `docs/architecture.md` and `docs/architecture/*.md`
- Templates in `.claude/templates/`
- `README.md`

## Usage

```text
retrieve(query="<topic>", corpus="governance")
```

## Query Patterns

Prefer concrete, decision-oriented queries:

- `"authentication standard"`
- `"file size limit"`
- `"coverage threshold"`
- `"error handling policy"`
- `"GDPR requirements"`
- `"release checklist"`
- `"database selection ADR"`

## Review / Gate Workflow

1. Get governance constraints → `retrieve(corpus="governance")`
2. Get implementation evidence → `Read`, `Grep`, test output
3. Map findings to explicit requirements
4. Cite file paths / lines for verdicts

Do not issue FAIL without tying it to a concrete project requirement.

## Fallback (If `retrieve` Is Unavailable)

- Search `docs/architecture.md`, `docs/architecture/`, `docs/decisions/`, `docs/adr/` and `README.md` with `Glob`/`Grep`
- State that GovernanceDb retrieval is unavailable and direct reads were used instead
