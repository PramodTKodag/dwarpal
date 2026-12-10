# 0019. Solo onboarding: client setup, Host and Origin rules, local token file

- Status: accepted
- Date: 2026-12-10
- Amends: [0001](0001-learner-and-exporter-not-enforcer.md), [0011](0011-cli-only.md), [0012](0012-tls-and-ingest-token.md), [0015](0015-repo-path-resolution.md)

## Context

A solo developer should reach a working setup in one terminal, without a team server, MDM or Docker. The manual path is a dozen steps and a hand edit of `~/.claude/settings.json`.

A spike (`docs/superpowers/notes/2026-12-09-otlp-user-settings-spike.md`) showed that Claude Code reads the OTLP environment variables and `otelHeadersHelper` from the user's own `~/.claude/settings.json`. The Claude Code docs say the same: set them "in managed settings, or have each developer set them in their shell or `~/.claude/settings.json`". Earlier Dwarpal docs said managed settings only, which was wrong.

## Decision

- **Commands (amends 0011):** v1 ships `serve`, `token create` and `token rotate`, `suggest`, `replay`, `export`, `healthcheck`, `version`, `init`, `setup` (runs `init`, then `client setup`, with the same diff and confirmation), `client setup`, `client undo` and `client token`, `doctor`, `report`, and `service install` and `service uninstall`. There is still no web UI.
- **Opt-in write to user settings (amends 0001 and 0015):**
  - `client setup` may edit the developer's own `~/.claude/settings.json`. It merges only the telemetry `env` keys and `otelHeadersHelper`. It writes no hooks and no permission rules.
  - It shows a diff of the masked old content against the new, and asks for confirmation (`--yes` is required without a terminal). It keeps a one-time backup in the config directory and writes atomically. It refuses a symlinked file.
  - `client undo` restores the backup.
  - Dwarpal still runs no enforcement path, hook or proxy. `export` and `report` still write only to an output folder (0010).
- **Host and Origin rules (adds to 0012):**
  - The ingest server compares the hostname only, never the port. `127.0.0.1`, `localhost` and `::1` are always accepted. In TLS mode the `public_url` host is accepted too. Any other Host gets 421.
  - Any request that carries an `Origin` header gets 403. OTLP exporters send none.
  - `/healthz` stays unauthenticated and returns only `ok`.
  - Plain HTTP on loopback stays allowed (0012). A solo config listens on `127.0.0.1:4318`.
- **Token file (adds to 0012):**
  - The server still stores only the token hash.
  - The plaintext copy lives only in `ingest-token`, mode 0600, in the per-user config directory, never inside `data_dir`.
  - `token rotate` rewrites that file when it exists. `client token` refuses a group- or world-readable file.
  - Running Claude Code sessions keep the old token until they restart or the helper refresh interval passes (default 29 minutes).
- **Per-user layout and service:**
  - Config and token go in the OS per-user config directory, data in the per-user data directory. On Windows every command needs `--config`.
  - `service install` writes a per-user LaunchAgent or systemd user unit that holds no secrets, and prints the one command that enables it. It never runs it.
- **Packages (per 0017):** a pure core package `clientsetup` (may import `export`) and a shell package `service`.

## Consequences

- A solo developer runs `setup` (or `init` then `client setup`), `serve`, then `report`. A team server keeps the managed-settings path unchanged.
- The Docker image and compose flow are unchanged. The Host check accepts loopback names, so the container healthcheck and the end-to-end script keep working.
- Dwarpal now writes to a developer's own settings file, but only on request, with a visible diff and an undo.
- A reverse proxy in front of a team server must forward a Host that matches `public_url`.
- Windows is not a solo target yet: no `service install`, and explicit config paths only.

## Alternatives rejected

- **Docker as the solo default:** client setup must edit host files anyway, so Docker adds a second piece. A loopback binary is as isolated for a localhost service.
- **TLS on loopback:** a local CA adds trust-store changes for no gain against a same-machine caller. Host and Origin checks plus a token cover browser and rebinding attacks.
- **Writing hooks or permission rules from `client setup`:** that would move Dwarpal toward enforcement (0001).
- **Token in the OS keychain:** deferred. A 0600 file in the config directory matches common local tools.
- **Per-developer tokens and a managed-settings drop-in:** deferred to the team path.

## Enforced by

- `internal/archtest` (`clientsetup` is core and may import only `export`; `service` is shell; only `cmd/dwarpal` imports cobra and only `ingest` and `cmd/dwarpal` import `net/http`)
- `internal/ingest` (tests for the Host and Origin rules)
- `.golangci.yml` (forbidigo still bans outbound HTTP clients and dialing; `service` is exempt from the core-purity message like the other shell packages)
