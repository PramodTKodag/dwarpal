# 0006. Company floor plus per-repo layer

- Status: accepted
- Date: 2026-12-08

## Context

Teams work across many repos with different needs. In Claude Code:

- Permission lists are unioned across managed, project, local and user scopes.
- A deny anywhere wins.
- Project allow rules can grant what managed settings do not mention, once the workspace is trusted.

## Decision

Dwarpal exports two layers:

1. **Company floor**, in the managed settings file:
   - The deny list.
   - Org-wide ask rules.
   - Allow rules seen in at least `company_floor_min_repos` repos.
2. **Repo layer**, in each repo's `.claude/settings.json`:
   - Rules specific to that repo.
   - All path rules.

## Consequences

- Least privilege per repo, reviewed by each repo's owners through CODEOWNERS and PRs.
- Dwarpal never sets `allowManagedPermissionRulesOnly`, which would discard the repo layer.

## Alternatives rejected

- **One company-wide policy:** over-grants every repo.
- **Per-team policies:** Claude Code has no team scope to export to.
