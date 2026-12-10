# 0011. CLI only for v1

- Status: accepted
- Date: 2026-12-08
- Amended by: [0019](0019-solo-onboarding.md)

## Context

The user is a platform lead who is comfortable in a terminal. Review already happens in Git PRs. A web UI adds auth, sessions and a frontend stack.

## Decision

v1 ships these commands:

- `serve`
- `token create` and `token rotate`
- `suggest`
- `replay`
- `export`

There is no web UI. Drift is reported by `suggest`, and `cron` can schedule it.

## Consequences

- Smaller attack surface and a faster build.
- A web review UI, notifications and auto-PRs remain candidates for paid features.

## Enforced by

- `internal/archtest` (only `ingest` and `cmd/dwarpal` import `net/http`; only `cmd/dwarpal` imports cobra)
- `.golangci.yml` (forbidigo bans outbound HTTP clients and dialing)
