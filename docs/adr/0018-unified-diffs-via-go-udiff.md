# 0018. Unified diffs via aymanbagabas/go-udiff

- Status: accepted
- Date: 2026-12-09

## Context

ADR 0010 makes every export write a `diff.patch` next to the merged settings files, so a human
reviews exactly what changes before copying files into repositories or shipping the company file
through MDM. The diff must be a standard unified diff (`--- a/<path>`, `+++ b/<path>`,
`/dev/null` for a new file) that `git apply` and code review tools read, and it must be
byte-identical on re-runs.

The Go standard library has no unified diff. `export` is a pure core package (ADR 0017): no
I/O, no processes, so shelling out to `diff` or `git diff` is not an option (only `jobs` runs
processes, and only `git`). AGENTS.md requires an ADR for every new dependency; the shared
contracts list `github.com/aymanbagabas/go-udiff` for `export` with "latest stable".

## Decision

- Use `github.com/aymanbagabas/go-udiff`, pinned exactly at `v0.4.2` (tag published
  2026-11-15; the latest upstream release when this was written).
- Only `internal/export` imports it, through one function: `export.UnifiedDiff(path, old, new)`
  calls `udiff.Unified` with labels `a/<path>` and `b/<path>`, or `/dev/null` when `old` is nil,
  and the default three context lines. Equal input returns `""`.
- Added with `make deps MOD='github.com/aymanbagabas/go-udiff@v0.4.2'`.

## Consequences

- One new direct module dependency with no transitive dependencies: its `go.mod` has no
  `require` lines, and its non-test code imports only the standard library (`bytes`, `fmt`,
  `log`, `regexp`, `slices`, `sort`, `strconv`, `strings`, `unicode/utf8`) and its own `lcs`
  package. It is pure Go (`go 1.24` in its `go.mod`, fine under Dwarpal's `go 1.26`), so the
  no-cgo build holds. It does no I/O, uses no clock or randomness, so `export` stays pure.
- Licence: dual files in the module (checked in the module cache for `v0.4.2`):
  - `LICENSE-MIT`, MIT, Copyright (c) 2023 Ayman Bagabas, for the module's own code.
  - `LICENSE-BSD`, BSD-3-Clause, Copyright (c) 2009 The Go Authors, for the diff code vendored
    from the Go project's `internal/diff`.
  Both are permissive and compatible with Apache-2.0 (ADR 0016). Both notices must ship with
  any redistribution of the binary.
- `udiff.Unified` calls `log.Fatalf("internal error in diff.Unified: ...")` if `ToUnified`
  returns an error. Upstream marks this "can't happen": `Unified` computes the edits itself with
  `Lines(old, new)`, so they are always consistent with `old`. A failure there would be an
  upstream bug and would exit the process. It prints no file content beyond the error text.
  Dwarpal accepts this rather than re-implementing `Unified` on top of `ToUnified`; if it ever
  needs an error path, `export.UnifiedDiff` can switch to `udiff.ToUnified` without changing its
  callers.
- Output is deterministic: the same inputs give the same diff, so re-running an export yields a
  byte-identical `diff.patch`.
- Upgrades follow the exact-pin rule: a new version is a reviewed change to `go.mod` and the
  shared-contracts pin table.

## Enforced by

- `internal/export/diff_test.go` (`TestUnifiedDiff`: changed, new, emptied, existing-empty,
  missing trailing newline, unchanged and both-empty files; `TestUnifiedDiffIsDeterministic`)
- `internal/archtest` (only `internal/export` may import `github.com/aymanbagabas/go-udiff`)
- `go.mod` (`github.com/aymanbagabas/go-udiff v0.4.2`)

## Alternatives rejected

- **Running `diff -u` or `git diff --no-index`:** `export` is pure and may not run processes;
  doing it in `jobs` would add a host tool requirement (the distroless runtime image has
  neither) and move output formatting into the shell layer.
- **Hand-written Myers diff plus hunk formatting:** re-implements and must test the LCS and
  hunk/context logic that go-udiff already ships (taken from the Go project's own `internal/diff`).
- **`github.com/sergi/go-diff` (diff-match-patch):** character-level diffs with its own patch
  format, not a standard unified diff that `git apply` reads.
