# Solo onboarding design

Status: draft for owner review. Date: 2026-12-09.

## Goal

A solo developer goes from download to a reviewed set of least-privilege Claude Code
permission rules with a handful of commands and no hand-written YAML or JSON.

```
dwarpal init
dwarpal client setup
dwarpal serve                      # trial, foreground
dwarpal service install            # daily use, opt-in
claude --permission-mode default   # approve pop-ups as usual
dwarpal doctor
dwarpal report --repos ~/code --out ./dwarpal-out
```

This is the first slice of the onboarding redesign. Team servers, per-developer tokens, the
managed-settings drop-in and the learner `permission_mode` filter are separate specs.

## Decisions

| # | Decision | Why |
|---|---|---|
| 1 | Solo runs the native binary on `127.0.0.1`. Docker stays the documented way to run a shared team server. | Single-process tools document a native install first. Docker adds a second piece for solo users, because client setup must run on the host anyway. |
| 2 | Solo uses plain HTTP on loopback, with a token and Host and Origin checks. TLS stays mandatory off loopback. | ADR 0012 already allows loopback HTTP. The attacks on a localhost service (browser requests, DNS rebinding) are stopped by Host and Origin checks plus a token, in either run mode. |
| 3 | The server stays running through an explicit opt-in `service install`. Trial use is a foreground `serve`. | An auto-installed LaunchAgent or user unit is a persistence mechanism, so it must be explicit and reversible. |
| 4 | `client setup` edits `~/.claude/settings.json` after a diff and a confirmation. | Pasting JSON is the error-prone step this design removes. |
| 5 | `report` writes only to an output folder. | Matches ADR 0010. No new write path into project settings. |
| 6 | Config and data live in per-user OS-native directories. | Follows platform convention. |
| 7 | Everything ships in the one `dwarpal` binary. | No second artifact to sign and release. |
| 8 | The token plaintext lives in a 0600 file in the config directory. | The server keeps only a hash, and the client helper needs the plaintext on the same machine. |
| 9 | `init` writes a solo config. Built-in thresholds stay strict. | `min_developers: 3` stays safe for teams. Solo values are written explicitly. |
| 10 | `service install` writes the unit and prints the enable command. It never runs it. | No process spawning, no `os/exec` exemption, and the user sees what persists. |
| 11 | New packages: core `clientsetup` and shell `service`. | One feature per package, per ADR 0017. |

## Commands

### `init`

- Creates the per-user config and data directories at 0700.
- Writes `dwarpal.yaml` with `listen: 127.0.0.1:4318`, plain HTTP, `min_developers: 1` and
  `min_calls: 3`.
- Creates the ingest token. The SHA-256 hash goes to the database. The plaintext goes once to
  `ingest-token` (0600) in the config directory, outside `data_dir`.
- Idempotent. It never replaces an existing token or config without an explicit flag.
- No certificate and no CA.

### `client setup`, `client undo`, `client token`

- `client setup` merges the telemetry env block and an `otelHeadersHelper` entry into
  `~/.claude/settings.json`.
  - It touches only env and helper entries. It adds no hooks and no other executable keys.
  - It shows a unified diff of every change and asks before writing. `--yes` skips the prompt.
    Without a TTY, `--yes` is required.
  - It re-reads the file after the prompt and aborts if the file changed since the plan.
  - It writes a 0600 backup, then the new file atomically (temp file and rename). Unknown keys
    and key order are preserved.
  - `--dry-run` prints the diff and writes nothing.
  - Invalid JSON in the existing file: refuse and write nothing.
  - A conflicting existing telemetry key appears in the diff and needs confirmation.
- `client undo` restores the backup.
- `client token` is the helper Claude Code runs. It prints the header JSON from the token file.
  It refuses to read a file that is group or world readable.
- `token rotate` also rewrites the token file when one exists in the per-user config directory,
  so the helper never sends a stale token. It still prints the new token once.

### `doctor`

Read-only. It checks that the server is reachable (reusing the healthcheck probe), the token is
accepted, the client settings are in place, and when the last event arrived. It also warns when
events have arrived but none is an approved permission pop-up, which is what auto mode and
`--dangerously-skip-permissions` produce, because those teach nothing. It reads this from stored
events only. It does not inspect the running Claude session.

### `report`

Runs `suggest`, then `replay`, then `export` into `--out`, and prints a plain summary and the
diff. Replay is a mandatory gate: if it fails, the command stops with exit code 2 and no flag
skips it. Each job takes the lock separately, so `report` is not one atomic step. That is fine,
because `export` re-replays the exact rules it writes (ADR 0010). `--repos` stays required.

### `service install`, `service uninstall`

