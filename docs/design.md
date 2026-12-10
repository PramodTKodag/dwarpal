# Dwarpal design

Status: approved 2026-12-08. Decisions are recorded one per file in [`adr/`](adr/).

## 1. What Dwarpal is

Dwarpal ("gatekeeper") learns least-privilege permission rules for Claude Code from what a team's agents actually do, proves those rules against history, and exports them as native Claude Code settings files.

Loop: **see → learn → test → lock → repeat.**

- **See:** Claude Code sends tool-call telemetry over OpenTelemetry to a Dwarpal server.
- **Learn:** Dwarpal turns repeated, human-approved calls into candidate allow/ask rules.
- **Test:** Dwarpal replays the candidate rules against recorded history and reports what would change.
- **Lock:** Dwarpal writes a company managed-settings file and merged per-repo `.claude/settings.json` files. A human reviews them and ships them through PRs and MDM.

Dwarpal never enforces anything itself. Claude Code enforces the exported rules ([ADR 0001](adr/0001-learner-and-exporter-not-enforcer.md)).

### User

The primary user is a platform lead at a 10 to 200 engineer company that uses Claude Code. Their problems:

- Developers click through permission pop-ups all day.
- Some developers run `--dangerously-skip-permissions`.
- Nobody knows which rules are actually needed.

### Out of scope for v1

- A web UI.
- Enforcement.
- Auto-opening PRs.
- Notifications.
- Agents other than Claude Code.
- Multi-tenant hosting.

## 2. Architecture

```
Developer laptops (Claude Code)
  managed settings: telemetry on, tool details on, repo attributes on, ingest token
        │  OTLP/HTTP over TLS, bearer token
        ▼
┌──────────────────── dwarpal (one Go binary) ────────────────────┐
│ ingest  auth → decode → keep-list → drop contents → mask →       │
│         pseudonymize → resolve repo path → upsert (events.db)    │
│ learn   accepted calls → generalize → gates → scope (state.db)   │
│ replay  candidate rules × history → report, exit code            │
│ export  managed-settings.json + merged .claude/settings.json     │
│         → <out>/export-<ts>/ with diff.patch and report.md       │
└──────────────────────────────────────────────────────────────────┘
        ▼
Platform lead: repo files → PR per repo; company file → MDM
```

### CLI ([ADR 0011](adr/0011-cli-only.md))

| Command | Purpose |
|---|---|
| `dwarpal serve` | Run the OTLP/HTTP receiver and the daily retention job |
| `dwarpal token create` / `dwarpal token rotate` | Issue or rotate the write-only ingest token |
| `dwarpal suggest` | Learn candidate rules and print a drift summary since the last export |
| `dwarpal replay` | Test the candidate rules against history. Non-zero exit if any rule is over-broad |
| `dwarpal export --repos <dir>` | Write the company file and merged repo files to `<out>/export-<timestamp>/` |
| `dwarpal healthcheck` | Check `GET /healthz` over loopback, verifying TLS. Used as the container healthcheck |
| `dwarpal version` | Print version, commit and build date |

### Docker

Dwarpal runs in Docker from day 1. A single multi-stage `Dockerfile` serves local runs, CI and release.

- **Runtime image:** distroless static, non-root, `ENTRYPOINT ["/dwarpal"]`.
- **`compose.yaml`** runs `serve` with:
  - A named data volume.
  - Read-only mounts for config and TLS.
  - A read-only root filesystem.
  - All capabilities dropped.
  - A healthcheck.
- **Analysis commands** run with `docker compose run --rm dwarpal <command>` against the same volume. Repos are mounted read-only, and the output directory is mounted.
- **TLS in containers:** a container must use TLS to be reachable from outside. Plain HTTP is accepted only on loopback, and that rule is not relaxed for containers.

`suggest`, `replay` and `export` run on the server host against the data directory. They take an exclusive file lock (`<data_dir>/jobs.lock`), so analysis jobs never run in parallel ([ADR 0005](adr/0005-sqlite-pure-go.md)).

### Configuration (`dwarpal.yaml`)

