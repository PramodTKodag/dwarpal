# 0007. Privacy by keep-list, content drop, masking, pseudonyms and expiry

- Status: accepted
- Date: 2026-12-08

## Context

With `OTEL_LOG_TOOL_DETAILS=1`, which Dwarpal needs to see commands and paths, Claude Code telemetry includes:

- Edit and Write file contents (`old_string`, `new_string`, `content`).
- User email and account IDs.
- Commands that may contain secrets.

## Decision

- **Keep-list:** store only the fields listed in the design's `tool_calls` table. Everything else is dropped at ingest.
- **Content drop:** never store file contents.
- **Masking:** mask secrets in commands and URLs before storage.
- **Pseudonyms:** replace the user email with `HMAC-SHA256(server_key, email)`.
- **Expiry:** delete rows older than `retention_days`, default 90.

## Consequences

- Dwarpal never holds source code or developer emails.
- Rules can be learned but not attributed to a named person.

## Alternatives rejected

- **Store everything and redact on read:** the data is already exposed.
- **Store emails for audit:** personal data with no learning benefit.
