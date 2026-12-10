# Dwarpal agent rules

Dwarpal learns least-privilege Claude Code permission rules from OpenTelemetry tool-call events
and exports them as native settings files. Spec: `docs/design.md`. Decisions: `docs/adr/`.
Terms: `docs/glossary.md` (use them exactly).

## Verify

- `make check` runs gofmt, golangci-lint, `go test` (no cgo), `go test -race`, the
  `CGO_ENABLED=0` build and govulncheck. Run it before you say a task is done.
- One test: `go test ./internal/<pkg> -run <Name>`.
- Goldens: `go test ./internal/<pkg> -update`, only when the behavior change is intended.
  State the reason in the same PR. CI never runs `-update`.
- Container (needs Docker, run in CI after `check`): `make docker-e2e` builds the image and runs
  `.github/scripts/docker-e2e.sh`.
- Fuzz (local, not in `check`): `make fuzz FUZZTIME=30s`.
- First clone: `make hooks` (enables the `commit-msg` hook).

## Hard rules (each is enforced by a test or lint; do not edit the guard)

- Core packages are pure: no I/O, no `time.Now`, no randomness, no processes. Pass values in.
  Core: `toolcall`, `bashcmd`, `rules`, `redact`, `repopath`, `denylist`, `learn`, `replay`, `export`, `clientsetup`.
- Effects live only in shell packages: `config`, `store`, `ingest`, `jobs`, `service`, `cmd/dwarpal`.
- Import directions are fixed in `internal/archtest`. A new package must be added to its table
  by the owner. If archtest blocks you, stop and ask.
- Only `store` imports `database/sql`. Only `ingest` and `cmd/dwarpal` import `net/http`.
  Only `cmd/dwarpal` imports cobra. Only `jobs` runs processes (git).
- Interfaces are declared by the consumer, only for a seam with two real implementations.
  No `Repository`, `Service`, ports, `models`, `utils`, `common` or `helpers` packages.
- Separate types per boundary (wire event, `toolcall.Call`, settings JSON, config, rows);
  map them with plain functions. `store` accepts only `toolcall.Call`.
- Only `redact` reads raw event attributes. Never log or return in an error: commands, paths,
  tokens, emails or attribute values.
- Parse shell with `mvdan.cc/sh/v3/syntax`. Never import `interp` or `expand`.
- No outbound network calls. Dwarpal only receives telemetry.
- No cgo. Pure-Go SQLite only.
- Errors: `fmt.Errorf("<op>: %w", err)`. Sentinels: `var ErrX = errors.New("...")` in the owning package.
- Logging: `log/slog` only.
- New dependencies need an ADR. Versions are pinned in `docs/plans/2026-12-08-shared-contracts.md`.

## Guard files

Never edit these, by any tool, including shell commands:
`.golangci.yml`, `internal/archtest/`, `.github/`, `docs/adr/`, `.githooks/`,
`.claude/settings.json`. If one blocks you, stop and ask the owner.

## Decisions

Accepted ADRs in `docs/adr/` are binding. If a task conflicts with one, stop and propose a
change to the task or a superseding ADR. Do not work around it.
Rule semantics: update the matcher conformance table first, then the matcher.

## Process

- TDD: write the failing test first, watch it fail, then make it pass.
- Keep diffs small. Reuse existing patterns before adding new ones.
- Conventional Commits: `feat:`, `fix:`, `test:`, `docs:`, `build:`, `ci:`, `chore:`.
- Work on a branch and open a pull request. Never push to `main`. Never merge.
- Commits and PRs carry no AI attribution: no `Co-Authored-By` for tools, no `Assisted-by`,
  no "Generated with" lines. The `commit-msg` hook and CI reject them.
- Never read or write `.env` files.
