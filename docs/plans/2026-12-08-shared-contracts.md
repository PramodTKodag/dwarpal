# Shared contracts across implementation plans

This file pins every cross-plan name, type and signature. Plans 1–4 implement against it. If an executor finds a contract wrong, they stop and ask; they never silently diverge.

**Spec:** [`../design.md`](../design.md). **Decisions:** [`../adr/`](../adr/). **Terms:** [`../glossary.md`](../glossary.md).

## Plans

| Plan | File | Delivers |
|---|---|---|
| 1 | `2026-12-08-plan-1-foundation-and-ingest.md` | Guard rails, `toolcall`, `config`, `store` (calls and state), `repopath`, `redact`, `ingest`, `serve`, `token` |
| 2 | `2026-12-08-plan-2-learn-and-suggest.md` | `bashcmd`, `rules`, `denylist`, `learn`, `jobs.Suggest`, `suggest` |
| 3 | `2026-12-08-plan-3-replay-and-export.md` | `replay`, `export`, `jobs.Replay`, `jobs.Export`, `replay`, `export` |
| 4 | `2026-12-08-plan-4-release.md` | GoReleaser, Docker, Homebrew, signing, SBOM, attestations, README, operator guide |

Plans execute strictly in order. A later plan may only use names listed here or produced by an earlier plan.

## Global constraints (all plans)

- **Module:** `github.com/PramodTKodag/dwarpal`
- **Go:** `go 1.26` in `go.mod`. Local toolchain is `go1.26.5`.
- **Dependencies:** pinned versions. Plan tasks run `go get <module>@<version>` exactly as listed:

  | Module | Version | Used by |
  |---|---|---|
  | `modernc.org/sqlite` | `v1.64.0` | `store` |
  | `github.com/pressly/goose/v3` | `v3.30.2` | `store` |
  | `github.com/spf13/cobra` | `v1.10.2` | `cmd/dwarpal` |
  | `mvdan.cc/sh/v3` | `v3.15.0` | `bashcmd` (only `mvdan.cc/sh/v3/syntax`) |
  | `go.opentelemetry.io/proto/otlp` | `v1.11.1` | `ingest` |
  | `google.golang.org/protobuf` | latest stable `v1.36.x`; check with `go list -m -versions` | `ingest` |
  | `go.yaml.in/yaml/v3` | `v3.0.6` | `config`, `denylist` |
  | `github.com/gofrs/flock` | `v0.13.2` | `jobs` |
  | `github.com/aymanbagabas/go-udiff` | `v0.4.2` ([ADR 0018](../adr/0018-unified-diffs-via-go-udiff.md)) | `export` |
  | `github.com/google/go-cmp` | `v0.7.0` | tests only |

  Nothing else gets added without an ADR.
- **No cgo in anything shipped.** Every build runs with `CGO_ENABLED=0`. Tests run twice in `make check`: `CGO_ENABLED=0 go test ./...`, then `CGO_ENABLED=1 go test -race ./...`, because the race detector needs cgo.
- **Lint:** golangci-lint v2 (`version: "2"` config). Local version is 2.15.0.
- **Logging:** `log/slog` only, JSON handler in `serve`. Never log commands, paths, tokens, emails or attribute values.
- **Errors:** wrap with `fmt.Errorf("<op>: %w", err)`. Sentinel errors are `var ErrX = errors.New("...")` in the owning package.
- **Tests:**
  - Standard `testing` plus `go-cmp`. Table-driven.
  - Goldens live in `<pkg>/testdata/*.golden` and update only via `go test ./internal/<pkg> -update`. Each package with goldens declares `var update = flag.Bool("update", false, "update golden files")` in its `_test.go`.
  - Fuzz targets are named `FuzzXxx`.
- **Commits:** Conventional Commits (`feat:`, `test:`, `chore:`, `docs:`, `build:`, `ci:`). **No AI attribution**: no `Co-Authored-By`, `Assisted-by` or "Generated with" lines. The `commit-msg` hook from Plan 1 enforces this.
- **Purity:**
  - Core packages may not call `time.Now`, `os.*`, `math/rand*`, `crypto/rand`, `os/exec`, or `net*`. They receive values instead.
  - Core packages: `toolcall`, `bashcmd`, `rules`, `redact`, `repopath`, `denylist`, `learn`, `replay`, `export`.
- **Dependency direction:** exactly as in design.md section 10, "Dependency rules". `archtest` holds the full table from Plan 1 onward, including packages that don't exist yet.

## Docker (all plans)

Dwarpal is containerized from Plan 1, and one `Dockerfile` is used everywhere: local runs, CI and release.

