# 0010. Export merged files to an output folder

- Status: accepted
- Date: 2026-12-08

## Context

Repos may already have a `.claude/settings.json` containing hooks, environment variables and hand-written rules. Writing straight into checkouts can clash with uncommitted work. Opening PRs automatically would require a write token for every repo.

## Decision

`dwarpal export --repos <dir>` does the following:

1. Finds checkouts by their `origin` remote.
2. Merges only the `permissions.allow`, `ask` and `deny` lists. It keeps all other keys and their order, and never removes human rules.
3. Writes these files into `dwarpal-out/`:
   - The company `managed-settings.json`.
   - One merged settings file per repo.
   - `diff.patch`.
   - `report.md`.

Output is written to a temp directory, then renamed into place. A human copies the files, opens PRs and ships the company file through MDM.

## Consequences

- Dwarpal needs no repo write access.
- Review stays in the team's existing PR flow.
- Shipping the files is manual for now.

## Alternatives rejected

- **Writing in place:** risks clashing with uncommitted work.
- **Rule snippets only:** manual and error-prone.
- **Auto-opening PRs:** requires a broad write token and is GitHub-only. Deferred to a later paid feature.
