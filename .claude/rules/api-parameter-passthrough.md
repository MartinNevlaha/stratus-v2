---
paths:
  - "api/**/*.go"
  - "config/**/*.go"
---

# API Parameter Passthrough

When an API handler validates a request parameter (for example `timeout_ms` or `categories`), it forwards that parameter to the underlying business logic. Do not validate and then discard it: either pass it through, or drop the validation and document that the endpoint uses the configured defaults only.