**`Dockerfile`:**
- Multi-stage. The build stage is `golang:1.26` pinned by digest and runs `CGO_ENABLED=0 go build -trimpath`.
- The runtime stage is `gcr.io/distroless/static-debian13:nonroot` pinned by digest, with `USER nonroot` (65532).
- The binary lives at `/dwarpal`, with `ENTRYPOINT ["/dwarpal"]` and `CMD ["serve"]`.
- `ENV DWARPAL_CONFIG=/etc/dwarpal/dwarpal.yaml`, `EXPOSE 4318`, `VOLUME /var/lib/dwarpal`.
- The data dir is created as owned by nonroot with mode 0700.
- Build args `VERSION`, `COMMIT` and `DATE` feed the ldflags. `DATE` is RFC 3339 UTC (e.g. `2026-12-08T10:00:00Z`).
- Cross-compile, never emulate: the build stage is `FROM --platform=$BUILDPLATFORM golang:1.26@sha256:…` and builds with `GOOS=$TARGETOS GOARCH=$TARGETARCH`.

**`compose.yaml`** has one service, `dwarpal`:
- Has both `image: ${DWARPAL_IMAGE:-ghcr.io/pramodtkodag/dwarpal:dev}` and `build: .`. Operators set `DWARPAL_IMAGE` to a release tag and run `docker compose pull && docker compose up -d --no-build`; contributors run `docker compose up --build`.
- Runs `serve`; publishes port `4318`.
- Volumes:
  - Named volume `dwarpal-data:/var/lib/dwarpal`.
  - `./dwarpal.yaml:/etc/dwarpal/dwarpal.yaml:ro`.
  - `./tls:/etc/dwarpal/tls:ro`.
- Hardening: `read_only: true`, `cap_drop: [ALL]`, `security_opt: [no-new-privileges:true]`, `restart: unless-stopped`.
- Healthcheck: `["CMD", "/dwarpal", "healthcheck"]`.

**Running commands with Compose:** analysis commands run against the same volume:

```
docker compose run --rm -v ~/code:/repos:ro -v ./dwarpal-out:/out dwarpal export --repos /repos --out /out
```

SQLite WAL is safe here because every container shares one host kernel and the volume is local.

**Health:**
- `GET /healthz` on the main listener needs no auth. It returns 200 `ok` when the store answers a ping and 503 otherwise, with no details in the body.
- `dwarpal healthcheck`:
  - Loads config and GETs `/healthz` on the loopback form of `Listen`.
  - With TLS, it verifies the server cert: it trusts the configured cert file and uses its first DNS SAN as ServerName (or `127.0.0.1`/`localhost` when present). It never skips verification.
  - Exits 0 or 1.
  - Manual check uses `docker compose exec dwarpal /dwarpal healthcheck`, never `run --rm`: a one-off container has its own loopback, where nothing listens.
  - This is the only client HTTP call in the codebase, and it is loopback-only. The forbidigo exception is scoped to that one file.

**Export output** (supersedes the `dwarpal-out/` tree in design.md section 6):
- Each run writes `<out>/export-<YYYYMMDDTHHMMSSZ>/` with the same tree inside: `company/`, `repos/`, `diff.patch`, `report.md`.
- Writes go to a temp dir `<out>/.tmp-*`, which is then renamed into place. Temp dir and target share a filesystem, so this works when `<out>` is a bind mount.

**Export file ownership (owner decision):**
- Output modes stay strict: folders 0700 and files 0600, because the company file holds the ingest token.
- On a Linux host the files belong to UID 65532. Before running export, the ops guide has the user make `<out>` writable by 65532: `sudo install -d -o 65532 -g 65532 -m 0700 ./dwarpal-out`.
- After the export, the user takes ownership with `sudo chown -R "$(id -u):$(id -g)" ./dwarpal-out/export-*`.
- Docker Desktop on macOS and Windows needs neither step.

**CI:** the `check` job builds the image and runs the end-to-end test against the container (Plan 1 for ingest, Plan 3 for the full suggest → replay → export flow).

**Release:** Plan 4 builds and pushes this same Dockerfile with `docker/build-push-action`, multi-arch and pinned by SHA, then attests the image digest. GoReleaser builds binaries only.

## Telemetry facts the code relies on

Verified on Claude Code 2.1.337. Source: `research_notes/Dwarpal design decisions/claude_code_telemetry_settings.md`, outside this repo.

**Transport:** Claude Code sends OTLP **logs** with `POST /v1/logs`.

**Event name:** in the attribute `event.name`, either bare (`tool_decision`, `tool_result`) or prefixed (`claude_code.tool_decision`). Accept both forms; ignore every other event.

**Join key:** `tool_use_id` appears on both events.

**`tool_decision` attributes:**
- `decision`: `accept` or `reject`.
- `source`: `config`, `hook`, `user_permanent`, `user_temporary`, `user_abort` or `user_reject`.
- `tool_name`.
- `permission_mode`.
- `session.id`.
- `tool_parameters`: a JSON string, present only for Bash, MCP, Skill and Agent.

