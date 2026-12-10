# 0001. Learner and exporter, not enforcer

- Status: accepted
- Date: 2026-12-08
- Amended by: [0019](0019-solo-onboarding.md)

## Context

Tool-call enforcement for coding agents is crowded:

- Claude Code has native permission rules and hooks.
- Open-source hook enforcers exist (Gryph, AgentJail).
- Cloud vendors ship agent policy engines.

None of them turns observed agent behaviour into least-privilege rules and proves those rules against history. Prior art for that pattern exists in other domains (audit2rbac, iamlive, Security Profiles Operator).

## Decision

Dwarpal observes, learns, replays and exports. Claude Code enforces the exported rules. Dwarpal runs no enforcement path, hook or proxy.

## Consequences

- Dwarpal is off the critical path. If Dwarpal is down, developers are not blocked.
- No laptop-side install is needed beyond managed settings.
- Dwarpal inherits Claude Code's enforcement limits, which are documented in the export report.

## Alternatives rejected

- **Hook binary that enforces:** duplicates Gryph and AgentJail, and sits on the critical path.
- **MCP or LLM proxy:** cannot see built-in tools like Bash, Read and Edit.
