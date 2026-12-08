# 0005. SQLite via pure-Go driver

- Status: accepted
- Date: 2026-12-08

## Context

### Expected volume

For 200 developers at 90-day retention:

| Case | Rows | Size |
|---|---|---|
| Mid | ~6.4M | ~2 GB |
| High | ~19M | ~6 GB |

### Local benchmarks on 5M rows

| Engine | Ingest | Learn queries | Replay |
|---|---|---|---|
| SQLite | 18k–30k calls/s | 0.5–8 s | 2–10 s |
| DuckDB | — | ~100× faster | — |

DuckDB's drawbacks: it requires cgo, a 76 MB binary, and has libstdc++ floor issues.

### What comparable tools use

- Self-hosted single-team tools (Phoenix, Gryph, AgentJail, PocketBase) use SQLite.
- Large multi-tenant services use ClickHouse.

### Postgres

Postgres does not fix the analytic workload, and adds an operational dependency.

## Decision

- Use `modernc.org/sqlite` in WAL mode, with `busy_timeout` and `BEGIN IMMEDIATE` for writes.
- Keep two files: `events.db` for tool calls and `state.db` for tokens, keys, suggestions and exports.
- Migrate with goose.
- Analysis jobs (`suggest`, `replay`, `export`) are serialized with a file lock, because parallel analytic queries on this driver degrade.

## Consequences

- No database to operate.
- Backups are file copies.
- Analytics are seconds, not milliseconds.

### Upgrade triggers

Move analytics to DuckDB when any of these happen:

- Learn or replay exceeds 10 s.
- Rows exceed 20M.
- An interactive explorer is needed.
- Encryption at rest is required.

## Enforced by

- `.golangci.yml` (depguard bans cgo SQLite and DuckDB drivers)
- `internal/archtest` (only `store` imports `database/sql`)

## Alternatives rejected

- **`mattn/go-sqlite3`:** needs cgo.
- **DuckDB now:** cgo and binary size.
- **Postgres:** operational burden, and no analytic gain.
- **Dual backends:** over-engineering.
