# Solo Onboarding Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A solo developer goes from download to a reviewed set of least-privilege Claude Code permission rules with `init`, `client setup`, `serve`, `doctor` and `report`, and never writes YAML or JSON by hand.

**Architecture:** The native binary serves plain HTTP on `127.0.0.1:4318` with a token plus Host and Origin checks. A new pure core package `internal/clientsetup` plans the edit to `~/.claude/settings.json` by reusing `export`'s telemetry env and ordered-JSON merge; `cmd/dwarpal` does the file I/O, prompts and backups. A new shell package `internal/service` writes a per-user LaunchAgent or `systemd --user` unit and prints the enable command; it never runs it.

**Tech Stack:** Go 1.26, cobra, `go.yaml.in/yaml/v3`, `github.com/aymanbagabas/go-udiff` (all already pinned). No new dependency.

**Spec:** `docs/superpowers/specs/2026-12-09-solo-onboarding-design.md`

## Global Constraints

- Greenfield: no users, no backward compat, no migrations, no shims, no temporary fixes or workarounds, no test-only bypass flags. Sustainable industry-standard solution, smallest correct diff, no over-engineering.
- AGENTS.md hard rules: core packages pure (no I/O, `time.Now`, randomness, processes); effects only in `config`, `store`, `ingest`, `jobs`, `cmd/dwarpal` and the new shell package `service`; errors `fmt.Errorf("<op>: %w")`; sentinels in the owning package; `slog` only; only `cmd/dwarpal` imports cobra; only `ingest` and `cmd/dwarpal` import `net/http`; no cgo; no outbound network; never log or return in errors commands, paths, tokens, emails or attribute values; TDD; Conventional Commits; commits carry NO AI attribution of any kind (no `Co-Authored-By`, no "Generated with"); work on a branch, never push to `main`, never merge; never read or write `.env` files.
- Guard files are never edited by the implementer: `.golangci.yml`, `internal/archtest/`, `.github/`, `docs/adr/`, `.githooks/`, `.claude/settings.json`. If one blocks a task, stop and ask the owner.
- Verification: each task runs its own package tests with `make test PKG=./<pkg>`; the whole plan ends with `make check`. Make-only dev container: never run `docker` or `go` directly on the host outside `make`.
- No error or log line contains the token, settings contents or telemetry values (spec, "Errors and privacy").
- Directories 0700, secret files 0600. The token file is never inside `data_dir`.
- Built-in learn thresholds stay strict (`min_developers: 3`, `min_calls: 10`); only the file `init` writes uses `min_developers: 1`, `min_calls: 3`.

## Owner prerequisites (guard files; the implementer never edits these)

Any task that needs one says **Blocked until OP-n**. Tasks 1-7 need none and come first.

- **OP-1** Write one superseding ADR: list the new commands (`init`, `client setup|undo|token`, `doctor`, `report`, `service install|uninstall`; ADR 0011 also lacks `healthcheck` and `version`); amend ADR 0001 and ADR 0015 to allow the opt-in, confirmed write to the user's `~/.claude/settings.json`; add to ADR 0012 the Host rule (hostname only; `127.0.0.1`, `localhost`, `::1` always; the `public_url` host in TLS mode; else 421), the Origin rule (any `Origin` → 403) and the 0600 token file in the config directory. Needed before the PR that contains Task 8 merges.
- **OP-2** `internal/archtest/archtest_test.go` table: add `"internal/clientsetup": {kind: core, internal: []string{"export"}}`, `"internal/service": {kind: shell}`, and add `"clientsetup"` and `"service"` to the `internal` list of the `"cmd/dwarpal"` row.
- **OP-3** `.golangci.yml` line 70: add `service` to the `[core]` forbidigo exclusion path, i.e. `^(internal/(config|store|ingest|jobs|service|archtest)|cmd/dwarpal)/`.
- **OP-4** Confirm that `.github/scripts/docker-e2e.sh` needs no change for the Host rule. Expected none: it sends `Host: 127.0.0.1:<port>` (always accepted) and its config is TLS with `public_url: https://localhost:<port>`. Task 4 adds a test that reproduces this exact pattern.

## File map

| File | Task | Responsibility |
|---|---|---|
| `docs/superpowers/notes/2026-12-09-otlp-user-settings-spike.md` (new) | 1 | Spike evidence |
| `internal/config/config.go` | 2, 6 | Default listen, derived `public_url`, `SoloYAML` |
| `internal/config/userdirs.go` (new) | 3 | Per-user config and data directories |
| `cmd/dwarpal/root.go` | 3, 6, 7, 9, 10, 11 | Config path resolution, command registration |
| `internal/ingest/handler.go`, `server.go` | 4 | Host and Origin checks, `NewHandler(cfg, ...)` |
| `internal/export/company.go`, `jsonobject.go`, `setkeys.go` (new) | 5 | Exported `EnvVar`, `TelemetryEnv`, `ValidIngestToken`, `EnvOTLPHeaders`, `SetStringKeys`, `EnvOverrides`, `MaskEnvSecretsRaw` |
| `cmd/dwarpal/fileerror.go`, `regularfile.go`, `atomicfile.go`, `tokenfile.go`, `init.go` (new) | 6 | Path-free file errors, no-follow reads, atomic writes, token file, `init` |
| `cmd/dwarpal/report.go` (new), `export.go` | 7 | `report` |
| `internal/clientsetup/clientsetup.go` (new) | 8 | Pure settings plan, helper JSON, helper command |
| `cmd/dwarpal/client.go`, `settingsfile.go`, `confirm.go` (new) | 9 | `client setup|undo|token` |
| `internal/store/store.go` | 10 | `OpenReadOnly` for doctor |
| `cmd/dwarpal/doctor.go` (new) | 10 | `doctor` |
| `internal/service/service.go` (new), `cmd/dwarpal/service.go` (new) | 11 | Unit files |
| `cmd/dwarpal/solo_e2e_test.go` (new) | 12 | End to end |
| `README.md`, `docs/operations.md`, `docs/design.md`, `AGENTS.md`, `docs/plans/2026-12-08-shared-contracts.md` | 4, 6-13 | Docs |

---

### Task 1: Spike — user-level OTLP settings and `otelHeadersHelper`

Manual. No product code. It answers spec "Checks before the plan commits to the design" 1-3.

**Files:**
- Create: `docs/superpowers/notes/2026-12-09-otlp-user-settings-spike.md`

**Interfaces:**
- Consumes: a host-native `dwarpal` binary. `make build` builds inside the Linux dev container, so its `bin/dwarpal` cannot run on macOS. Use `make release-snapshot` (goreleaser snapshot of all six OS/arch pairs into `dist/`; no publish, sign or announce) and take this machine's binary from `dist/dwarpal_<os>_<arch>*/dwarpal` (Step 2 sets `$BIN`).
- Produces: evidence that Tasks 6 and 8-13 rely on: (a) OTLP env plus `otelHeadersHelper` in `~/.claude/settings.json` deliver authenticated events; (b) the helper value is run by a shell, so a command with quoted arguments and a path containing a space works; (c) receiver-down behavior; (d) which header wins when both `OTEL_EXPORTER_OTLP_HEADERS` and `otelHeadersHelper` set `Authorization`; (e) the `Host` header Claude Code sends and that it sends no `Origin`; (f) when Claude Code runs the helper (session start, then once per refresh interval) and that a running session keeps sending the cached header until then.

Sources to cite in the note (the spike is what proves them):
- https://code.claude.com/docs/en/monitoring-usage
- https://code.claude.com/docs/en/settings
- https://code.claude.com/docs/en/settings-reference (if the settings page splits it out)

- [ ] **Step 1: Back up the real user settings**

```bash
SPIKE="/tmp/dwarpal spike"   # the space is deliberate: it tests quoting in the helper
mkdir -p -m 0700 "$SPIKE"
if [ -e ~/.claude/settings.json ]; then
  cp -p ~/.claude/settings.json "$SPIKE/settings.backup" && cmp ~/.claude/settings.json "$SPIKE/settings.backup" && echo "backup verified"
else
  touch "$SPIKE/no-settings-before-spike" && echo "no settings.json before the spike"
fi
```

Do not go on unless it printed "backup verified" or "no settings.json before the spike".

- [ ] **Step 2: Start a throwaway receiver with a token**

```bash
make release-snapshot
OS=$(uname -s | tr '[:upper:]' '[:lower:]')
ARCH=$(uname -m | sed 's/x86_64/amd64/;s/aarch64/arm64/')
BIN=$(ls -d "$PWD"/dist/dwarpal_"$OS"_"$ARCH"*/dwarpal)   # e.g. dist/dwarpal_darwin_arm64_v8.0/dwarpal
"$BIN" version                                              # must run on this host
printf 'listen: 127.0.0.1:4318\ndata_dir: "%s/data"\n' "$SPIKE" > "$SPIKE/dwarpal.yaml"
"$BIN" --config "$SPIKE/dwarpal.yaml" token create > "$SPIKE/token"
chmod 600 "$SPIKE/token"
cat > "$SPIKE/helper.sh" <<'EOF'
#!/bin/sh
# usage: helper.sh --token-file <path>; appends each run's time (never the token) for check (f)
[ "$1" = "--token-file" ] || exit 64
date -u +%H:%M:%S >> "$(dirname "$2")/helper-runs.log"
printf '{"Authorization":"Bearer %s"}\n' "$(cat "$2")"
EOF
chmod 700 "$SPIKE/helper.sh"
"$BIN" --config "$SPIKE/dwarpal.yaml" --log-level debug serve
```

Set `SPIKE` and `BIN` the same way in every terminal the later steps use.

Leave `serve` running in its own terminal.

- [ ] **Step 3: Write user-level settings by hand (exactly what `client setup` will write)**

Merge into `~/.claude/settings.json` (keep every other key):

```json
{
  "env": {
    "CLAUDE_CODE_ENABLE_TELEMETRY": "1",
    "OTEL_LOGS_EXPORTER": "otlp",
    "OTEL_EXPORTER_OTLP_PROTOCOL": "http/protobuf",
    "OTEL_EXPORTER_OTLP_ENDPOINT": "http://127.0.0.1:4318",
    "OTEL_LOG_TOOL_DETAILS": "1",
    "OTEL_METRICS_INCLUDE_REPOSITORY": "true"
  },
  "otelHeadersHelper": "'/tmp/dwarpal spike/helper.sh' --token-file '/tmp/dwarpal spike/token'"
}
```

Check that no managed settings file and no shell `OTEL_*` variable is set (`env | grep OTEL_` prints nothing), so only user settings are in play.

- [ ] **Step 4: Check (a) and (b) — authenticated delivery from user settings**

In a scratch git repo: `claude --permission-mode default`, ask it to run `ls`, approve the pop-up, then exit.
Expected in the `serve` log: a debug line `"msg":"ingested"` with `"events"` ≥ 1, and no `"ingest rejected request","status":401` line. Then:

```bash
"$BIN" --config "$SPIKE/dwarpal.yaml" suggest | head -5
```

Record: Claude Code version (`claude --version`), OS, the `ingested` log line (counts only), and whether any 401 appeared.

- [ ] **Step 5: Check (e) — Host and Origin on the wire**

Stop `serve`. Run `nc -l 127.0.0.1 4318 | head -20 > "$SPIKE/raw.txt"`, start `claude`, run one approved tool call, wait for `nc` to exit. Record from `raw.txt` the `Host:` line and whether any `Origin:` line exists. Do **not** copy the `Authorization` line into the note.

- [ ] **Step 6: Check (c) — receiver down**

With `serve` stopped: start `claude`, run one approved tool call; record whether Claude Code shows an error, hangs or carries on. Start `serve`, run another approved call in the same session; record whether events arrive (and whether the earlier ones arrive late or are dropped).

- [ ] **Step 7: Check (d) — static header versus helper**

Add `"OTEL_EXPORTER_OTLP_HEADERS": "Authorization=Bearer dwp_wrong"` to `env`, restart `claude`, run one approved call. A `status":401` line means the static header won; an `ingested` line means the helper won. Remove the key again.

- [ ] **Step 7b: Check (f) — helper caching and refresh**

Start `claude`, run one approved call, exit: `helper-runs.log` must gain a line at session start. Start `claude` again and keep it open. In another terminal rotate: `"$BIN" --config "$SPIKE/dwarpal.yaml" token rotate > "$SPIKE/token"`. Run one approved call in the open session. Record whether `serve` logs `status":401` (the session still sends the cached old token) and whether `helper-runs.log` gained a line. Find the helper refresh interval setting in the cited docs, start a session with it set short, repeat, and record after how long events are accepted again. Task 6's rotate message and Task 13's docs say exactly what this check shows.

- [ ] **Step 8: Restore settings, then clean up**

Restore first and verify. Delete nothing until the restore is proven.

```bash
if [ -f "$SPIKE/settings.backup" ]; then
  cp -p "$SPIKE/settings.backup" ~/.claude/settings.json && cmp "$SPIKE/settings.backup" ~/.claude/settings.json && echo "restore verified"
elif [ -f "$SPIKE/no-settings-before-spike" ]; then
  mv ~/.claude/settings.json "$SPIKE/settings.spike-written" && echo "restore verified (no settings.json before the spike)"
fi
```