**`tool_result` attributes:**
- `tool_name`.
- `decision_source`: `config`, `hook`, `user_permanent` or `user_temporary`.
- `decision_type`: always `accept`.
- `success`.
- `tool_parameters`: a JSON string.
- `tool_input`: a JSON string. Each value is truncated at 512 characters; the whole payload is about 4 KB.

**`tool_parameters` contents:**
- Bash: `full_command`, the entire command. `bash_command` holds only the first word, so never use it.
- MCP: `mcp_server_name` and `mcp_tool_name`.

**`tool_input` contents:**
- Read, Edit, Write and NotebookEdit: `file_path`, absolute.
- Edit: also `old_string` and `new_string`.
- Write: also `content`.
- WebFetch: `url`.
- Grep and Glob: `path` and `pattern`.

**MCP tool name:** for user-configured MCP, `tool_name` is the literal `mcp_tool`. The rule name is `mcp__<server>__<tool>`, with `.` and spaces in the server name replaced by `_`.

**Identity and repo attributes:** on the resource and/or the record. Record attributes win over resource attributes.
- `user.email` (may be absent), then `user.account_uuid`, then `user.id`. Use the first present as the pseudonym input.
- `vcs.repository.url.full`, `vcs.repository.name`.

**Calls with no path:**
- Rejected Read, Edit and Write calls have no path.
- Write, NotebookEdit and MultiEdit map to `Edit(...)` rules.
- Grep and Glob map to `Read(...)` rules.

## Claude Code rule semantics the matcher must follow

**Evaluation order:** deny → ask → allow. The first matching category wins, and a deny in any source wins. No match is `NoMatch`, which Claude Code treats as a prompt in `default` mode.

**Bash:**
- A trailing ` *` and a trailing `:*` are equivalent. `:*` is recognized only at the end of a pattern.
- Other `*` characters are globs within the command text.
- Compound commands are split on `&&`, `||`, `;`, `|`, `|&`, `&` and newlines:
  - Allow needs every part allowed.
  - Deny or ask matches if any part matches, including inside subshells and `$(...)`.
- These wrappers are stripped before matching: `timeout`, `time`, `nice`, `nohup`, `stdbuf`, `command`, `builtin`, `noglob`, and bare `xargs`.
- Leading env assignments:
  - Allow does not match past them.
  - Deny and ask match past any of them.
- Dwarpal emits only the ` *` form.

**Paths (gitignore syntax):**

| Anchor | Resolves to |
|---|---|
| `//p` | Absolute path |
| `~/p` | Home directory. Dwarpal matches `/Users/<x>/`, `/home/<x>/` or `/c/Users/<x>/` as home |
| `/p` (project settings) | `<session primary working directory>/p`. The repo's project file loads only when the session starts at the repo root, so `/p` means repo root whenever the file applies |
| `p` or `./p` | Current working directory |

- A bare filename matches at any depth. Deny and ask apply this to the absolute path. An allow bare filename is cwd-relative, so Dwarpal matches it at any depth of the repo-relative path only for a repo-scope rule with a resolved `RepoPath`; anywhere else (company file, unresolved `RepoPath`, a path that leaves the repo) it is unverifiable and never matches.
- `*` matches within one path segment; `**` matches across segments.
- **Allow** `src/**` is cwd-anchored. **Deny** `src/**` matches at any depth.

**Tool coverage:**
- `Edit` rules cover Edit, Write, NotebookEdit and MultiEdit.
- A `Read` deny also blocks Edit.
- `Write(...)`, `Grep(...)` and `Glob(...)` path rules never match anything.

**WebFetch:**
- `domain:` matching is case-insensitive.
- `domain:x.com` does not cover subdomains.
- `domain:*.x.com` covers any subdomain depth but not the apex.

**MCP:**
- Accepted forms: `mcp__s`, `mcp__s__*`, `mcp__s__t`.
- MCP allow rules never carry a specifier.

**Settings scope:** Dwarpal never sets `allowManagedPermissionRulesOnly`.

## Reconciled additions (from plan writing)

- **`toolcall.Call` has no struct tags.** JSON fixtures (`testdata/traces/*.jsonl`) use Go field names.
- **Additional exported names**, produced by Plan 2 and usable by Plan 3:
  - `rules.CompareScoped(a, b ScopedRule) int`
  - `rules.ErrInvalidRule`
  - `denylist.ErrInvalid`
  - `learn.ErrInvalidParams`
  - `learn.SuggestionID(rules.ScopedRule) string`
  - `learn.RenderText(SuggestionSet) []byte`
  - `jobs.ErrGitConfig`
