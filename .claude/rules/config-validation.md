---
paths:
  - "api/**/*.go"
  - "config/**/*.go"
---

# Config Update Validation

A POST or PUT endpoint that updates configuration checks the bounds of its input:

- Numeric fields have a minimum and a maximum.
- Threshold fields (0–1) reject values outside [0, 1].
- Duration fields are capped at a reasonable maximum.
- Enum and set fields are checked against the allowed values.

Answer 400 with a specific message for an invalid value. Do not silently accept a nonsensical configuration.
