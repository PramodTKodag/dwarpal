# 0009. Curated built-in deny list, extendable

- Status: accepted
- Date: 2026-12-08

## Context

Learning must never produce allow rules for dangerous actions, even when many developers approved them. Most teams will not write a deny list themselves.

## Decision

Dwarpal embeds a small, versioned deny list. Each entry carries a reason and a test. It covers:

- Destructive deletes of root or home.
- Force-push.
- Reading `.env`, private keys, `~/.ssh` and cloud credential files.
- `curl | sh`-style pipes.
- Database drop and truncate CLIs.
- Cloud credential commands.

Operators can add entries through `deny_list.extra_file`. Removing a built-in entry requires an explicit override with a stated reason, recorded in the export report.

## Consequences

- There is a safety floor on day one.
- Deny entries always win over learned rules, and are exported in the company file.

## Alternatives rejected

- **No default list:** most teams would have no floor.
- **A large community list:** noisy, blocks normal work, and hard to audit.