```yaml
listen: ":4318"
public_url: https://dwarpal.internal.example:4318   # what laptops send telemetry to; written into the company file by export
tls:
  cert_file: /etc/dwarpal/tls.crt
  key_file: /etc/dwarpal/tls.key
data_dir: /var/lib/dwarpal
retention_days: 90
learn:
  window_days: 30
  min_developers: 3
  min_calls: 10
  min_files_for_dir_glob: 5
  company_floor_min_repos: 3
deny_list:
  extra_file: /etc/dwarpal/deny-extra.yaml
```

Startup fails with a clear message on any invalid value.

## 3. Ingest and data model

### Claude Code telemetry facts this design depends on

These were verified on Claude Code 2.1.337. Details are in the research notes.

- `tool_decision` events carry:
  - `decision` (`accept`/`reject`).
  - `source` (`config`, `hook`, `user_permanent`, `user_temporary`, `user_abort`, `user_reject`).
  - `permission_mode` and `tool_use_id`.
- `tool_result` events carry `tool_input` when `OTEL_LOG_TOOL_DETAILS=1`:
  - Absolute file paths.
  - The full Bash command (`full_command`).
  - Edit and Write **file contents** (`old_string`, `new_string`, `content`).
- `OTEL_METRICS_INCLUDE_REPOSITORY=true` adds `vcs.repository.url.full` and `vcs.repository.name`, derived from the `origin` remote.
- There is no cwd or repo root on events.
- Rejected Read/Edit/Write calls carry no path.
- Exporter, endpoint, header and `OTEL_LOG_*` variables are ignored in project settings. They come from managed settings (teams) or user settings (solo, `dwarpal client setup`); see [operations](operations.md#turn-on-telemetry-on-laptops).

### Pipeline (`POST /v1/logs`)

1. **Authenticate.**
   - Check the bearer token against the stored SHA-256 hash, in constant time.
   - Return 401 on failure.
2. **Limit size.** Bodies over 4 MB get 413.
3. **Decode.**
   - Accept OTLP protobuf or JSON.
   - Return 400 on malformed input. Per the OTLP spec, 400 means the client won't retry.
4. **Filter.** Keep only Claude Code `tool_decision` and `tool_result` events.
5. **Keep-list.** Extract only the fields in the table below and drop everything else ([ADR 0007](adr/0007-privacy-by-keep-list.md)).
6. **Drop contents.**
   - Never read `old_string`, `new_string` or `content` beyond discarding them.
   - Never store any value outside the keep-list.
7. **Mask secrets** in commands and URLs:
   - Known token formats.
   - `KEY=value` assignments.
   - Credentials in URLs.
   - Values after `--password`/`--token`-style flags.
8. **Pseudonymize.** Store `user_key = HMAC-SHA256(server_key, email)`. Never store the email.
9. **Resolve the repo path** ([ADR 0015](adr/0015-repo-path-resolution.md)).
10. **Upsert** by `tool_use_id`, merging the decision and result halves.
    - Retries never create duplicates.
    - A busy DB returns 503, which the client retries.

### `events.db` → table `tool_calls`

| Column | Notes |
|---|---|
| `tool_use_id` | Primary key |
| `occurred_at` | Event timestamp |
| `user_key` | HMAC pseudonym |
| `session_id` | Claude Code session |
| `repo` | Normalized `vcs.repository.url.full`, e.g. `github.com/acme/frontend` |
| `tool_name` | `Bash`, `Read`, `Edit`, `Write`, `WebFetch`, `mcp__<server>__<tool>`, … |
| `command` | Masked `full_command` (Bash only) |
| `file_path` | Absolute path (file tools) |
| `repo_path` | Repo-relative path, or NULL when unresolved |
| `url_domain` | WebFetch host only |
| `decision`, `decision_source`, `permission_mode` | From `tool_decision` |

A daily job in `serve` deletes rows older than `retention_days`.

`state.db` holds the ingest token hash, the HMAC key, suggestion sets, replay results and export history. Both databases are migrated with goose.

## 4. Learn

Learning is deterministic and uses no AI: the same data always produces the same rules.

### Input

- **Learned from:** calls with `decision=accept` and `decision_source` in (`user_permanent`, `user_temporary`). These are the pop-ups worth removing.
- **Used only to detect stale rules:** calls accepted by `config`.

### Generalization per tool

| Tool | Rule shape | Example |
|---|---|---|
| Bash | `Bash(<command> <subcommand>:*)` | `npm run test -- --watch` → `Bash(npm run test:*)` |
| Edit, Write | `Edit(/<dir>/**)` | ≥5 distinct files under `src/` → `Edit(/src/**)` |
| Read | `Read(/<dir>/**)` | Same rule as Edit |
| WebFetch | `WebFetch(domain:<host>)` | `WebFetch(domain:docs.github.com)` |
| MCP | Exact `mcp__<server>__<tool>` | No wildcards (Claude Code forbids specifiers on MCP allow rules) |

`Write` calls produce `Edit(...)` rules, because Claude Code matches only `Read` and `Edit` path rules.

### Bash ([ADR 0008](adr/0008-learning-safeguards.md))

- **Parsing:** `mvdan.cc/sh/v3` parses every command. Compound commands (`&&`, `||`, `;`, `|`, `&`, newlines) are split, and each simple command is learned separately, matching Claude Code's own split.
- **Prefix depth:** comes from a built-in table of known CLIs (`git status`, `npm run test`, `kubectl get`, `go test`, …). Unknown commands use the command name plus first argument.
- **Never generalized:** commands containing command substitution, `eval`, pipes into a shell, output redirection, `sudo`, or leading env assignments. These produce no allow suggestion.

### Paths

- Never suggest `/**` (whole repo).
- Never suggest paths outside the repo.
- Never use unresolved paths.

### Gates

A candidate becomes a suggestion only if every gate passes:

1. ≥ `min_developers` distinct `user_key`s and ≥ `min_calls` calls within `window_days`.
2. Zero human rejects (`user_reject`, `user_abort`) matching the pattern. Any reject turns the candidate into an `ask` suggestion instead of `allow`.
3. No overlap with the deny list ([ADR 0009](adr/0009-curated-deny-list.md)). Conflicts are listed in the output and never suggested.
4. Not previously removed by a human. If a rule Dwarpal exported is absent from the current files at the next export, Dwarpal records it as rejected and never re-suggests it.

### Scope ([ADR 0006](adr/0006-company-floor-and-repo-layer.md))

- A pattern seen in ≥ `company_floor_min_repos` repos is a company floor candidate.
- Otherwise it belongs to that repo's layer.
- Path rules are always repo-scoped.

### Output

Every suggestion carries:

- A stable ID.
- Its rule text and scope.
- Evidence: number of calls, developers and repos, three masked sample commands, and the pop-ups it would remove.

`suggest` prints a drift summary first: new tools, rising ask counts, and stale rules since the last export.

## 5. Replay

`dwarpal replay` evaluates the proposed ruleset against every call in the window. The proposed ruleset is the current managed file, plus the current repo files, plus the suggestions.

The matcher in `internal/rules` re-implements Claude Code's documented semantics:

- Deny, then ask, then allow; a deny anywhere wins.
- Trailing ` *` and `:*` are equivalent.
- Compound commands are split; every part must be allowed, and any denied part denies.
- Path anchors: `//` absolute, `~/` home, `/` relative to the settings source, `./` relative to cwd.
- Gitignore-style globs.

Telemetry carries no cwd, so existing human rules anchored with `./` can't be evaluated exactly. Replay lists them under "unverifiable" and never guesses. Dwarpal itself never emits `./` rules, only `/`-anchored repo rules. Replay fails closed: a new allow rule the matcher can't verify against a call a human rejected counts as over-broad. The proposed ruleset also includes the effective deny list.

A conformance suite pins these semantics ([ADR 0013](adr/0013-testing-strategy.md)).

| Report section | Meaning | Effect |
|---|---|---|
| Pop-ups removed | Asked and human-approved, now allowed | Reported |
| Over-broad | A rule Dwarpal proposes (or a new allow rule it can't verify) now allows a call a human rejected before. A call allowed only by an existing human rule is not counted | Must be zero. Otherwise replay exits 2 and export refuses |
| Newly blocked | Previously accepted, now denied | Warning |
| Stale rules | Matched zero calls in the window | Flagged, never auto-deleted |

Output is text, or JSON with `--format json`.

## 6. Export ([ADR 0010](adr/0010-export-to-output-folder.md))

`dwarpal export --repos <dir> [--company-file <path>] [--ingest-token-file <path>] [--out <dir>]` runs only when the latest replay of the current suggestion set passed. It also re-runs replay on the exact rules it writes. If either check fails, or the store has no suggestion set, it exits 2 and writes nothing. `--out` defaults to `dwarpal-out`.

```
<out>/export-<YYYYMMDDTHHMMSSZ>/
  company/managed-settings.json
  repos/<host>/<owner>/<repo>/.claude/settings.json
  diff.patch
  report.md
```

Each run gets its own timestamped directory. Export writes into `<out>/.tmp-*` and then renames that directory into place. The temp directory sits on the same filesystem as `<out>`, so the rename also works when `<out>` is a Docker bind mount.

### Repo discovery

Scan `--repos` for git checkouts and match each by the `origin` URL read from `.git/config` (no `git` process). Repos seen in telemetry but not found locally are listed in the report. A checkout whose `.claude` is not a real directory, or whose settings file is a symlink, is refused.

### Merge rules

- Read the existing `.claude/settings.json`.
- Change only `permissions.allow`, `permissions.ask` and `permissions.deny`.
- Preserve all other keys and their order.
- Never remove human-written rules.
- Sort and de-duplicate rules, so the output is byte-identical on re-runs.

### Company file

Contains:

- Floor rules.
- The full deny list.
- The telemetry environment:
  - `CLAUDE_CODE_ENABLE_TELEMETRY=1`
  - `OTEL_LOGS_EXPORTER=otlp`
  - `OTEL_EXPORTER_OTLP_PROTOCOL=http/protobuf`
  - `OTEL_EXPORTER_OTLP_ENDPOINT`
  - `OTEL_LOG_TOOL_DETAILS=1`
  - `OTEL_METRICS_INCLUDE_REPOSITORY=true`

It never sets `allowManagedPermissionRulesOnly`, because that would make Claude Code ignore every repo layer. If `--company-file` already sets it, export warns. Export also warns if `--company-file` is missing, and if the file sets `OTEL_EXPORTER_OTLP_LOGS_ENDPOINT`, `_HEADERS` or `_PROTOCOL`, which override the endpoint Dwarpal writes. Warnings name the key, never the value.

### Token

The ingest token is write-only: it can submit telemetry and nothing else. It is placed in `OTEL_EXPORTER_OTLP_HEADERS` only when `--ingest-token-file` is given. Otherwise `report.md` states that it must be added.

### `report.md`

- Evidence per rule.
- Replay results.
- Unresolved repos.
- Warnings:
  - Server-managed settings outrank file and MDM managed settings, so an exported file is ignored where server-managed settings are in use.
  - Claude Code documents Bash and Read/Edit rules as not a security boundary, so pair them with sandboxing.

### Shipping

A human ships the files:

- Repo files go through a PR per repo.
- The company file goes through MDM, to these paths:
  - macOS: `/Library/Application Support/ClaudeCode/managed-settings.json`
  - Linux: `/etc/claude-code/managed-settings.json`
  - Windows: `C:\Program Files\ClaudeCode\managed-settings.json`

Every export is recorded in `state.db` (rules and content hash) for drift detection and human-removal tracking. A rule a human removed after an export is not suggested again, and export lists it as a warning. Human removals accumulate across all earlier exports.

## 7. Security

- **TLS** ([ADR 0012](adr/0012-tls-and-ingest-token.md)):
  - Built in, minimum version 1.2.
  - Plain HTTP is allowed only on a loopback address; otherwise startup fails.
- **Ingest token:**
  - 256-bit random value, write-only.
  - Stored only as SHA-256 and compared in constant time.
  - Rotation via `dwarpal token rotate`.
- **HTTP server:** read-header, read and write timeouts, plus the 4 MB body limit.
- **Files:**
  - Data files and the HMAC key are mode `0600`.
  - Startup refuses world-readable files.
- **Network:** zero outbound network calls (no update checks, no phone-home).
- **Logging:** never logs tokens, commands, paths or emails.
- **Poisoning defense:** multi-developer threshold, zero-reject gate, deny list precedence, replay gate and human PR review.

## 8. Errors and logging

- **Logs:** `log/slog` JSON with a request ID per ingest call.
- **Status codes:** ingest follows OTLP/HTTP semantics:
  - 200 on success.
  - 400 for bad data (non-retryable).
  - 401 for a bad token.
  - 413 for an oversized body.
  - 503 for a busy store (retryable).
- **Commands:** analysis commands exit non-zero with a single clear message, and never leave a partial export folder. Writes go to a temp directory and are renamed into place.

## 9. Testing ([ADR 0013](adr/0013-testing-strategy.md))

- TDD for all packages.
- **Matcher conformance suite:** table tests derived from Claude Code's documented rule semantics, including compound commands, wildcard forms and path anchors.
- **Golden files:** for suggest, replay and export output, from fixture traces in `testdata/`.
- **Go native fuzzing:** for the OTLP decoder, the Bash splitter and the settings merge.
- **CI:** `CGO_ENABLED=0 go test ./...`, then `CGO_ENABLED=1 go test -race ./...` (the race detector needs cgo; shipped builds never use it), golangci-lint, govulncheck, and the container end-to-end test.

## 10. Code architecture and repository layout ([ADR 0017](adr/0017-pure-core-package-by-feature.md))

The code uses idiomatic Go package-by-feature with a functional core and an imperative shell.

- **Core packages are pure.** They do no I/O and read no clock or randomness. Time, keys and history are passed in as values.
- **Effects live only in shell packages.**
- **No DDD layers, ports package or `Repository`/`Service` interfaces.** The only DDD artifact is [`glossary.md`](glossary.md).
- **Interfaces are declared by the consumer,** and only where two real implementations exist.

```
dwarpal/
  AGENTS.md                 agent rules and pointers (~100 lines)
  CLAUDE.md                 one line: @AGENTS.md
  Makefile                  `make check` = the single verify command
  .golangci.yml             forbidigo, depguard, complexity limit
  .claude/settings.json     deny agent edits to guard files
  .github/CODEOWNERS        owner review on guard files
  cmd/dwarpal/              main.go: run(ctx, args, getenv, stdin, stdout, stderr) error
                            cobra files only parse flags; composition root
  internal/
    # pure core
    toolcall/               the keep-listed call record and its normalizers
    bashcmd/                shell parsing (mvdan syntax only), splitting, prefixes
    rules/                  Claude Code rule model and matcher
    redact/                 keep-list, content drop, masking, HMAC pseudonym (key passed in)
    repopath/               absolute path → repo-relative path
    denylist/               embedded built-in list; Parse(bytes)
    learn/                  calls in → candidates and suggestions out
    replay/                 rules + calls in → report out
    export/                 settings merge, report render, diff (bytes in → bytes out)
    clientsetup/            merge of the telemetry env and otelHeadersHelper into user settings (bytes in → plan out)
    # shell
    config/                 dwarpal.yaml loading and validation
    store/                  SQLite, goose migrations, history-window iterator
    ingest/                 OTLP/HTTP receiver, auth, decode
    jobs/                   suggest/replay/export drivers: lock, replay gate,
                            repo discovery, temp-dir-and-rename writes
    service/                per-user LaunchAgent or systemd --user unit files (never starts anything)
    # test-only
    archtest/               import-boundary test
  testdata/traces/          shared fixture traces (goldens live in each package's testdata/)
  docs/design.md  docs/glossary.md  docs/adr/
```

### Dependency rules

- **Core packages:**
  - `toolcall` and `repopath` import only the standard library.
  - `bashcmd` adds `mvdan.cc/sh/v3/syntax`.
  - `rules` imports `bashcmd` and `toolcall`.
  - `redact` imports `toolcall`.
  - `denylist` imports `rules`, `embed` and `go.yaml.in/yaml/v3`.
  - `learn` imports `rules`, `bashcmd`, `toolcall` and `denylist`.
  - `replay` imports `rules` and `toolcall`.
  - `export` imports `rules`, `learn`, `replay` and `denylist` for their value types.
  - `clientsetup` imports `export`.
- **Shell packages** may import core packages, never the reverse.
- **Restricted imports:**
  - Only `store` imports `database/sql` and the SQLite driver.
  - Only `cmd` imports cobra.
  - Only `ingest` and `cmd` import `net/http`.
  - Nothing imports `mvdan.cc/sh/v3/interp`.
- **Interfaces:**
  - `learn` and `replay` take history as `iter.Seq2[toolcall.Call, error]`, not a database handle, so the DuckDB upgrade in ADR 0005 changes only `store` and `jobs`.
  - `store` accepts only `toolcall.Call`, never free-form maps.
  - Wire events, settings JSON, config and rows are separate types, mapped with plain functions.

### Guard checks

Each check fails the build when a decision is undone.

| Decision | Check |
|---|---|
| Core is pure | `archtest` import table; `forbidigo` bans `time.Now`, `os.*`, `rand.*`, `exec.*` in core paths |
| No cgo, pure-Go SQLite (ADRs 0004, 0005) | `depguard` denies cgo SQLite and DuckDB drivers; `CGO_ENABLED=0` CI build |
| Zero outbound network | `forbidigo` bans outbound HTTP clients and dialing |
| Privacy keep-list (ADR 0007) | End-to-end canary test: a planted secret, email and file content never reach the DB, logs or error bodies |
| Parse, never execute, shell (ADR 0008) | `archtest` bans `mvdan.cc/sh/v3/interp`; fuzz on the splitter |
| Matcher matches Claude Code (ADR 0013) | Conformance table; update the table first |
| Deny list beats learned rules (ADR 0009) | One test per deny entry |
| Byte-identical export | Golden test run twice and compared |
| No AI attribution | `commit-msg` hook and CI grep for attribution trailers |

`archtest` fails on any internal package missing from its import table, so every new package must declare where it belongs. Its failure messages say how to fix the problem.

Guard files (`.golangci.yml`, `internal/archtest/**`, CI workflows, `.githooks/**`, `docs/adr/**`) are protected three ways:

- Claude Code `Edit` deny rules.
- `CODEOWNERS`.
- CI.

Goldens update only through an explicit `-update` flag, never in CI, with the reason stated in the same PR.

These guard rails land before any feature code.

## 11. Stack ([ADR 0004](adr/0004-go-single-binary.md), [ADR 0005](adr/0005-sqlite-pure-go.md))

- **Language:** Go, single static binary, no cgo.
- **Libraries:**
  - `modernc.org/sqlite` in WAL mode with `busy_timeout` and `BEGIN IMMEDIATE` writes.
  - `github.com/pressly/goose/v3`.
  - `mvdan.cc/sh/v3`.
  - `github.com/spf13/cobra`.
  - `log/slog`.
- **Release** ([ADR 0014](adr/0014-release-packaging.md)):
  - GoReleaser for macOS, Linux and Windows binaries and a Homebrew tap; the release workflow builds the Docker image from the root Dockerfile.
  - Each release ships a syft SBOM, cosign signatures and GitHub artifact attestations.

### Upgrade triggers to DuckDB

Move analytics to DuckDB if any of these happen:

- Learn or replay takes more than 10 s.
- Event rows exceed 20M.
- An interactive explorer is needed.
- Encryption at rest is required.

## 12. Delivery plan

The repository stays private until week 4, then goes public under Apache-2.0 ([ADR 0016](adr/0016-apache-2-open-core.md)).

| Week | Deliverable |
|---|---|
| 1 | Guard rails first: `make check`, `archtest`, `.golangci.yml`, AGENTS.md, CLAUDE.md, protected guard files, `commit-msg` hook. Then `serve`, `token`, the ingest pipeline, `events.db` and TLS. Recruit three design-partner teams and connect their telemetry |
| 2 | `rules` matcher with the conformance suite, `bashcmd`, `learn`, `suggest` |
| 3 | `replay`, `export` with merge and report |
| 4 | Release pipeline, README, public repo, demo using design-partner data |

**Success target for the experiment:**

- Three partner teams are connected.
- Each team merges at least one Dwarpal-generated rule PR.
- Replay shows a material drop in permission pop-ups.