- **`denylist` imports** `rules`, `embed` and `go.yaml.in/yaml/v3`. `archtest` and `depguard` allow these.
- **Purity lint scope:** core-purity `forbidigo` rules exclude `_test.go` files, because golden and trace loaders use `os.ReadFile`.
- **`cmd/dwarpal` goldens** update via `go test ./cmd/dwarpal -update`. Plan 1 has no command golden test, so it declares no `update` flag in `cmd/dwarpal`; an unused one would fail the `unused` lint. Plan 2 Task 10 declares the only one, `var update = flag.Bool("update", false, "update golden files")`, in `cmd/dwarpal/golden_test.go`. Plan 3 reuses it.
- **Command wiring (Plan 1):** a `globals` struct carries the global flags. Each subcommand is built by `newXxxCmd(g *globals) *cobra.Command` and calls `g.loadConfig() (config.Config, error)` only when it needs config. `g.logger(json bool) (*slog.Logger, error)` builds the logger. `version` never loads config.
- **HTTP:** paths other than `/v1/logs` and `/healthz` return 404. Store failures return 503; there is no 500.
- **Learn window:** `jobs` applies `window_days` by calling `CallsSince(Now - window)`. `jobs` also reads `deny_list.extra_file`, because `denylist` never touches the filesystem.

## Package contracts

### `internal/toolcall` (Plan 1, core)

```go
package toolcall

type Decision string

const (
	DecisionUnknown Decision = ""
	DecisionAccept  Decision = "accept"
	DecisionReject  Decision = "reject"
)

type DecisionSource string

const (
	SourceUnknown       DecisionSource = ""
	SourceConfig        DecisionSource = "config"
	SourceHook          DecisionSource = "hook"
	SourceUserPermanent DecisionSource = "user_permanent"
	SourceUserTemporary DecisionSource = "user_temporary"
	SourceUserAbort     DecisionSource = "user_abort"
	SourceUserReject    DecisionSource = "user_reject"
)

// Call is one keep-listed tool call. Zero values mean "not known yet".
// The decision half and the result half arrive as separate events and merge in store.
type Call struct {
	ToolUseID      string
	OccurredAt     time.Time // UTC
	UserKey        string    // hex HMAC-SHA256 pseudonym
	SessionID      string
	Repo           string    // NormalizeRepoURL output, e.g. "github.com/acme/frontend"; "" if unknown
	ToolName       string    // "Bash", "Read", "Edit", "Write", "WebFetch", "mcp__github__create_pr", ...
	Command        string    // masked full_command (Bash only)
	FilePath       string    // absolute path (file tools)
	RepoPath       string    // repo-relative, no leading slash, "" when unresolved
	URLDomain      string    // lowercased host (WebFetch)
	Decision       Decision
	DecisionSource DecisionSource
	PermissionMode string
}

func (c Call) HumanApproved() bool // Decision==accept && Source in {user_permanent,user_temporary}
func (c Call) HumanRejected() bool // Decision==reject && Source in {user_reject,user_abort}

// NormalizeRepoURL maps https/ssh/scp-style remotes to "host/owner/name", lowercased, no ".git",
// no credentials, query or fragment. Returns ErrInvalidRepoURL for unparseable input.
func NormalizeRepoURL(raw string) (string, error)

var ErrInvalidRepoURL = errors.New("invalid repository url")

// RepoName returns the last path segment of a normalized repo ("frontend").
func RepoName(repo string) string
```

### `internal/config` (Plan 1, shell)

```go
package config

type Config struct {
	Listen        string    `yaml:"listen"`         // default "127.0.0.1:4318"
	PublicURL     string    `yaml:"public_url"`     // derived from listen in plain loopback mode; required by export with TLS
	TLS           TLS       `yaml:"tls"`
	DataDir       string    `yaml:"data_dir"`       // required
	RetentionDays int       `yaml:"retention_days"` // default 90, min 1
	Learn         Learn     `yaml:"learn"`
	DenyList      DenyList  `yaml:"deny_list"`
}
type TLS struct {
	CertFile string `yaml:"cert_file"`
	KeyFile  string `yaml:"key_file"`
}
type Learn struct {
	WindowDays           int `yaml:"window_days"`             // default 30
	MinDevelopers        int `yaml:"min_developers"`          // default 3, min 1
	MinCalls             int `yaml:"min_calls"`               // default 10, min 1
	MinFilesForDirGlob   int `yaml:"min_files_for_dir_glob"`  // default 5, min 2
	CompanyFloorMinRepos int `yaml:"company_floor_min_repos"` // default 3, min 2
}
type DenyList struct {
	ExtraFile string            `yaml:"extra_file"`
	Disable   []DisabledBuiltin `yaml:"disable"`
}
type DisabledBuiltin struct {
	Rule   string `yaml:"rule"`
	Reason string `yaml:"reason"` // required, non-empty
}

func Load(path string) (Config, error) // reads YAML (strict: unknown keys are errors), applies defaults, validates
func (c Config) Validate() error
```

Validation:
- TLS: both files are set, or neither.
- With no TLS, `Listen` must resolve to a loopback host. `Validate` checks the literal host: `127.0.0.1`, `::1`, `localhost`. An empty host is not loopback.
- `PublicURL`, when set, must be `https://` unless its host is loopback.
- With no TLS and a loopback listen on a non-zero port, Load derives an empty PublicURL as http://<listen>, with localhost written as 127.0.0.1.