If it did not print "restore verified", stop and restore `~/.claude/settings.json` by hand from `$SPIKE`. Only after "restore verified", and after the owner confirms nothing else was put there, remove the spike directory (it holds only the spike's own files): `rm -rf "/tmp/dwarpal spike"`.

- [ ] **Step 9: Write the evidence note**

Sections: Environment (Claude Code version, OS, date); Procedure (link to this task); Results (a)-(f), each PASS/FAIL with the recorded evidence; Doc citations (the three URLs, quoting the sentence that says env and `otelHeadersHelper` are read from any settings file); Consequences (which docs lines Task 13 corrects; whether Task 8 must warn about a static `OTEL_EXPORTER_OTLP_HEADERS`).

- [ ] **Step 10: STOP condition**

If (a) or (b) fails, stop the plan here. Commit the note, report to the owner, and do not start Task 8 onward: `client setup` would have no valid target and the delivery path must be redesigned. (Tasks 2-7 stay valid either way.) If (c) shows Claude Code fails hard with the receiver down, report it to the owner before Task 13, because the quick start must then put `serve` before `claude`.

- [ ] **Step 11: Commit**

```bash
git add docs/superpowers/notes/2026-12-09-otlp-user-settings-spike.md
git commit -m "docs: record user-settings OTLP and otelHeadersHelper spike"
```

---

### Task 2: config — loopback default listen and derived `public_url`

**Files:**
- Modify: `internal/config/config.go:17-26` (field comments), `:56-68` (`Defaults`), `:71-90` (`Load`)
- Test: `internal/config/config_test.go`
- Modify: `docs/plans/2026-12-08-shared-contracts.md:281-282,316`

**Interfaces:**
- Consumes: nothing new.
- Produces: `config.Defaults().Listen == "127.0.0.1:4318"`; after `config.Load`, a plain-HTTP loopback config with no `public_url` and a non-zero port has `PublicURL == "http://<loopback literal>:<port>"` (`localhost` becomes `127.0.0.1`, matching what `serve` binds). Port 0 derives nothing (cmd tests use `127.0.0.1:0`, `cmd/dwarpal/main_test.go:110`). TLS configs keep an empty `PublicURL`, so `jobs.ErrPublicURLRequired` still guards team exports.

- [ ] **Step 1: Write the failing tests**

Append to `internal/config/config_test.go`:

```go
func TestDefaultsBoot(t *testing.T) {
	c := Defaults()
	if c.Listen != "127.0.0.1:4318" {
		t.Fatalf("default listen = %q, want 127.0.0.1:4318", c.Listen)
	}
	c.DataDir = "/var/lib/dwarpal"
	if err := c.Validate(); err != nil {
		t.Fatalf("a default config must validate: %v", err)
	}
}

func TestLoadDerivesPublicURLOnPlainLoopback(t *testing.T) {
	tests := []struct{ name, listen, want string }{
		{"default listen", "", "http://127.0.0.1:4318"},
		{"ipv4", "127.0.0.1:9000", "http://127.0.0.1:9000"},
		{"localhost is bound as 127.0.0.1", "localhost:4318", "http://127.0.0.1:4318"},
		{"ipv6", "[::1]:4318", "http://[::1]:4318"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body := "data_dir: /var/lib/dwarpal\n"
			if tt.listen != "" {
				body += "listen: \"" + tt.listen + "\"\n"
			}
			got, err := Load(writeConfig(t, body))
			if err != nil {
				t.Fatal(err)
			}
			if got.PublicURL != tt.want {
				t.Fatalf("PublicURL = %q, want %q", got.PublicURL, tt.want)
			}
		})
	}
}

func TestLoadDerivesNothingForPortZero(t *testing.T) {
	got, err := Load(writeConfig(t, "listen: 127.0.0.1:0\ndata_dir: /d\n"))
	if err != nil {
		t.Fatal(err)
	}
	if got.PublicURL != "" {
		t.Fatalf("PublicURL = %q, want empty: port 0 is chosen at bind time", got.PublicURL)
	}
}

func TestLoadKeepsExplicitPublicURL(t *testing.T) {
	got, err := Load(writeConfig(t, "listen: 127.0.0.1:4318\npublic_url: http://localhost:4318\ndata_dir: /d\n"))
	if err != nil {
		t.Fatal(err)
	}
	if got.PublicURL != "http://localhost:4318" {
		t.Fatalf("PublicURL = %q, want the configured value", got.PublicURL)
	}
}

func TestLoadNeverDerivesPublicURLWithTLS(t *testing.T) {
	got, err := Load(writeConfig(t, "listen: \":8443\"\ntls:\n  cert_file: /c\n  key_file: /k\ndata_dir: /d\n"))
	if err != nil {
		t.Fatal(err)
	}
	if got.PublicURL != "" {
		t.Fatalf("PublicURL = %q, want empty: a TLS server names itself", got.PublicURL)
	}
}
```

In `TestLoadAppliesDefaults` (`config_test.go:22-34`) add `want.PublicURL = "http://127.0.0.1:4318"` after `want.DataDir`.

- [ ] **Step 2: Run to verify they fail**

Run: `make test PKG=./internal/config`
Expected: FAIL (`default listen = ":4318"`, `PublicURL = ""`).

- [ ] **Step 3: Implement**

In `config.go`: change the field comments to `// default "127.0.0.1:4318"` and `// URL laptops send to; derived from listen in plain loopback mode; required by export with TLS`. In `Defaults()` set `Listen: "127.0.0.1:4318",`. In `Load`, call `cfg.derivePublicURL()` right before `cfg.Validate()`. Add:

```go
// derivePublicURL fills an empty public_url in plain loopback mode from listen, so a solo
// install needs none. "localhost" becomes 127.0.0.1 because that is what serve binds. With TLS
// the server's public name is unknowable here, so public_url stays empty and export asks for it.
func (c *Config) derivePublicURL() {
	if c.PublicURL != "" || c.TLS.CertFile != "" || c.TLS.KeyFile != "" {
		return
	}
	host, port, err := net.SplitHostPort(c.Listen)
	if err != nil || !IsLoopbackHost(host) {
		return // Validate reports the listen problem
	}
	if port == "0" {
		return // the kernel picks the port at bind time, so no URL can name it now
	}
	if host == "localhost" {
		host = "127.0.0.1"
	}
	c.PublicURL = "http://" + net.JoinHostPort(host, port)
}
```

- [ ] **Step 4: Confirm the cmd tests need no change**

`writeConfig` (`cmd/dwarpal/main_test.go:110`) uses `listen: 127.0.0.1:0`, which derives no `public_url`, so `TestExportCommandNeedsPublicURL` (`export_test.go:130`) still gets `jobs.ErrPublicURLRequired` unchanged. Tests that export use `writeExportConfig`, which sets `public_url`.

- [ ] **Step 5: Run to verify they pass**

Run: `make test PKG=./internal/config` then `make test PKG=./cmd/dwarpal`
Expected: PASS.

- [ ] **Step 6: Update the shared contracts**

In `docs/plans/2026-12-08-shared-contracts.md`: line 281 comment → `// default "127.0.0.1:4318"`; line 282 comment → `// derived from listen in plain loopback mode; required by export with TLS`; after line 316 add `- With no TLS and a loopback listen on a non-zero port, Load derives an empty PublicURL as http://<listen>, with localhost written as 127.0.0.1.`

- [ ] **Step 7: Commit**

```bash
git add internal/config docs/plans/2026-12-08-shared-contracts.md
git commit -m "feat(config): default to loopback listen and derive public_url"
```

---

### Task 3: config — per-user directories and default config path

**Files:**
- Create: `internal/config/userdirs.go`, `internal/config/userdirs_test.go`
- Modify: `cmd/dwarpal/root.go:13-16,39-40,50-59`
- Test: `cmd/dwarpal/main_test.go`
- Modify: `docs/plans/2026-12-08-shared-contracts.md:717` (global flags line)

**Interfaces:**
- Consumes: nothing new.
- Produces:
  - `config.ConfigFileName = "dwarpal.yaml"`, `config.TokenFileName = "ingest-token"`
  - `type config.UserDirs struct{ Config, Data string }`
  - `func config.ResolveUserDirs(goos string, getenv func(string) string) (config.UserDirs, error)`
  - `var config.ErrNoUserDirs`
  - `globals.goos string`, set once in `newRootCmd` to `runtime.GOOS`; every per-user lookup in `cmd/dwarpal` reads it, so the Windows path is testable on the Linux test container.
  - `func (g *globals) configFile() (string, error)` in `cmd/dwarpal`: `--config`, then `DWARPAL_CONFIG`, then `<UserDirs.Config>/dwarpal.yaml`. The current-directory `dwarpal.yaml` fallback is removed. Docker (`DWARPAL_CONFIG` set in the image), Compose and docker-e2e keep working because they always pass an explicit path.
  - **Windows:** there is no per-user default. With no `--config` and no `DWARPAL_CONFIG`, `configFile` returns an error wrapping `config.ErrNoUserDirs` whose text says "pass --config or set DWARPAL_CONFIG". `ErrNoUserDirs` itself names no flag; each caller says only what it is missing (Task 6's `initDataDir` says "pass --data-dir"). This is a runtime check: no build tags, no Windows directories. The Windows release still builds.

- [ ] **Step 1: Write the failing resolver tests**

`internal/config/userdirs_test.go`:

```go
package config

import (
	"errors"
	"testing"
)

func envOf(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func TestResolveUserDirs(t *testing.T) {
	tests := []struct {
		name string
		goos string
		env  map[string]string
		want UserDirs
	}{
		{"macOS", "darwin", map[string]string{"HOME": "/Users/a"},
			UserDirs{Config: "/Users/a/Library/Application Support/dwarpal", Data: "/Users/a/Library/Application Support/dwarpal/data"}},
		{"macOS ignores XDG", "darwin", map[string]string{"HOME": "/Users/a", "XDG_CONFIG_HOME": "/x", "XDG_DATA_HOME": "/y"},
			UserDirs{Config: "/Users/a/Library/Application Support/dwarpal", Data: "/Users/a/Library/Application Support/dwarpal/data"}},
		{"linux defaults", "linux", map[string]string{"HOME": "/home/a"},
			UserDirs{Config: "/home/a/.config/dwarpal", Data: "/home/a/.local/share/dwarpal"}},
		{"linux XDG", "linux", map[string]string{"HOME": "/home/a", "XDG_CONFIG_HOME": "/xc", "XDG_DATA_HOME": "/xd"},
			UserDirs{Config: "/xc/dwarpal", Data: "/xd/dwarpal"}},
		{"linux relative XDG is ignored", "linux", map[string]string{"HOME": "/home/a", "XDG_CONFIG_HOME": "rel", "XDG_DATA_HOME": "rel"},
			UserDirs{Config: "/home/a/.config/dwarpal", Data: "/home/a/.local/share/dwarpal"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ResolveUserDirs(tt.goos, envOf(tt.env))
			if err != nil || got != tt.want {
				t.Fatalf("ResolveUserDirs = %+v, %v; want %+v", got, err, tt.want)
			}
		})
	}
}

func TestResolveUserDirsRefuses(t *testing.T) {
	for _, tt := range []struct{ goos, home string }{{"windows", "/home/a"}, {"linux", ""}, {"darwin", "relative"}} {
		if _, err := ResolveUserDirs(tt.goos, envOf(map[string]string{"HOME": tt.home})); !errors.Is(err, ErrNoUserDirs) {
			t.Errorf("%s HOME=%q: err = %v, want ErrNoUserDirs", tt.goos, tt.home, err)
		}
	}
}
```

- [ ] **Step 2: Run to verify it fails**

Run: `make test PKG=./internal/config`
Expected: FAIL to compile (`undefined: ResolveUserDirs`).

- [ ] **Step 3: Implement the resolver**

`internal/config/userdirs.go`:

```go
package config

import (
	"errors"
	"path/filepath"
)

const (
	// ConfigFileName is the config file in the per-user config directory.
	ConfigFileName = "dwarpal.yaml"
	// TokenFileName holds the ingest token plaintext, next to the config file and never in data_dir.
	TokenFileName = "ingest-token"
	appDirName    = "dwarpal"
)

// ErrNoUserDirs means there is no per-user default: the OS is not macOS or Linux (Windows is
// unsupported here on purpose), or HOME is not an absolute path. Callers add which flag is missing.
var ErrNoUserDirs = errors.New("unsupported: no per-user dwarpal directory (macOS and Linux only, with an absolute HOME)")

// UserDirs are the per-user directories of a solo install.
type UserDirs struct {
	Config string // dwarpal.yaml and ingest-token
	Data   string // default data_dir
}

// ResolveUserDirs returns the OS-native per-user directories. goos and getenv are parameters so
// every platform's layout is testable on any host.
func ResolveUserDirs(goos string, getenv func(string) string) (UserDirs, error) {
	home := getenv("HOME")
	if !filepath.IsAbs(home) {
		return UserDirs{}, ErrNoUserDirs
	}
	switch goos {
	case "darwin":
		dir := filepath.Join(home, "Library", "Application Support", appDirName)
		return UserDirs{Config: dir, Data: filepath.Join(dir, "data")}, nil
	case "linux":
		return UserDirs{
			Config: filepath.Join(xdgBase(getenv("XDG_CONFIG_HOME"), home, ".config"), appDirName),
			Data:   filepath.Join(xdgBase(getenv("XDG_DATA_HOME"), home, ".local", "share"), appDirName),
		}, nil
	default:
		return UserDirs{}, ErrNoUserDirs
	}
}

// xdgBase returns value when it is absolute (the XDG spec ignores relative values), else
// home joined with fallback.
func xdgBase(value, home string, fallback ...string) string {
	if filepath.IsAbs(value) {
		return value
	}
	return filepath.Join(append([]string{home}, fallback...)...)
}
```

- [ ] **Step 4: Run to verify it passes**

Run: `make test PKG=./internal/config`
Expected: PASS.

- [ ] **Step 5: Write the failing CLI tests**

Append to `cmd/dwarpal/main_test.go`:

```go
func TestConfigDefaultsToPerUserDir(t *testing.T) {
	env := map[string]string{"HOME": t.TempDir()}
	dirs, err := config.ResolveUserDirs(runtime.GOOS, func(k string) string { return env[k] })
	if errors.Is(err, config.ErrNoUserDirs) {
		t.Skip("no per-user directories on " + runtime.GOOS)
	}
	if err := os.MkdirAll(dirs.Config, 0o700); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(dirs.Config, config.ConfigFileName),
		"listen: 127.0.0.1:0\ndata_dir: "+filepath.Join(t.TempDir(), "data")+"\n")
	if r := runCLI(t, env, "token", "create"); r.err != nil {
		t.Fatalf("token create with the per-user config: %v", r.err)
	}
}

func TestConfigWithoutHomeOrFlagFails(t *testing.T) {
	r := runCLI(t, nil, "token", "create")
	if !errors.Is(r.err, config.ErrNoUserDirs) {
		t.Fatalf("err = %v, want ErrNoUserDirs", r.err)
	}
}

// testGlobals is a globals for an OS other than the host's; root has no --config flag set.
func testGlobals(goos string, env map[string]string) *globals {
	return &globals{goos: goos, getenv: func(k string) string { return env[k] }, root: &cobra.Command{},
		stdout: io.Discard, stderr: io.Discard}
}

func TestConfigFileOnWindowsNeedsExplicitPath(t *testing.T) {
	if _, err := config.ResolveUserDirs("windows", func(string) string { return "/home/a" }); !errors.Is(err, config.ErrNoUserDirs) {
		t.Fatalf("ResolveUserDirs(windows) = %v, want ErrNoUserDirs", err)
	}
	_, err := testGlobals("windows", map[string]string{"HOME": t.TempDir()}).configFile()
	if !errors.Is(err, config.ErrNoUserDirs) || !strings.Contains(err.Error(), "pass --config") {
		t.Fatalf("configFile on windows = %v, want ErrNoUserDirs telling the user to pass --config", err)
	}
	got, err := testGlobals("windows", map[string]string{configEnv: `C:\dwarpal\dwarpal.yaml`}).configFile()
	if err != nil || got != `C:\dwarpal\dwarpal.yaml` {
		t.Fatalf("configFile with DWARPAL_CONFIG on windows = %q, %v", got, err)
	}
}
```

`main_test.go` already imports `errors`, `io`, `os`, `path/filepath` and `strings`; add `runtime`, `github.com/PramodTKodag/dwarpal/internal/config` and `github.com/spf13/cobra`.

- [ ] **Step 6: Run to verify they fail**

Run: `make test PKG=./cmd/dwarpal`
Expected: FAIL (the per-user config is not found; the second test gets a "no such file" error for `dwarpal.yaml`; `globals` has no field `goos`).

- [ ] **Step 7: Implement `configFile` in `root.go`**

Add `goos string // runtime.GOOS; a field so tests can resolve paths for another OS` to `globals`, and set it in `newRootCmd`: `g := &globals{goos: runtime.GOOS, getenv: getenv, stdout: stdout, stderr: stderr}`. Remove `defaultConfigPath`. Register the flag with an empty default: `root.PersistentFlags().StringVar(&g.configPath, "config", "", "path to dwarpal.yaml (env "+configEnv+"; default: dwarpal.yaml in the per-user config directory)")`. Replace `loadConfig` with:

```go
// configFile resolves the config path: --config, then DWARPAL_CONFIG, then dwarpal.yaml in the
// per-user config directory. Windows has no per-user default, so there it needs one of the first two.
func (g *globals) configFile() (string, error) {
	if g.root.PersistentFlags().Changed("config") {
		return g.configPath, nil
	}
	if env := g.getenv(configEnv); env != "" {
		return env, nil
	}
	dirs, err := config.ResolveUserDirs(g.goos, g.getenv)
	if err != nil {
		return "", fmt.Errorf("config path: pass --config or set %s: %w", configEnv, err)
	}
	return filepath.Join(dirs.Config, config.ConfigFileName), nil
}

// loadConfig loads the config at configFile.
func (g *globals) loadConfig() (config.Config, error) {
	path, err := g.configFile()
	if err != nil {
		return config.Config{}, err
	}
	return config.Load(path)
}
```

Imports: add `path/filepath`, `runtime` (`runtime` is used only in `newRootCmd`).

- [ ] **Step 8: Run to verify they pass**

Run: `make test PKG=./cmd/dwarpal`
Expected: PASS, including every existing test that passes `--config` or `DWARPAL_CONFIG`.

- [ ] **Step 9: Update the shared contracts**

Line 717 → `**Global flags:** \`--config\` (default: \`dwarpal.yaml\` in the per-user config directory, see \`config.ResolveUserDirs\`; env \`DWARPAL_CONFIG\`) and \`--log-level\` (default \`info\`). ...` (rest of the line unchanged).

- [ ] **Step 10: Commit**

```bash
git add internal/config cmd/dwarpal/root.go cmd/dwarpal/main_test.go docs/plans/2026-12-08-shared-contracts.md
git commit -m "feat(config): resolve per-user config and data directories"
```

---

### Task 4: ingest — Host and Origin checks

**Files:**
- Modify: `internal/ingest/handler.go:44-73` (struct, `NewHandler`, `ServeHTTP`)
- Modify: `internal/ingest/server.go:159` (call site)
- Create: `internal/ingest/handler_host_test.go`
- Modify tests (every `httptest.NewRequest` site, `example.com` Host → loopback): `internal/ingest/handler_test.go:60,65,156,184,185,210`, `internal/ingest/privacy_test.go:164`, `internal/ingest/handler_hardening_test.go:56,124,137,252`, `cmd/dwarpal/main_test.go:335,354`, `cmd/dwarpal/healthcheck_test.go:125`
- Modify: `internal/ingest/server_hardening_test.go:288` (the one hand-written raw request: `Host: dwarpal` → `Host: 127.0.0.1`)
- Modify: `docs/plans/2026-12-08-shared-contracts.md:420-422`

**Interfaces:**
- Consumes: `config.Config` (Task 2 semantics), `tlsRequested(cfg)` in `server.go`.
- Produces: `func ingest.NewHandler(cfg config.Config, st *store.Store, r *redact.Redactor, logger *slog.Logger) http.Handler`. Every path (`/v1/logs`, `/healthz`, unknown) answers 421 when the Host's hostname is not allowed, then 403 when any `Origin` header is present, before auth and before reading the body.

- [ ] **Step 1: Write the failing tests**

`internal/ingest/handler_host_test.go`:

```go
package ingest

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/PramodTKodag/dwarpal/internal/config"
)

// teamConfig is a TLS config with the given public_url. (server.go already has a
// tlsConfigFor, so this helper has a different name.)
func teamConfig(publicURL string) config.Config {
	c := config.Defaults()
	c.Listen = ":4318"
	c.TLS = config.TLS{CertFile: "/c", KeyFile: "/k"}
	c.PublicURL = publicURL
	return c
}

func TestHandlerHostCheck(t *testing.T) {
	plain := config.Defaults()
	plainWithURL := config.Defaults()
	plainWithURL.PublicURL = "http://dwarpal.example.test:4318"
	team := teamConfig("https://dwarpal.example.test:8443")
	tests := []struct {
		name string
		cfg  config.Config
		host string
		want int
	}{
		{"ipv4 loopback", plain, "127.0.0.1:4318", http.StatusOK},
		{"port is ignored (published container port)", plain, "127.0.0.1:18443", http.StatusOK},
		{"no port", plain, "127.0.0.1", http.StatusOK},
		{"localhost", plain, "localhost:4318", http.StatusOK},
		{"case-insensitive", plain, "LocalHost:4318", http.StatusOK},
		{"ipv6 loopback", plain, "[::1]:4318", http.StatusOK},
		{"rebinding name", plain, "attacker.example:4318", http.StatusMisdirectedRequest},
		{"trailing dot", plain, "localhost.:4318", http.StatusMisdirectedRequest},
		{"empty", plain, "", http.StatusMisdirectedRequest},
		{"public_url host needs TLS", plainWithURL, "dwarpal.example.test:4318", http.StatusMisdirectedRequest},
		{"public_url host with TLS", team, "dwarpal.example.test:8443", http.StatusOK},
		{"public_url host, other port", team, "dwarpal.example.test", http.StatusOK},
		{"public_url lookalike", team, "dwarpal.example.test.attacker.example", http.StatusMisdirectedRequest},
		{"loopback still allowed with TLS", team, "127.0.0.1:8443", http.StatusOK},
		// docker-e2e: TLS, public_url https://localhost:<port>, probes and posts to https://127.0.0.1:<port>.
		{"docker-e2e pattern", teamConfig("https://localhost:18443"), "127.0.0.1:18443", http.StatusOK},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixtureFor(t, tt.cfg)
			req := httptest.NewRequest(http.MethodGet, HealthPath, nil)
			req.Host = tt.host
			rec := httptest.NewRecorder()
			f.handler.ServeHTTP(rec, req)
			if rec.Code != tt.want {
				t.Fatalf("Host %q: status %d, want %d", tt.host, rec.Code, tt.want)
			}
		})
	}
}

func TestHandlerBadHostStopsBeforeAuthAndStore(t *testing.T) {
	f := newFixture(t)
	req := httptest.NewRequest(http.MethodPost, LogsPath, bytes.NewReader(readFixture(t)))
	req.Host = "attacker.example:4318"
	req.Header.Set("Authorization", "Bearer "+testToken)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusMisdirectedRequest {
		t.Fatalf("status %d, want 421", rec.Code)
	}
	if got := f.calls(t); len(got) != 0 {
		t.Fatalf("stored %d calls from a refused request", len(got))
	}
	if bytes.Contains(f.logs.Bytes(), []byte("attacker.example")) {
		t.Fatal("log echoes the request Host")
	}
}

func TestHandlerRefusesAnyOrigin(t *testing.T) {
	for _, origin := range []string{"http://127.0.0.1:4318", "null", "https://attacker.example", ""} {
		for _, target := range []string{HealthPath, LogsPath} {
			f := newFixture(t)
			req := newLoopbackRequest(http.MethodPost, target, bytes.NewReader(readFixture(t)))
			req.Header["Origin"] = []string{origin}
			req.Header.Set("Authorization", "Bearer "+testToken)
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			f.handler.ServeHTTP(rec, req)
			if rec.Code != http.StatusForbidden {
				t.Fatalf("%s with Origin %q: status %d, want 403", target, origin, rec.Code)
			}
			if got := f.calls(t); len(got) != 0 {
				t.Fatalf("stored %d calls from a browser request", len(got))
			}
		}
	}
}

func TestHandlerValidRequestPassesThrough(t *testing.T) {
	f := newFixture(t)
	if rec := f.post(t, testToken, "application/json", readFixture(t)); rec.Code != http.StatusOK {
		t.Fatalf("status %d, want 200", rec.Code)
	}
	if len(f.calls(t)) == 0 {
		t.Fatal("valid request stored nothing")
	}
}
```

In `handler_test.go`: split the fixture constructor and add the request helper:

```go
// newFixtureWithoutToken is a handler over a store where no ingest token was ever created.
func newFixtureWithoutToken(t *testing.T) *fixture {
	t.Helper()
	return newFixtureFor(t, config.Defaults())
}

// newFixtureFor is a handler built from cfg over a store with no ingest token. Callers that
// need the token create it, as newFixture does.
```

Move the existing body of `newFixtureWithoutToken` into `newFixtureFor(t *testing.T, cfg config.Config) *fixture` and change its last line to `handler: NewHandler(cfg, st, r, logger)`. `TestHandlerHostCheck` needs no token (it probes `/healthz`), so `newFixtureFor` does not set one. Add:

```go
// newLoopbackRequest is httptest.NewRequest with the Host a local exporter sends. httptest's
// default Host, example.com, is refused with 421.
func newLoopbackRequest(method, target string, body io.Reader) *http.Request {
	req := httptest.NewRequest(method, target, body)
	req.Host = "127.0.0.1:4318"
	return req
}
```

Replace `httptest.NewRequest(` with `newLoopbackRequest(` at `handler_test.go:65,156,185,210`, `privacy_test.go:164`, `handler_hardening_test.go:56,124,137,252`. In `server_hardening_test.go:288` (`TestServeShutdownIsBoundedWhenARequestHangs`) change the raw request line `Host: dwarpal\r\n` to `Host: 127.0.0.1\r\n`: with `Host: dwarpal` the request would get 421 before it takes a decode slot, and the test would stop testing a hung decode. A grep for `Host:` and `\r\n` under `internal/` and `cmd/` finds no other hand-written request; the `server_test.go` requests (`postFixture`) go through a real client to `srv.url` (`127.0.0.1:<port>`), so their Host is allowed. Change `handler_test.go:184` to `NewHandler(config.Defaults(), st, r, ...)`. In `cmd/dwarpal/main_test.go:335` add `req.Host = "127.0.0.1:4318"` after `httptest.NewRequest`; at `main_test.go:354` and `healthcheck_test.go:125` pass `config.Defaults()` as the first argument (the healthcheck test server is reached through a real client at `127.0.0.1:<port>`, so its Host is allowed).

- [ ] **Step 2: Run to verify they fail**

Run: `make test PKG=./internal/ingest`
Expected: FAIL to compile (`too many arguments in call to NewHandler`).

- [ ] **Step 3: Implement**

`handler.go`: add `"net"`, `"net/url"` and `"github.com/PramodTKodag/dwarpal/internal/config"` to imports; add `allowedHosts map[string]bool` to `handler`; replace `NewHandler` and the top of `ServeHTTP`:

```go
// NewHandler serves POST /v1/logs: bearer auth (constant-time against the stored hash), decode,
// redact, repopath.Resolve, store.UpsertCalls. Status: 200/400/401/403/404/405/413/415/421/503.
// It also serves GET and HEAD /healthz without auth: 200 "ok" when the store answers a ping, else 503.
// Every request first passes the Host check (421) and the Origin check (403), which stop browser
// requests and DNS rebinding in every run mode. Authentication runs before the body is read, and
// at most maxConcurrentDecodes requests decode at once.
func NewHandler(cfg config.Config, st *store.Store, r *redact.Redactor, logger *slog.Logger) http.Handler {
	return &handler{
		store: st, redactor: r, logger: logger, now: time.Now,
		decodeSlots:  make(chan struct{}, maxConcurrentDecodes),
		allowedHosts: allowedHosts(cfg),
	}
}

// ServeHTTP checks Host and Origin, then routes on the exact path; the query string is never consulted.
func (h *handler) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	if !h.allowedHosts[hostname(req.Host)] {
		h.logger.Warn("request refused: host not allowed", slog.Int("status", http.StatusMisdirectedRequest))
		writeStatus(w, http.StatusMisdirectedRequest)
		return
	}
	if _, browser := req.Header["Origin"]; browser {
		h.logger.Warn("request refused: browser origin", slog.Int("status", http.StatusForbidden))
		writeStatus(w, http.StatusForbidden)
		return
	}
	switch req.URL.Path {
	// ... unchanged cases ...
	}
}

// allowedHosts is the Host allowlist: the loopback names always, and with TLS the host of
// public_url. Only the hostname counts: DNS rebinding needs an attacker-chosen name, so the
// port adds nothing, and ignoring it keeps published container ports working.
func allowedHosts(cfg config.Config) map[string]bool {
	hosts := map[string]bool{"127.0.0.1": true, "localhost": true, "::1": true}
	if tlsRequested(cfg) && cfg.PublicURL != "" {
		if u, err := url.Parse(cfg.PublicURL); err == nil && u.Hostname() != "" {
			hosts[strings.ToLower(u.Hostname())] = true
		}
	}
	return hosts
}

// hostname returns the lowercased host of a Host header value, without port or IPv6 brackets.
func hostname(hostHeader string) string {
	host := hostHeader
	if h, _, err := net.SplitHostPort(hostHeader); err == nil {
		host = h
	} else {
		host = strings.TrimSuffix(strings.TrimPrefix(host, "["), "]")
	}
	return strings.ToLower(host)
}
```

`server.go:159`: `return newHTTPServer(NewHandler(cfg, st, r, logger), tlsCfg, logger), tlsCfg != nil, nil`.

- [ ] **Step 4: Run to verify they pass**

Run: `make test PKG=./internal/ingest` then `make test PKG=./cmd/dwarpal`
Expected: PASS (the healthcheck probe tests stay green: the probe dials `127.0.0.1` or `::1`).

- [ ] **Step 5: Update the shared contracts**

Replace `shared-contracts.md:420-422` with:

```go
// NewHandler serves POST /v1/logs: Host check (421; hostname only; 127.0.0.1, localhost, ::1,
// plus the public_url host with TLS), Origin check (any Origin → 403), bearer auth (constant-time
// vs store hash), decode, redact, repopath.Resolve, store.UpsertCalls.
// Status: 200/400/401/403/404/405/413/415/421/503.
func NewHandler(cfg config.Config, st *store.Store, r *redact.Redactor, logger *slog.Logger) http.Handler
```

- [ ] **Step 6: Commit**

```bash
git add internal/ingest cmd/dwarpal/main_test.go cmd/dwarpal/healthcheck_test.go docs/plans/2026-12-08-shared-contracts.md
git commit -m "feat(ingest): refuse unknown Host with 421 and any Origin with 403"
```

---

### Task 5: export — expose the telemetry env and a key-level settings merge

`clientsetup` (Task 8) needs the telemetry variables, an order-preserving merge of string keys, the override check and a format-keeping mask. This task exports the minimum from `export` so nothing is duplicated.

**Files:**
- Modify: `internal/export/company.go:28-56,58,100-106,132-220`
- Modify: `internal/export/jsonobject.go` (add `setStrings`, `presentKeys`)
- Create: `internal/export/setkeys.go`, `internal/export/setkeys_test.go`
- Test: `internal/export/company_test.go` (`MaskEnvSecretsRaw`)
- Modify: `docs/plans/2026-12-08-shared-contracts.md:632` area (export section)

**Interfaces:**
- Consumes: unexported `parseObject`, `childObject`, `encode`, `(*object).get/set`, `ErrInvalidSettings`.
- Produces (exactly these new exported identifiers):
  - `type export.EnvVar struct{ Name, Value string }` (renames unexported `envVar{name, value}`)
  - `func export.TelemetryEnv(t export.Telemetry) []export.EnvVar` (renames `telemetryEnv`)
  - `func export.ValidIngestToken(token string) bool` (renames `validIngestToken`)
  - `const export.EnvOTLPHeaders = "OTEL_EXPORTER_OTLP_HEADERS"` (renames `envOTLPHeaders`)
  - `func export.EnvOverrides(settings []byte, extra ...string) ([]string, error)` — the env keys present in `settings` among `logsOverrideKeys` (the one list, unexported, also used by `setTelemetryEnv`), then `extra`, in that order; parsed with `parseObject`, so key matching is exact (a lowercase key is a different variable)
  - `func export.MaskEnvSecretsRaw(settings []byte) ([]byte, error)` — `MaskEnvSecrets` without re-encoding: each secret value under the top-level `env` becomes `"***"` in place and every other byte is kept, so a diff shows every byte a rewrite changes on disk. `MaskEnvSecrets` (export's `diff.patch`, deliberately re-encoded) is unchanged
  - `type export.KeyChange struct{ Key string; Replaced bool }` — `Key` is a top-level key or `env.<NAME>`; `Replaced` is false when the key was added
  - `func export.SetStringKeys(existing []byte, env, top []export.EnvVar) (out []byte, changes []export.KeyChange, err error)` — returns `existing` unchanged (not re-encoded) when `changes` is empty

- [ ] **Step 1: Write the failing tests**

`internal/export/setkeys_test.go`:

```go
package export

import (
	"errors"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
)

var (
	testEnv = []EnvVar{{"OTEL_LOGS_EXPORTER", "otlp"}, {"OTEL_EXPORTER_OTLP_ENDPOINT", "http://127.0.0.1:4318"}}
	testTop = []EnvVar{{"otelHeadersHelper", "'/bin/dwarpal' client token"}}
)

func TestSetStringKeysNewFile(t *testing.T) {
	out, changes, err := SetStringKeys(nil, testEnv, testTop)
	if err != nil {
		t.Fatal(err)
	}
	want := "{\n  \"env\": {\n    \"OTEL_LOGS_EXPORTER\": \"otlp\",\n    \"OTEL_EXPORTER_OTLP_ENDPOINT\": \"http://127.0.0.1:4318\"\n  },\n  \"otelHeadersHelper\": \"'/bin/dwarpal' client token\"\n}\n"
	if diff := cmp.Diff(want, string(out)); diff != "" {
		t.Fatalf("output (-want +got):\n%s", diff)
	}
	wantChanges := []KeyChange{{"env.OTEL_LOGS_EXPORTER", false}, {"env.OTEL_EXPORTER_OTLP_ENDPOINT", false}, {"otelHeadersHelper", false}}
	if diff := cmp.Diff(wantChanges, changes); diff != "" {
		t.Fatalf("changes (-want +got):\n%s", diff)
	}
}

func TestSetStringKeysKeepsOtherKeysAndOrder(t *testing.T) {
	in := `{"model":"opus","env":{"API_KEY":"s3cret","OTEL_EXPORTER_OTLP_ENDPOINT":"http://old:1"},"hooks":{"x":[1,2]}}`
	out, changes, err := SetStringKeys([]byte(in), testEnv, testTop)
	if err != nil {
		t.Fatal(err)
	}
	got := string(out)
	for _, want := range []string{`"model": "opus"`, `"API_KEY": "s3cret"`, `"hooks"`} {
		if !strings.Contains(got, want) {
			t.Errorf("lost %s:\n%s", want, got)
		}
	}
	if strings.Index(got, `"model"`) > strings.Index(got, `"env"`) || strings.Index(got, `"env"`) > strings.Index(got, `"hooks"`) {
		t.Errorf("key order changed:\n%s", got)
	}
	if !cmp.Equal(changes[1], KeyChange{"env.OTEL_EXPORTER_OTLP_ENDPOINT", true}) {
		t.Errorf("conflicting endpoint not reported as replaced: %+v", changes)
	}
}

func TestSetStringKeysIsIdempotent(t *testing.T) {
	first, _, err := SetStringKeys([]byte(`{"a":1}`), testEnv, testTop)
	if err != nil {
		t.Fatal(err)
	}
	second, changes, err := SetStringKeys(first, testEnv, testTop)
	if err != nil || len(changes) != 0 || string(second) != string(first) {
		t.Fatalf("second run: changes %+v, err %v, bytes equal %v", changes, err, string(second) == string(first))
	}
}

func TestSetStringKeysNoChangeKeepsBytes(t *testing.T) {
	in := []byte(`{"env":{"OTEL_LOGS_EXPORTER":"otlp","OTEL_EXPORTER_OTLP_ENDPOINT":"http://127.0.0.1:4318"},"otelHeadersHelper":"'/bin/dwarpal' client token"}`)
	out, changes, err := SetStringKeys(in, testEnv, testTop)
	if err != nil || len(changes) != 0 || string(out) != string(in) {
		t.Fatalf("no-op rewrote the file: %q, %+v, %v", out, changes, err)
	}
}

func TestSetStringKeysRefusesInvalidSettings(t *testing.T) {
	for _, in := range []string{`{"a":1,}`, `[]`, `{"env":[]}`, `{"a":"s3cret"`, "\ufeff{}"} {
		_, _, err := SetStringKeys([]byte(in), testEnv, testTop)
		if !errors.Is(err, ErrInvalidSettings) {
			t.Errorf("%q: err = %v, want ErrInvalidSettings", in, err)
		}
		if err != nil && strings.Contains(err.Error(), "s3cret") {
			t.Errorf("error leaks file content: %v", err)
		}
	}
}

func TestEnvOverrides(t *testing.T) {
	in := []byte(`{"env":{"OTEL_EXPORTER_OTLP_HEADERS":"s3cret","otel_exporter_otlp_logs_endpoint":"x",` +
		`"OTEL_EXPORTER_OTLP_LOGS_HEADERS":"s3cret"},"a":{"env":{"OTEL_EXPORTER_OTLP_LOGS_PROTOCOL":"grpc"}}}`)
	got, err := EnvOverrides(in, EnvOTLPHeaders)
	if err != nil {
		t.Fatal(err)
	}
	// Exact keys only (a lowercase name is another variable) and only the top-level env.
	want := []string{"OTEL_EXPORTER_OTLP_LOGS_HEADERS", EnvOTLPHeaders}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Fatalf("overrides (-want +got):\n%s", diff)
	}
	if got, err := EnvOverrides(nil); err != nil || len(got) != 0 {
		t.Fatalf("EnvOverrides(nil) = %v, %v", got, err)
	}
	if _, err := EnvOverrides([]byte(`{"env":"s3cret"}`)); !errors.Is(err, ErrInvalidSettings) || strings.Contains(err.Error(), "s3cret") {
		t.Fatalf("env not an object: %v", err)
	}
}
```

Append to `internal/export/company_test.go`:

```go
func TestMaskEnvSecretsRawKeepsEveryOtherByte(t *testing.T) {
	in := "{\"model\":\"opus\",\n\t\"env\": {\"API_KEY\" :  \"s3cret\", \"OTEL_LOGS_EXPORTER\":\"otlp\", \"N\": 3, \"O\": {\"k\": \"s3cret\"}},\n" +
		"\t\"a\": {\"env\": {\"KEEP\": \"v\"}}}"
	want := "{\"model\":\"opus\",\n\t\"env\": {\"API_KEY\" :  \"***\", \"OTEL_LOGS_EXPORTER\":\"otlp\", \"N\": \"***\", \"O\": \"***\"},\n" +
		"\t\"a\": {\"env\": {\"KEEP\": \"v\"}}}"
	got, err := MaskEnvSecretsRaw([]byte(in))
	if err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff(want, string(got)); diff != "" {
		t.Fatalf("masked (-want +got):\n%s", diff)
	}
}

func TestMaskEnvSecretsRawRefusesLikeMaskEnvSecrets(t *testing.T) {
	if got, err := MaskEnvSecretsRaw(nil); got != nil || err != nil {
		t.Fatalf("MaskEnvSecretsRaw(nil) = %q, %v; want nil, nil", got, err)
	}
	for _, in := range []string{`{"env":"SECRET-VALUE"}`, `{"env":{"A":"SECRET-VALUE"`, `{"env":{"A":"SECRET-VALUE"}} x`} {
		_, err := MaskEnvSecretsRaw([]byte(in))
		if !errors.Is(err, ErrInvalidSettings) || strings.Contains(err.Error(), "SECRET") {
			t.Errorf("%q: err = %v, want ErrInvalidSettings without the value", in, err)
		}
	}
}
```

- [ ] **Step 2: Run to verify it fails**

Run: `make test PKG=./internal/export`
Expected: FAIL to compile (`undefined: EnvVar`, `undefined: SetStringKeys`, `undefined: EnvOverrides`, `undefined: MaskEnvSecretsRaw`).

- [ ] **Step 3: Rename the four identifiers**

In `company.go`: `type envVar struct{ name, value string }` → `type EnvVar struct{ Name, Value string }` with doc `// EnvVar is one settings key and its string value.`; `telemetryEnv` → `TelemetryEnv` (doc: `// TelemetryEnv lists the variables Claude Code needs to send tool-call events, in output order.`), its literals become `{"CLAUDE_CODE_ENABLE_TELEMETRY", "1"}` (positional, unchanged) and `EnvVar{envOTLPHeaders, ...}`; `validIngestToken` → `ValidIngestToken` (doc unchanged, starting `// ValidIngestToken accepts ...`); `envOTLPHeaders` → `EnvOTLPHeaders` (doc: `// EnvOTLPHeaders is the static OTLP headers variable; it carries the ingest token.`; move it out of the unexported const block). Update the callers in `validateTelemetry`, `setTelemetryEnv`, `warnNoIngestToken`, `TelemetryEnv`, and the tests in `internal/export` that use the old names (`company_test.go:65,386`).

- [ ] **Step 4: Add `setStrings` and `presentKeys` and route `setTelemetryEnv` through them**

Append to `jsonobject.go`:

```go
// presentKeys returns the keys o holds, in the order of keys.
func presentKeys(o *object, keys []string) []string {
	var out []string
	for _, k := range keys {
		if _, ok := o.get(k); ok {
			out = append(out, k)
		}
	}
	return out
}

// setStrings sets each value on o, skipping keys that already hold it, and reports the keys it
// changed in input order.
func setStrings(o *object, vars []EnvVar) []KeyChange {
	var changes []KeyChange
	for _, v := range vars {
		old, ok := o.get(v.Name)
		if ok && old == v.Value {
			continue
		}
		o.set(v.Name, v.Value)
		changes = append(changes, KeyChange{Key: v.Name, Replaced: ok})
	}
	return changes
}
```

Replace the first loop of `setTelemetryEnv` (`company.go:141-147`) with:

```go
	for _, c := range setStrings(env, TelemetryEnv(t)) {
		if c.Replaced {
			warnings = append(warnings, fmt.Sprintf(
				"The existing company file set %s to a different value; Dwarpal replaced it.", c.Key))
		}
	}
```

and its `logsOverrideKeys` loop (`company.go:149-154`) with `for _, key := range presentKeys(env, logsOverrideKeys) {` (body unchanged, no `if`).

- [ ] **Step 5: Add `SetStringKeys`, `EnvOverrides` and `MaskEnvSecretsRaw`**

`internal/export/setkeys.go`:

```go
package export

import "fmt"

// KeyChange is one key SetStringKeys added or replaced. Key is a top-level key or "env.<NAME>".
// It names the key only, never a value.
type KeyChange struct {
	Key      string
	Replaced bool // the key held a different value; false means it was added
}

// SetStringKeys sets env entries under "env" and top entries as top-level keys of a settings
// file. Every other key and the order of existing keys are kept. Keys that already hold the
// wanted value are left alone, so repeating a call changes nothing; when nothing changes the
// input bytes are returned as they are. Invalid input wraps ErrInvalidSettings and the error
// never quotes the file.
func SetStringKeys(existing []byte, env, top []EnvVar) (out []byte, changes []KeyChange, err error) {
	root, err := parseObject(existing)
	if err != nil {
		return nil, nil, fmt.Errorf("set settings keys: %w", err)
	}
	envObj, err := childObject(root, "env")
	if err != nil {
		return nil, nil, fmt.Errorf("set settings keys: %w", err)
	}
	for _, c := range setStrings(envObj, env) {
		changes = append(changes, KeyChange{Key: "env." + c.Key, Replaced: c.Replaced})
	}
	if len(changes) > 0 {
		root.set("env", envObj)
	}
	changes = append(changes, setStrings(root, top)...)
	if len(changes) == 0 {
		return existing, nil, nil
	}
	out, err = encode(root)
	if err != nil {
		return nil, nil, fmt.Errorf("set settings keys: %w", err)
	}
	return out, changes, nil
}

// EnvOverrides names the env keys in settings that take precedence over the telemetry Dwarpal
// writes: the logs-specific OTLP keys, then any extra key the caller does not write itself, in
// that order. It reads key names only, never values. Invalid input wraps ErrInvalidSettings.
func EnvOverrides(settings []byte, extra ...string) ([]string, error) {
	root, err := parseObject(settings)
	if err != nil {
		return nil, fmt.Errorf("env overrides: %w", err)
	}
	env, err := childObject(root, "env")
	if err != nil {
		return nil, fmt.Errorf("env overrides: %w", err)
	}
	return append(presentKeys(env, logsOverrideKeys), presentKeys(env, extra)...), nil
}
```

Append to `company.go`, after `MaskEnvSecrets` (add `"encoding/json"` to its imports):

```go
// MaskEnvSecretsRaw is MaskEnvSecrets without re-encoding: each secret value under the top-level
// env is replaced by "***" where it stands and every other byte is kept, so a diff against it
// shows every change a rewrite makes on disk. nil or JSON-whitespace-only input is returned as
// is. Errors never carry a value.
func MaskEnvSecretsRaw(settings []byte) ([]byte, error) {
	if len(bytes.Trim(settings, jsonWhitespace)) == 0 {
		return settings, nil
	}
	root, err := parseObject(settings) // one parser decides what is valid
	if err != nil {
		return nil, fmt.Errorf("mask env: %w", err)
	}
	if _, err := childObject(root, "env"); err != nil {
		return nil, fmt.Errorf("mask env: %w", err)
	}
	spans, err := secretEnvSpans(settings)
	if err != nil {
		return nil, fmt.Errorf("mask env: %w", err)
	}
	out := make([]byte, 0, len(settings))
	last := 0
	for _, sp := range spans {
		out = append(out, settings[last:sp[0]]...)
		out = append(out, `"`+maskedValue+`"`...)
		last = sp[1]
	}
	return append(out, settings[last:]...), nil
}

// secretEnvSpans returns the byte ranges [start, end) of the top-level env values isPublicEnv
// does not name. data has passed parseObject, so env, if present, is an object.
func secretEnvSpans(data []byte) ([][2]int, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	if _, err := dec.Token(); err != nil { // '{'
		return nil, syntaxError(dec)
	}
	for dec.More() {
		key, err := dec.Token()
		if err != nil {
			return nil, syntaxError(dec)
		}
		if key == "env" {
			return envValueSpans(dec)
		}
		var skip json.RawMessage
		if err := dec.Decode(&skip); err != nil {
			return nil, syntaxError(dec)
		}
	}
	return nil, nil
}

// envValueSpans reads the env object at dec. A decoded RawMessage holds the value's exact bytes
// and InputOffset then points just past them, so the span is [offset-len, offset).
func envValueSpans(dec *json.Decoder) ([][2]int, error) {
	if _, err := dec.Token(); err != nil { // '{'
		return nil, syntaxError(dec)
	}
	var spans [][2]int
	for dec.More() {
		nameTok, err := dec.Token()
		if err != nil {
			return nil, syntaxError(dec)
		}
		var value json.RawMessage
		if err := dec.Decode(&value); err != nil {
			return nil, syntaxError(dec)
		}
		if name, _ := nameTok.(string); !isPublicEnv(name) {
			end := int(dec.InputOffset())
			spans = append(spans, [2]int{end - len(value), end})
		}
	}
	return spans, nil
}
```

- [ ] **Step 6: Run to verify they pass**

Run: `make test PKG=./internal/export`
Expected: PASS, including every existing `CompanySettings`, `MaskEnvSecrets` and golden test (behavior unchanged).

- [ ] **Step 7: Update the shared contracts**

In the `internal/export` section of `shared-contracts.md` (near line 632) add the eight exported identifiers with the signatures from this task's Interfaces block.

- [ ] **Step 8: Commit**

```bash
git add internal/export docs/plans/2026-12-08-shared-contracts.md
git commit -m "refactor(export): export telemetry env, key merge, override check and raw mask"
```

---

### Task 6: `dwarpal init`

**Files:**
- Modify: `internal/config/config.go` (add `SoloYAML`), test in `internal/config/config_test.go`
- Create: `cmd/dwarpal/fileerror.go`, `cmd/dwarpal/regularfile.go`, `cmd/dwarpal/atomicfile.go`, `cmd/dwarpal/tokenfile.go`, `cmd/dwarpal/init.go`
- Create: `cmd/dwarpal/openflags_unix.go`, `cmd/dwarpal/openflags_other.go` (mirror `internal/jobs/openflags_*.go`, which are unexported)
- Create: `cmd/dwarpal/tokenfile_test.go`, `cmd/dwarpal/init_test.go`
- Modify: `cmd/dwarpal/root.go:43` (register `newInitCmd(g)`)
- Modify: `cmd/dwarpal/token.go` (`issueToken` keeps an existing token file in sync on rotate; Steps 11-15, own commit)
- Test: `cmd/dwarpal/token_file_sync_test.go` (new)
- Modify: `docs/plans/2026-12-08-shared-contracts.md` command table (`:726-734`)

**Interfaces:**
- Consumes: `config.ResolveUserDirs`, `config.TokenFileName`, `globals.goos`, `(g *globals) configFile()` (Task 3); `export.ValidIngestToken` (Task 5); `newToken()`, `ingest.HashToken`, `store.Open`, `(*store.Store).CreateIngestTokenHash/SetIngestTokenHash/IngestTokenHash`.
- Produces:
  - `func config.SoloYAML(dataDir string) ([]byte, error)`
  - `func fileError(op, name string, err error) error` — wraps a file error under a fixed name (`ingest-token`, `dwarpal.yaml`, `config dir`), dropping the path an `*fs.PathError` or `*os.LinkError` carries and keeping the cause (`errors.Is(err, fs.ErrNotExist)` still works). Same pattern as `jobs.exportError` (`internal/jobs/output.go:100`) and `jobs.readError` (`internal/jobs/repos.go:298`). Every file error in `cmd/dwarpal` added by this plan goes through it.
  - `const nonBlockFlag`, `const readOpenFlags` (unix: `O_NONBLOCK`, `O_NONBLOCK|O_NOFOLLOW`; `!unix`: 0)
  - `func openRegularFile(path, name string) (*os.File, fs.FileInfo, error)` — Lstat refuses a non-regular file (`errNotRegularFile`); opens with `readOpenFlags` (a FIFO swapped in cannot block, a symlink swapped in fails); checks the opened fd is regular and `os.SameFile` with the Lstat (`errFileChanged`). Errors go through `fileError` under `name`. Used by `readTokenFile` and Task 9's `readSettingsFile`
  - `type pendingFile`; `func stageFile(path string, data []byte, perm os.FileMode) (*pendingFile, error)`; `(*pendingFile).commit() error`; `(*pendingFile).discard()` (nil-safe) — a written, synced temp file next to `path`, renamed over it only on `commit`
  - `func writeFileAtomic(path string, data []byte, perm os.FileMode) error` (`stageFile` then `commit`)
  - `func tokenFilePath(configPath string) string` → `filepath.Join(filepath.Dir(configPath), config.TokenFileName)`
  - `func readTokenFile(path string) (string, error)` — `openRegularFile`, then the fd's mode (skipped on Windows, like `store.checkMode`). Sentinels `errTokenFileExposed`, `errTokenFileInvalid`
  - `func (g *globals) initDataDir(flag string) (string, error)` (uses `g.goos`)
  - `func replaceTokenFile(path, token string, setHash func() error) (updated bool, err error)` — with no file at `path` it only runs `setHash`. Otherwise: stage the new file (0600) → `setHash` → rename. Staging or `setHash` failing removes the temp and changes nothing. A rename failing after `setHash` returns an error wrapping `errTokenFileNotUpdated`
  - `func (g *globals) finishRotate(token string, updated bool, err error) error` — prints the token once unless nothing changed; on `errTokenFileNotUpdated` it still prints the token (the server already accepts only it) and returns how to recover
  - `init` flags: `--data-dir`, `--replace-config`, `--replace-token`. `--replace-token` stays because it is the only way to recreate a **lost** token file: `token rotate` updates an existing file but never creates one. A mismatched file is fixed with `token rotate`.
  - `token rotate`: same output as today (the token once on stdout); additionally, when `ingest-token` exists next to the config file (where `init` writes it), `replaceTokenFile` updates it. The stderr notice says what Task 1 check (f) shows: Claude Code caches the helper's output until its refresh interval, so running sessions keep sending the old token and get 401 until they refresh or restart. With no token file, none is created. `token create` is unchanged.
  - **Windows:** with no `--config` and no `DWARPAL_CONFIG`, `init` fails with the `config.ErrNoUserDirs` error wrapped by Task 3's `configFile` ("pass --config or set DWARPAL_CONFIG") before creating anything. With a config path but no `--data-dir`, it fails with `ErrNoUserDirs` wrapped as `init: data dir: pass --data-dir: ...` and does not mention `--config`. No Windows directories are invented.

- [ ] **Step 1: Write the failing `SoloYAML` test**

Append to `internal/config/config_test.go`:

```go
func TestSoloYAMLLoadsAsSoloConfig(t *testing.T) {
	dataDir := "/Users/a b/Library/Application Support/dwarpal/data: #x"
	raw, err := SoloYAML(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(writeConfig(t, string(raw)))
	if err != nil {
		t.Fatalf("Load(SoloYAML): %v", err)
	}
	if cfg.Listen != "127.0.0.1:4318" || cfg.DataDir != dataDir || cfg.Learn.MinDevelopers != 1 || cfg.Learn.MinCalls != 3 ||
		cfg.TLS != (TLS{}) || cfg.PublicURL != "http://127.0.0.1:4318" {
		t.Fatalf("solo config = %+v", cfg)
	}
	if d := Defaults(); d.Learn.MinDevelopers != 3 || d.Learn.MinCalls != 10 {
		t.Fatal("built-in thresholds must stay strict")
	}
}
```

- [ ] **Step 2: Run, watch it fail, implement, run again**

Run: `make test PKG=./internal/config` → FAIL (`undefined: SoloYAML`). Add to `config.go`:

```go
// SoloYAML renders the dwarpal.yaml that init writes for one developer: plain HTTP on loopback
// and learning thresholds one person can meet. The built-in defaults stay strict for teams.
func SoloYAML(dataDir string) ([]byte, error) {
	type learn struct {
		MinDevelopers int `yaml:"min_developers"`
		MinCalls      int `yaml:"min_calls"`
	}
	doc := struct {
		Listen  string `yaml:"listen"`
		DataDir string `yaml:"data_dir"`
		Learn   learn  `yaml:"learn"`
	}{Listen: "127.0.0.1:4318", DataDir: dataDir, Learn: learn{MinDevelopers: 1, MinCalls: 3}}
	body, err := yaml.Marshal(doc)
	if err != nil {
		return nil, fmt.Errorf("solo config: %w", err)
	}
	return append([]byte("# Written by dwarpal init: one developer, this machine only.\n"), body...), nil
}
```

Run: `make test PKG=./internal/config` → PASS.

- [ ] **Step 3: Write the failing token-file tests**

`cmd/dwarpal/tokenfile_test.go`:

```go
package main

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"
)

const fileToken = "dwp_AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"

func TestReadTokenFile(t *testing.T) {
	dir := t.TempDir()
	ok := filepath.Join(dir, "ok")
	writeTestFile(t, ok, fileToken+"\n")
	if err := os.Chmod(ok, 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := readTokenFile(ok); err != nil || got != fileToken {
		t.Fatalf("readTokenFile = %q, %v", got, err)
	}
	for _, mode := range []os.FileMode{0o640, 0o604, 0o644} {
		p := filepath.Join(dir, mode.String())
		writeTestFile(t, p, fileToken+"\n")
		if err := os.Chmod(p, mode); err != nil {
			t.Fatal(err)
		}
		if _, err := readTokenFile(p); !errors.Is(err, errTokenFileExposed) {
			t.Errorf("mode %v: err = %v, want errTokenFileExposed", mode, err)
		}
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(ok, link); err != nil {
		t.Fatal(err)
	}
	if _, err := readTokenFile(link); err == nil {
		t.Error("followed a symlink")
	}
	bad := filepath.Join(dir, "bad")
	writeTestFile(t, bad, "dwp_has space s3cret\n")
	if err := os.Chmod(bad, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := readTokenFile(bad); !errors.Is(err, errTokenFileInvalid) || strings.Contains(err.Error(), "s3cret") {
		t.Errorf("invalid token: err = %v", err)
	}
}

// A FIFO at the token path must fail fast, never block waiting for a writer.
func TestReadTokenFileRefusesFIFOWithoutBlocking(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no FIFOs")
	}
	fifo := filepath.Join(t.TempDir(), "fifo")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { _, err := readTokenFile(fifo); done <- err }()
	select {
	case err := <-done:
		if !errors.Is(err, errNotRegularFile) {
			t.Fatalf("err = %v, want errNotRegularFile", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("readTokenFile blocked on a FIFO")
	}
}

// File errors name a fixed file name, never the path (it can hold a user name).
func TestFileErrorsNameNoPath(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "private-user-name")
	if err := os.Mkdir(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	err := writeFileAtomic(filepath.Join(dir, "ingest-token"), []byte("x"), 0o600)
	if !errors.Is(err, fs.ErrPermission) || strings.Contains(err.Error(), "private-user-name") {
		t.Fatalf("unwritable dir: err = %v, want ErrPermission without the path", err)
	}
	_, err = readTokenFile(filepath.Join(dir, "missing"))
	if !errors.Is(err, fs.ErrNotExist) || strings.Contains(err.Error(), "private-user-name") {
		t.Fatalf("missing file: err = %v, want ErrNotExist without the path", err)
	}
}

func TestWriteFileAtomic(t *testing.T) {
	p := filepath.Join(t.TempDir(), "f")
	for _, body := range []string{"one", "two"} {
		if err := writeFileAtomic(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(p)
		if err != nil || string(got) != body {
			t.Fatalf("content %q, %v", got, err)
		}
	}
	info, err := os.Stat(p)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v, %v", info.Mode().Perm(), err)
	}
	entries, _ := os.ReadDir(filepath.Dir(p))
	if len(entries) != 1 {
		t.Fatalf("temp files left behind: %d entries", len(entries))
	}
}
```

- [ ] **Step 4: Run, watch it fail, implement**

Run: `make test PKG=./cmd/dwarpal` → FAIL (`undefined: readTokenFile`).

`cmd/dwarpal/fileerror.go`:

```go
package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
)

// fileError wraps err for the file called name (a fixed name such as ingest-token, never a
// path). It drops the path of an *fs.PathError or *os.LinkError, which can hold a user name,
// and keeps the cause, so errors.Is(err, fs.ErrNotExist) still works. jobs.exportError and
// jobs.readError do the same for their files.
func fileError(op, name string, err error) error {
	if pathErr, ok := errors.AsType[*fs.PathError](err); ok {
		err = fmt.Errorf("%s: %w", pathErr.Op, pathErr.Err)
	}
	if linkErr, ok := errors.AsType[*os.LinkError](err); ok {
		err = fmt.Errorf("%s: %w", linkErr.Op, linkErr.Err)
	}
	return fmt.Errorf("%s %s: %w", op, name, err)
}
```

`cmd/dwarpal/openflags_unix.go`:

```go
//go:build unix

package main

import "syscall"

// nonBlockFlag keeps opening a FIFO or device from blocking. It does not change reads of a
// regular file.
const nonBlockFlag = syscall.O_NONBLOCK

// readOpenFlags close the window between readTokenFile's Lstat and its open: a FIFO or device
// swapped in does not block the open, and a symlink swapped in fails it.
const readOpenFlags = nonBlockFlag | syscall.O_NOFOLLOW
```

`cmd/dwarpal/openflags_other.go`:

```go
//go:build !unix

package main

// readOpenFlags is empty where the platform has no O_NOFOLLOW; readTokenFile's SameFile check
// still refuses a file swapped in after the Lstat.
const readOpenFlags = 0

// nonBlockFlag is empty where the platform has no O_NONBLOCK for opening.
const nonBlockFlag = 0
```

`cmd/dwarpal/regularfile.go`:

```go
package main

import (
	"errors"
	"io/fs"
	"os"
)

var (
	errNotRegularFile = errors.New("not a regular file")
	errFileChanged    = errors.New("file changed while opening")
)

// openRegularFile opens a regular file for reading. A symlink, FIFO or device is refused before
// the open; readOpenFlags keep one swapped in after the Lstat from blocking or being followed,
// and the opened descriptor is checked again. Errors name the file as name, never its path.
func openRegularFile(path, name string) (*os.File, fs.FileInfo, error) {
	before, err := os.Lstat(path)
	if err != nil {
		return nil, nil, fileError("read", name, err)
	}
	if !before.Mode().IsRegular() {
		return nil, nil, fileError("read", name, errNotRegularFile)
	}
	f, err := os.OpenFile(path, os.O_RDONLY|readOpenFlags, 0) //nolint:gosec // G304: callers pass a fixed per-user file
	if err != nil {
		return nil, nil, fileError("read", name, err)
	}
	opened, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, nil, fileError("read", name, err)
	}
	// SameFile alone is not enough: a FIFO swapped in can reuse the checked file's inode.
	if !opened.Mode().IsRegular() || !os.SameFile(before, opened) {
		_ = f.Close()
		return nil, nil, fileError("read", name, errFileChanged)
	}
	return f, opened, nil
}
```

`cmd/dwarpal/atomicfile.go`:

```go
package main

import (
	"os"
	"path/filepath"
)

// pendingFile is a fully written, synced temp file next to path, waiting to replace it.
type pendingFile struct {
	tmp, path string
}

// stageFile writes data with perm to a temp file in path's directory and syncs it. Nothing at
// path changes until commit. Errors name path's base name only.
func stageFile(path string, data []byte, perm os.FileMode) (_ *pendingFile, err error) {
	name := filepath.Base(path)
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+name+".tmp-*")
	if err != nil {
		return nil, fileError("write", name, err)
	}
	defer func() {
		if err != nil {
			_ = tmp.Close()
			_ = os.Remove(tmp.Name())
		}
	}()
	if err = tmp.Chmod(perm); err != nil {
		return nil, fileError("write", name, err)
	}
	if _, err = tmp.Write(data); err != nil {
		return nil, fileError("write", name, err)
	}
	if err = tmp.Sync(); err != nil {
		return nil, fileError("write", name, err)
	}
	if err = tmp.Close(); err != nil {
		return nil, fileError("write", name, err)
	}
	return &pendingFile{tmp: tmp.Name(), path: path}, nil
}

// commit renames the staged file over path, so a reader sees the old file or the new one.
func (p *pendingFile) commit() error {
	if err := os.Rename(p.tmp, p.path); err != nil {
		return fileError("write", filepath.Base(p.path), err)
	}
	return nil
}

// discard removes the staged file. It is safe on nil and after commit.
func (p *pendingFile) discard() {
	if p != nil {
		_ = os.Remove(p.tmp)
	}
}

// writeFileAtomic replaces path with data (perm) through a synced temp file and a rename.
func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	pending, err := stageFile(path, data, perm)
	if err != nil {
		return err
	}
	if err := pending.commit(); err != nil {
		pending.discard()
		return err
	}
	return nil
}
```

`cmd/dwarpal/tokenfile.go`:

```go
package main

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/PramodTKodag/dwarpal/internal/config"
	"github.com/PramodTKodag/dwarpal/internal/export"
)

var (
	errTokenFileExposed = errors.New("ingest token file is readable by group or others; run chmod 600 on it")
	errTokenFileInvalid = errors.New("ingest token file does not hold a dwp_ token")
)

// maxTokenFileBytes bounds the read; a token is 47 bytes.
const maxTokenFileBytes = 4 << 10

// tokenFilePath is the token file next to the config file. data_dir is what gets backed up, so
// the plaintext never lives there.
func tokenFilePath(configPath string) string {
	return filepath.Join(filepath.Dir(configPath), config.TokenFileName)
}

// readTokenFile reads the ingest token from a regular file only its owner can access (see
// openRegularFile). Errors name the file, never its path or content.
func readTokenFile(path string) (string, error) {
	const name = config.TokenFileName
	f, opened, err := openRegularFile(path, name)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	// Windows has no POSIX mode bits; there the directory ACLs apply (as in store.checkMode).
	if runtime.GOOS != "windows" && opened.Mode().Perm()&0o077 != 0 {
		return "", errTokenFileExposed
	}
	data, err := io.ReadAll(io.LimitReader(f, maxTokenFileBytes))
	if err != nil {
		return "", fileError("read", name, err)
	}
	token := strings.TrimSpace(string(data))
	if !export.ValidIngestToken(token) {
		return "", errTokenFileInvalid
	}
	return token, nil
}
```

Run: `make test PKG=./cmd/dwarpal` → PASS for the token-file tests.

- [ ] **Step 5: Write the failing `init` tests**

`cmd/dwarpal/init_test.go`:

```go
package main

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/PramodTKodag/dwarpal/internal/config"
	"github.com/PramodTKodag/dwarpal/internal/ingest"
)

// soloHome returns an env with a fresh HOME and the per-user dirs it implies, or skips.
func soloHome(t *testing.T) (map[string]string, config.UserDirs) {
	t.Helper()
	env := map[string]string{"HOME": t.TempDir()}
	dirs, err := config.ResolveUserDirs(runtime.GOOS, func(k string) string { return env[k] })
	if errors.Is(err, config.ErrNoUserDirs) {
		t.Skip("no per-user directories on " + runtime.GOOS)
	}
	return env, dirs
}

func mode(t *testing.T, path string) os.FileMode {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return info.Mode().Perm()
}

func TestInitCreatesSoloSetup(t *testing.T) {
	env, dirs := soloHome(t)
	r := runCLI(t, env, "init")
	if r.err != nil {
		t.Fatalf("init: %v\n%s", r.err, r.stderr)
	}
	cfgPath := filepath.Join(dirs.Config, config.ConfigFileName)
	tokenPath := filepath.Join(dirs.Config, config.TokenFileName)
	for path, want := range map[string]os.FileMode{dirs.Config: 0o700, dirs.Data: 0o700, cfgPath: 0o600, tokenPath: 0o600} {
		if got := mode(t, path); got != want {
			t.Errorf("%s mode %v, want %v", filepath.Base(path), got, want)
		}
	}
	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Listen != "127.0.0.1:4318" || cfg.DataDir != dirs.Data || cfg.Learn.MinDevelopers != 1 || cfg.Learn.MinCalls != 3 {
		t.Fatalf("config = %+v", cfg)
	}
	token, err := readTokenFile(tokenPath)
	if err != nil {
		t.Fatal(err)
	}
	if storedTokenHash(t, dirs.Data) != ingest.HashToken(token) {
		t.Fatal("stored hash does not match the token file")
	}
	assertTokenNowhere(t, token, dirs.Data, r)
}

func TestInitIsIdempotent(t *testing.T) {
	env, dirs := soloHome(t)
	runCLI(t, env, "init")
	cfgBefore, _ := os.ReadFile(filepath.Join(dirs.Config, config.ConfigFileName))
	tokBefore, _ := os.ReadFile(filepath.Join(dirs.Config, config.TokenFileName))
	if r := runCLI(t, env, "init"); r.err != nil {
		t.Fatalf("second init: %v", r.err)
	}
	cfgAfter, _ := os.ReadFile(filepath.Join(dirs.Config, config.ConfigFileName))
	tokAfter, _ := os.ReadFile(filepath.Join(dirs.Config, config.TokenFileName))
	if !bytes.Equal(cfgBefore, cfgAfter) || !bytes.Equal(tokBefore, tokAfter) {
		t.Fatal("second init changed the config or the token")
	}
}

func TestInitNeverReplacesConfigWithoutFlag(t *testing.T) {
	env, dirs := soloHome(t)
	runCLI(t, env, "init")
	cfgPath := filepath.Join(dirs.Config, config.ConfigFileName)
	edited := "listen: 127.0.0.1:4318\ndata_dir: " + dirs.Data + "\nlearn:\n  min_calls: 5\n"
	writeTestFile(t, cfgPath, edited)
	runCLI(t, env, "init")
	if got, _ := os.ReadFile(cfgPath); string(got) != edited {
		t.Fatal("init replaced an existing config without --replace-config")
	}
	if r := runCLI(t, env, "init", "--replace-config"); r.err != nil {
		t.Fatal(r.err)
	}
	if got, _ := os.ReadFile(cfgPath); string(got) == edited {
		t.Fatal("--replace-config kept the old config")
	}
}

func TestInitReplaceToken(t *testing.T) {
	env, dirs := soloHome(t)
	runCLI(t, env, "init")
	tokenPath := filepath.Join(dirs.Config, config.TokenFileName)
	old, _ := readTokenFile(tokenPath)
	if r := runCLI(t, env, "init", "--replace-token"); r.err != nil {
		t.Fatal(r.err)
	}
	fresh, err := readTokenFile(tokenPath)
	if err != nil || fresh == old || storedTokenHash(t, dirs.Data) != ingest.HashToken(fresh) {
		t.Fatalf("token not replaced (err %v)", err)
	}
}

func TestInitRefusesMismatchedTokenFile(t *testing.T) {
	env, dirs := soloHome(t)
	runCLI(t, env, "init")
	tokenPath := filepath.Join(dirs.Config, config.TokenFileName)
	if err := writeFileAtomic(tokenPath, []byte(fileToken+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	r := runCLI(t, env, "init")
	if !errors.Is(r.err, errTokenMismatch) || strings.Contains(r.stderr, fileToken) {
		t.Fatalf("err = %v; stderr %q", r.err, r.stderr)
	}
}

func TestInitRefusesTokenInsideDataDir(t *testing.T) {
	env, dirs := soloHome(t)
	r := runCLI(t, env, "init", "--data-dir", dirs.Config)
	if !errors.Is(r.err, errTokenInsideDataDir) {
		t.Fatalf("err = %v, want errTokenInsideDataDir", r.err)
	}
	if _, err := os.Stat(filepath.Join(dirs.Config, config.TokenFileName)); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("wrote a token file despite refusing")
	}
}

func TestInitStoredHashWithoutTokenFile(t *testing.T) {
	env, dirs := soloHome(t)
	runCLI(t, env, "init")
	if err := os.Remove(filepath.Join(dirs.Config, config.TokenFileName)); err != nil {
		t.Fatal(err)
	}
	if r := runCLI(t, env, "init"); !errors.Is(r.err, errTokenFileMissing) {
		t.Fatalf("err = %v, want errTokenFileMissing", r.err)
	}
	// --replace-token is the recovery path for a lost token file.
	if r := runCLI(t, env, "init", "--replace-token"); r.err != nil {
		t.Fatalf("init --replace-token: %v", r.err)
	}
	token, err := readTokenFile(filepath.Join(dirs.Config, config.TokenFileName))
	if err != nil || storedTokenHash(t, dirs.Data) != ingest.HashToken(token) {
		t.Fatalf("recovered token file does not match the stored hash (err %v)", err)
	}
}

func TestInitOnWindowsNeedsExplicitPaths(t *testing.T) {
	if _, err := config.ResolveUserDirs("windows", func(string) string { return "/home/a" }); !errors.Is(err, config.ErrNoUserDirs) {
		t.Fatalf("ResolveUserDirs(windows) = %v, want ErrNoUserDirs", err)
	}
	home := t.TempDir()
	err := testGlobals("windows", map[string]string{"HOME": home}).runInit(context.Background(), initOptions{})
	if !errors.Is(err, config.ErrNoUserDirs) || !strings.Contains(err.Error(), "pass --config") {
		t.Fatalf("init on windows = %v, want ErrNoUserDirs telling the user to pass --config", err)
	}
	g := testGlobals("windows", map[string]string{configEnv: filepath.Join(home, "dwarpal.yaml")})
	if err := g.runInit(context.Background(), initOptions{}); !errors.Is(err, config.ErrNoUserDirs) || !strings.Contains(err.Error(), "pass --data-dir") || strings.Contains(err.Error(), "--config") {
		t.Fatalf("init on windows without --data-dir = %v, want ErrNoUserDirs asking only for --data-dir", err)
	}
	if entries, _ := os.ReadDir(home); len(entries) != 0 {
		t.Fatalf("init on windows created %d entries before refusing", len(entries))
	}
}

// assertTokenNowhere fails if the token appears in the data dir, stdout, stderr or the error.
func assertTokenNowhere(t *testing.T, token, dataDir string, r result) {
	t.Helper()
	if strings.Contains(r.stdout, token) || strings.Contains(r.stderr, token) || (r.err != nil && strings.Contains(r.err.Error(), token)) {
		t.Error("token printed")
	}
	_ = filepath.WalkDir(dataDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		if body, _ := os.ReadFile(path); bytes.Contains(body, []byte(token)) {
			t.Errorf("%s holds the plaintext token", filepath.Base(path))
		}
		return nil
	})
}
```

- [ ] **Step 6: Run to verify they fail**

Run: `make test PKG=./cmd/dwarpal`
Expected: FAIL (`unknown command "init"`, undefined sentinels).

- [ ] **Step 7: Implement `init`**

`cmd/dwarpal/init.go`:

```go
package main

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/spf13/cobra"

	"github.com/PramodTKodag/dwarpal/internal/config"
	"github.com/PramodTKodag/dwarpal/internal/ingest"
	"github.com/PramodTKodag/dwarpal/internal/store"
)

var (
	errTokenInsideDataDir  = errors.New("the token file would be inside data_dir, which gets backed up; choose another --data-dir")
	errTokenMismatch       = errors.New("the ingest token file does not match the stored token; run dwarpal token rotate")
	errTokenFileMissing    = errors.New("an ingest token exists but its file is missing; run dwarpal init --replace-token to issue a new one")
	errConfigDataDirExists = errors.New("dwarpal.yaml already exists with another data_dir; pass --replace-config to rewrite it")
)

type initOptions struct {
	dataDir       string
	replaceConfig bool
	replaceToken  bool
}

func newInitCmd(g *globals) *cobra.Command {
	var opts initOptions
	cmd := &cobra.Command{
		Use:   "init",
		Short: "Set up dwarpal for one developer on this machine",
		Long: "Creates the per-user config and data directories (0700), writes dwarpal.yaml for plain HTTP " +
			"on 127.0.0.1:4318 with solo learning thresholds, and creates the ingest token: its hash goes " +
			"to the database, the token itself to ingest-token (0600) next to dwarpal.yaml. Safe to re-run; " +
			"it never replaces the config or the token without --replace-config or --replace-token. " +
			"To change the token later use dwarpal token rotate, which also updates ingest-token; " +
			"--replace-token is for a lost ingest-token file.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return g.runInit(cmd.Context(), opts) },
	}
	f := cmd.Flags()
	f.StringVar(&opts.dataDir, "data-dir", "", "database directory (default: the per-user data directory)")
	f.BoolVar(&opts.replaceConfig, "replace-config", false, "rewrite an existing dwarpal.yaml")
	f.BoolVar(&opts.replaceToken, "replace-token", false, "issue a new ingest token and write ingest-token even if it was lost; the old token stops working at once")
	return cmd
}

func (g *globals) runInit(ctx context.Context, opts initOptions) error {
	path, err := g.configFile()
	if err != nil {
		return err
	}
	cfgPath, err := filepath.Abs(path)
	if err != nil {
		return fmt.Errorf("init: config path: %w", err)
	}
	dataDir, err := g.initDataDir(opts.dataDir)
	if err != nil {
		return err
	}
	tokenPath := tokenFilePath(cfgPath)
	if within(dataDir, tokenPath) { // checked before anything is written
		return errTokenInsideDataDir
	}
	if err := ensurePrivateDir(filepath.Dir(cfgPath)); err != nil {
		return err
	}
	cfg, err := g.initConfig(cfgPath, dataDir, opts)
	if err != nil {
		return err
	}
	if within(cfg.DataDir, tokenPath) { // a kept config may name another data_dir
		return errTokenInsideDataDir
	}
	return g.initToken(ctx, cfg.DataDir, tokenPath, opts.replaceToken)
}

// initDataDir is --data-dir made absolute, or the per-user data directory. Windows has no
// per-user data directory, so there --data-dir is required.
func (g *globals) initDataDir(flag string) (string, error) {
	if flag != "" {
		abs, err := filepath.Abs(flag)
		if err != nil {
			return "", fmt.Errorf("init: data dir: %w", err)
		}
		return abs, nil
	}
	dirs, err := config.ResolveUserDirs(g.goos, g.getenv)
	if err != nil {
		return "", fmt.Errorf("init: data dir: pass --data-dir: %w", err)
	}
	return dirs.Data, nil
}

// within reports whether path is dir or below it.
func within(dir, path string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// ensurePrivateDir creates dir with 0700 and refuses an existing one others can access.
func ensurePrivateDir(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("init: %w", fileError("create", "config dir", err))
	}
	info, err := os.Stat(dir)
	if err != nil {
		return fmt.Errorf("init: %w", fileError("check", "config dir", err))
	}
	if runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0 {
		return errors.New("init: config dir is accessible by group or others; run chmod 700 on it")
	}
	return nil
}

// initConfig writes the solo config unless one exists, and returns the config in effect.
func (g *globals) initConfig(path, dataDir string, opts initOptions) (config.Config, error) {
	_, statErr := os.Lstat(path)
	exists := statErr == nil
	if statErr != nil && !errors.Is(statErr, fs.ErrNotExist) {
		return config.Config{}, fmt.Errorf("init: %w", fileError("check", config.ConfigFileName, statErr))
	}
	if exists && !opts.replaceConfig {
		cfg, err := config.Load(path)
		if err != nil {
			return config.Config{}, fmt.Errorf("init: %w", err)
		}
		if opts.dataDir != "" && cfg.DataDir != dataDir {
			return config.Config{}, errConfigDataDirExists
		}
		fmt.Fprintf(g.stdout, "kept     %s\n", path)
		return cfg, nil
	}
	body, err := config.SoloYAML(dataDir)
	if err != nil {
		return config.Config{}, fmt.Errorf("init: %w", err)
	}
	if err := writeFileAtomic(path, body, 0o600); err != nil {
		return config.Config{}, fmt.Errorf("init: %w", err)
	}
	fmt.Fprintf(g.stdout, "wrote    %s\n", path)
	return config.Load(path)
}

// initToken makes the token file and the stored hash agree, creating a token when there is none.
// It never prints the token.
func (g *globals) initToken(ctx context.Context, dataDir, tokenPath string, replace bool) (err error) {
	st, err := store.Open(ctx, dataDir) // creates data_dir with 0700
	if err != nil {
		return fmt.Errorf("init: %w", err)
	}
	defer func() {
		if closeErr := st.Close(); closeErr != nil {
			err = errors.Join(err, fmt.Errorf("close store: %w", closeErr))
		}
	}()
	stored, hashErr := st.IngestTokenHash(ctx)
	hasHash := hashErr == nil
	if hashErr != nil && !errors.Is(hashErr, store.ErrNotFound) {
		return fmt.Errorf("init: %w", hashErr)
	}
	fileToken, fileErr := readTokenFile(tokenPath)
	hasFile := fileErr == nil
	if fileErr != nil && !errors.Is(fileErr, fs.ErrNotExist) {
		return fmt.Errorf("init: %w", fileErr)
	}
	switch {
	case replace || (!hasHash && !hasFile):
		token := newToken()
		if err := writeFileAtomic(tokenPath, []byte(token+"\n"), 0o600); err != nil {
			return fmt.Errorf("init: token: %w", err)
		}
		if err := st.SetIngestTokenHash(ctx, ingest.HashToken(token)); err != nil {
			return fmt.Errorf("init: token: %w", err)
		}
		fmt.Fprintf(g.stdout, "wrote    %s (ingest token, 0600)\n", tokenPath)
	case hasHash && !hasFile:
		return errTokenFileMissing
	case !hasHash:
		if err := st.CreateIngestTokenHash(ctx, ingest.HashToken(fileToken)); err != nil {
			return fmt.Errorf("init: token: %w", err)
		}
		fmt.Fprintf(g.stdout, "stored   the hash of %s\n", tokenPath)
	default:
		presented := ingest.HashToken(fileToken)
		if subtle.ConstantTimeCompare(presented[:], stored[:]) != 1 {
			return errTokenMismatch
		}
		fmt.Fprintf(g.stdout, "kept     %s\n", tokenPath)
	}
	return nil
}
```

Register it in `root.go:43`: add `newInitCmd(g)` to `root.AddCommand(...)`.

- [ ] **Step 8: Run to verify they pass**

Run: `make test PKG=./cmd/dwarpal`
Expected: PASS, including `TestTokenIsNeverStoredInPlaintext`.

- [ ] **Step 9: Docs**

Add to the command table in `shared-contracts.md`: `| \`init\` | \`--data-dir\`, \`--replace-config\`, \`--replace-token\` |`.

- [ ] **Step 10: Commit**

```bash
git add internal/config cmd/dwarpal docs/plans/2026-12-08-shared-contracts.md
git commit -m "feat(cmd): add init for a solo per-user setup"
```

- [ ] **Step 11: Write the failing `token rotate` file-sync tests**

`token rotate` must keep `ingest-token` valid, so the `client token` helper never goes stale. It updates the file only when it already exists; it never creates one (a team server, configured with an explicit `--config` and no `init`, keeps no plaintext on disk). Order: stage the new file (0600) → store the hash → rename. Each failure branch has a test.

`cmd/dwarpal/token_file_sync_test.go`:

```go
package main

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/PramodTKodag/dwarpal/internal/config"
	"github.com/PramodTKodag/dwarpal/internal/ingest"
)

var errHashStore = errors.New("store refused the hash")

func TestTokenRotateUpdatesTokenFile(t *testing.T) {
	env, dirs := soloHome(t)
	if r := runCLI(t, env, "init"); r.err != nil {
		t.Fatalf("init: %v", r.err)
	}
	tokenPath := filepath.Join(dirs.Config, config.TokenFileName)
	old, err := readTokenFile(tokenPath)
	if err != nil {
		t.Fatal(err)
	}
	r := runCLI(t, env, "--log-level", "debug", "token", "rotate")
	if r.err != nil {
		t.Fatalf("token rotate: %v\n%s", r.err, r.stderr)
	}
	printed := strings.TrimSpace(r.stdout)
	got, err := readTokenFile(tokenPath)
	if err != nil || got != printed || got == old {
		t.Fatalf("token file not updated to the printed token (err %v)", err)
	}
	if m := mode(t, tokenPath); m != 0o600 {
		t.Fatalf("token file mode %v, want 0600", m)
	}
	if storedTokenHash(t, dirs.Data) != ingest.HashToken(got) {
		t.Fatal("stored hash does not match the token file")
	}
	if strings.Count(r.stdout, got) != 1 {
		t.Fatal("rotate must print the token exactly once")
	}
	if !strings.Contains(r.stderr, "restart") {
		t.Errorf("rotate does not tell the user that running sessions keep the old token:\n%s", r.stderr)
	}
	r.stdout = "" // stdout is the one place rotate prints it, by design
	assertTokenNowhere(t, got, dirs.Data, r)
}

func TestTokenRotateWithoutTokenFileCreatesNone(t *testing.T) {
	cfgPath, _ := writeConfig(t)
	if r := runCLI(t, nil, "--config", cfgPath, "token", "create"); r.err != nil {
		t.Fatal(r.err)
	}
	if r := runCLI(t, nil, "--config", cfgPath, "token", "rotate"); r.err != nil {
		t.Fatal(r.err)
	}
	if _, err := os.Lstat(tokenFilePath(cfgPath)); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("rotate created a token file (stat err %v)", err)
	}
}

// Branch 1: the new file cannot be staged. Nothing changes and no token is printed.
func TestTokenRotateStageFailureChangesNothing(t *testing.T) {
	env, dirs := soloHome(t)
	if r := runCLI(t, env, "init"); r.err != nil {
		t.Fatalf("init: %v", r.err)
	}
	tokenPath := filepath.Join(dirs.Config, config.TokenFileName)
	before, _ := os.ReadFile(tokenPath)
	hashBefore := storedTokenHash(t, dirs.Data)
	if err := os.Chmod(dirs.Config, 0o500); err != nil { // the temp file cannot be created
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dirs.Config, 0o700) })
	r := runCLI(t, env, "token", "rotate")
	if r.err == nil {
		t.Fatal("rotate succeeded although the token file could not be written")
	}
	if r.stdout != "" || strings.Contains(r.err.Error(), "dwp_") || strings.Contains(r.stderr, "dwp_") {
		t.Fatalf("a failed rotate leaked a token: stdout %q, err %v", r.stdout, r.err)
	}
	if after, _ := os.ReadFile(tokenPath); string(after) != string(before) || storedTokenHash(t, dirs.Data) != hashBefore {
		t.Fatal("a failed rotate changed the token file or the stored hash")
	}
}

// Branch 2: storing the hash fails. The staged file is removed and the token file is unchanged.
func TestReplaceTokenFileHashFailureChangesNothing(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, config.TokenFileName)
	writeTestFile(t, path, fileToken+"\n")
	_, err := replaceTokenFile(path, "dwp_new", func() error { return errHashStore })
	if !errors.Is(err, errHashStore) {
		t.Fatalf("err = %v, want the store error", err)
	}
	if got, _ := os.ReadFile(path); string(got) != fileToken+"\n" {
		t.Fatal("token file changed although the hash was not stored")
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 1 {
		t.Fatalf("staged file left behind: %d entries", len(entries))
	}
}

// Branch 3: the rename fails after the hash was stored. The caller learns the file is stale.
func TestReplaceTokenFileRenameFailureAfterHash(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, config.TokenFileName)
	writeTestFile(t, path, fileToken+"\n")
	hashStored := false
	updated, err := replaceTokenFile(path, "dwp_new", func() error {
		hashStored = true
		return os.Chmod(dir, 0o500) // the rename that follows is refused
	})
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	if !hashStored || updated || !errors.Is(err, errTokenFileNotUpdated) || strings.Contains(err.Error(), dir) {
		t.Fatalf("hashStored %v, updated %v, err %v; want errTokenFileNotUpdated without the path", hashStored, updated, err)
	}
	if got, _ := os.ReadFile(path); string(got) != fileToken+"\n" {
		t.Fatal("token file changed although the rename failed")
	}
}

// After branch 3 the server accepts only the new token, so it is printed once, with recovery steps.
func TestFinishRotatePrintsTokenWhenFileIsStale(t *testing.T) {
	var stdout, stderr bytes.Buffer
	g := &globals{stdout: &stdout, stderr: &stderr}
	err := g.finishRotate("dwp_new", false, fmt.Errorf("token file: %w", errTokenFileNotUpdated))
	if !errors.Is(err, errTokenFileNotUpdated) || strings.Contains(err.Error(), "dwp_new") {
		t.Fatalf("err = %v, want errTokenFileNotUpdated without the token", err)
	}
	if strings.Count(stdout.String(), "dwp_new") != 1 || strings.Contains(stderr.String(), "dwp_new") {
		t.Fatalf("token must be on stdout exactly once: stdout %q, stderr %q", stdout.String(), stderr.String())
	}
}
```

(The tests run as a non-root user in the dev container, so a 0500 directory really refuses writes.)

- [ ] **Step 12: Run to verify they fail**

Run: `make test PKG=./cmd/dwarpal`
Expected: FAIL to compile (`undefined: replaceTokenFile`, `errTokenFileNotUpdated`, `finishRotate`).

- [ ] **Step 13: Implement**

Append to `cmd/dwarpal/tokenfile.go` (add `"fmt"` and `"io/fs"` to its imports):

```go
// errTokenFileNotUpdated means the new token's hash is stored but ingest-token still holds the
// old token.
var errTokenFileNotUpdated = errors.New("the new token is active, but ingest-token still holds the old one")

// replaceTokenFile runs setHash and, when a token file exists at path, moves it to token in the
// only safe order: stage the new file (0600), store the hash, rename. If staging or setHash
// fails, the staged file is removed and nothing has changed. If the rename fails after setHash,
// the error wraps errTokenFileNotUpdated. It never creates a token file: only init does that.
func replaceTokenFile(path, token string, setHash func() error) (updated bool, err error) {
	if _, err := os.Lstat(path); errors.Is(err, fs.ErrNotExist) {
		return false, setHash()
	} else if err != nil {
		return false, fileError("check", config.TokenFileName, err)
	}
	pending, err := stageFile(path, []byte(token+"\n"), 0o600)
	if err != nil {
		return false, err
	}
	if err := setHash(); err != nil {
		pending.discard()
		return false, err
	}
	if err := pending.commit(); err != nil {
		pending.discard()
		return false, fmt.Errorf("%w: %w", errTokenFileNotUpdated, err)
	}
	return true, nil
}
```

In `cmd/dwarpal/token.go` add the notices and replace `issueToken` (it resolves the config path itself, because it needs it for the token file):

```go
const (
	saveTokenNotice   = "Save this token now; dwarpal stores only its hash and cannot show it again."
	rotateTokenNotice = "Updated ingest-token. Claude Code sessions that are already running keep sending " +
		"the old token, and dwarpal refuses their events, until they re-run the headers helper; " +
		"restart them to switch now."
)

// issueToken stores the hash of a new token and prints the token once to stdout. create stores
// only if no token exists. rotate replaces the stored hash and, when an ingest-token file exists
// next to the config (init writes one), updates it through replaceTokenFile.
func (g *globals) issueToken(ctx context.Context, replace bool) error {
	cfgPath, err := g.configFile()
	if err != nil {
		return err
	}
	cfg, err := config.Load(cfgPath)
	if err != nil {
		return err
	}
	st, err := store.Open(ctx, cfg.DataDir)
	if err != nil {
		return err
	}
	defer func() { _ = st.Close() }()

	token := newToken()
	hash := ingest.HashToken(token)
	if !replace {
		switch err := st.CreateIngestTokenHash(ctx, hash); {
		case errors.Is(err, store.ErrExists):
			return errTokenExists
		case err != nil:
			return fmt.Errorf("token: %w", err)
		}
		return g.printToken(token, saveTokenNotice)
	}
	updated, err := replaceTokenFile(tokenFilePath(cfgPath), token, func() error {
		return st.SetIngestTokenHash(ctx, hash)
	})
	return g.finishRotate(token, updated, err)
}

// finishRotate reports a rotate. Before the hash is stored any error means nothing changed, so
// no token is printed. Once it is stored the token is printed even if ingest-token is stale,
// because the server now accepts only the new token.
func (g *globals) finishRotate(token string, updated bool, err error) error {
	switch {
	case errors.Is(err, errTokenFileNotUpdated):
		printErr := g.printToken(token, "")
		return errors.Join(printErr, fmt.Errorf("token: %w; put the token printed above into "+
			"ingest-token next to dwarpal.yaml with mode 0600, or run dwarpal token rotate again", err))
	case err != nil:
		return fmt.Errorf("token: %w", err)
	case updated:
		return g.printToken(token, rotateTokenNotice)
	default:
		return g.printToken(token, saveTokenNotice)
	}
}

// printToken prints token once to stdout and notice, if any, to stderr.
func (g *globals) printToken(token, notice string) error {
	if _, err := fmt.Fprintln(g.stdout, token); err != nil {
		return fmt.Errorf("token: stored, but writing it to stdout failed (%w); run `dwarpal token rotate` to issue a new one", err)
	}
	if notice != "" {
		fmt.Fprintln(g.stderr, notice)
	}
	return nil
}
```

Add `"github.com/PramodTKodag/dwarpal/internal/config"` to `token.go`'s imports. `token create` is unchanged in behavior: on a solo install `init` already created the token, so `create` fails with `errTokenExists` before anything is written. If Task 1 check (f) shows that sessions pick up the new token without a restart, change `rotateTokenNotice` (and its test) to say so instead.

- [ ] **Step 14: Run to verify they pass**

Run: `make test PKG=./cmd/dwarpal`
Expected: PASS, including the existing `token create`/`rotate` tests in `main_test.go` (`:190-250`) and `TestTokenIsNeverStoredInPlaintext`.

- [ ] **Step 15: Commit**

```bash
git add cmd/dwarpal/token.go cmd/dwarpal/tokenfile.go cmd/dwarpal/token_file_sync_test.go
git commit -m "feat(cmd): keep the ingest-token file in sync on token rotate"
```

---

### Task 7: `dwarpal report`

**Files:**
- Create: `cmd/dwarpal/report.go`, `cmd/dwarpal/report_test.go`
- Modify: `cmd/dwarpal/export.go` (`runExport` returns the result), `cmd/dwarpal/root.go:43`
- Modify: `docs/plans/2026-12-08-shared-contracts.md` command table

**Interfaces:**
- Consumes: `runSuggest(ctx, cfg, jobs.Options, io.Writer, *slog.Logger) error`, `runReplay(ctx, cfg, jobs.Options, format string, io.Writer, *slog.Logger) error` (returns an error wrapping `errReplayFailed` after printing a failed report), `jobs.ExportOptions`, `jobs.DefaultOutDir`, `export.SafeText`.
- Produces: `func runExport(ctx context.Context, cfg config.Config, opts jobs.ExportOptions, stdout io.Writer, logger *slog.Logger) (jobs.ExportResult, error)`; `func runReport(ctx context.Context, cfg config.Config, opts jobs.ExportOptions, stdout io.Writer, logger *slog.Logger) error`. `report --repos <dir> --out <dir> [--ingest-token-file <file>]`; exit 2 when replay fails, with no skip flag. Without `--ingest-token-file`, report uses `ingest-token` next to the config file when it exists (Task 6 `tokenFilePath`), so a solo install never sees export's `warnNoIngestToken` (`internal/export/company.go:38-40`), and that warning's `--ingest-token-file` advice is a flag report really has.

Note on the gate test: a replay failure cannot be produced through `runReport` from real data. `runReport` runs `suggest` first, `learn` never proposes a rule that covers a human-rejected unit (`internal/learn/learn.go:101-139`), and `jobs.Suggest` and `jobs.Replay` read the same window with the same `Now` (`internal/jobs/suggest.go:47`, `internal/jobs/replay.go:56`), so replay right after suggest passes by construction; the gate is defense in depth. `TestReportWrapsStepErrorsAndStops` therefore calls `runReport` with a real failing step (the job lock held, `jobs.ErrLocked`) and asserts `errors.Is` through `runReport`'s `%w` wrap and that nothing is written; the exit-2 mapping of `errReplayFailed` through that same wrap, and the missing skip flag, are asserted directly. The replay failure path itself stays covered by `TestReplayCommandOverBroadExitsTwo` (`cmd/dwarpal/replay_test.go:119`).

- [ ] **Step 1: Write the failing tests**

`cmd/dwarpal/report_test.go`:

```go
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/PramodTKodag/dwarpal/internal/config"
	"github.com/PramodTKodag/dwarpal/internal/jobs"
)

func TestReportRunsSuggestReplayExport(t *testing.T) {
	cfg, _ := writeSuggestConfig(t)
	appendPublicURL(t, cfg)
	reposDir := t.TempDir()
	writeCheckout(t, reposDir, "web", "git@github.com:acme/web.git")
	out := filepath.Join(t.TempDir(), "dwarpal-out")
	r := runCLI(t, nil, "--config", cfg, "report", "--repos", reposDir, "--out", out)
	if r.err != nil {
		t.Fatalf("report: %v\n%s", r.err, r.stderr)
	}
	folder := exportFolder(t, out)
	for _, want := range []string{"Suggestion set ", "Result: PASSED", "wrote " + filepath.Join(folder, "report.md"), "--- ", "+++ "} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("stdout lacks %q:\n%s", want, r.stdout)
		}
	}
}

// A solo install has ingest-token next to dwarpal.yaml; report uses it, so export's
// "No ingest token was given ... --ingest-token-file" warning never appears.
func TestReportUsesTokenFileNextToConfig(t *testing.T) {
	cfg, _ := writeSuggestConfig(t)
	appendPublicURL(t, cfg)
	if err := writeFileAtomic(tokenFilePath(cfg), []byte(fileToken+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	reposDir := t.TempDir()
	writeCheckout(t, reposDir, "web", "git@github.com:acme/web.git")
	r := runCLI(t, nil, "--config", cfg, "report", "--repos", reposDir, "--out", filepath.Join(t.TempDir(), "out"))
	if r.err != nil {
		t.Fatalf("report: %v\n%s", r.err, r.stderr)
	}
	if out := r.stdout + r.stderr; strings.Contains(out, "No ingest token was given") || strings.Contains(out, fileToken) {
		t.Fatalf("report warned about a missing token or printed it:\n%s", out)
	}
}

func TestReportNeedsRepos(t *testing.T) {
	cfg, _ := writeSuggestConfig(t)
	r := runCLI(t, nil, "--config", cfg, "report")
	if r.err == nil || !strings.Contains(r.err.Error(), "repos") {
		t.Fatalf("err = %v, want a missing --repos error", r.err)
	}
}

func TestReportWrapsStepErrorsAndStops(t *testing.T) {
	cfgPath, dataDir := writeSuggestConfig(t)
	appendPublicURL(t, cfgPath)
	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "out")
	opts := jobs.ExportOptions{Options: jobs.Options{Now: time.Now().UTC(), ReposDir: t.TempDir()}, OutDir: out}
	err = jobs.WithLock(dataDir, func() error { // another job holds the lock: suggest fails
		return runReport(context.Background(), cfg, opts, io.Discard, slog.New(slog.DiscardHandler))
	})
	if !errors.Is(err, jobs.ErrLocked) || !strings.HasPrefix(err.Error(), "report: ") {
		t.Fatalf("runReport err = %v, want jobs.ErrLocked wrapped with %%w under report:", err)
	}
	if _, statErr := os.Stat(out); !errors.Is(statErr, fs.ErrNotExist) {
		t.Fatal("report wrote output after a failed step")
	}
	// runReport wraps the replay step the same way, so a failed replay exits 2.
	if got := code(fmt.Errorf("report: %w", fmt.Errorf("%w: 1 calls", errReplayFailed))); got != 2 {
		t.Fatalf("code = %d, want 2", got)
	}
	cmd := newReportCmd(&globals{})
	for _, name := range []string{"skip-replay", "force", "no-replay"} {
		if cmd.Flags().Lookup(name) != nil {
			t.Errorf("report must not offer --%s", name)
		}
	}
}
```

- [ ] **Step 2: Run to verify they fail**

Run: `make test PKG=./cmd/dwarpal`
Expected: FAIL (`unknown command "report"`, `undefined: newReportCmd`, `undefined: runReport`).

- [ ] **Step 3: Implement**

In `export.go` change `runExport` to `(res jobs.ExportResult, err error)`: return `res` on success and `jobs.ExportResult{}` with each error; in `newExportCmd`'s `RunE` use `_, err = runExport(...); return err`.

`cmd/dwarpal/report.go`:

```go
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/PramodTKodag/dwarpal/internal/config"
	"github.com/PramodTKodag/dwarpal/internal/export"
	"github.com/PramodTKodag/dwarpal/internal/jobs"
)

func newReportCmd(g *globals) *cobra.Command {
	var opts jobs.ExportOptions
	cmd := &cobra.Command{
		Use:   "report",
		Short: "Suggest, replay and export in one step; exit 2 when replay fails",
		Long: "Runs suggest, then replay, then export into --out, and prints the result and the diff.\n" +
			"Replay is a mandatory gate: if it fails, report stops with exit code 2 and writes nothing.\n" +
			"Each step takes the job lock on its own; export replays the exact rules it writes again.\n" +
			"The company file gets the ingest token from --ingest-token-file, else from ingest-token next to dwarpal.yaml.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			logger, err := g.logger(false)
			if err != nil {
				return err
			}
			cfgPath, err := g.configFile()
			if err != nil {
				return err
			}
			cfg, err := config.Load(cfgPath)
			if err != nil {
				return err
			}
			if opts.IngestTokenFile == "" {
				// init writes ingest-token next to the config; use it when it is there.
				if _, err := os.Lstat(tokenFilePath(cfgPath)); !errors.Is(err, fs.ErrNotExist) {
					opts.IngestTokenFile = tokenFilePath(cfgPath)
				}
			}
			opts.Now = time.Now().UTC()
			return runReport(cmd.Context(), cfg, opts, g.stdout, logger)
		},
	}
	f := cmd.Flags()
	f.StringVar(&opts.ReposDir, "repos", "", "directory whose immediate children are git checkouts (required)")
	f.StringVar(&opts.OutDir, "out", jobs.DefaultOutDir, "directory that receives one export-<timestamp> folder per run")
	f.StringVar(&opts.IngestTokenFile, "ingest-token-file", "", "file holding the ingest token (default: ingest-token next to dwarpal.yaml, if present)")
	if err := cmd.MarkFlagRequired("repos"); err != nil {
		panic(fmt.Sprintf("report: mark --repos required: %v", err)) // programming error: flag defined above
	}
	return cmd
}

// runReport runs the three jobs in order and stops at the first failure; a failed replay
// returns an error wrapping errReplayFailed, which exits 2.
func runReport(ctx context.Context, cfg config.Config, opts jobs.ExportOptions, stdout io.Writer, logger *slog.Logger) error {
	if err := runSuggest(ctx, cfg, opts.Options, stdout, logger); err != nil {
		return fmt.Errorf("report: %w", err)
	}
	if err := runReplay(ctx, cfg, opts.Options, formatText, stdout, logger); err != nil {
		return fmt.Errorf("report: %w", err)
	}
	res, err := runExport(ctx, cfg, opts, stdout, logger)
	if err != nil {
		return fmt.Errorf("report: %w", err)
	}
	return printExportDiff(stdout, res.Dir)
}

// printExportDiff prints diff.patch, escaped line by line for the terminal.
func printExportDiff(stdout io.Writer, dir string) error {
	diff, err := os.ReadFile(filepath.Join(dir, "diff.patch")) //nolint:gosec // G304: the folder export just wrote
	if err != nil {
		return fmt.Errorf("report: read diff: %w", err)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "\nDiff of the files written (also in %s):\n", export.SafeText(filepath.Join(dir, "diff.patch")))
	for line := range strings.Lines(string(diff)) {
		b.WriteString(export.SafeText(strings.TrimSuffix(line, "\n")) + "\n")
	}
	b.WriteString("\nReview the files, then copy each repo file into its repository through a pull request.\n")
	if _, err := io.WriteString(stdout, b.String()); err != nil {
		return fmt.Errorf("report: write output: %w", err)
	}
	return nil
}
```

Register `newReportCmd(g)` in `root.go`.

- [ ] **Step 4: Run to verify they pass**

Run: `make test PKG=./cmd/dwarpal`
Expected: PASS. The `--- `/`+++ ` lines come from the company file, which every export writes into `diff.patch`.

- [ ] **Step 5: Docs and commit**

Add `| \`report\` | \`--repos\` (required), \`--out\`, \`--ingest-token-file\` |` to the shared-contracts command table, then:

```bash
git add cmd/dwarpal docs/plans/2026-12-08-shared-contracts.md
git commit -m "feat(cmd): add report to run suggest, replay and export in one step"
```

---

### Task 8: `internal/clientsetup` core package

**Blocked until OP-2.** (OP-1 must land before this PR merges.)

**Files:**
- Create: `internal/clientsetup/clientsetup.go`, `internal/clientsetup/clientsetup_test.go`
- Create goldens: `internal/clientsetup/testdata/new-file.json`, `new-file.diff`, `merge-input.json`, `merge.json`, `merge.diff`
- Modify: `AGENTS.md` (core list: add `clientsetup`)

**Interfaces:**
- Consumes: `export.TelemetryEnv`, `export.Telemetry`, `export.EnvVar`, `export.KeyChange`, `export.SetStringKeys`, `export.EnvOverrides`, `export.EnvOTLPHeaders`, `export.MaskEnvSecretsRaw`, `export.UnifiedDiff`, `export.ValidIngestToken`, `export.ErrNoEndpoint`, `export.ErrInvalidIngestToken`, `export.ErrInvalidSettings`.
- Produces:
  - `const clientsetup.HelperKey = "otelHeadersHelper"`
  - `type clientsetup.Input struct{ Existing []byte; Endpoint, HelperCommand string }` (`Existing` nil = no file)
  - `type clientsetup.Plan struct{ New []byte; Diff string; Changes []export.KeyChange; Warnings []string }`
  - `func clientsetup.NewPlan(in clientsetup.Input) (clientsetup.Plan, error)`
  - `func clientsetup.MaskedDiff(old, new []byte) (string, error)` (`old` nil = new file; `new` nil = removed file)
  - `func clientsetup.HeadersJSON(token string) ([]byte, error)`
  - `func clientsetup.HelperCommand(executable, configPath string) string`
  - `var clientsetup.ErrNoHelperCommand`

The plan never writes `OTEL_EXPORTER_OTLP_HEADERS`: the token reaches Claude Code only through the helper. Re-encoding uses `export`'s 2-space format, which is the format Claude Code writes. The diff compares the raw old bytes with the new bytes, both through `export.MaskEnvSecretsRaw`: env secrets never reach the terminal, and any reformatting the write causes is shown, because the user confirms exactly what lands on disk. Override warnings come from `export.EnvOverrides` (export's one `logsOverrideKeys` list, plus `EnvOTLPHeaders`, which `client setup` does not write).

- [ ] **Step 1: Write the failing tests**

`internal/clientsetup/clientsetup_test.go`:

```go
package clientsetup

import (
	"encoding/json"
	"errors"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/PramodTKodag/dwarpal/internal/export"
)

var update = flag.Bool("update", false, "update golden files")

const (
	endpoint = "http://127.0.0.1:4318"
	helper   = "'/opt/homebrew/bin/dwarpal' client token --config '/Users/a/Library/Application Support/dwarpal/dwarpal.yaml'"
)

func golden(t *testing.T, name string, got []byte) {
	t.Helper()
	path := filepath.Join("testdata", name)
	if *update {
		if err := os.WriteFile(path, got, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff(string(want), string(got)); diff != "" {
		t.Fatalf("%s (-want +got):\n%s", name, diff)
	}
}

func TestNewPlanNewFile(t *testing.T) {
	p, err := NewPlan(Input{Endpoint: endpoint, HelperCommand: helper})
	if err != nil {
		t.Fatal(err)
	}
	golden(t, "new-file.json", p.New)
	golden(t, "new-file.diff", []byte(p.Diff))
	if strings.Contains(string(p.New), "OTEL_EXPORTER_OTLP_HEADERS") {
		t.Fatal("the plan must not write the token header; the helper supplies it")
	}
}

func TestNewPlanMergesAndMasks(t *testing.T) {
	in, err := os.ReadFile(filepath.Join("testdata", "merge-input.json"))
	if err != nil {
		t.Fatal(err)
	}
	p, err := NewPlan(Input{Existing: in, Endpoint: endpoint, HelperCommand: helper})
	if err != nil {
		t.Fatal(err)
	}
	golden(t, "merge.json", p.New)
	golden(t, "merge.diff", []byte(p.Diff))
	if strings.Contains(p.Diff, "sk-ant-s3cret") {
		t.Fatal("diff shows an env secret")
	}
	want := export.KeyChange{Key: "env.OTEL_EXPORTER_OTLP_ENDPOINT", Replaced: true}
	if !containsChange(p.Changes, want) {
		t.Fatalf("changes %+v lack %+v", p.Changes, want)
	}
}

func containsChange(cs []export.KeyChange, want export.KeyChange) bool {
	for _, c := range cs {
		if c == want {
			return true
		}
	}
	return false
}

func TestNewPlanDiffShowsReformatting(t *testing.T) {
	in := []byte(`{"model":"opus","env":{"ANTHROPIC_API_KEY":"sk-ant-s3cret"}}`) // one line on disk
	p, err := NewPlan(Input{Existing: in, Endpoint: endpoint, HelperCommand: helper})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(p.Diff, `-{"model":"opus","env":{"ANTHROPIC_API_KEY":"***"}}`) {
		t.Fatalf("diff hides that the one-line file is rewritten:\n%s", p.Diff)
	}
	if strings.Contains(p.Diff, "sk-ant-s3cret") {
		t.Fatal("diff shows an env secret")
	}
}

func TestNewPlanTouchesOnlyEnvAndHelper(t *testing.T) {
	in, _ := os.ReadFile(filepath.Join("testdata", "merge-input.json"))
	p, err := NewPlan(Input{Existing: in, Endpoint: endpoint, HelperCommand: helper})
	if err != nil {
		t.Fatal(err)
	}
	var before, after map[string]any
	if err := json.Unmarshal(in, &before); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(p.New, &after); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"env", HelperKey} {
		delete(before, k)
		delete(after, k)
	}
	if diff := cmp.Diff(before, after); diff != "" {
		t.Fatalf("keys other than env and %s changed (-before +after):\n%s", HelperKey, diff)
	}
}

func TestNewPlanIsIdempotent(t *testing.T) {
	first, err := NewPlan(Input{Endpoint: endpoint, HelperCommand: helper})
	if err != nil {
		t.Fatal(err)
	}
	second, err := NewPlan(Input{Existing: first.New, Endpoint: endpoint, HelperCommand: helper})
	if err != nil || len(second.Changes) != 0 || second.Diff != "" || string(second.New) != string(first.New) {
		t.Fatalf("second plan: %+v, %v", second, err)
	}
}

func TestNewPlanWarnsAboutOverrides(t *testing.T) {
	in := []byte(`{"env":{"OTEL_EXPORTER_OTLP_HEADERS":"Authorization=Bearer old","OTEL_EXPORTER_OTLP_LOGS_ENDPOINT":"http://x"}}`)
	p, err := NewPlan(Input{Existing: in, Endpoint: endpoint, HelperCommand: helper})
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(p.Warnings, "\n")
	for _, key := range []string{"OTEL_EXPORTER_OTLP_HEADERS", "OTEL_EXPORTER_OTLP_LOGS_ENDPOINT"} {
		if !strings.Contains(joined, key) {
			t.Errorf("no warning names %s", key)
		}
	}
	if strings.Contains(joined, "Bearer old") || strings.Contains(joined, "http://x") {
		t.Error("warning shows a value")
	}
}

func TestNewPlanRefuses(t *testing.T) {
	if _, err := NewPlan(Input{Existing: []byte(`{"a":"s3cret",}`), Endpoint: endpoint, HelperCommand: helper}); !errors.Is(err, export.ErrInvalidSettings) || strings.Contains(err.Error(), "s3cret") {
		t.Errorf("invalid JSON: %v", err)
	}
	if _, err := NewPlan(Input{HelperCommand: helper}); !errors.Is(err, export.ErrNoEndpoint) {
		t.Errorf("no endpoint: %v", err)
	}
	if _, err := NewPlan(Input{Endpoint: endpoint}); !errors.Is(err, ErrNoHelperCommand) {
		t.Errorf("no helper: %v", err)
	}
}

func TestHeadersJSON(t *testing.T) {
	const token = "dwp_abc-DEF_123"
	got, err := HeadersJSON(token)
	if err != nil || string(got) != `{"Authorization":"Bearer dwp_abc-DEF_123"}`+"\n" {
		t.Fatalf("HeadersJSON = %q, %v", got, err)
	}
	if _, err := HeadersJSON(`dwp_a","X":"s3cret`); !errors.Is(err, export.ErrInvalidIngestToken) || strings.Contains(err.Error(), "s3cret") {
		t.Fatalf("injection attempt: %v", err)
	}
}

func TestHelperCommandQuotes(t *testing.T) {
	got := HelperCommand("/Apps/my bin/dwarpal", "/Users/o'neil/dwarpal.yaml")
	want := `'/Apps/my bin/dwarpal' client token --config '/Users/o'\''neil/dwarpal.yaml'`
	if got != want {
		t.Fatalf("HelperCommand = %s, want %s", got, want)
	}
}

func FuzzNewPlan(f *testing.F) {
	for _, seed := range []string{"", "{}", `{"env":{"A":"b"}}`, `{"env":[]}`, `{"a":1,}`, "\ufeff{}", `{"a":{"b":{"c":[1,{"d":null}]}}}`} {
		f.Add([]byte(seed))
	}
	f.Fuzz(func(t *testing.T, existing []byte) {
		p, err := NewPlan(Input{Existing: existing, Endpoint: endpoint, HelperCommand: helper})
		if err != nil {
			if !errors.Is(err, export.ErrInvalidSettings) {
				t.Fatalf("unexpected error kind: %v", err)
			}
			return
		}
		if !json.Valid(p.New) {
			t.Fatalf("plan produced invalid JSON: %q", p.New)
		}
		again, err := NewPlan(Input{Existing: p.New, Endpoint: endpoint, HelperCommand: helper})
		if err != nil || len(again.Changes) != 0 {
			t.Fatalf("not idempotent: %+v, %v", again.Changes, err)
		}
	})
}
```

`internal/clientsetup/testdata/merge-input.json` (hand-written input, not a golden):

```json
{
  "model": "opus",
  "env": {
    "ANTHROPIC_API_KEY": "sk-ant-s3cret",
    "OTEL_EXPORTER_OTLP_ENDPOINT": "http://old.example:4318"
  },
  "permissions": {
    "allow": ["Bash(make test)"]
  },
  "hooks": {}
}
```

- [ ] **Step 2: Run to verify they fail**

Run: `make test PKG=./internal/clientsetup`
Expected: FAIL to compile (`undefined: NewPlan`).

- [ ] **Step 3: Implement**

`internal/clientsetup/clientsetup.go`:

```go
// Package clientsetup plans the opt-in edit `dwarpal client setup` makes to the user's Claude Code
// settings: the telemetry env block and the otelHeadersHelper entry, nothing else. It is pure:
// bytes and values in, new bytes, a masked diff and a change list out.
package clientsetup

import (
	"errors"
	"fmt"
	"strings"

	"github.com/PramodTKodag/dwarpal/internal/export"
)

// HelperKey is the settings key whose command Claude Code runs to get OTLP headers.
const HelperKey = "otelHeadersHelper"

// diffPath names the file in diff headers.
const diffPath = ".claude/settings.json"

// ErrNoHelperCommand means the caller gave no helper command.
var ErrNoHelperCommand = errors.New("helper command is empty")

// Input is what NewPlan needs. Existing is nil when the settings file does not exist.
type Input struct {
	Existing      []byte
	Endpoint      string // config.PublicURL
	HelperCommand string // see HelperCommand
}

// Plan is the edit. New equals Existing and Diff is "" when Changes is empty.
type Plan struct {
	New      []byte
	Diff     string
	Changes  []export.KeyChange
	Warnings []string // name keys, never values
}

// NewPlan merges the telemetry env and the helper entry into the existing settings.
func NewPlan(in Input) (Plan, error) {
	switch {
	case in.Endpoint == "":
		return Plan{}, export.ErrNoEndpoint
	case in.HelperCommand == "":
		return Plan{}, ErrNoHelperCommand
	}
	env := export.TelemetryEnv(export.Telemetry{Endpoint: in.Endpoint})
	top := []export.EnvVar{{Name: HelperKey, Value: in.HelperCommand}}
	out, changes, err := export.SetStringKeys(in.Existing, env, top)
	if err != nil {
		return Plan{}, fmt.Errorf("client setup plan: %w", err)
	}
	// A static OTEL_EXPORTER_OTLP_HEADERS is an override here: client setup sends the token
	// through the helper and never writes that key.
	overrides, err := export.EnvOverrides(out, export.EnvOTLPHeaders)
	if err != nil {
		return Plan{}, fmt.Errorf("client setup plan: %w", err)
	}
	p := Plan{New: out, Changes: changes}
	for _, key := range overrides {
		p.Warnings = append(p.Warnings, fmt.Sprintf(
			"env.%s is set and overrides what dwarpal configures; remove it so telemetry reaches dwarpal.", key))
	}
	if len(changes) > 0 {
		if p.Diff, err = MaskedDiff(in.Existing, out); err != nil {
			return Plan{}, fmt.Errorf("client setup plan: %w", err)
		}
	}
	return p, nil
}

// MaskedDiff is a unified diff of two settings files as they are on disk, with every secret env
// value masked in place. old nil means the file is new; new nil means the file is removed.
func MaskedDiff(old, new []byte) (string, error) {
	oldMasked, err := export.MaskEnvSecretsRaw(old)
	if err != nil {
		return "", err
	}
	newMasked, err := export.MaskEnvSecretsRaw(new)
	if err != nil {
		return "", err
	}
	return export.UnifiedDiff(diffPath, oldMasked, newMasked), nil
}

// HeadersJSON is what `dwarpal client token` prints for otelHeadersHelper.
func HeadersJSON(token string) ([]byte, error) {
	if !export.ValidIngestToken(token) {
		return nil, export.ErrInvalidIngestToken
	}
	return []byte(`{"Authorization":"Bearer ` + token + `"}` + "\n"), nil
}

// HelperCommand is the otelHeadersHelper value: the dwarpal binary running `client token` for
// the given config, each path single-quoted for the POSIX shell Claude Code runs it with.
func HelperCommand(executable, configPath string) string {
	return shellQuote(executable) + " client token --config " + shellQuote(configPath)
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
```

- [ ] **Step 4: Create goldens, review them, run again**

`make test` quotes each `PKG` word, so `-update` cannot go through it. Generate the goldens inside the dev container (AGENTS.md "Goldens"):

```bash
make dev-shell
# inside the container:
go test ./internal/clientsetup -update
exit
```

Review every generated file before committing. `testdata/new-file.json` must equal:

```json
{
  "env": {
    "CLAUDE_CODE_ENABLE_TELEMETRY": "1",
    "OTEL_LOGS_EXPORTER": "otlp",
    "OTEL_EXPORTER_OTLP_PROTOCOL": "http/protobuf",
    "OTEL_EXPORTER_OTLP_ENDPOINT": "http://127.0.0.1:4318",
    "OTEL_LOG_TOOL_DETAILS": "1",
    "OTEL_METRICS_INCLUDE_REPOSITORY": "true"
  },
  "otelHeadersHelper": "'/opt/homebrew/bin/dwarpal' client token --config '/Users/a/Library/Application Support/dwarpal/dwarpal.yaml'"
}
```

Check by eye that `new-file.diff` starts `--- /dev/null`, that `merge.json` keeps `model`, `permissions`, `hooks` and `ANTHROPIC_API_KEY` in their places, and that `merge.diff` shows `***` for `ANTHROPIC_API_KEY` and also shows the one-line `"allow": ["Bash(make test)"]` array becoming three lines (the reformat the write really does). Then run: `make test PKG=./internal/clientsetup`
Expected: PASS.

- [ ] **Step 5: Run the fuzz target briefly**

Run: `make fuzz PKG=./internal/clientsetup FUZZTIME=30s`
Expected: no failure.

- [ ] **Step 6: AGENTS.md and commit**

In `AGENTS.md` "Hard rules", add `clientsetup` to the core list (`Core: toolcall, bashcmd, rules, redact, repopath, denylist, learn, replay, export, clientsetup.`).

```bash
git add internal/clientsetup AGENTS.md
git commit -m "feat(clientsetup): plan the user settings edit for client setup"
```

---

### Task 9: `dwarpal client setup`, `client undo`, `client token`

**Blocked until OP-2.**

**Files:**
- Create: `cmd/dwarpal/client.go`, `cmd/dwarpal/settingsfile.go`, `cmd/dwarpal/confirm.go`
- Create: `cmd/dwarpal/client_test.go`, `cmd/dwarpal/confirm_test.go`
- Modify: `cmd/dwarpal/root.go:43`, shared-contracts command table

**Interfaces:**
- Consumes: `clientsetup.NewPlan`, `clientsetup.MaskedDiff`, `clientsetup.HeadersJSON`, `clientsetup.HelperCommand`, `clientsetup.HelperKey` (Task 8); `fileError`, `openRegularFile`, `stageFile`, `writeFileAtomic`, `readTokenFile`, `tokenFilePath` (Task 6); `(g *globals) configFile()` (Task 3).
- Produces:
  - `func confirm(in io.Reader, prompt io.Writer, yes bool, question string) error`; `errConfirmationRequired`, `errNotConfirmed`
  - `type settingsFile struct{ path string; data []byte; exists bool; perm os.FileMode }`; `func readSettingsFile(path string) (settingsFile, error)` (`openRegularFile`; a missing file is an empty snapshot); `func (s settingsFile) unchanged() (bool, error)`
  - `func userSettingsPath(getenv func(string) string) (string, error)` — `$HOME/.claude/settings.json`; a symlink there is refused with `errSettingsSymlink` (dwarpal never writes through a link)
  - `func settingsBackupPath(cfgPath string) string` (`claude-settings.backup`) and `func settingsCreatedPath(cfgPath string) string` (`claude-settings.created`), both in the directory of the config file — the per-user config dir (0700) after `init`
  - `func writeFileOnce(path string, data []byte, perm os.FileMode) error` — `stageFile` then `os.Link`; an existing file is kept, never overwritten
  - `func recordOriginal(snap settingsFile, cfgPath string) error` — only when neither record exists: the backup (0600) when settings.json existed, else the empty `created` marker (0600)
  - `func commitSettings(snap settingsFile, next []byte, cfgPath string) error` — re-check snapshot → `recordOriginal` → `writeFileAtomic`
  - `func readOriginal(cfgPath string) ([]byte, string, error)` — the backup's bytes (non-nil, possibly empty) or nil for the `created` marker; `errNoBackup` when neither exists
  - `func (g *globals) helperCommand() (string, error)` (absolute executable + absolute config path)
  - `errSettingsChanged`, `errNoBackup`, `errNoHome`, `errSettingsSymlink`
  - `client undo` restores the backup (or removes the file setup created), then removes that record. Every file error goes through `fileError` (`settings.json`, `.claude dir`, `claude-settings.backup`, `claude-settings.created`).

- [ ] **Step 1: Write the failing confirm tests**

`cmd/dwarpal/confirm_test.go`:

```go
package main

import (
	"errors"
	"io"
	"os"
	"strings"
	"testing"
)

func TestAskYesNo(t *testing.T) {
	for answer, want := range map[string]error{"y\n": nil, "YES\n": nil, "n\n": errNotConfirmed, "\n": errNotConfirmed, "": errNotConfirmed, "yep\n": errNotConfirmed} {
		if err := askYesNo(strings.NewReader(answer), io.Discard, "Write?"); !errors.Is(err, want) {
			t.Errorf("answer %q: err = %v, want %v", answer, err, want)
		}
	}
}

func TestConfirmNeedsYesWithoutTerminal(t *testing.T) {
	if err := confirm(strings.NewReader("y\n"), io.Discard, false, "Write?"); !errors.Is(err, errConfirmationRequired) {
		t.Fatalf("non-terminal stdin: err = %v, want errConfirmationRequired", err)
	}
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close(); _ = w.Close() }()
	if isTerminal(r) {
		t.Fatal("a pipe is not a terminal")
	}
	if err := confirm(r, io.Discard, true, "Write?"); err != nil {
		t.Fatalf("--yes: %v", err)
	}
}
```

- [ ] **Step 2: Run, watch it fail, implement `confirm.go`**

Run: `make test PKG=./cmd/dwarpal` → FAIL (`undefined: askYesNo`).

```go
package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
)

var (
	errConfirmationRequired = errors.New("stdin is not a terminal; re-run with --yes to write without a prompt")
	errNotConfirmed         = errors.New("not confirmed; nothing written")
)

// confirm returns nil when the user agreed: --yes, or "y"/"yes" typed on a terminal. Without a
// terminal and without --yes it refuses, so a script never writes by accident.
func confirm(in io.Reader, prompt io.Writer, yes bool, question string) error {
	if yes {
		return nil
	}
	if !isTerminal(in) {
		return errConfirmationRequired
	}
	return askYesNo(in, prompt, question)
}

func askYesNo(in io.Reader, prompt io.Writer, question string) error {
	fmt.Fprintf(prompt, "%s [y/N] ", question)
	line, err := bufio.NewReader(in).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return fmt.Errorf("read answer: %w", err)
	}
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "y", "yes":
		return nil
	default:
		return errNotConfirmed
	}
}

// isTerminal reports whether r is a character device such as a terminal.
func isTerminal(r io.Reader) bool {
	f, ok := r.(*os.File)
	if !ok {
		return false
	}
	info, err := f.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}
```

Run again → PASS.

- [ ] **Step 3: Write the failing client tests**

`cmd/dwarpal/client_test.go`:

```go
package main

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/PramodTKodag/dwarpal/internal/config"
	"github.com/PramodTKodag/dwarpal/internal/export"
)

