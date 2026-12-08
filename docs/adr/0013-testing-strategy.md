# 0013. Testing strategy

- Status: accepted
- Date: 2026-12-08

## Context

Replay results are only trustworthy if Dwarpal's matcher behaves exactly like Claude Code's.

## Decision

- **TDD** for all packages.
- **Matcher conformance suite:**
  - Table tests derived from Claude Code's documented semantics.
  - Covers compound splitting, ` *` versus `:*` wildcards, path anchors, deny/ask/allow order and MCP naming.
- **Golden-file tests** for `suggest`, `replay` and `export` output, using fixture traces.
- **Go native fuzz tests** for the OTLP decoder, the Bash splitter and the settings merge.
- **CI:** `go test -race ./...`, golangci-lint and govulncheck on every push.

## Consequences

- When Claude Code's rule semantics change, the conformance suite is updated first, then the matcher.

## Enforced by

- `Makefile` target `check`
- `.github/workflows/ci.yml` (job `check`)
- `.github/scripts/docker-e2e.sh` (container end-to-end test)