### `internal/store` (Plan 1, shell; extended in Plans 2 and 3)

```go
package store

var ErrBusy = errors.New("store busy")         // SQLITE_BUSY/LOCKED after busy_timeout
var ErrNotFound = errors.New("not found")
var ErrExists = errors.New("already exists")   // CreateIngestTokenHash when a hash is already stored
var ErrInsecurePermissions = errors.New("insecure file permissions")

type Store struct{ /* events, state *sql.DB */ }

// Open creates dataDir (0700) and events.db/state.db (0600) if missing, refuses group/world-accessible
// files or dir (ErrInsecurePermissions), sets WAL + busy_timeout=5000 + foreign_keys, runs goose
// migrations embedded from migrations/events/*.sql and migrations/state/*.sql.
func Open(ctx context.Context, dataDir string) (*Store, error)
func (s *Store) Close() error

// Plan 1 — events.db
func (s *Store) UpsertCalls(ctx context.Context, calls []toolcall.Call) error // one BEGIN IMMEDIATE tx; first write wins on content fields (a later half only fills empty fields); occurred_at is fill-only (first non-zero wins); a reject is sticky, and a human reject source (user_reject/user_abort) replaces a non-human one
func (s *Store) CallsSince(ctx context.Context, since time.Time) iter.Seq2[toolcall.Call, error] // ordered by occurred_at, tool_use_id
func (s *Store) DeleteCallsBefore(ctx context.Context, cutoff time.Time) (int64, error)

// Plan 1 — state.db
func (s *Store) HMACKey(ctx context.Context) ([]byte, error)        // 32 bytes; generated with crypto/rand on first call, then stable
func (s *Store) CreateIngestTokenHash(ctx context.Context, hash [32]byte) error // atomic insert-if-absent; ErrExists if a hash is stored
func (s *Store) SetIngestTokenHash(ctx context.Context, hash [32]byte) error     // replace (rotation)
func (s *Store) IngestTokenHash(ctx context.Context) ([32]byte, error) // ErrNotFound if none

// Plan 2 — state.db migration 00002_suggestion_sets.sql
func (s *Store) SaveSuggestionSet(ctx context.Context, set learn.SuggestionSet) (int64, error) // JSON blob
func (s *Store) LatestSuggestionSet(ctx context.Context) (learn.SuggestionSet, int64, error)  // ErrNotFound

// Plan 3 — state.db migration 00003_replays_and_exports.sql
func (s *Store) SaveReplay(ctx context.Context, setID int64, passed bool, report []byte) error
func (s *Store) LatestReplay(ctx context.Context, setID int64) (passed bool, err error) // ErrNotFound
func (s *Store) SaveExport(ctx context.Context, rec ExportRecord) error
func (s *Store) LatestExport(ctx context.Context) (ExportRecord, error) // ErrNotFound
// ExportHistory returns every recorded export ordered by id. Human removals are evaluated per
// record and unioned (an export counts as adopted per scope, see export.HumanRemoved).
func (s *Store) ExportHistory(ctx context.Context) ([]ExportRecord, error)

type ExportRecord struct {
	SetID      int64
	CreatedAt  time.Time
	Exported   rules.Layers // exactly the Dwarpal-added rules written by this export
	ContentSHA string       // sha256 hex over all written files, path-sorted
}
```

### `internal/repopath` (Plan 1, core)

```go
package repopath

// Resolve returns absPath relative to the repo root: the prefix ending at the LAST path segment
// equal to toolcall.RepoName(repo), compared case-insensitively. ok=false if repo is empty, no segment
// matches, or the result would be empty or escape the root. Accepts "/" and "\" separators and
// returns "/"-separated output.
func Resolve(repo, absPath string) (rel string, ok bool)
```

### `internal/redact` (Plan 1, core)

```go
package redact

// Event is one decoded OTLP log record with resource attributes merged under record attributes.
// All attribute values are rendered as strings (ints/bools formatted with strconv).
type Event struct {
	Time       time.Time
	Attributes map[string]string
}

type Redactor struct{ /* key */ }

var ErrShortKey = errors.New("hmac key must be at least 32 bytes")

func New(hmacKey []byte) (*Redactor, error)

// Redact keeps only keep-listed fields, drops file contents, masks secrets and pseudonymizes the user.
// ok=false for non-tool events or a missing tool_use_id. Never returns attribute values outside the keep-list.
// Does NOT resolve RepoPath (ingest calls repopath.Resolve after Redact).
func (r *Redactor) Redact(ev Event) (call toolcall.Call, ok bool)

// MaskSecrets replaces secret-looking substrings with "***".
func MaskSecrets(s string) string
```

### `internal/ingest` (Plan 1, shell)