func settingsPathIn(env map[string]string) string {
	return filepath.Join(env["HOME"], ".claude", "settings.json")
}

func readJSON(t *testing.T, path string) map[string]any {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func initedHome(t *testing.T) (map[string]string, config.UserDirs) {
	t.Helper()
	env, dirs := soloHome(t)
	if r := runCLI(t, env, "init"); r.err != nil {
		t.Fatal(r.err)
	}
	return env, dirs
}

func soloConfigPath(dirs config.UserDirs) string {
	return filepath.Join(dirs.Config, config.ConfigFileName)
}

func notExist(t *testing.T, path, what string) {
	t.Helper()
	if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("%s exists (err %v)", what, err)
	}
}

func TestClientSetupWritesSettingsAndIsIdempotent(t *testing.T) {
	env, dirs := initedHome(t)
	cfgPath := soloConfigPath(dirs)
	r := runCLI(t, env, "client", "setup", "--yes")
	if r.err != nil {
		t.Fatalf("setup: %v\n%s", r.err, r.stderr)
	}
	path := settingsPathIn(env)
	got := readJSON(t, path)
	envBlock := got["env"].(map[string]any)
	if envBlock["OTEL_EXPORTER_OTLP_ENDPOINT"] != "http://127.0.0.1:4318" {
		t.Fatalf("endpoint = %v", envBlock["OTEL_EXPORTER_OTLP_ENDPOINT"])
	}
	if h, _ := got["otelHeadersHelper"].(string); !strings.Contains(h, " client token --config '") {
		t.Fatalf("helper = %q", h)
	}
	if _, ok := envBlock["OTEL_EXPORTER_OTLP_HEADERS"]; ok {
		t.Fatal("token header written into settings")
	}
	if mode(t, settingsCreatedPath(cfgPath)) != 0o600 {
		t.Fatal("created marker is not 0600")
	}
	notExist(t, settingsBackupPath(cfgPath), "backup of a file that did not exist")
	before, _ := os.ReadFile(path)
	r = runCLI(t, env, "client", "setup", "--yes")
	after, _ := os.ReadFile(path)
	if r.err != nil || string(before) != string(after) || !strings.Contains(r.stdout, "nothing to change") {
		t.Fatalf("second setup: %v, changed %v, stdout %q", r.err, string(before) != string(after), r.stdout)
	}
}

