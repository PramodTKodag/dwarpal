# 0003. Native Claude Code rule syntax and settings files as output

- Status: accepted
- Date: 2026-12-08
- Supersedes: the earlier YAML + CEL policy language choice, which applied only to an enforcement engine

## Context

Claude Code reads permission rules from managed settings and from per-repo `.claude/settings.json` files, in its own syntax. Examples: `Bash(npm run test:*)`, `Edit(/src/**)`, `WebFetch(domain:x)`, `mcp__server__tool`.

## Decision

- Dwarpal's internal rule model is Claude Code's rule syntax.
- Output is native settings files.
- There is no intermediate policy language and no CEL.
- YAML is used only for Dwarpal's own configuration.

## Consequences

- Exported files work as-is, and reviewers read the same syntax Claude Code runs.
- Dwarpal's matcher must exactly re-implement Claude Code's semantics. A conformance suite pins this ([ADR 0013](0013-testing-strategy.md)).

## Alternatives rejected

- **Dwarpal-specific YAML/CEL policy compiled to settings:** an extra language to learn and a lossy translation.