```go
package ingest

const MaxBodyBytes = 4 << 20 // applies to the raw body and the decompressed body

// Decode parses an OTLP ExportLogsServiceRequest (protobuf or JSON per content type; gzip per Content-Encoding).
func Decode(contentType, contentEncoding string, body io.Reader) ([]redact.Event, error)
var ErrUnsupportedMediaType = errors.New("unsupported media type") // 415
var ErrMalformed = errors.New("malformed otlp payload")           // 400
var ErrTooLarge = errors.New("payload too large")                  // 413

// NewHandler serves POST /v1/logs: Host check (421; hostname only; 127.0.0.1, localhost, ::1,
// plus the public_url host with TLS), Origin check (any Origin → 403), bearer auth (constant-time
// vs store hash), decode, redact, repopath.Resolve, store.UpsertCalls.
// Status: 200/400/401/403/404/405/413/415/421/503.
func NewHandler(cfg config.Config, st *store.Store, r *redact.Redactor, logger *slog.Logger) http.Handler

// Serve runs the HTTPS server (or HTTP on loopback only) with timeouts until ctx is done,
// plus the daily retention job. Graceful shutdown within 10s.
func Serve(ctx context.Context, cfg config.Config, st *store.Store, logger *slog.Logger) error

// HashToken returns sha256 of the token string.
func HashToken(token string) [32]byte
```

### `internal/bashcmd` (Plan 2, core)

```go
package bashcmd

type Command struct {
	Text          string   // normalized source of one simple command (wrappers stripped)
	Words         []string // literal words; nil if any word is non-literal
	EnvAssigned   bool     // leading VAR=value present
	Generalizable bool     // false if substitution, eval, redirect to file, pipe into shell, sudo, env assignment, wrapper/runner (npx, docker exec, bash -c, sh -c, xargs with flags, find -exec/-delete)
}

var ErrUnparseable = errors.New("unparseable command")

func Split(src string) ([]Command, error) // splits on && || ; | |& & newline, descends into subshells and $(...)
func Prefix(c Command) (string, bool)      // learnable prefix via built-in depth table; false when not generalizable
```

### `internal/rules` (Plan 2, core)

```go
package rules

type Behavior string

const (
	Allow Behavior = "allow"
	Ask   Behavior = "ask"
	Deny  Behavior = "deny"
)

type Outcome string

const (
	OutcomeAllow   Outcome = "allow"
	OutcomeAsk     Outcome = "ask"
	OutcomeDeny    Outcome = "deny"
	OutcomeNoMatch Outcome = "no_match"
)

type Rule struct {
	Tool      string // "Bash", "Read", "Edit", "WebFetch", "mcp__s__t", "Agent", "Skill", ...
	Specifier string // inside parentheses; "" when none
}

func Parse(s string) (Rule, error)
func (r Rule) String() string // canonical; Bash emitted with " *" form

type Set struct{ Allow, Ask, Deny []Rule }

type ScopeKind string

const (
	ScopeCompany ScopeKind = "company"
	ScopeRepo    ScopeKind = "repo"
)

type Scope struct {
	Kind ScopeKind
	Repo string // normalized repo when Kind==ScopeRepo
}

type ScopedRule struct {
	Scope    Scope
	Behavior Behavior
	Rule     Rule
}

type Layers struct {
	Company Set
	Repos   map[string]Set // key: normalized repo
}

func (l Layers) Add(sr ScopedRule) Layers     // returns a copy; dedups
func (l Layers) Rules() []ScopedRule          // deterministic order: scope, behavior, rule string

type Result struct {
	Outcome      Outcome
	Matched      []ScopedRule // rules that decided the outcome
	Unverifiable []ScopedRule // relative/./-anchored path rules that could not be evaluated
}

// Evaluate applies company + the call's repo layer to one call, with Claude Code semantics.
func Evaluate(l Layers, c toolcall.Call) Result

// FromSettingsJSON reads permissions.allow/ask/deny from a Claude Code settings file.
func FromSettingsJSON(data []byte) (Set, error)
```

### `internal/denylist` (Plan 2, core)

```go
package denylist

type Entry struct {
	Rule    rules.Rule
	Reason  string
	Builtin bool
}

func Builtin() []Entry                                // parsed from embedded builtin.yaml; panics only if the embedded file is invalid (guarded by test)
func Parse(data []byte) ([]Entry, error)              // YAML list of {rule, reason}
func Effective(extra []Entry, disabled map[string]string) ([]Entry, error) // builtin minus disabled (rule string -> reason, reason required) plus extra
```

### `internal/learn` (Plan 2, core)