func TestClientSetupNeedsYesWithoutTerminal(t *testing.T) {
	env, _ := initedHome(t)
	r := runCLI(t, env, "client", "setup")
	if !errors.Is(r.err, errConfirmationRequired) {
		t.Fatalf("err = %v, want errConfirmationRequired", r.err)
	}
	if _, err := os.Stat(settingsPathIn(env)); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("wrote settings without confirmation")
	}
}

func TestClientSetupDryRunWritesNothing(t *testing.T) {
	env, _ := initedHome(t)
	r := runCLI(t, env, "client", "setup", "--dry-run")
	if r.err != nil || !strings.Contains(r.stdout, "+++ b/.claude/settings.json") {
		t.Fatalf("dry run: %v\n%s", r.err, r.stdout)
	}
	if _, err := os.Stat(filepath.Dir(settingsPathIn(env))); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("dry run created files")
	}
}

func TestClientSetupKeepsUnknownKeysAndMasksSecrets(t *testing.T) {
	env, _ := initedHome(t)
	path := settingsPathIn(env)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, path, `{"model":"opus","env":{"ANTHROPIC_API_KEY":"sk-ant-s3cret","OTEL_EXPORTER_OTLP_ENDPOINT":"http://old:1"}}`)
	r := runCLI(t, env, "client", "setup", "--yes")
	if r.err != nil {
		t.Fatal(r.err)
	}
	if strings.Contains(r.stdout+r.stderr, "sk-ant-s3cret") {
		t.Fatal("printed an env secret")
	}
	if !strings.Contains(r.stdout, "replace env.OTEL_EXPORTER_OTLP_ENDPOINT") {
		t.Fatalf("conflict not shown:\n%s", r.stdout)
	}
	got := readJSON(t, path)
	if got["model"] != "opus" || got["env"].(map[string]any)["ANTHROPIC_API_KEY"] != "sk-ant-s3cret" {
		t.Fatalf("lost keys: %v", got)
	}
}

