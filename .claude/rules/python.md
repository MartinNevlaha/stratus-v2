---
paths:
  - "**/*.py"
---

# Python

- Raise and catch specific exception types (`ValueError`, `UserNotFoundError`); no bare `except:` and no blanket `except Exception:`.
- Log an error where you handle it, and re-raise what you cannot handle.
- Test names read `test_<function>_<scenario>_<expected>`, for example `test_login_invalid_password_returns_401`.
