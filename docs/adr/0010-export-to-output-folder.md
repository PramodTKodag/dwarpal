# 0010. Export merged files to an output folder

- Status: accepted
- Date: 2026-12-08

## Context

Repos may already have a `.claude/settings.json` containing hooks, environment variables and hand-written rules. Writing straight into checkouts can clash with uncommitted work. Opening PRs automatically would require a write token for every repo.

## Decision

`dwarpal export --repos <dir>` does the following:

1. Finds checkouts by the `origin` remote, read from `.git/config`. It never runs `git`.
2. Merges only the `permissions.allow`, `ask` and `deny` lists. It keeps all other keys and their order, and never removes human rules.
3. Writes a fresh `<out>/export-<YYYYMMDDTHHMMSSZ>/` folder for each run, containing:
   - `company/managed-settings.json`.
   - `repos/<host>/<owner>/<repo>/.claude/settings.json` for each repo.
   - `diff.patch`.
   - `report.md`.

Export refuses to run until a replay has passed (exit code 2). It writes to `<out>/.tmp-*` first, then renames the folder into place. The temp folder sits on the same filesystem as the target, so this also works when `<out>` is a Docker bind mount. A human copies the files, opens PRs and ships the company file through MDM.

## Consequences

- Dwarpal needs no repo write access.
- Review stays in the team's existing PR flow.
- Shipping the files is manual for now.

## Alternatives rejected

- **Writing in place:** risks clashing with uncommitted work.
- **Rule snippets only:** manual and error-prone.
- **Auto-opening PRs:** requires a broad write token and is GitHub-only. Deferred to a later paid feature.