func TestClientSetupRefusesInvalidJSON(t *testing.T) {
	env, dirs := initedHome(t)
	cfgPath := soloConfigPath(dirs)
	path := settingsPathIn(env)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	const broken = `{"apiKey": "s3cret",}`
	writeTestFile(t, path, broken)
	r := runCLI(t, env, "client", "setup", "--yes")
	if !errors.Is(r.err, export.ErrInvalidSettings) || strings.Contains(r.stderr, "s3cret") {
		t.Fatalf("err = %v, stderr %q", r.err, r.stderr)
	}
	if got, _ := os.ReadFile(path); string(got) != broken {
		t.Fatal("changed an invalid file")
	}
	notExist(t, settingsBackupPath(cfgPath), "backup written while refusing")
	notExist(t, settingsCreatedPath(cfgPath), "created marker written while refusing")
}

func TestClientSetupRefusesSymlinkedSettings(t *testing.T) {
	env, dirs := initedHome(t)
	cfgPath := soloConfigPath(dirs)
	real := filepath.Join(t.TempDir(), "dotfiles-settings.json")
	const original = `{"model":"opus"}`
	writeTestFile(t, real, original)
	link := settingsPathIn(env)
	if err := os.MkdirAll(filepath.Dir(link), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	r := runCLI(t, env, "client", "setup", "--yes")
	if !errors.Is(r.err, errSettingsSymlink) || strings.Contains(r.err.Error(), real) {
		t.Fatalf("err = %v, want errSettingsSymlink without the path", r.err)
	}
	if got, _ := os.ReadFile(real); string(got) != original {
		t.Fatal("wrote through the symlink")
	}
	notExist(t, settingsCreatedPath(cfgPath), "created marker")
}

func TestCommitSettingsAbortsWhenFileChanged(t *testing.T) {
	dir := t.TempDir()
	path, cfgPath := filepath.Join(dir, "settings.json"), filepath.Join(dir, "dwarpal.yaml")
	writeTestFile(t, path, `{"a":1}`)
	snap, err := readSettingsFile(path)
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, path, `{"a":2}`)
	if err := commitSettings(snap, []byte(`{"b":1}`), cfgPath); !errors.Is(err, errSettingsChanged) {
		t.Fatalf("err = %v, want errSettingsChanged", err)
	}
	if got, _ := os.ReadFile(path); string(got) != `{"a":2}` {
		t.Fatal("overwrote a file that changed")
	}
	notExist(t, settingsBackupPath(cfgPath), "backup")
}

