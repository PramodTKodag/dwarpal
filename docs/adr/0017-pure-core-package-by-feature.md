# 0017. Pure core, package-by-feature, boundaries enforced by tests

- Status: accepted
- Date: 2026-12-08

## Context

Dwarpal is mostly built with AI coding agents, and those agents tend to erode structure and undo earlier decisions over many iterations. Research for this decision found:

- No study shows that DDD, hexagonal, clean architecture or vertical slice improves agent accuracy.
- Prompt-only rules do not stop structural erosion. Mechanical checks do.
- 14 comparable Go tools (Gryph, AgentJail, OPA, OTel Collector, Trivy, gitleaks, Loki and others) use flat, capability-named packages under `internal/`. Only a DDD teaching repo uses domain/app/adapters/ports layers.
- The Go team recommends `cmd/` plus `internal/`, interfaces defined by the consumer, and no `util`/`models` packages.

Dwarpal's complexity is algorithmic (rule generalization, matcher semantics), not business-domain complexity.

The research report is kept outside this repo in the owner's research notes.

## Decision

- **Layout:** idiomatic Go package-by-feature under `internal/`.
- **Functional core, imperative shell:**
  - Pure core packages: `toolcall`, `bashcmd`, `rules`, `redact`, `repopath`, `denylist`, `learn`, `replay`, `export`.
  - Shell packages, which hold all effects: `config`, `store`, `ingest`, `jobs`, `cmd/dwarpal`.
- **Interfaces:** only where two real implementations exist. History reaches the core as `iter.Seq2[toolcall.Call, error]`.
- **DDD:** used only as vocabulary (`docs/glossary.md`) and valid-by-construction types. No aggregates, repositories, ports or service layers.
- **Enforcement:** an import-boundary test (`internal/archtest`), golangci-lint `forbidigo` and `depguard`, a `CGO_ENABLED=0` build, a privacy canary test and a `commit-msg` attribution check, as listed in design.md section 10.
- **Guard file protection:** Claude Code deny rules, CODEOWNERS and CI.
- **ADRs are binding:** a conflicting task means stopping and proposing a superseding ADR, never working around the decision.

## Consequences

- Core logic is tested with plain function calls, golden files and fuzzing, with no mocks.
- Moving analytics to DuckDB changes only `store` and `jobs`.
- An agent that breaks a decision gets a failing build with a fix hint.
- About one day of guard-rail setup happens before feature code.

### Revisit triggers

Extract an interface at that specific seam only if one of these happens:

- A second storage backend.
- A second agent beyond Claude Code.
- A second regular contributor.

## Enforced by

- `internal/archtest`
- `.golangci.yml`
- `Makefile` target `check`
- `.github/CODEOWNERS`
- `.githooks/commit-msg`
- `.claude/settings.json`

## Alternatives rejected

- **Full DDD layers:** ceremony without evidence of benefit, and over-engineering for this domain.
- **Hexagonal with a ports package and per-entity repositories:** interfaces made for mocking, against Go guidance.
- **Clean architecture layers:** Java-style layering. None of the comparable tools use it.
- **Relying on AGENTS.md prose alone:** shown not to prevent erosion.