```go
package learn

type Params struct {
	Now                  time.Time
	MinDevelopers        int
	MinCalls             int
	MinFilesForDirGlob   int
	CompanyFloorMinRepos int
	Deny                 []denylist.Entry
	Existing             rules.Layers      // current company file + repo files
	HumanRemoved         []rules.ScopedRule
	LastExportAt         time.Time         // zero if never exported
}

type Evidence struct {
	Calls         int
	Developers    int
	Repos         int
	Samples       []string // up to 3 masked commands/paths/domains, sorted
	PopupsRemoved int
}

type Suggestion struct {
	ID       string // first 12 hex of sha256(scope|behavior|rule)
	Rule     rules.ScopedRule
	Evidence Evidence
}

type Conflict struct {
	Candidate rules.ScopedRule
	DenyRule  rules.Rule
	Reason    string
}

type Drift struct {
	NewTools        []string         // tools first seen after LastExportAt
	PromptsByTool   map[string]int   // human-approved prompts after LastExportAt
	StaleRules      []rules.ScopedRule
	UnresolvedCalls int
}

type SuggestionSet struct {
	CreatedAt   time.Time
	Suggestions []Suggestion
	Conflicts   []Conflict
	Drift       Drift
}

func Learn(calls iter.Seq2[toolcall.Call, error], p Params) (SuggestionSet, error)

// Apply returns existing layers plus every suggestion (used by replay and export).
func (s SuggestionSet) Apply(existing rules.Layers) rules.Layers

// RemovedByHuman reports whether sr is covered by a rule a human removed after an export. Suggest
// and export's planner both use it, so a removed rule is never proposed again.
func RemovedByHuman(removed []rules.ScopedRule, sr rules.ScopedRule) bool
```

### `internal/replay` (Plan 3, core)

```go
package replay

type Item struct {
	Call  toolcall.Call
	Rules []rules.ScopedRule
}

type Report struct {
	PopupsRemoved int
	OverBroad     []Item
	NewlyBlocked  []Item
	Stale         []rules.ScopedRule
	Unverifiable  []rules.ScopedRule
	TotalCalls    int
}

// Run replays calls. OverBroad lists human-rejected calls newly allowed by a rule in proposed that is
// not in current (or by a new allow rule the matcher cannot verify); a call allowed only by rules
// already in current is not counted.
func Run(calls iter.Seq2[toolcall.Call, error], current, proposed rules.Layers) (Report, error)
func (r Report) Passed() bool // len(OverBroad)==0
func RenderText(r Report) []byte
func RenderJSON(r Report) ([]byte, error)
```

### `internal/export` (Plan 3, core)

```go
package export

type Telemetry struct {
	Endpoint    string // config.PublicURL
	IngestToken string // "" → no OTEL_EXPORTER_OTLP_HEADERS; report says to add it
}

// MergeSettings adds rules to permissions.allow/ask/deny of an existing settings file, preserving
// all other keys and their order, never removing existing rules; sorted + deduped; 2-space indent,
// trailing newline. existing==nil → new file.
func MergeSettings(existing []byte, add rules.Set) ([]byte, error)

// CompanySettings merges floor + deny into existing managed settings and sets the telemetry env.
// Returns ErrManagedOnly-style warning text if existing sets allowManagedPermissionRulesOnly.
func CompanySettings(existing []byte, floor rules.Set, deny []denylist.Entry, t Telemetry) (out []byte, warnings []string, err error)

func UnifiedDiff(path string, old, new []byte) string

// HumanRemoved returns rules in previous that are absent from current. A scope (company or one repo)
// counts only if at least one rule previously exported to it is present in current; otherwise the
// export was never applied there and nothing in that scope is human-removed.
func HumanRemoved(previous, current rules.Layers) []rules.ScopedRule

// Additional exported names (Plan 3): ErrInvalidSettings, ErrNoEndpoint, ErrInvalidIngestToken,
// BinaryExportCommand, ComposeExportCommand.

// MaskEnvSecrets replaces secret-looking env values in a settings file (used for diff.patch).
func MaskEnvSecrets(settings []byte) ([]byte, error)

// MaskEnvSecretsRaw is MaskEnvSecrets without re-encoding: each secret value under the top-level
// env becomes "***" in place and every other byte is kept, so a diff shows every byte a rewrite
// changes on disk.
func MaskEnvSecretsRaw(settings []byte) ([]byte, error)

// EnvVar is one settings key and its string value.
type EnvVar struct{ Name, Value string }

// TelemetryEnv lists the variables Claude Code needs to send tool-call events, in output order.
func TelemetryEnv(t Telemetry) []EnvVar

// ValidIngestToken accepts "dwp_" followed by base64url characters.
func ValidIngestToken(token string) bool

// EnvOTLPHeaders is the static OTLP headers variable; it carries the ingest token.
const EnvOTLPHeaders = "OTEL_EXPORTER_OTLP_HEADERS"

// EnvOverrides returns the env keys present in settings among the logs-specific OTLP override
// keys, then extra, in that order. Key matching is exact. Invalid input wraps ErrInvalidSettings.
func EnvOverrides(settings []byte, extra ...string) ([]string, error)

// KeyChange is one key SetStringKeys added or replaced. Key is a top-level key or "env.<NAME>".
type KeyChange struct {
	Key      string
	Replaced bool // false when the key was added
}

// SetStringKeys sets env entries under "env" and top entries as top-level keys, keeping every
// other key and the order of existing keys. It returns existing unchanged (not re-encoded) when
// changes is empty.
func SetStringKeys(existing []byte, env, top []EnvVar) (out []byte, changes []KeyChange, err error)

// SafeText escapes control, bidi and other non-graphic runes and backslashes in call-derived text
// for terminals; CodeSpan renders call-derived text as a Markdown code span. Use them for every
// string derived from calls, rules or repo names that reaches a terminal or a report.
func SafeText(s string) string
func CodeSpan(s string) string

func RenderReport(set learn.SuggestionSet, rep replay.Report, warnings []string) []byte
```

