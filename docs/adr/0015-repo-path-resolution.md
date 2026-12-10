# 0015. Repo path resolution by repository name

- Status: accepted
- Date: 2026-12-08
- Amended by: [0019](0019-solo-onboarding.md)

## Context

Telemetry provides the repository name and URL (`OTEL_METRICS_INCLUDE_REPOSITORY=true`) and absolute file paths. It provides no working directory or repo root. Repo-layer rules need repo-relative paths, for example `Edit(/src/**)`.

## Decision

The repo root is the path prefix ending at the last path segment equal to the repository name. For example, with repo `frontend`, `/Users/a/code/frontend/src/app.ts` becomes `src/app.ts`.

If no segment matches, `repo_path` is NULL. This happens with renamed clone folders or worktrees with other names. Such calls are reported as unresolved and never produce path rules. Dwarpal never guesses.

## Consequences

- Deterministic and safe.
- Path rules are lost for unusual checkout layouts. Unresolved counts in the report show how many.

## Alternatives rejected

- **A laptop-side hook reporting cwd:** breaks the no-laptop-install design.
- **No per-repo path rules:** loses the main source of Edit pop-up reduction.
