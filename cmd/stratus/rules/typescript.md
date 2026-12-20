---
paths:
  - "**/*.ts"
  - "**/*.tsx"
  - "**/*.svelte"
---

# TypeScript

- Throw typed errors (a class extending `Error` with a `code`).
- In `catch`, narrow with `instanceof` before using the error, and re-throw what you do not recognise; an empty `catch {}` hides failures.
- Tests read `describe("<function>")` with `it("should <expected> when <scenario>")`.