### `internal/jobs` (Plans 2–3, shell)

```go
package jobs

type Options struct {
	ReposDir    string // --repos; optional for suggest/replay, required for export
	CompanyFile string // --company-file; optional
	Now         time.Time
}

// WithLock takes an exclusive lock on <dataDir>/jobs.lock (gofrs/flock) for the duration of fn.
func WithLock(dataDir string, fn func() error) error
var ErrLocked = errors.New("another dwarpal job is running")

// DiscoverRepos maps normalized repo → absolute checkout path for each immediate child directory of
// reposDir that contains .git. It reads the `[remote "origin"] url` from the git config file directly
// (.git/config; for a `.git` FILE with `gitdir:`, follow it and its `commondir`) — no `git` binary,
// so it works in the distroless image.
func DiscoverRepos(ctx context.Context, reposDir string) (map[string]string, error)

// LoadExisting reads the company file and each discovered repo's .claude/settings.json into rules.Layers.
func LoadExisting(ctx context.Context, opts Options) (rules.Layers, map[string]string, error)

func Suggest(ctx context.Context, st *store.Store, cfg config.Config, opts Options) (learn.SuggestionSet, int64, error) // Plan 2
func Replay(ctx context.Context, st *store.Store, cfg config.Config, opts Options) (replay.Report, error)         // Plan 3
func Export(ctx context.Context, st *store.Store, cfg config.Config, opts ExportOptions) (ExportResult, error)    // Plan 3

type ExportOptions struct {
	Options
	OutDir          string // default "dwarpal-out"
	IngestTokenFile string
}
type ExportResult struct {
	Dir      string   // absolute path of the new <out>/export-<YYYYMMDDTHHMMSSZ>/ folder
	Files    []string // paths relative to Dir
	Warnings []string
}
// Additional exported names (Plan 3): ErrNoSuggestionSet, ErrReposDirRequired, ErrPublicURLRequired,
// ErrEmptyIngestToken, ErrExportExists, DefaultOutDir. An empty store makes Export return
// ErrReplayNotPassed wrapping ErrNoSuggestionSet (exit 2).
var ErrReplayNotPassed = errors.New("latest replay of the current suggestion set has not passed")
```

### `cmd/dwarpal` (Plans 1–3)

```go
func main() { os.Exit(code(run(context.Background(), os.Args[1:], os.Getenv, os.Stdin, os.Stdout, os.Stderr))) }
func run(ctx context.Context, args []string, getenv func(string) string, stdin io.Reader, stdout, stderr io.Writer) error
```

**Global flags:** `--config` (default: `dwarpal.yaml` in the per-user config directory, see `config.ResolveUserDirs`; env `DWARPAL_CONFIG`) and `--log-level` (default `info`). Config is loaded lazily by each command that needs it; `version` never loads config.

**Version metadata:** `cmd/dwarpal/version.go` declares `var (version = "dev"; commit = ""; date = "")`, set via `-ldflags "-X main.version=… -X main.commit=… -X main.date=…"`. When unset, fall back to `runtime/debug.ReadBuildInfo` (module version, `vcs.revision`, `vcs.time`). `dwarpal version` prints one line: `dwarpal <version> (<commit>, <date>)`.

**Commands:**

| Command | Flags |
|---|---|
| `init` | `--data-dir`, `--replace-config`, `--replace-token` |
| `serve` | — |
| `token create` | — |
| `token rotate` | — |
| `suggest` | `--repos`, `--company-file` |
| `replay` | `--repos`, `--company-file`, `--format text\|json` |
| `export` | `--repos` (required), `--company-file`, `--ingest-token-file`, `--out` |
| `report` | `--repos` (required), `--out`, `--ingest-token-file` |
| `client setup` | `--yes`, `--dry-run` |
| `client undo` | `--yes`, `--dry-run` |
| `client token` | — |
| `doctor` | — |
| `service install` | — |
| `service uninstall` | — |
| `version` | — |

**Tokens:** formatted `dwp_` + base64url(32 random bytes), printed once to stdout. `create` fails if a token exists; `rotate` replaces it.

**Exit codes:**
- 0: ok.
- 1: error.
- 2: replay not passed, or over-broad rules found.