func TestClientUndoRestoresBackup(t *testing.T) {
	env, dirs := initedHome(t)
	cfgPath := soloConfigPath(dirs)
	path := settingsPathIn(env)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	const original = `{"model":"opus"}`
	writeTestFile(t, path, original)
	runCLI(t, env, "client", "setup", "--yes")
	if r := runCLI(t, env, "client", "undo", "--yes"); r.err != nil {
		t.Fatal(r.err)
	}
	if got, _ := os.ReadFile(path); string(got) != original {
		t.Fatalf("undo restored %q", got)
	}
	notExist(t, settingsBackupPath(cfgPath), "backup after undo")
	if r := runCLI(t, env, "client", "undo", "--yes"); !errors.Is(r.err, errNoBackup) {
		t.Fatalf("second undo: %v, want errNoBackup", r.err)
	}
}

// A second setup (after the user edited the file) must not replace the original backup.
func TestClientSetupKeepsFirstBackup(t *testing.T) {
	env, dirs := initedHome(t)
	cfgPath := soloConfigPath(dirs)
	path := settingsPathIn(env)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	const original = `{"model":"opus"}`
	writeTestFile(t, path, original)
	runCLI(t, env, "client", "setup", "--yes")
	writeTestFile(t, path, `{"model":"sonnet"}`)
	if r := runCLI(t, env, "client", "setup", "--yes"); r.err != nil {
		t.Fatal(r.err)
	}
	if got, _ := os.ReadFile(settingsBackupPath(cfgPath)); string(got) != original {
		t.Fatalf("backup = %q, want the first original", got)
	}
	if r := runCLI(t, env, "client", "undo", "--yes"); r.err != nil {
		t.Fatal(r.err)
	}
	if got, _ := os.ReadFile(path); string(got) != original {
		t.Fatalf("undo restored %q", got)
	}
}

// An existing empty file is backed up as empty and restored as an empty file, not removed.
func TestClientUndoRestoresEmptyFile(t *testing.T) {
	env, dirs := initedHome(t)
	cfgPath := soloConfigPath(dirs)
	path := settingsPathIn(env)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, path, "")
	runCLI(t, env, "client", "setup", "--yes")
	notExist(t, settingsCreatedPath(cfgPath), "created marker for an existing file")
	if r := runCLI(t, env, "client", "undo", "--yes"); r.err != nil {
		t.Fatal(r.err)
	}
	if got, err := os.ReadFile(path); err != nil || len(got) != 0 {
		t.Fatalf("undo: %q, %v; want the empty file back", got, err)
	}
}

func TestClientUndoRemovesFileSetupCreated(t *testing.T) {
	env, dirs := initedHome(t)
	cfgPath := soloConfigPath(dirs)
	runCLI(t, env, "client", "setup", "--yes")
	if r := runCLI(t, env, "client", "undo", "--yes"); r.err != nil {
		t.Fatal(r.err)
	}
	notExist(t, settingsPathIn(env), "settings file that did not exist before setup")
	notExist(t, settingsCreatedPath(cfgPath), "created marker after undo")
}

func TestClientFileErrorsNameNoPath(t *testing.T) {
	env, dirs := initedHome(t)
	cfgPath := soloConfigPath(dirs)
	path := settingsPathIn(env)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, path, `{}`)
	if err := os.Chmod(path, 0o000); err != nil {
		t.Fatal(err)
	}
	r := runCLI(t, env, "client", "setup", "--yes")
	if r.err == nil || strings.Contains(r.err.Error(), env["HOME"]) {
		t.Fatalf("setup on an unreadable file: %v", r.err)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatal(err)
	}
	runCLI(t, env, "client", "setup", "--yes")
	if err := os.Chmod(settingsBackupPath(cfgPath), 0o000); err != nil {
		t.Fatal(err)
	}
	r = runCLI(t, env, "client", "undo", "--yes")
	if r.err == nil || strings.Contains(r.err.Error(), env["HOME"]) {
		t.Fatalf("undo with an unreadable backup: %v", r.err)
	}
}

func TestClientTokenPrintsHeaders(t *testing.T) {
	env, dirs := initedHome(t)
	cfgPath := soloConfigPath(dirs)
	tokenPath := tokenFilePath(cfgPath)
	token, err := readTokenFile(tokenPath)
	if err != nil {
		t.Fatal(err)
	}
	r := runCLI(t, env, "client", "token")
	if r.err != nil || r.stdout != `{"Authorization":"Bearer `+token+`"}`+"\n" {
		t.Fatalf("client token: %v, %q", r.err, r.stdout)
	}
	if err := os.Chmod(tokenPath, 0o644); err != nil {
		t.Fatal(err)
	}
	r = runCLI(t, env, "client", "token")
	if !errors.Is(r.err, errTokenFileExposed) || strings.Contains(r.stdout+r.stderr, token) {
		t.Fatalf("exposed file: %v; output leaks token %v", r.err, strings.Contains(r.stdout+r.stderr, token))
	}
}
```

- [ ] **Step 4: Run to verify they fail**

Run: `make test PKG=./cmd/dwarpal`
Expected: FAIL (`unknown command "client"`).

- [ ] **Step 5: Implement `settingsfile.go`**

```go
package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
)

var (
	errSettingsChanged = errors.New("the settings file changed while waiting for confirmation; nothing written, run the command again")
	errNoBackup        = errors.New("no client setup backup to restore")
	errNoHome          = errors.New("HOME is not an absolute path")
	errSettingsSymlink = errors.New("the Claude Code user settings file is a symlink; dwarpal writes only a regular file, so edit it by hand")
)

// settingsName names the settings file in errors, which never carry its path.
const settingsName = "settings.json"

// settingsFile is a snapshot of the user's Claude Code settings file.
type settingsFile struct {
	path   string
	data   []byte // nil when the file does not exist
	exists bool
	perm   os.FileMode
}

// userSettingsPath is $HOME/.claude/settings.json. A symlink there is refused: writing through
// it would change a file outside ~/.claude, and replacing it would break the user's link.
func userSettingsPath(getenv func(string) string) (string, error) {
	home := getenv("HOME")
	if !filepath.IsAbs(home) {
		return "", errNoHome
	}
	path := filepath.Join(home, ".claude", settingsName)
	info, err := os.Lstat(path)
	switch {
	case err == nil && info.Mode()&fs.ModeSymlink != 0:
		return "", errSettingsSymlink
	case err == nil, errors.Is(err, fs.ErrNotExist):
		return path, nil
	default:
		return "", fileError("read", settingsName, err)
	}
}

// settingsBackupPath holds settings.json as it was before the first client setup write. It sits
// in dwarpal's config directory (0700 after init), not in ~/.claude, at 0600: it can hold secrets.
func settingsBackupPath(cfgPath string) string {
	return filepath.Join(filepath.Dir(cfgPath), "claude-settings.backup")
}

// settingsCreatedPath marks that client setup created settings.json, so undo removes it.
func settingsCreatedPath(cfgPath string) string {
	return filepath.Join(filepath.Dir(cfgPath), "claude-settings.created")
}

// readSettingsFile snapshots path. A missing file is an empty snapshot; anything but a regular
// file is refused (openRegularFile).
func readSettingsFile(path string) (settingsFile, error) {
	f, info, err := openRegularFile(path, settingsName)
	if errors.Is(err, fs.ErrNotExist) {
		return settingsFile{path: path, perm: 0o600}, nil
	}
	if err != nil {
		return settingsFile{}, err
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(f)
	if err != nil {
		return settingsFile{}, fileError("read", settingsName, err)
	}
	return settingsFile{path: path, data: data, exists: true, perm: info.Mode().Perm()}, nil
}

// unchanged reports whether the file on disk still matches the snapshot.
func (s settingsFile) unchanged() (bool, error) {
	now, err := readSettingsFile(s.path)
	if err != nil {
		return false, err
	}
	return now.exists == s.exists && bytes.Equal(now.data, s.data), nil
}

// writeFileOnce creates path with data (perm) unless something is already there. The hard link
// from a synced temp file is atomic and fails on an existing name, so an existing file is never
// overwritten or left half-written.
func writeFileOnce(path string, data []byte, perm os.FileMode) error {
	pending, err := stageFile(path, data, perm)
	if err != nil {
		return err
	}
	defer pending.discard()
	if err := os.Link(pending.tmp, path); err != nil && !errors.Is(err, fs.ErrExist) {
		return fileError("write", filepath.Base(path), err)
	}
	return nil
}

// recordOriginal keeps what undo needs, once: the original bytes when settings.json existed, else
// a marker that setup created it. A later setup keeps the first record.
func recordOriginal(snap settingsFile, cfgPath string) error {
	for _, record := range []string{settingsBackupPath(cfgPath), settingsCreatedPath(cfgPath)} {
		_, err := os.Lstat(record)
		if err == nil {
			return nil
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return fileError("read", filepath.Base(record), err)
		}
	}
	if snap.exists {
		return writeFileOnce(settingsBackupPath(cfgPath), snap.data, 0o600)
	}
	return writeFileOnce(settingsCreatedPath(cfgPath), nil, 0o600)
}

// commitSettings re-checks the snapshot, records the original, then writes next atomically with
// the file's existing mode.
func commitSettings(snap settingsFile, next []byte, cfgPath string) error {
	same, err := snap.unchanged()
	if err != nil {
		return err
	}
	if !same {
		return errSettingsChanged
	}
	if err := os.MkdirAll(filepath.Dir(snap.path), 0o700); err != nil {
		return fileError("write", ".claude dir", err)
	}
	if err := recordOriginal(snap, cfgPath); err != nil {
		return err
	}
	return writeFileAtomic(snap.path, next, snap.perm)
}

// readOriginal returns what undo restores and the record to remove afterwards: the backup's bytes
// (non-nil, possibly empty), or nil when setup created the file.
func readOriginal(cfgPath string) ([]byte, string, error) {
	backup := settingsBackupPath(cfgPath)
	f, _, err := openRegularFile(backup, filepath.Base(backup))
	if err == nil {
		defer func() { _ = f.Close() }()
		data, readErr := io.ReadAll(f)
		if readErr != nil {
			return nil, "", fileError("read", filepath.Base(backup), readErr)
		}
		return data, backup, nil
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return nil, "", err
	}
	created := settingsCreatedPath(cfgPath)
	if _, err := os.Lstat(created); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, "", errNoBackup
		}
		return nil, "", fileError("read", filepath.Base(created), err)
	}
	return nil, created, nil
}
```

`io.ReadAll` returns a non-nil slice, so an empty original file restores as an empty file (`TestClientUndoRestoresEmptyFile`).

- [ ] **Step 6: Implement `client.go`**

```go
package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/PramodTKodag/dwarpal/internal/clientsetup"
)

type writeOptions struct{ yes, dryRun bool }

func newClientCmd(g *globals) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "client",
		Short: "Point this machine's Claude Code at dwarpal",
		Args:  cobra.NoArgs,
	}
	var setupOpts, undoOpts writeOptions
	setup := &cobra.Command{
		Use:   "setup",
		Short: "Add the telemetry env and otelHeadersHelper to ~/.claude/settings.json",
		Long: "Shows a diff and asks before writing. Touches only env and otelHeadersHelper. The first write " +
			"keeps the original as a 0600 copy in dwarpal's config directory (later writes keep that first copy); " +
			"the new file is written atomically. Refuses a symlinked settings file. Without a terminal, --yes is required.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return g.runClientSetup(cmd.InOrStdin(), setupOpts) },
	}
	undo := &cobra.Command{
		Use:   "undo",
		Short: "Restore ~/.claude/settings.json as it was before client setup, then drop the backup",
		Args:  cobra.NoArgs,
		RunE:  func(cmd *cobra.Command, _ []string) error { return g.runClientUndo(cmd.InOrStdin(), undoOpts) },
	}
	for c, o := range map[*cobra.Command]*writeOptions{setup: &setupOpts, undo: &undoOpts} {
		c.Flags().BoolVar(&o.yes, "yes", false, "write without asking")
		c.Flags().BoolVar(&o.dryRun, "dry-run", false, "print the diff and write nothing")
	}
	token := &cobra.Command{
		Use:   "token",
		Short: "Print the OTLP auth header JSON (Claude Code runs this as otelHeadersHelper)",
		Args:  cobra.NoArgs,
		RunE:  func(*cobra.Command, []string) error { return g.runClientToken() },
	}
	cmd.AddCommand(setup, undo, token)
	return cmd
}

// helperCommand is the otelHeadersHelper value for this binary and config.
func (g *globals) helperCommand() (string, error) {
	cfgPath, err := g.configFile()
	if err != nil {
		return "", err
	}
	absCfg, err := filepath.Abs(cfgPath)
	if err != nil {
		return "", fmt.Errorf("client setup: config path: %w", err)
	}
	exe, err := os.Executable()
	if err != nil {
		return "", fmt.Errorf("client setup: executable: %w", err)
	}
	return clientsetup.HelperCommand(exe, absCfg), nil
}

func (g *globals) runClientSetup(stdin io.Reader, opts writeOptions) error {
	cfgPath, err := g.configFile()
	if err != nil {
		return err
	}
	cfg, err := config.Load(cfgPath)
	if err != nil {
		return err
	}
	helper, err := g.helperCommand()
	if err != nil {
		return err
	}
	path, err := userSettingsPath(g.getenv)
	if err != nil {
		return fmt.Errorf("client setup: %w", err)
	}
	snap, err := readSettingsFile(path)
	if err != nil {
		return fmt.Errorf("client setup: %w", err)
	}
	plan, err := clientsetup.NewPlan(clientsetup.Input{Existing: snap.data, Endpoint: cfg.PublicURL, HelperCommand: helper})
	if err != nil {
		return fmt.Errorf("client setup: %w", err)
	}
	for _, w := range plan.Warnings {
		fmt.Fprintf(g.stdout, "warning: %s\n", w)
	}
	if len(plan.Changes) == 0 {
		fmt.Fprintln(g.stdout, "Claude Code settings already point at dwarpal; nothing to change.")
		return nil
	}
	fmt.Fprint(g.stdout, plan.Diff)
	for _, c := range plan.Changes {
		verb := "add    "
		if c.Replaced {
			verb = "replace"
		}
		fmt.Fprintf(g.stdout, "%s %s\n", verb, c.Key)
	}
	if opts.dryRun {
		return nil
	}
	if err := confirm(stdin, g.stderr, opts.yes, "Write "+path+"?"); err != nil {
		return err
	}
	if err := commitSettings(snap, plan.New, cfgPath); err != nil {
		return fmt.Errorf("client setup: %w", err)
	}
	fmt.Fprintf(g.stdout, "wrote %s\nStart a new Claude Code session to pick it up. dwarpal client undo restores the original.\n", path)
	return nil
}

func (g *globals) runClientUndo(stdin io.Reader, opts writeOptions) error {
	cfgPath, err := g.configFile()
	if err != nil {
		return err
	}
	path, err := userSettingsPath(g.getenv)
	if err != nil {
		return fmt.Errorf("client undo: %w", err)
	}
	restored, record, err := readOriginal(cfgPath)
	if err != nil {
		return fmt.Errorf("client undo: %w", err)
	}
	snap, err := readSettingsFile(path)
	if err != nil {
		return fmt.Errorf("client undo: %w", err)
	}
	diff, err := clientsetup.MaskedDiff(snap.data, restored)
	if err != nil {
		return fmt.Errorf("client undo: %w", err)
	}
	fmt.Fprint(g.stdout, diff)
	if opts.dryRun {
		return nil
	}
	if err := confirm(stdin, g.stderr, opts.yes, "Restore "+path+"?"); err != nil {
		return err
	}
	same, err := snap.unchanged()
	if err != nil {
		return fmt.Errorf("client undo: %w", err)
	}
	if !same {
		return errSettingsChanged
	}
	if restored == nil { // setup created the file, so undo removes it
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("client undo: %w", fileError("remove", settingsName, err))
		}
	} else if err := writeFileAtomic(path, restored, snap.perm); err != nil {
		return fmt.Errorf("client undo: %w", err)
	}
	if err := os.Remove(record); err != nil {
		return fmt.Errorf("client undo: %w", fileError("remove", filepath.Base(record), err))
	}
	fmt.Fprintf(g.stdout, "restored %s\n", path)
	return nil
}

// runClientToken prints the header JSON. It needs only the config path, not a valid config,
// so it stays fast and quiet when Claude Code runs it.
func (g *globals) runClientToken() error {
	cfgPath, err := g.configFile()
	if err != nil {
		return err
	}
	token, err := readTokenFile(tokenFilePath(cfgPath))
	if err != nil {
		return fmt.Errorf("client token: %w", err)
	}
	out, err := clientsetup.HeadersJSON(token)
	if err != nil {
		return fmt.Errorf("client token: %w", err)
	}
	if _, err := g.stdout.Write(out); err != nil {
		return fmt.Errorf("client token: %w", err)
	}
	return nil
}
```

Add `errors`, `io/fs` and `github.com/PramodTKodag/dwarpal/internal/config` to the imports. Register `newClientCmd(g)` in `root.go`.

- [ ] **Step 7: Run to verify they pass**

Run: `make test PKG=./cmd/dwarpal`
Expected: PASS.

- [ ] **Step 8: Docs and commit**

Add to the shared-contracts command table: `client setup` (`--yes`, `--dry-run`), `client undo` (`--yes`, `--dry-run`), `client token` (—).

```bash
git add cmd/dwarpal docs/plans/2026-12-08-shared-contracts.md
git commit -m "feat(cmd): add client setup, undo and token"
```

---

### Task 10: `dwarpal doctor`

**Blocked until OP-2.**

**Files:**
- Modify: `internal/store/store.go` (add `OpenReadOnly`), test in `internal/store/store_test.go`
- Create: `cmd/dwarpal/doctor.go`, `cmd/dwarpal/doctor_test.go`
- Modify: `cmd/dwarpal/root.go:43`, shared-contracts command table

**Interfaces:**
- Consumes: `newHealthTarget(cfg config.Config) (healthTarget, error)`, `(healthTarget).probe(ctx) error`, `healthTimeout` (healthcheck.go); `readTokenFile`, `tokenFilePath` (Task 6); `userSettingsPath`, `readSettingsFile`, `(g *globals) helperCommand()` (Task 9); `clientsetup.NewPlan`, `clientsetup.HelperKey` (Task 8); `(*store.Store).IngestTokenHash`, `(*store.Store).CallsSince`, `toolcall.Call.HumanApproved()`.
- Produces:
  - `func store.OpenReadOnly(ctx context.Context, dataDir string) (*store.Store, error)` — no mkdir, no file creation by dwarpal, no migrations; same private-dir/file/sidecar checks as `Open`; DSN `mode=ro` + `_pragma=query_only(1)`, pinged once. A missing data dir or database returns an error matching `fs.ErrNotExist`. (SQLite itself may add its 0600 `-shm` sidecar to read a WAL database.)
  - `errDoctorFailed`; `type callSummary struct{ count, approved int; last time.Time }`; `func summarizeCalls(ctx context.Context, st *store.Store) (callSummary, error)`. Exit 0 with warnings, exit 1 on any failed check.
  - Doctor is read-only: it opens the store with `OpenReadOnly` and writes no file. The token line says what it checks: the token file matches the hash stored in `state.db` (a local check; the `/healthz` probe carries no token, so it proves nothing about auth).

- [ ] **Step 1: Write the failing store test**

Append to `internal/store/store_test.go` (add `"io/fs"` to its imports):

```go
func TestOpenReadOnlyReadsAndRefusesWrites(t *testing.T) {
	ctx := context.Background()
	st, dir := openTestStore(t)
	want := [32]byte{1, 2, 3}
	if err := st.CreateIngestTokenHash(ctx, want); err != nil {
		t.Fatal(err)
	}
	ro, err := OpenReadOnly(ctx, dir)
	if err != nil {
		t.Fatalf("OpenReadOnly: %v", err)
	}
	t.Cleanup(func() { _ = ro.Close() })
	if got, err := ro.IngestTokenHash(ctx); err != nil || got != want {
		t.Fatalf("IngestTokenHash = %x, %v", got, err)
	}
	if _, err := ro.state.ExecContext(ctx, "CREATE TABLE doctor_probe(a)"); err == nil {
		t.Fatal("read-only store accepted a write")
	}
}

