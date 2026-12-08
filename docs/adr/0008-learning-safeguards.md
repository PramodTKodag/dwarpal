# 0008. Learning safeguards

- Status: accepted
- Date: 2026-12-08

## Context

Learning allow rules from telemetry can be poisoned: one developer, or a stolen ingest token, could submit fake approved calls. Naive generalization can also produce rules that are too broad.

## Decision

- **Deterministic generalization:** no AI is involved.
- **Bash parsing:**
  - Commands are parsed with `mvdan.cc/sh/v3`, never with regex.
  - Compound commands are split.
  - Commands containing substitution, `eval`, pipes into a shell, output redirects, `sudo` or env assignments are never generalized.
- **Gates:** a suggestion needs all of the following:
  - At least `min_developers` (default 3) distinct developers.
  - At least `min_calls` (default 10) calls.
  - Zero human rejects. A rejected pattern becomes `ask` at most.
  - No overlap with the deny list.
- **Path limits:** never suggest `/**` or paths outside the repo.
- **Human removals stick:** a removed rule is never re-suggested.
- **Replay gate:** replay must show zero over-broad rules before export.
- **Human review:** a person reviews every change through a PR.

## Consequences

- Small teams with fewer than three active developers get few suggestions until they lower `min_developers`.

## Enforced by

- `internal/archtest` (bans `mvdan.cc/sh/v3/interp` and `expand`)
- `.golangci.yml` (depguard bans `interp`)

## Alternatives rejected

- **LLM-based generalization:** non-deterministic and hard to audit.
- **Single-developer learning:** trivially poisoned.
