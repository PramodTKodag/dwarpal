# 0004. Go, single static binary

- Status: accepted
- Date: 2026-12-08

## Context

The target user installs Dwarpal on one server or laptop and wants a five-minute first run. Comparable tools (Gryph, AgentJail, PocketBase) ship as single Go binaries.

## Decision

- Dwarpal is written in Go and ships as one static binary with no cgo.
- Main libraries:
  - cobra for the CLI.
  - `log/slog` for logging.
  - `mvdan.cc/sh/v3` for shell parsing.

## Consequences

- Trivial cross-compilation and install via Homebrew, Docker or direct download.
- Every dependency must be pure Go.

## Enforced by

- `Makefile` target `build` (`CGO_ENABLED=0`)
- `.golangci.yml` (depguard bans cgo drivers)
- `.github/workflows/ci.yml`

## Alternatives rejected

- **TypeScript or Python:** a runtime install and a weaker single-binary story.
- **Rust:** slower iteration for a solo, time-boxed build.