func TestOpenReadOnlyNeedsAnExistingStore(t *testing.T) {
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "data")
	if _, err := OpenReadOnly(ctx, dir); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("missing dir: err = %v, want fs.ErrNotExist", err)
	}
	if _, err := os.Stat(dir); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("OpenReadOnly created the data dir")
	}
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenReadOnly(ctx, dir); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("missing databases: err = %v, want fs.ErrNotExist", err)
	}
	if _, err := os.Stat(filepath.Join(dir, eventsFile)); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("OpenReadOnly created events.db")
	}
}
```

- [ ] **Step 2: Run to verify it fails**

Run: `make test PKG=./internal/store`
Expected: FAIL (`undefined: OpenReadOnly`).

- [ ] **Step 3: Implement `OpenReadOnly`**

In `internal/store/store.go`, split the URI building out of `dsn` so both DSNs share the path escaping, and add:

```go
// OpenReadOnly opens an existing store for reading only. Unlike Open it creates no directory or
// database and runs no migrations; the same private-mode checks apply. Writes fail (mode=ro,
// query_only). A missing data dir or database returns an error matching fs.ErrNotExist.
func OpenReadOnly(ctx context.Context, dataDir string) (*Store, error) {
	dataDir, err := filepath.Abs(dataDir)
	if err != nil {
		return nil, fmt.Errorf("open store read-only: resolve data dir: %w", err)
	}
	if err := checkPrivateDir(dataDir); err != nil {
		return nil, fmt.Errorf("open store read-only: %w", err)
	}
	events, err := openReadOnlyDB(ctx, filepath.Join(dataDir, eventsFile))
	if err != nil {
		return nil, fmt.Errorf("open store read-only: %w", err)
	}
	state, err := openReadOnlyDB(ctx, filepath.Join(dataDir, stateFile))
	if err != nil {
		_ = events.Close()
		return nil, fmt.Errorf("open store read-only: %w", err)
	}
	return &Store{events: events, state: state}, nil
}

func openReadOnlyDB(ctx context.Context, path string) (*sql.DB, error) {
	if err := checkPrivateFile(path); err != nil {
		return nil, err
	}
	if err := checkSidecars(path); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", readOnlyDSN(path))
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", filepath.Base(path), err)
	}
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("open %s: %w", filepath.Base(path), mapErr(err))
	}
	return db, nil
}

// dsn builds the read-write SQLite URI for an absolute path.
func dsn(path string) string {
	q := url.Values{}
	q.Add("_pragma", "busy_timeout(5000)")
	q.Add("_pragma", "journal_mode(WAL)")
	q.Add("_pragma", "foreign_keys(1)")
	q.Set("_txlock", "immediate")
	return fileURI(path, q)
}

// readOnlyDSN builds a URI that SQLite opens read-only; query_only also refuses writes on the
// connection. It sets no journal mode, since that is a write.
func readOnlyDSN(path string) string {
	q := url.Values{}
	q.Set("mode", "ro")
	q.Add("_pragma", "busy_timeout(5000)")
	q.Add("_pragma", "query_only(1)")
	return fileURI(path, q)
}

// fileURI escapes the path so that '?', '#' and '%' in the data dir cannot change which file
// SQLite opens.
func fileURI(path string, q url.Values) string {
	slashed := filepath.ToSlash(path)
	if !strings.HasPrefix(slashed, "/") {
		slashed = "/" + slashed // Windows drive path: file:///C:/...
	}
	return (&url.URL{Scheme: "file", Path: slashed, RawQuery: q.Encode()}).String()
}
```

(The old `dsn` body is replaced by the `dsn` + `fileURI` pair above; its existing tests keep passing.)

- [ ] **Step 4: Run to verify it passes, then commit**

Run: `make test PKG=./internal/store`
Expected: PASS.

```bash
git add internal/store
git commit -m "feat(store): add OpenReadOnly for read-only checks"
```

- [ ] **Step 5: Write the failing tests**

`cmd/dwarpal/doctor_test.go`:

```go
package main

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/PramodTKodag/dwarpal/internal/config"
	"github.com/PramodTKodag/dwarpal/internal/ingest"
	"github.com/PramodTKodag/dwarpal/internal/store"
	"github.com/PramodTKodag/dwarpal/internal/toolcall"
)

// doctorSetup runs init and client setup in a temp HOME against a config whose listen is a
// live test server, and returns the env, dirs and store path.
func doctorSetup(t *testing.T, serverUp bool, calls ...toolcall.Call) (map[string]string, config.UserDirs) {
	t.Helper()
	env, dirs := initedHome(t)
	st, err := store.Open(context.Background(), dirs.Data)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if len(calls) > 0 {
		if err := st.UpsertCalls(context.Background(), calls); err != nil {
			t.Fatal(err)
		}
	}
	srv := httptest.NewServer(ingest.NewHandler(config.Defaults(), st, nil, slog.New(slog.NewTextHandler(io.Discard, nil))))
	t.Cleanup(srv.Close)
	addr := srv.Listener.Addr().String()
	if !serverUp {
		srv.Close()
	}
	writeTestFile(t, filepath.Join(dirs.Config, config.ConfigFileName),
		"listen: "+addr+"\ndata_dir: "+dirs.Data+"\nlearn:\n  min_developers: 1\n  min_calls: 3\n")
	if r := runCLI(t, env, "client", "setup", "--yes"); r.err != nil {
		t.Fatal(r.err)
	}
	return env, dirs
}

func approved(id string) toolcall.Call {
	return frontendBash(id, "npm test a", toolcall.DecisionAccept, toolcall.SourceUserTemporary)
}

func TestDoctorAllGood(t *testing.T) {
	env, dirs := doctorSetup(t, true, approved("toolu_1"))
	r := runCLI(t, env, "doctor")
	if r.err != nil {
		t.Fatalf("doctor: %v\n%s", r.err, r.stdout)
	}
	for _, want := range []string{"ok   server", "ok   token", "ok   client", "ok   events: 1 tool calls stored, last at "} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("stdout lacks %q:\n%s", want, r.stdout)
		}
	}
	token, _ := readTokenFile(filepath.Join(dirs.Config, config.TokenFileName))
	if strings.Contains(r.stdout+r.stderr, token) {
		t.Fatal("doctor printed the token")
	}
}

func TestDoctorWarnsWhenNothingWasApproved(t *testing.T) {
	env, _ := doctorSetup(t, true, frontendBash("toolu_1", "npm test a", toolcall.DecisionAccept, toolcall.SourceConfig))
	r := runCLI(t, env, "doctor")
	if r.err != nil || !strings.Contains(r.stdout, "warn events") || !strings.Contains(r.stdout, "--permission-mode default") {
		t.Fatalf("doctor: %v\n%s", r.err, r.stdout)
	}
}

func TestDoctorFailsWhenServerDown(t *testing.T) {
	env, _ := doctorSetup(t, false)
	r := runCLI(t, env, "doctor")
	if !errors.Is(r.err, errDoctorFailed) || code(r.err) != 1 || !strings.Contains(r.stdout, "FAIL server") {
		t.Fatalf("doctor: %v\n%s", r.err, r.stdout)
	}
}

func TestDoctorFailsWithoutClientSettings(t *testing.T) {
	env, _ := doctorSetup(t, true)
	if r := runCLI(t, env, "client", "undo", "--yes"); r.err != nil {
		t.Fatal(r.err)
	}
	r := runCLI(t, env, "doctor")
	if !errors.Is(r.err, errDoctorFailed) || !strings.Contains(r.stdout, "FAIL client") {
		t.Fatalf("doctor: %v\n%s", r.err, r.stdout)
	}
}

// Doctor is read-only: a missing data_dir is reported, not created.
func TestDoctorDoesNotCreateTheDataDir(t *testing.T) {
	env, dirs := initedHome(t)
	missing := filepath.Join(t.TempDir(), "no-data")
	writeTestFile(t, filepath.Join(dirs.Config, config.ConfigFileName), "listen: 127.0.0.1:1\ndata_dir: "+missing+"\n")
	r := runCLI(t, env, "doctor")
	if !errors.Is(r.err, errDoctorFailed) || !strings.Contains(r.stdout, "FAIL data") {
		t.Fatalf("doctor: %v\n%s", r.err, r.stdout)
	}
	if _, err := os.Stat(missing); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("doctor created data_dir")
	}
}

