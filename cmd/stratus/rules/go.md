---
paths:
  - "**/*.go"
---

# Go

- Wrap an error with what failed: `return fmt.Errorf("create user: %w", err)`. A bare `return err` leaves no trail.
- Expected conditions are sentinel errors (`var ErrNotFound = errors.New("not found")`), checked with `errors.Is`.
- Test names read `Test<Function>_<Scenario>`, for example `TestLogin_InvalidPassword`.