Per-user only (macOS LaunchAgent, Linux `systemd --user` unit). The unit holds no secrets. The
command writes the unit, shows it, and prints the exact enable command (`launchctl bootstrap`
or `systemctl --user enable --now`) for the user to run. `uninstall` removes the unit. On Windows
the command returns a clear "unsupported" error at runtime. The Windows release still builds.

## Server changes

- Built-in default `listen` becomes `127.0.0.1:4318`. Today `:4318` without TLS fails
  validation, so a default config does not boot. Team servers set an explicit address and TLS.
- `public_url` is optional in plain loopback mode and is derived from `listen`.
- Host check, one code path driven by config. It compares the hostname only, never the port.
  `127.0.0.1`, `localhost` and `::1` are always accepted, and in TLS mode the host of
  `public_url` is accepted too. Anything else gets 421. DNS rebinding needs an attacker-chosen
  hostname, so the port adds nothing, and ignoring it keeps published container ports (Compose
  `DWARPAL_PORT`) and the existing docker-e2e script working. Handler tests send a correct Host.
  There is no test-only bypass.
- Origin check. Any request with an `Origin` header gets 403. OTLP exporters send none.
- `/healthz` stays unauthenticated and returns only `ok`.

## Components

| Unit | Kind | Job |
|---|---|---|
| `internal/clientsetup` (new) | core, pure | Current settings bytes and desired telemetry values in; new bytes, a unified diff and a change list out. Builds the helper JSON. Reuses `export`'s telemetry env and JSON merge. |
| `internal/service` (new) | shell | Builds unit text for macOS and Linux and writes the file. |
| `internal/config` | shell | New default listen. Resolves per-user config and data directories. Optional `public_url` in loopback mode. |
| `cmd/dwarpal` | shell | `init`, `client`, `doctor`, `report`, `service`. |
| `internal/jobs` | shell | No new job. `report` calls `Suggest`, `Replay`, `Export`. |

## Paths and permissions

- macOS: config, `dwarpal.yaml` and `ingest-token` in `~/Library/Application Support/dwarpal/`;
  database in `~/Library/Application Support/dwarpal/data/`.
- Linux: config in `os.UserConfigDir()/dwarpal` (`~/.config/dwarpal`); database in
  `$XDG_DATA_HOME/dwarpal` or `~/.local/share/dwarpal`.
- Windows is not a solo target. With no `--config` and no `DWARPAL_CONFIG`, the commands fail
  with a clear "pass --config" error. The release still builds Windows.
- `--data-dir` overrides the data directory. The token file is never inside `data_dir`, because
  `data_dir` is what gets backed up.
- Directories 0700, files 0600. `store.Open` already refuses anything looser, so `init` must
  create directories with 0700.
- Backup and restore stay as documented in `docs/operations.md`. A live-database snapshot command
  is out of scope.

## Errors and privacy

- Errors wrap as `fmt.Errorf("<op>: %w", err)`. Sentinels live in the owning package.
- No error or log line contains the token, settings contents or telemetry values.
- Downloads are verified. The release publishes checksums and attestations, and the README shows
  `gh attestation verify`.

## Testing

TDD, tests first.

- `clientsetup`: idempotent merge, unknown keys and order preserved, golden diff, a fuzz test on
  settings parsing.
- Ingest: 421 for a bad Host, 403 for any `Origin`, pass-through for a valid request.
- Token file: mode check, and a test that the plaintext appears in no log or error.
- End to end: `init`, `client setup` (temporary HOME), `serve`, one event, `report`.
- Existing docker-e2e and explicit-config paths stay green.

## Owner actions (guard files)

- Write one superseding ADR that lists the new commands (ADR 0011 is already missing
  `healthcheck` and `version`), amends 0001 and 0015 to allow the opt-in write to a user settings
  file, and adds the Host and Origin rules and the token file to 0012.
- Add `clientsetup` (may import `export`) and `service` to the archtest table.
- Add `internal/service` to the `[core]` forbidigo exclusion path in `.golangci.yml` (today it
  lists only `config`, `store`, `ingest`, `jobs`, `archtest` and `cmd/dwarpal`). `doctor` needs no
  change there, because it reuses the healthcheck probe.

## Checks before the plan commits to the design

1. Do OTLP env settings and `otelHeadersHelper` in the user's `~/.claude/settings.json` work?
   `docs/operations.md` says managed settings only. Research says user settings work. Untested.
   If this fails, `client setup` has no valid target and the delivery path must change.
2. Does Claude Code recover when the receiver is down at startup?
3. Does Claude Code send a Host header the allowlist accepts, and do the healthcheck probe and
   the docker-e2e script still pass with the hostname-only Host check?

## Out of scope

Per-developer tokens, the managed-settings drop-in, the learner `permission_mode` filter, Windows
service support, auto-start without `service install`, OS keychain storage.