func TestDoctorFailsOnTokenMismatch(t *testing.T) {
	env, dirs := doctorSetup(t, true)
	if err := writeFileAtomic(filepath.Join(dirs.Config, config.TokenFileName), []byte(fileToken+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	r := runCLI(t, env, "doctor")
	if !errors.Is(r.err, errDoctorFailed) || !strings.Contains(r.stdout, "FAIL token") || strings.Contains(r.stdout, fileToken) {
		t.Fatalf("doctor: %v\n%s", r.err, r.stdout)
	}
}
```

- [ ] **Step 6: Run to verify they fail**

Run: `make test PKG=./cmd/dwarpal`
Expected: FAIL (`unknown command "doctor"`).

- [ ] **Step 7: Implement**

`cmd/dwarpal/doctor.go`:

```go
package main

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"io/fs"
	"time"

	"github.com/spf13/cobra"

	"github.com/PramodTKodag/dwarpal/internal/clientsetup"
	"github.com/PramodTKodag/dwarpal/internal/config"
	"github.com/PramodTKodag/dwarpal/internal/ingest"
	"github.com/PramodTKodag/dwarpal/internal/store"
)

var errDoctorFailed = errors.New("doctor: one or more checks failed")

const noApprovalsHint = "events arrived, but none is an approved permission pop-up. Auto mode and " +
	"--dangerously-skip-permissions teach nothing; run claude --permission-mode default and approve pop-ups."

func newDoctorCmd(g *globals) *cobra.Command {
	return &cobra.Command{
		Use:   "doctor",
		Short: "Check that the server, token, client settings and events are in place (read-only)",
		Args:  cobra.NoArgs,
		RunE:  func(cmd *cobra.Command, _ []string) error { return g.runDoctor(cmd.Context()) },
	}
}

type doctorReport struct {
	g      *globals
	failed bool
}

func (r *doctorReport) ok(name, detail string)   { fmt.Fprintf(r.g.stdout, "ok   %s: %s\n", name, detail) }
func (r *doctorReport) warn(name, detail string) { fmt.Fprintf(r.g.stdout, "warn %s: %s\n", name, detail) }
func (r *doctorReport) fail(name, detail string) {
	r.failed = true
	fmt.Fprintf(r.g.stdout, "FAIL %s: %s\n", name, detail)
}

func (g *globals) runDoctor(ctx context.Context) error {
	cfg, err := g.loadConfig()
	if err != nil {
		return err
	}
	rep := &doctorReport{g: g}
	g.checkServer(ctx, cfg, rep)
	g.checkClient(cfg, rep)
	if err := g.checkStore(ctx, cfg, rep); err != nil {
		return err
	}
	if rep.failed {
		return errDoctorFailed
	}
	return nil
}

func (g *globals) checkServer(ctx context.Context, cfg config.Config, rep *doctorReport) {
	target, err := newHealthTarget(cfg)
	if err != nil {
		rep.fail("server", "listen is not a loopback address doctor can probe")
		return
	}
	ctx, cancel := context.WithTimeout(ctx, healthTimeout)
	defer cancel()
	if err := target.probe(ctx); err != nil {
		rep.fail("server", "not reachable at "+target.url+"; start it with dwarpal serve or dwarpal service install")
		return
	}
	rep.ok("server", "answers at "+target.url)
}

func (g *globals) checkClient(cfg config.Config, rep *doctorReport) {
	helper, err := g.helperCommand()
	if err != nil {
		rep.fail("client", "cannot build the helper command")
		return
	}
	path, err := userSettingsPath(g.getenv)
	if err != nil {
		rep.fail("client", err.Error()) // errNoHome, errSettingsSymlink or a path-free fileError
		return
	}
	snap, err := readSettingsFile(path)
	if err != nil {
		rep.fail("client", "cannot read the Claude Code settings file")
		return
	}
	plan, err := clientsetup.NewPlan(clientsetup.Input{Existing: snap.data, Endpoint: cfg.PublicURL, HelperCommand: helper})
	switch {
	case err != nil:
		rep.fail("client", "the Claude Code settings file is not valid JSON")
	case len(plan.Changes) == 0:
		rep.ok("client", path+" sends telemetry to this server")
	case len(plan.Changes) == 1 && plan.Changes[0].Key == clientsetup.HelperKey && plan.Changes[0].Replaced:
		rep.warn("client", "otelHeadersHelper points at another dwarpal binary; run dwarpal client setup")
	default:
		rep.fail("client", "telemetry settings missing or different; run dwarpal client setup")
	}
	for _, w := range plan.Warnings {
		rep.warn("client", w)
	}
}

func (g *globals) checkStore(ctx context.Context, cfg config.Config, rep *doctorReport) (err error) {
	st, err := store.OpenReadOnly(ctx, cfg.DataDir) // doctor never creates or migrates anything
	if errors.Is(err, fs.ErrNotExist) {
		rep.fail("data", "data_dir or its databases do not exist; run dwarpal init")
		return nil
	}
	if err != nil {
		return fmt.Errorf("doctor: %w", err)
	}
	defer func() {
		if closeErr := st.Close(); closeErr != nil {
			err = errors.Join(err, fmt.Errorf("close store: %w", closeErr))
		}
	}()
	g.checkToken(ctx, st, rep)
	sum, err := summarizeCalls(ctx, st)
	if err != nil {
		return fmt.Errorf("doctor: %w", err)
	}
	switch {
	case sum.count == 0:
		rep.warn("events", "no tool calls stored yet; start a new Claude Code session and approve a pop-up")
	case sum.approved == 0:
		rep.warn("events", noApprovalsHint)
	default:
		rep.ok("events", fmt.Sprintf("%d tool calls stored, last at %s", sum.count, sum.last.Format(time.RFC3339)))
	}
	return nil
}

func (g *globals) checkToken(ctx context.Context, st *store.Store, rep *doctorReport) {
	cfgPath, err := g.configFile()
	if err != nil {
		rep.fail("token", "cannot locate the token file")
		return
	}
	token, err := readTokenFile(tokenFilePath(cfgPath))
	if err != nil {
		rep.fail("token", "cannot use the token file ("+tokenFileProblem(err)+"); run dwarpal init")
		return
	}
	want, err := st.IngestTokenHash(ctx)
	presented := ingest.HashToken(token)
	if err != nil || subtle.ConstantTimeCompare(presented[:], want[:]) != 1 {
		rep.fail("token", "token file does not match the stored hash; run dwarpal token rotate")
		return
	}
	// A local comparison: the /healthz probe in checkServer carries no token.
	rep.ok("token", "token file matches the stored hash (local check; the server probe is unauthenticated)")
}

// tokenFileProblem names the problem without quoting the file.
func tokenFileProblem(err error) string {
	switch {
	case errors.Is(err, errTokenFileExposed):
		return "readable by others"
	case errors.Is(err, errTokenFileInvalid):
		return "not a dwp_ token"
	case errors.Is(err, fs.ErrNotExist):
		return "missing"
	default:
		return "unreadable"
	}
}

// callSummary counts stored calls; doctor reads stored events only.
type callSummary struct {
	count, approved int
	last            time.Time
}

func summarizeCalls(ctx context.Context, st *store.Store) (callSummary, error) {
	var s callSummary
	for c, err := range st.CallsSince(ctx, time.Time{}) {
		if err != nil {
			return callSummary{}, err
		}
		s.count++
		if c.OccurredAt.After(s.last) {
			s.last = c.OccurredAt
		}
		if c.HumanApproved() {
			s.approved++
		}
	}
	return s, nil
}
```

The "ok   events" format in the test expects `ok   events: 1 tool calls stored, last at `; `rep.ok` prints `ok   <name>: <detail>`, which matches. Register `newDoctorCmd(g)` in `root.go`.

- [ ] **Step 8: Run to verify they pass**

Run: `make test PKG=./cmd/dwarpal`
Expected: PASS.

- [ ] **Step 9: Docs and commit**

Add `| \`doctor\` | — |` to the shared-contracts command table.

```bash
git add cmd/dwarpal docs/plans/2026-12-08-shared-contracts.md
git commit -m "feat(cmd): add doctor to check a solo setup"
```

---

### Task 11: `internal/service` and `dwarpal service install|uninstall`

**Blocked until OP-2 and OP-3.**

**Files:**
- Create: `internal/service/service.go`, `internal/service/service_test.go`, goldens `internal/service/testdata/launchagent.plist`, `internal/service/testdata/dwarpal.service`
- Create: `cmd/dwarpal/service.go`, `cmd/dwarpal/service_test.go`
- Modify: `cmd/dwarpal/root.go:43`, `AGENTS.md` (shell list: add `service`), shared-contracts command table

**Interfaces:**
- Consumes: `(g *globals) configFile()`, `loadConfig()`.
- Produces:
  - `const service.Label = "io.github.pramodtkodag.dwarpal"`
  - `type service.Spec struct{ GOOS, Home, XDGConfigHome string; UID int; Executable, ConfigPath string }`
  - `type service.Unit struct{ Path string; Content []byte; EnableCommand, DisableCommand string; enabledLink string }`
  - `func service.New(s service.Spec) (service.Unit, error)` (pure text building)
  - `func service.Install(u service.Unit) (changed bool, err error)` (writes 0644; no-op when identical)
  - `func service.Uninstall(u service.Unit) error` — systemd: refused while the unit is enabled. macOS: launchd state cannot be read without running `launchctl`, which this package never does, so `service install` prints the `launchctl bootout gui/<uid>/<label>` command to run before uninstalling, and `uninstall` prints it again; bootout by label also works after the plist is gone.
  - `var service.ErrUnsupportedOS, service.ErrStillEnabled, service.ErrNotInstalled`
  - `systemdQuote` double-quotes a word and escapes `\`, `"`, `%`, `$` and every control byte (`\xHH`, so a newline cannot start a new unit line). `unitFileError` drops the path from file errors, the same pattern as `jobs.exportError`; no error from this package carries a path.

- [ ] **Step 1: Write the failing package tests**

`internal/service/service_test.go`:

```go
package service

import (
	"errors"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
)

var update = flag.Bool("update", false, "update golden files")

func spec(goos, home string) Spec {
	return Spec{GOOS: goos, Home: home, UID: 501, Executable: "/opt/my apps/dwarpal",
		ConfigPath: home + "/Library/Application Support/dwarpal/dwarpal.yaml"}
}

func golden(t *testing.T, name string, got []byte) {
	t.Helper()
	path := filepath.Join("testdata", name)
	if *update {
		if err := os.WriteFile(path, got, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff(string(want), string(got)); diff != "" {
		t.Fatalf("%s (-want +got):\n%s", name, diff)
	}
}

func TestNewLaunchAgent(t *testing.T) {
	u, err := New(spec("darwin", "/Users/a"))
	if err != nil {
		t.Fatal(err)
	}
	golden(t, "launchagent.plist", u.Content)
	if u.Path != "/Users/a/Library/LaunchAgents/io.github.pramodtkodag.dwarpal.plist" {
		t.Errorf("path = %s", u.Path)
	}
	if u.EnableCommand != "launchctl bootstrap gui/501 '/Users/a/Library/LaunchAgents/io.github.pramodtkodag.dwarpal.plist'" {
		t.Errorf("enable = %s", u.EnableCommand)
	}
	if u.DisableCommand != "launchctl bootout gui/501/io.github.pramodtkodag.dwarpal" {
		t.Errorf("disable = %s", u.DisableCommand)
	}
}

func TestNewSystemdUnit(t *testing.T) {
	s := spec("linux", "/home/a")
	s.ConfigPath = "/home/a/.config/dwarpal/dwarpal 100%.yaml"
	u, err := New(s)
	if err != nil {
		t.Fatal(err)
	}
	golden(t, "dwarpal.service", u.Content)
	if u.Path != "/home/a/.config/systemd/user/dwarpal.service" {
		t.Errorf("path = %s", u.Path)
	}
	if u.EnableCommand != "systemctl --user enable --now dwarpal.service" || u.DisableCommand != "systemctl --user disable --now dwarpal.service" {
		t.Errorf("commands = %q, %q", u.EnableCommand, u.DisableCommand)
	}
	s.XDGConfigHome = "/xdg"
	if u, _ := New(s); u.Path != "/xdg/systemd/user/dwarpal.service" {
		t.Errorf("XDG path = %s", u.Path)
	}
}

func TestSystemdQuoteEscapes(t *testing.T) {
	got := systemdQuote("/home/a/x\ny\"z w%$v\\")
	if want := `"/home/a/x\x0ay\"z w%%$$v\\"`; got != want {
		t.Fatalf("systemdQuote = %s, want %s", got, want)
	}
	s := spec("linux", "/home/a")
	s.ConfigPath = "/home/a/x\nExecStartPre=/bin/sh -c evil"
	u, err := New(s)
	if err != nil {
		t.Fatal(err)
	}
	for line := range strings.Lines(string(u.Content)) {
		if strings.HasPrefix(line, "ExecStartPre") {
			t.Fatalf("a newline in the path started a unit line:\n%s", u.Content)
		}
	}
}

func TestFileErrorsNameNoPath(t *testing.T) {
	home := t.TempDir()
	u, err := New(spec("linux", home))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(home, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(home, 0o700) })
	if _, err := Install(u); err == nil || strings.Contains(err.Error(), home) {
		t.Fatalf("Install into a read-only home: %v", err)
	}
	if err := os.Chmod(home, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(u.Path, "x"), 0o700); err != nil { // a non-empty dir cannot be removed
		t.Fatal(err)
	}
	if err := Uninstall(u); err == nil || strings.Contains(err.Error(), home) {
		t.Fatalf("Uninstall of a directory: %v", err)
	}
}

func TestNewRefusesOtherSystems(t *testing.T) {
	if _, err := New(spec("windows", "/home/a")); !errors.Is(err, ErrUnsupportedOS) {
		t.Fatalf("err = %v, want ErrUnsupportedOS", err)
	}
}

func TestUnitsHoldNoSecrets(t *testing.T) {
	for _, goos := range []string{"darwin", "linux"} {
		u, _ := New(spec(goos, "/home/a"))
		for _, secret := range []string{"dwp_", "ingest-token", "Authorization", "Bearer"} {
			if strings.Contains(string(u.Content), secret) {
				t.Errorf("%s unit contains %q", goos, secret)
			}
		}
	}
}

func TestInstallAndUninstall(t *testing.T) {
	home := t.TempDir()
	u, err := New(spec("linux", home))
	if err != nil {
		t.Fatal(err)
	}
	if changed, err := Install(u); err != nil || !changed {
		t.Fatalf("Install = %v, %v", changed, err)
	}
	if info, err := os.Stat(u.Path); err != nil || info.Mode().Perm() != 0o644 {
		t.Fatalf("unit file: %v", err)
	}
	if changed, err := Install(u); err != nil || changed {
		t.Fatalf("second Install = %v, %v; want unchanged", changed, err)
	}
	link := filepath.Join(filepath.Dir(u.Path), "default.target.wants", "dwarpal.service")
	if err := os.MkdirAll(filepath.Dir(link), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(u.Path, link); err != nil {
		t.Fatal(err)
	}
	if err := Uninstall(u); !errors.Is(err, ErrStillEnabled) {
		t.Fatalf("Uninstall while enabled: %v", err)
	}
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if err := Uninstall(u); err != nil {
		t.Fatal(err)
	}
	if err := Uninstall(u); !errors.Is(err, ErrNotInstalled) {
		t.Fatalf("second Uninstall: %v", err)
	}
}
```

- [ ] **Step 2: Run to verify it fails**

Run: `make test PKG=./internal/service`
Expected: FAIL to compile (`undefined: New`).

- [ ] **Step 3: Implement**

`internal/service/service.go`:

```go
// Package service writes the per-user unit that keeps `dwarpal serve` running: a macOS
// LaunchAgent or a Linux systemd --user unit. It never starts, stops or enables anything and runs
// no process; the user runs the printed command. Units hold no secrets.
package service

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Label is the launchd label of the LaunchAgent.
const Label = "io.github.pramodtkodag.dwarpal"

const systemdUnitName = "dwarpal.service"

var (
	ErrUnsupportedOS = errors.New("service install supports macOS and Linux only")
	ErrStillEnabled  = errors.New("the systemd user unit is still enabled; disable it first")
	ErrNotInstalled  = errors.New("no dwarpal service unit is installed")
)

// Spec are the inputs of a unit. Paths are absolute.
type Spec struct {
	GOOS          string
	Home          string
	XDGConfigHome string
	UID           int
	Executable    string
	ConfigPath    string
}

// Unit is a per-user service definition and the commands that turn it on and off.
type Unit struct {
	Path           string
	Content        []byte
	EnableCommand  string
	DisableCommand string
	enabledLink    string // systemd: present while the unit is enabled
}

// New builds the unit for s.GOOS.
func New(s Spec) (Unit, error) {
	switch s.GOOS {
	case "darwin":
		path := filepath.Join(s.Home, "Library", "LaunchAgents", Label+".plist")
		gui := "gui/" + strconv.Itoa(s.UID)
		return Unit{
			Path:           path,
			Content:        launchAgent(s),
			EnableCommand:  "launchctl bootstrap " + gui + " " + shellQuote(path),
			DisableCommand: "launchctl bootout " + gui + "/" + Label,
		}, nil
	case "linux":
		base := filepath.Join(s.Home, ".config")
		if filepath.IsAbs(s.XDGConfigHome) {
			base = s.XDGConfigHome
		}
		dir := filepath.Join(base, "systemd", "user")
		return Unit{
			Path:           filepath.Join(dir, systemdUnitName),
			Content:        systemdUnit(s),
			EnableCommand:  "systemctl --user enable --now " + systemdUnitName,
			DisableCommand: "systemctl --user disable --now " + systemdUnitName,
			enabledLink:    filepath.Join(dir, "default.target.wants", systemdUnitName),
		}, nil
	default:
		return Unit{}, ErrUnsupportedOS
	}
}

func launchAgent(s Spec) []byte {
	var b bytes.Buffer
	str := func(v string) string {
		var e bytes.Buffer
		_ = xml.EscapeText(&e, []byte(v)) // writing to a bytes.Buffer cannot fail
		return "<string>" + e.String() + "</string>"
	}
	logPath := filepath.Join(s.Home, "Library", "Logs", "dwarpal.log")
	fmt.Fprintf(&b, `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key>
	%s
	<key>ProgramArguments</key>
	<array>
		%s
		%s
		%s
		%s
	</array>
	<key>RunAtLoad</key>
	<true/>
	<key>KeepAlive</key>
	<true/>
	<key>ProcessType</key>
	%s
	<key>StandardErrorPath</key>
	%s
</dict>
</plist>
`, str(Label), str(s.Executable), str("serve"), str("--config"), str(s.ConfigPath), str("Background"), str(logPath))
	return b.Bytes()
}

func systemdUnit(s Spec) []byte {
	return fmt.Appendf(nil, `[Unit]
Description=Dwarpal telemetry receiver (loopback)
Documentation=https://github.com/PramodTKodag/dwarpal

[Service]
ExecStart=%s serve --config %s
Restart=on-failure

[Install]
WantedBy=default.target
`, systemdQuote(s.Executable), systemdQuote(s.ConfigPath))
}

// systemdQuote double-quotes a word for ExecStart. It escapes backslash and quote, specifiers (%)
// and variables ($), and writes every control byte as a C escape (\xHH), which systemd decodes
// inside quotes; so a newline in a path cannot end the ExecStart line.
func systemdQuote(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for i := range len(s) {
		switch c := s[i]; {
		case c == '\\' || c == '"':
			b.WriteByte('\\')
			b.WriteByte(c)
		case c == '%':
			b.WriteString("%%")
		case c == '$':
			b.WriteString("$$")
		case c < 0x20 || c == 0x7f:
			fmt.Fprintf(&b, `\x%02x`, c)
		default:
			b.WriteByte(c)
		}
	}
	b.WriteByte('"')
	return b.String()
}

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// unitFileError drops the path an *fs.PathError carries and keeps its cause, so errors never
// name a path (same pattern as jobs.exportError).
func unitFileError(op string, err error) error {
	if pathErr, ok := errors.AsType[*fs.PathError](err); ok {
		err = fmt.Errorf("%s: %w", pathErr.Op, pathErr.Err)
	}
	return fmt.Errorf("%s: unit file: %w", op, err)
}

// Install writes the unit file (0644; it holds no secrets). It reports false when the file
// already has this content.
func Install(u Unit) (changed bool, err error) {
	if old, err := os.ReadFile(u.Path); err == nil && bytes.Equal(old, u.Content) {
		return false, nil
	}
	if err := os.MkdirAll(filepath.Dir(u.Path), 0o700); err != nil {
		return false, unitFileError("service install", err)
	}
	if err := os.WriteFile(u.Path, u.Content, 0o644); err != nil { //nolint:gosec // G306: a unit file holds no secrets and the service manager reads it
		return false, unitFileError("service install", err)
	}
	return true, nil
}

// Uninstall removes the unit file. A systemd unit that is still enabled is refused, because
// systemctl cannot disable a unit whose file is gone.
func Uninstall(u Unit) error {
	if u.enabledLink != "" {
		if _, err := os.Lstat(u.enabledLink); err == nil {
			return ErrStillEnabled
		}
	}
	if err := os.Remove(u.Path); errors.Is(err, fs.ErrNotExist) {
		return ErrNotInstalled
	} else if err != nil {
		return unitFileError("service uninstall", err)
	}
	return nil
}
```

Generate the two goldens in the dev container (`make dev-shell`, then `go test ./internal/service -update`, then `exit`) and check them by eye: the plist's `ProgramArguments` are exactly the four strings with paths XML-escaped; the unit's line is `ExecStart="/opt/my apps/dwarpal" serve --config "/home/a/.config/dwarpal/dwarpal 100%%.yaml"`. Then run `make test PKG=./internal/service` → PASS.

- [ ] **Step 4: Write the failing CLI test, implement `cmd/dwarpal/service.go`**

`cmd/dwarpal/service_test.go`:

```go
package main

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/PramodTKodag/dwarpal/internal/config"
	"github.com/PramodTKodag/dwarpal/internal/service"
)

func TestServiceInstallWritesUnitAndPrintsCommand(t *testing.T) {
	env, dirs := initedHome(t)
	r := runCLI(t, env, "service", "install")
	if r.err != nil {
		t.Fatalf("install: %v\n%s", r.err, r.stderr)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	want, err := service.New(service.Spec{
		GOOS: runtime.GOOS, Home: env["HOME"], UID: os.Getuid(),
		Executable: exe, ConfigPath: filepath.Join(dirs.Config, config.ConfigFileName),
	})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(want.Path); err != nil || string(got) != string(want.Content) {
		t.Fatalf("unit file: %v", err)
	}
	if !strings.Contains(r.stdout, want.EnableCommand) || !strings.Contains(r.stdout, want.DisableCommand) {
		t.Fatalf("stdout lacks the enable or the stop command:\n%s", r.stdout)
	}
	if r := runCLI(t, env, "service", "install"); r.err != nil || !strings.Contains(r.stdout, "unchanged") {
		t.Fatalf("second install: %v\n%s", r.err, r.stdout)
	}
}

func TestServiceUnitForUnsupportedOS(t *testing.T) {
	env := map[string]string{configEnv: filepath.Join(t.TempDir(), "dwarpal.yaml")}
	if _, err := testGlobals("windows", env).serviceUnitFor("windows"); !errors.Is(err, service.ErrUnsupportedOS) {
		t.Fatalf("err = %v, want ErrUnsupportedOS", err)
	}
}
```

(`testGlobals` is the Task 3 helper. `DWARPAL_CONFIG` is set because Windows has no per-user config path, so the call reaches `service.New`, which refuses Windows.)

Run: `make test PKG=./cmd/dwarpal`
Expected: FAIL (`unknown command "service"`, `undefined: serviceUnitFor`).

Implement `cmd/dwarpal/service.go`. The command passes `runtime.GOOS` in; the test passes `"windows"`, so both go through the same method:

```go
package main

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"

	"github.com/spf13/cobra"

	"github.com/PramodTKodag/dwarpal/internal/service"
)

func newServiceCmd(g *globals) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "service",
		Short: "Write or remove the per-user unit that keeps dwarpal serve running (opt-in)",
		Args:  cobra.NoArgs,
	}
	cmd.AddCommand(
		&cobra.Command{
			Use:   "install",
			Short: "Write the LaunchAgent or systemd --user unit and print the command that enables it",
			Long:  "Writes the unit file and shows it. It never enables or starts anything: run the printed command yourself.",
			Args:  cobra.NoArgs,
			RunE:  func(*cobra.Command, []string) error { return g.runServiceInstall(runtime.GOOS) },
		},
		&cobra.Command{
			Use:   "uninstall",
			Short: "Remove the unit file and print the command that stops the service",
			Long:  "Stop the service first with the command service install printed. systemd: uninstall refuses " +
				"while the unit is enabled. macOS: run launchctl bootout gui/<uid>/" + service.Label +
				" (it also works after the file is gone; dwarpal cannot see launchd state without running launchctl).",
			Args:  cobra.NoArgs,
			RunE:  func(*cobra.Command, []string) error { return g.runServiceUninstall(runtime.GOOS) },
		},
	)
	return cmd
}

func (g *globals) serviceUnitFor(goos string) (service.Unit, error) {
	cfgPath, err := g.configFile()
	if err != nil {
		return service.Unit{}, err
	}
	absCfg, err := filepath.Abs(cfgPath)
	if err != nil {
		return service.Unit{}, fmt.Errorf("service: config path: %w", err)
	}
	exe, err := os.Executable()
	if err != nil {
		return service.Unit{}, fmt.Errorf("service: executable: %w", err)
	}
	u, err := service.New(service.Spec{
		GOOS: goos, Home: g.getenv("HOME"), XDGConfigHome: g.getenv("XDG_CONFIG_HOME"),
		UID: os.Getuid(), Executable: exe, ConfigPath: absCfg,
	})
	if err != nil {
		return service.Unit{}, fmt.Errorf("service: %w", err)
	}
	return u, nil
}

func (g *globals) runServiceInstall(goos string) error {
	if _, err := g.loadConfig(); err != nil {
		return err
	}
	u, err := g.serviceUnitFor(goos)
	if err != nil {
		return err
	}
	changed, err := service.Install(u)
	if err != nil {
		return err
	}
	verb := "wrote"
	if !changed {
		verb = "unchanged"
	}
	fmt.Fprintf(g.stdout, "%s %s:\n\n%s\nRun this to start it now and at every login:\n  %s\n"+
		"To remove it later, first stop it with:\n  %s\nthen run dwarpal service uninstall.\n",
		verb, u.Path, u.Content, u.EnableCommand, u.DisableCommand)
	return nil
}

func (g *globals) runServiceUninstall(goos string) error {
	u, err := g.serviceUnitFor(goos)
	if err != nil {
		return err
	}
	if err := service.Uninstall(u); err != nil {
		return fmt.Errorf("%w; run: %s", err, u.DisableCommand)
	}
	fmt.Fprintf(g.stdout, "removed %s\nIf it is still running, stop it with:\n  %s\n", u.Path, u.DisableCommand)
	return nil
}
```

Register `newServiceCmd(g)` in `root.go`. Note that `serviceUnitFor` reads `XDG_CONFIG_HOME` while the test's expected unit leaves it empty; `runCLI` passes only the test's env map, so both see it unset.

Run: `make test PKG=./internal/service` and `make test PKG=./cmd/dwarpal` → PASS.

- [ ] **Step 5: AGENTS.md, docs, commit**

`AGENTS.md`: "Effects live only in shell packages: `config`, `store`, `ingest`, `jobs`, `service`, `cmd/dwarpal`." Add `service install`, `service uninstall` to the shared-contracts command table.

```bash
git add internal/service cmd/dwarpal AGENTS.md docs/plans/2026-12-08-shared-contracts.md
git commit -m "feat(service): write per-user LaunchAgent and systemd units"
```

---

### Task 12: End-to-end solo test

**Blocked until OP-2.**

**Files:**
- Create: `cmd/dwarpal/solo_e2e_test.go`

**Interfaces:**
- Consumes: `init`, `client setup`, `client token`, `serve`, `doctor`, `report` (Tasks 6-10); `soloHome`, `writeTestFile`, `writeCheckout`, `exportFolder`, `syncBuffer`, `readJSON`, `settingsPathIn` test helpers.
- Produces: one test that walks the spec's journey.

- [ ] **Step 1: Write the test**

```go
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/PramodTKodag/dwarpal/internal/config"
)

func freeLoopbackAddr(t *testing.T) string {
	t.Helper()
	var lc net.ListenConfig
	ln, err := lc.Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	return addr
}

func TestSoloJourney(t *testing.T) {
	env, dirs := soloHome(t)
	if r := runCLI(t, env, "init"); r.err != nil {
		t.Fatalf("init: %v", r.err)
	}
	// Move the server off 4318 so the test never collides with a real one.
	cfgPath := filepath.Join(dirs.Config, config.ConfigFileName)
	raw, _ := os.ReadFile(cfgPath)
	addr := freeLoopbackAddr(t)
	writeTestFile(t, cfgPath, strings.Replace(string(raw), "127.0.0.1:4318", addr, 1))

	if r := runCLI(t, env, "client", "setup", "--yes"); r.err != nil {
		t.Fatalf("client setup: %v", r.err)
	}
	endpoint := readJSON(t, settingsPathIn(env))["env"].(map[string]any)["OTEL_EXPORTER_OTLP_ENDPOINT"].(string)
	if endpoint != "http://"+addr {
		t.Fatalf("endpoint %q, want http://%s", endpoint, addr)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var serveOut, serveErr syncBuffer
	done := make(chan error, 1)
	go func() {
		done <- run(ctx, []string{"serve"}, func(k string) string { return env[k] }, strings.NewReader(""), &serveOut, &serveErr)
	}()
	deadline := time.Now().Add(5 * time.Second)
	for runCLI(t, env, "healthcheck").err != nil {
		if time.Now().After(deadline) {
			t.Fatalf("serve did not come up: %s", serveErr.String())
		}
		time.Sleep(20 * time.Millisecond)
	}

	// One event, sent exactly as Claude Code would: headers from the helper, body to the endpoint.
	var headers map[string]string
	if err := json.Unmarshal([]byte(runCLI(t, env, "client", "token").stdout), &headers); err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(filepath.Join("..", "..", "testdata", "traces", "claude_code_tool_events.json"))
	if err != nil {
		t.Fatal(err)
	}
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, endpoint+"/v1/logs", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("ingest status %d", resp.StatusCode)
	}

	if r := runCLI(t, env, "doctor"); !strings.Contains(r.stdout, "tool calls stored") && !strings.Contains(r.stdout, "warn events") {
		t.Fatalf("doctor saw no events:\n%s", r.stdout)
	}

	reposDir := t.TempDir()
	writeCheckout(t, reposDir, "web", "git@github.com:acme/web.git")
	out := filepath.Join(t.TempDir(), "dwarpal-out")
	r := runCLI(t, env, "report", "--repos", reposDir, "--out", out)
	if r.err != nil {
		t.Fatalf("report: %v\n%s", r.err, r.stdout)
	}
	if strings.Contains(r.stdout+r.stderr, "No ingest token was given") {
		t.Fatal("report did not use the per-user ingest-token file")
	}
	if _, err := os.Stat(filepath.Join(exportFolder(t, out), "report.md")); err != nil {
		t.Fatalf("report.md missing: %v", err)
	}

	cancel()
	if err := <-done; err != nil {
		t.Fatalf("serve: %v", err)
	}
}
```

- [ ] **Step 2: Run it**

Run: `make test PKG=./cmd/dwarpal`
Expected: PASS. (It passes immediately because Tasks 6-10 built the pieces; if it fails, the failure is a real integration bug: fix it in the owning task's code, not in the test.)

- [ ] **Step 3: Commit**

```bash
git add cmd/dwarpal/solo_e2e_test.go
git commit -m "test(cmd): walk the solo journey end to end"
```

---

### Task 13: Docs — solo quick start and corrected telemetry scope

**Blocked until OP-2** (the docs describe commands from Tasks 8-11) and needs Task 1's evidence.

**Files:**
- Modify: `README.md:27-60` (Install and Quick start)
- Modify: `docs/operations.md:12` (heading), `:273` (managed-only claim), and the section that link points to
- Modify: `docs/design.md:121`

**Interfaces:**
- Consumes: Task 1 evidence note; command names and flags from Tasks 6-11.
- Produces: user docs.

- [ ] **Step 1: README Install**

Replace README line 29 (`**Docker Compose** (recommended): ...`) with two entries, native first:

```markdown
**Native binary** (one developer, this machine): Homebrew or a release archive, below. Run it on `127.0.0.1`; see [Quick start](#quick-start).

**Docker Compose** (a shared team server): clone this repo at a release tag and use its `compose.yaml`. See the [operator guide](docs/operations.md#install-with-docker-compose), which pins the image by a verified digest. The image is `ghcr.io/pramodtkodag/dwarpal` (linux/amd64, linux/arm64).
```

- [ ] **Step 2: README Quick start**

Insert a new first subsection `### Solo, native` above `### With Docker Compose`:

````markdown
### Solo, native

[Verify the download](#verification) first, for example:

```sh
gh attestation verify "dwarpal_${VERSION}_darwin_arm64.tar.gz" --repo PramodTKodag/dwarpal
```

Then:

```sh
dwarpal init                      # config, token and database in your per-user directories
dwarpal client setup              # shows a diff of ~/.claude/settings.json and asks first
dwarpal serve                     # try it in the foreground; Ctrl-C stops it
dwarpal service install           # optional: writes a LaunchAgent or systemd --user unit and prints the command to enable it
claude --permission-mode default  # work as usual and approve pop-ups
dwarpal doctor                    # server, token, settings and events in one check
dwarpal report --repos ~/code --out ./dwarpal-out
```

> **Only approved pop-ups teach Dwarpal.** Auto mode and `--dangerously-skip-permissions` produce no approvals, so they teach nothing. `doctor` warns when that is all it has seen.

If port 4318 is busy (another OpenTelemetry collector), change `listen` in `dwarpal.yaml` and run `dwarpal client setup` again; it updates the endpoint. `dwarpal client undo` puts your settings file back as it was before the first `client setup`.

**After `dwarpal token rotate`**, running Claude Code sessions keep sending the old token, and dwarpal refuses their events, until they re-run the headers helper; restart them to switch now.

**After upgrading** (for example `brew upgrade dwarpal`), the binary path can change. Run `dwarpal client setup` and, if you use it, `dwarpal service install` again; `dwarpal doctor` warns when the settings point at another binary.
````

Match the rotate sentence to what Task 1 check (f) recorded (when the helper is re-run).

Rename `### With Docker Compose` to `### Team server with Docker Compose` and keep its body.

- [ ] **Step 3: operations.md and design.md**

- `operations.md:12`: heading `## Install with Docker Compose (recommended)` → `## Install with Docker Compose`; grep the repo for `install-with-docker-compose-recommended` and update every link (README had one).
- `operations.md:273`: replace "Claude Code reads exporter, endpoint and header settings only from managed settings, never from project settings." with the finding from the spike note, for example: "Claude Code reads exporter, endpoint and header settings from managed and user settings, never from project settings (verified, see `docs/superpowers/notes/2026-12-09-otlp-user-settings-spike.md`). For a team, ship them through managed settings so every laptop gets them; a solo developer uses `dwarpal client setup`." Use the exact scope the spike recorded.
- `design.md:121`: same correction in one line: "Exporter, endpoint, header and `OTEL_LOG_*` variables are ignored in project settings. They come from managed settings (teams) or user settings (solo, `dwarpal client setup`)."
- If the spike found Claude Code fails hard with the receiver down, add one sentence to the solo quick start: "Start `dwarpal serve` before `claude`."

- [ ] **Step 4: Check links and commit**

Run: `grep -rn "install-with-docker-compose-recommended\|(recommended)" README.md docs/` — expect no hits.

```bash
git add README.md docs/operations.md docs/design.md
git commit -m "docs: lead with the solo native quick start"
```

---

### Task 14: Final verification and owner follow-ups

**Files:** none changed.

- [ ] **Step 1: Full check**

Run: `make check`
Expected: gofmt, golangci-lint, `go test`, `go test -race`, the `CGO_ENABLED=0` build and govulncheck all pass. A forbidigo `[core]` hit in `internal/service` means OP-3 is missing; an archtest failure naming `clientsetup` or `service` means OP-2 is missing: stop and ask the owner.

- [ ] **Step 2: Container check (CI runs it; run locally only if the owner asks)**

`make docker-e2e` must stay green without edits to `.github/` (OP-4).

- [ ] **Step 3: Report to the owner**

Open the PR (never merge). List in the PR body: OP-1 (ADR) still to land before merge if not done; the spike verdict; that on Windows every command needs `--config` (or `DWARPAL_CONFIG`) and `init` also needs `--data-dir`; that a binary moved by an upgrade needs `client setup` and `service install` re-run (doctor warns about the helper; the README says so; no upgrade hook is added); that store errors from before this plan still name paths (`internal/store/store.go:126,139,154`), which this plan does not change.

---

## Spec coverage

| Spec section / requirement | Tasks |
|---|---|
| Goal (command sequence) | 6, 7, 9, 10, 11, 12, 13 |
| Decision 1 native on 127.0.0.1, Docker for teams | 2, 13 |
| Decision 2 plain HTTP on loopback + token + Host/Origin | 2, 4 |
| Decision 3 opt-in `service install`, foreground `serve` | 11, 13 |
| Decision 4 `client setup` edits user settings after diff + confirm | 8, 9 |
| Decision 5 `report` writes only to an output folder | 7 |
| Decision 6 per-user OS-native dirs | 3, 6 |
| Decision 7 one binary | 6-11 (all in `cmd/dwarpal`) |
| Decision 8 token plaintext 0600 in config dir (kept in sync by `token rotate`) | 6, 9 |
| Decision 9 solo config written by `init`, strict built-ins | 6 |
| Decision 10 `service install` prints, never runs | 11 |
| Decision 11 packages `clientsetup` (core), `service` (shell) | 8, 11, OP-2, OP-3 |
| `init` (dirs 0700, solo yaml, token hash + file, idempotent, flags, no CA) | 6 |
| `client setup` (env + helper only, masked byte-exact diff, override warnings from export's list, `--yes`, TTY rule, re-read, first-write-only 0600 backup or `created` marker in the config dir, symlink refused, atomic, order, `--dry-run`, invalid JSON, conflicts) | 5, 8, 9 |
| `client undo` (restores, then removes the record; empty file stays a file), `client token` (mode check, no-follow non-blocking open) | 6, 9 |
| `doctor` (read-only via `store.OpenReadOnly`, probe reuse, local token-hash check labeled as such, settings, last event, approval warning, stored events only) | 10 |
| `report` (suggest → replay gate exit 2 → export, `--repos` required, no skip, per-user token file by default, `--ingest-token-file`) | 7 |
| `service install/uninstall` (LaunchAgent, systemd user, no secrets, newline-safe `ExecStart` quoting, stop-first guidance, Windows error) | 11 |
| Upgrades (binary path moves) | 10 (doctor warning), 13 (README note), 14 (owner note) |
| Server: default listen, derived `public_url` (none for port 0) | 2 |
| Server: Host check (hostname only, 421), Origin (403), `/healthz` unchanged, no bypass | 4 |
| Components table | 3, 4, 5, 8, 11 |
| Paths and permissions (macOS/Linux, `--data-dir`, token outside `data_dir`) | 3, 6 |
| Windows: no per-user default; clear "pass --config" runtime error, no build tags (owner decision) | 3, 6 |
| `token rotate` updates an existing `ingest-token` (stage → hash → rename; each failure branch tested; truthful cached-helper notice), never creates one (owner decision) | 1 (check f), 6 (Steps 11-15), 10 (doctor points to it), 13 |
| Backup/restore unchanged | none needed (docs untouched) |
| Errors and privacy (wrapping, no token/settings/values/paths in logs or errors: `fileError`, `unitFileError`, no-path tests) | 4, 6, 8, 9, 10, 11 |
| Downloads verified, `gh attestation verify` in README | 13 |
| Testing: clientsetup idempotent/order/golden/fuzz | 8 |
| Testing: ingest 421/403/pass-through | 4 |
| Testing: token file mode + no plaintext leaks (init, rotate, client token) | 6, 9 |
| Testing: end to end | 12 |
| Testing: docker-e2e and explicit-config paths stay green | 3, 4, 14, OP-4 |
| Owner actions (ADR, archtest, golangci) | OP-1, OP-2, OP-3 |
| Checks before the plan commits (1-3) | 1 (host-native snapshot binary; verified settings backup and restore; 3 also by Task 4's e2e-pattern test) |
| Out of scope | not implemented |

## Self-review

- **Placeholders:** none of "TBD", "TODO", "add validation" or "similar to Task N". Golden files for `clientsetup` and `service` are produced by running the test once and reviewing the printed output, with the exact properties to check named in the step; `new-file.json` is given in full.
- **Type consistency:**
  - `config.ResolveUserDirs(goos string, getenv func(string) string) (config.UserDirs, error)` and `config.ErrNoUserDirs` ("... pass --config or set DWARPAL_CONFIG") — defined Task 3; used Tasks 3 (`configFile`), 6 (`(g *globals) initDataDir`), tests in 3 and 6 with `"windows"`, and in 6, 9, 10, 11, 12 via `soloHome`.
  - `globals.goos` (set to `runtime.GOOS` in `newRootCmd`) and test helper `testGlobals(goos string, env map[string]string) *globals` — Task 3; used by `configFile`, `initDataDir`, and the Windows tests in Tasks 3 and 6.
  - `config.ConfigFileName`, `config.TokenFileName` — Task 3; used 6, 9, 10, 12.
  - `derivePublicURL` derives nothing for port 0 — Task 2; `writeConfig` (port 0) tests keep an empty `PublicURL`, tests that export call `appendPublicURL`.
  - `config.SoloYAML(dataDir string) ([]byte, error)` — Task 6 only.
  - `(g *globals) configFile() (string, error)` — Task 3; used 6, 9, 10, 11.
  - `ingest.NewHandler(cfg config.Config, st *store.Store, r *redact.Redactor, logger *slog.Logger)` — Task 4; used in Task 10's test. Test helper `teamConfig(publicURL string)` — Task 4 only.
  - `export.EnvVar{Name, Value}`, `export.TelemetryEnv`, `export.ValidIngestToken`, `export.EnvOTLPHeaders`, `export.KeyChange{Key, Replaced}`, `export.SetStringKeys(existing []byte, env, top []export.EnvVar) ([]byte, []export.KeyChange, error)`, `export.EnvOverrides(settings []byte, extra ...string) ([]string, error)`, `export.MaskEnvSecretsRaw(settings []byte) ([]byte, error)` — Task 5; used Tasks 6 (`ValidIngestToken`) and 8. Unexported `presentKeys(o *object, keys []string) []string` serves both `setTelemetryEnv` and `EnvOverrides` over the one `logsOverrideKeys` list.
  - `fileError(op, name string, err error) error`, `nonBlockFlag`, `readOpenFlags`, `openRegularFile(path, name string) (*os.File, fs.FileInfo, error)`, `errNotRegularFile`, `errFileChanged`, `pendingFile`, `stageFile(path string, data []byte, perm os.FileMode) (*pendingFile, error)`, `(*pendingFile).commit/discard`, `writeFileAtomic(path string, data []byte, perm os.FileMode) error`, `readTokenFile(path string) (string, error)`, `tokenFilePath(configPath string) string`, `errTokenFileExposed`, `errTokenFileInvalid` — Task 6; used 7 (`tokenFilePath`), 9, 10.
  - `replaceTokenFile(path, token string, setHash func() error) (updated bool, err error)`, `errTokenFileNotUpdated`, `(g *globals) finishRotate(token string, updated bool, err error) error`, `(g *globals) printToken(token, notice string) error` — Task 6 Steps 11-15; used only by `issueToken` (`token rotate`). `init --replace-token` stays, with one purpose: recreating a lost token file, which `token rotate` never does; `errTokenMismatch` and doctor's token check point to `token rotate`, `errTokenFileMissing` points to `init --replace-token`.
  - `runExport(...) (jobs.ExportResult, error)`, `runReport(ctx, cfg, opts jobs.ExportOptions, stdout, logger) error` — Task 7; `report --ingest-token-file` defaults to `tokenFilePath(cfgPath)` when that file exists.
  - `clientsetup.NewPlan(Input) (Plan, error)`, `clientsetup.MaskedDiff(old, new []byte) (string, error)`, `clientsetup.HeadersJSON(token string) ([]byte, error)`, `clientsetup.HelperCommand(executable, configPath string) string`, `clientsetup.HelperKey` — Task 8; used 9, 10.
  - `settingsFile`, `readSettingsFile`, `(settingsFile).unchanged`, `userSettingsPath` (`errSettingsSymlink`, `errNoHome`), `settingsBackupPath(cfgPath)`, `settingsCreatedPath(cfgPath)`, `writeFileOnce`, `recordOriginal(snap, cfgPath)`, `commitSettings(snap settingsFile, next []byte, cfgPath string) error`, `readOriginal(cfgPath) ([]byte, string, error)`, `errSettingsChanged`, `errNoBackup`, `(g *globals) helperCommand()` — Task 9; `userSettingsPath`, `readSettingsFile`, `helperCommand` used 10.
  - `store.OpenReadOnly(ctx, dataDir string) (*store.Store, error)` (with unexported `openReadOnlyDB`, `readOnlyDSN`, `fileURI`) — Task 10; used only by doctor.
  - `service.New(Spec) (Unit, error)`, `service.Install(Unit) (bool, error)`, `service.Uninstall(Unit) error`, unexported `systemdQuote`, `unitFileError`, `(g *globals) serviceUnitFor(goos string) (service.Unit, error)` — Task 11 only.
  - Test helpers `soloHome` (Task 6), `initedHome`, `soloConfigPath`, `notExist`, `settingsPathIn`, `readJSON` (Task 9), `fileToken` (Task 6), `appendPublicURL` (existing, `cmd/dwarpal/export_test.go:21`) are each defined once in `package main` test files and reused later.
