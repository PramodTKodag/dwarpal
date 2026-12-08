# Plan 1: Foundation and ingest — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Land Dwarpal's guard rails, then a working `dwarpal serve` that receives Claude Code OTLP/HTTP log exports, authenticates them with a write-only token, applies the privacy keep-list and stores tool calls in SQLite. `dwarpal token create|rotate`, `dwarpal healthcheck` and `dwarpal version` ship too, along with the Docker image and Compose file, which CI tests end to end.

**Architecture:** Functional core, imperative shell, package by feature ([ADR 0017](../adr/0017-pure-core-package-by-feature.md)).
- Pure core packages: `toolcall`, `repopath` and `redact`.
- Shell packages: `config`, `store`, `ingest` and `cmd/dwarpal`.
- Boundaries fail the build through `internal/archtest`, golangci-lint (forbidigo, depguard, gocyclo), a `commit-msg` hook and CI.
- Request path: `POST /v1/logs` → bearer check → `ingest.Decode` → `redact.Redact` → `repopath.Resolve` → `store.UpsertCalls`.
- `GET /healthz` (no auth) pings the store. `dwarpal healthcheck` probes it over loopback for the container health check.
- One multi-stage `Dockerfile` (distroless, nonroot) and one `compose.yaml` serve local runs, CI and release.

**Tech stack:**
- Go 1.26 with toolchain `go1.26.11`.
- `modernc.org/sqlite` v1.64.0 and `github.com/pressly/goose/v3` v3.30.2.
- `go.opentelemetry.io/proto/otlp` v1.11.1 and `google.golang.org/protobuf` v1.36.12.
- `go.yaml.in/yaml/v3` v3.0.6, `github.com/spf13/cobra` v1.10.2 and `github.com/google/go-cmp` v0.7.0 (tests only).
- Tools: golangci-lint v2.15.0 and govulncheck v1.10.0.
- Images, pinned by multi-arch index digest (looked up with `docker buildx imagetools inspect` on 2026-12-08):
  - `golang:1.26@sha256:dd1390438221f8eeb6ac8d2c298a22a55a7212a09d2e66bee100f6103e036d62`, which ships go1.26.11.
  - `gcr.io/distroless/static-debian13:nonroot@sha256:8ce6dd87e9823c5b48dcfb2c8604714ccb351ce59607327bcc4957448da279b5`.

**Binding inputs:**
- [`2026-12-08-shared-contracts.md`](2026-12-08-shared-contracts.md) pins every name and signature used here.
- Also bound by [`../design.md`](../design.md), [`../adr/`](../adr/) and [`../glossary.md`](../glossary.md).
- If a step disagrees with the contracts, stop and ask. Never diverge silently.

---

## Before you start

**Git workflow:**
- Work on branch `feat/plan-1-foundation-and-ingest`, created from `main`.
- Commit once per task with the message given in that task.
- Push the branch and open one pull request at the end (Task 16).
- Never push to `main`. Never merge.
- No AI attribution in any commit or PR: no `Co-Authored-By` for tools, no `Assisted-by`, no "Generated with" line. The hook from Task 1 rejects them.

```bash
cd /path/to/dwarpal
git switch main && git pull --ff-only
git switch -c feat/plan-1-foundation-and-ingest
```

**Toolchain:**
- `go.mod` pins `toolchain go1.26.11`. With the default `GOTOOLCHAIN=auto`, Go downloads it on first use.
- Older 1.26 patch releases fail `govulncheck`: go1.26.5 has 12 reachable standard-library vulnerabilities, fixed in 1.26.6 and later.
- Required tools on `PATH`: `golangci-lint` v2.15.0 and `govulncheck` (install with `go install golang.org/x/vuln/cmd/govulncheck@v1.10.0`).
- Task 15 and later also need Docker with Compose v2, `openssl`, `curl` and `python3`. All four are preinstalled on GitHub's `ubuntu-latest` runners.

**Guard files:**
- The guard files are `.golangci.yml`, `internal/archtest/`, `.github/` (which includes the container e2e script), `docs/adr/`, `Makefile`, `.githooks/` and `.claude/settings.json`.
- Task 1 creates or edits all of them.
- Task 1 writes `.claude/settings.json` last; it denies agent edits to every guard file.
- From Task 2 on, never edit a guard file by any means, including shell commands. If one blocks you, stop and ask the owner.

**Privacy:** never read or write any `.env` file.

## File map

| Path | Task | Role |
|---|---|---|
| `go.mod`, `go.sum` | 1 (and each `go get`) | Module `github.com/PramodTKodag/dwarpal` |
| `Makefile` | 1 | `make check`, the single verify command (guard) |
| `.golangci.yml` | 1 | forbidigo, depguard, gocyclo and others (guard) |
| `internal/archtest/` | 1 | Import-boundary and ADR "Enforced by" checks (guard) |
| `.githooks/commit-msg` | 1 | Rejects AI attribution (guard) |
| `.github/workflows/ci.yml` | 1 | One job, `check`: `make check`, then `make docker-e2e` (guard) |
| `.github/scripts/docker-e2e.sh` | 1 | Container end-to-end test over TLS (guard) |
| `AGENTS.md`, `CLAUDE.md` | 1 | Agent rules and pointers |
| `.claude/settings.json` | 1 | Edit-deny on guard files; empty attribution (guard) |
| `docs/adr/0004,0005,0008,0011,0013,0017` | 1 | `## Enforced by` sections |
| `cmd/dwarpal/` | 2, 12, 13, 14 | `main`, `run`, cobra wiring, `serve`, `token`, `healthcheck`, `version` |
| `internal/toolcall/` | 3 | `Call`, decisions, `NormalizeRepoURL`, `RepoName` |
| `internal/config/` | 4 | `dwarpal.yaml` load and validate |
| `internal/store/` | 5, 6, 7 | SQLite open, migrations, calls, state |
| `internal/repopath/` | 8 | Absolute path to repo-relative path |
| `internal/redact/` | 9 | Keep-list, masking and HMAC pseudonym |
| `internal/ingest/` | 10, 11, 12 | Decode, handler, privacy canary, server |
| `testdata/traces/claude_code_tool_events.json` | 10 | Shared OTLP JSON fixture |
| `Dockerfile`, `.dockerignore`, `compose.yaml` | 15 | The one container image and its Compose service |

---
## Task 1: Guard rails

Guard rails land before feature code (design.md section 12, week 1). This task creates every guard file. Its archtest table already covers the packages that Plans 2 and 3 add.

**Files:**
- Create: `go.mod`, `Makefile`, `.golangci.yml`, `internal/archtest/doc.go`, `internal/archtest/archtest_test.go`, `.githooks/commit-msg`, `.github/workflows/ci.yml`, `.github/scripts/docker-e2e.sh`, `AGENTS.md`, `CLAUDE.md`, `.claude/settings.json`
- Modify: `docs/adr/0004-go-single-binary.md`, `docs/adr/0005-sqlite-pure-go.md`, `docs/adr/0008-learning-safeguards.md`, `docs/adr/0011-cli-only.md`, `docs/adr/0013-testing-strategy.md`, `docs/adr/0017-pure-core-package-by-feature.md`

**Decision on `-race` and cgo:**
- The contracts require `CGO_ENABLED=0` for every CI build and test. The Go race detector needs cgo on Linux.
- `make check` therefore runs the suite twice:
  - `make test` with `CGO_ENABLED=0`, matching the contracts and the shipped binary.
  - `make race` with `CGO_ENABLED=1 go test -race`, for tests only.
- Release builds (`make build`, and GoReleaser in Plan 4) always use `CGO_ENABLED=0`.
- `depguard` plus the `CGO_ENABLED=0` build and test catch any cgo dependency.

**Guard files that reference later tasks:**
- Every guard file is denied to agents from Step 11 on, so Task 1 writes their final content now.
- That content covers the Docker targets, the CI e2e step, the e2e script and the forbidigo exception for `cmd/dwarpal/healthcheck.go`.
- These pieces run for real only once Tasks 14 and 15 add the code they test.

- [ ] **Step 1: Create the module**

```bash
go mod init github.com/PramodTKodag/dwarpal
go mod edit -go=1.26 -toolchain=go1.26.11
cat go.mod
```

Expected:

```
module github.com/PramodTKodag/dwarpal

go 1.26

toolchain go1.26.11
```

- [ ] **Step 2: Write the archtest package (the test comes first; it is the guard)**

`internal/archtest/doc.go`:

```go
// Package archtest holds the import-boundary test for ADR 0017. It has no runtime code.
package archtest
```

`internal/archtest/archtest_test.go`:

```go
package archtest

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

const module = "github.com/PramodTKodag/dwarpal"

// kind is a package's role in the functional core / imperative shell split (ADR 0017).
type kind string

const (
	core     kind = "core"     // pure: no I/O, no clock, no randomness
	shell    kind = "shell"    // effects live here
	testOnly kind = "testonly" // test helpers with no runtime code
)

// boundary declares what one package may import. Internal imports are listed by short name
// ("toolcall"); external imports by module path prefix.
type boundary struct {
	kind     kind
	internal []string
	external []string
	stdlib   []string // restricted standard-library packages this package may use
}

// table is the full dependency table from docs/design.md section 10 and the shared contracts,
// including packages later plans add. Every package in the module must appear here.
var table = map[string]boundary{
	// pure core
	"internal/toolcall": {kind: core},
	"internal/repopath": {kind: core},
	"internal/bashcmd":  {kind: core, external: []string{"mvdan.cc/sh/v3/syntax"}},
	"internal/rules":    {kind: core, internal: []string{"bashcmd", "toolcall"}},
	"internal/redact":   {kind: core, internal: []string{"toolcall"}},
	"internal/denylist": {kind: core, internal: []string{"rules"}, external: []string{"go.yaml.in/yaml/v3"}},
	"internal/learn":    {kind: core, internal: []string{"rules", "bashcmd", "toolcall", "denylist"}},
	"internal/replay":   {kind: core, internal: []string{"rules", "toolcall"}},
	"internal/export":   {kind: core, internal: []string{"rules", "learn", "replay", "denylist"}, external: []string{"github.com/aymanbagabas/go-udiff"}},
	// shell
	"internal/config": {kind: shell, external: []string{"go.yaml.in/yaml/v3"}},
	"internal/store": {kind: shell, internal: []string{"toolcall", "learn", "rules"},
		external: []string{"modernc.org/sqlite", "github.com/pressly/goose/v3"},
		stdlib:   []string{"database/sql"}},
	"internal/ingest": {kind: shell, internal: []string{"config", "store", "redact", "repopath", "toolcall"},
		external: []string{"go.opentelemetry.io/proto/otlp/common/v1", "go.opentelemetry.io/proto/otlp/logs/v1",
			"go.opentelemetry.io/proto/otlp/resource/v1", "google.golang.org/protobuf"},
		stdlib: []string{"net/http"}},
	"internal/jobs": {kind: shell,
		internal: []string{"config", "store", "toolcall", "rules", "denylist", "learn", "replay", "export"},
		external: []string{"github.com/gofrs/flock"},
		stdlib:   []string{"os/exec"}},
	"cmd/dwarpal": {kind: shell,
		internal: []string{"config", "store", "ingest", "jobs", "toolcall", "rules", "learn", "replay", "export"},
		external: []string{"github.com/spf13/cobra"},
		stdlib:   []string{"net/http"}},
	// test-only
	"internal/archtest": {kind: testOnly},
}

// coreBannedStdlib lists standard-library packages that do I/O, read the clock source of
// truth, or produce randomness. Core packages receive these effects as values instead.
var coreBannedStdlib = []string{
	"os", "os/exec", "os/signal", "os/user", "io/ioutil", "path/filepath", "syscall",
	"net", "net/http", "net/rpc", "net/smtp", "crypto/rand", "math/rand", "math/rand/v2",
	"database/sql", "log", "log/slog", "plugin", "unsafe",
}

// restrictedStdlib packages may be imported only by packages that list them in boundary.stdlib.
var restrictedStdlib = map[string]string{
	"database/sql": "only internal/store talks to SQLite",
	"net/http":     "only internal/ingest and cmd/dwarpal serve HTTP",
	"os/exec":      "only internal/jobs runs git",
}

// bannedEverywhere is checked against production and test imports.
var bannedEverywhere = map[string]string{
	"mvdan.cc/sh/v3/interp":           "Dwarpal parses shell and never executes it (ADR 0008); use mvdan.cc/sh/v3/syntax",
	"mvdan.cc/sh/v3/expand":           "expansion evaluates the environment; Dwarpal only parses (ADR 0008)",
	"github.com/mattn/go-sqlite3":     "cgo SQLite is banned (ADRs 0004, 0005); use modernc.org/sqlite",
	"github.com/marcboeker/go-duckdb": "DuckDB needs cgo and an ADR (ADR 0005 upgrade triggers)",
}

type goPackage struct {
	ImportPath   string
	Standard     bool
	Imports      []string
	TestImports  []string
	XTestImports []string
}

func listPackages(t *testing.T) []goPackage {
	t.Helper()
	cmd := exec.Command("go", "list", "-json", module+"/...")
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("go list: %v\n%s", err, stderr.String())
	}
	var pkgs []goPackage
	dec := json.NewDecoder(bytes.NewReader(out))
	for {
		var p goPackage
		if err := dec.Decode(&p); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			t.Fatalf("decode go list output: %v", err)
		}
		pkgs = append(pkgs, p)
	}
	if len(pkgs) == 0 {
		t.Fatal("go list returned no packages")
	}
	return pkgs
}

func isStdlib(path string) bool {
	first, _, _ := strings.Cut(path, "/")
	return !strings.Contains(first, ".")
}

func hasPrefixPath(path, prefix string) bool {
	return path == prefix || strings.HasPrefix(path, prefix+"/")
}

func TestEveryPackageIsDeclared(t *testing.T) {
	for _, p := range listPackages(t) {
		rel := strings.TrimPrefix(p.ImportPath, module+"/")
		if _, ok := table[rel]; !ok {
			t.Errorf("%s is not in the archtest table. Decide whether it is core (pure) or shell (effects), "+
				"then ask the owner to add it to internal/archtest/archtest_test.go; do not add it yourself.", rel)
		}
	}
}

func TestImportBoundaries(t *testing.T) {
	for _, p := range listPackages(t) {
		rel := strings.TrimPrefix(p.ImportPath, module+"/")
		b, ok := table[rel]
		if !ok {
			continue // reported by TestEveryPackageIsDeclared
		}
		for _, imp := range p.Imports {
			if msg := checkImport(rel, b, imp); msg != "" {
				t.Error(msg)
			}
		}
		for _, imp := range slices.Concat(p.Imports, p.TestImports, p.XTestImports) {
			for banned, why := range bannedEverywhere {
				if hasPrefixPath(imp, banned) {
					t.Errorf("%s imports %s: %s", rel, imp, why)
				}
			}
		}
	}
}

// checkImport returns a remediation message when rel may not import imp, or "".
func checkImport(rel string, b boundary, imp string) string {
	switch {
	case strings.HasPrefix(imp, module+"/internal/"):
		name := strings.TrimPrefix(imp, module+"/internal/")
		if !slices.Contains(b.internal, name) {
			if b.kind == core {
				return rel + " may not import internal/" + name + ". Core packages depend only on the core packages in docs/design.md section 10; " +
					"pass data in as values (for history, an iter.Seq2 built by internal/jobs)."
			}
			return rel + " may not import internal/" + name + ". If the dependency is right, it needs a design.md section 10 change reviewed by the owner."
		}
	case isStdlib(imp):
		if b.kind == core && slices.Contains(coreBannedStdlib, imp) {
			return rel + " is a pure core package and may not import " + imp + ". Move the effect to a shell package " +
				"(config, store, ingest, jobs, cmd) and pass the value in."
		}
		if why, restricted := restrictedStdlib[imp]; restricted && !slices.Contains(b.stdlib, imp) {
			return rel + " may not import " + imp + ": " + why + "."
		}
	default:
		for _, allowed := range b.external {
			if hasPrefixPath(imp, allowed) {
				return ""
			}
		}
		return rel + " may not import " + imp + ". Third-party modules need an ADR and an owner-approved archtest table entry."
	}
	return ""
}

// TestADREnforcedByPathsExist checks that the first `code` reference of every bullet under an
// ADR's "## Enforced by" heading names a file or directory that exists.
func TestADREnforcedByPathsExist(t *testing.T) {
	root := filepath.Join("..", "..")
	adrs, err := filepath.Glob(filepath.Join(root, "docs", "adr", "*.md"))
	if err != nil {
		t.Fatal(err)
	}
	if len(adrs) == 0 {
		t.Fatal("no ADRs found under docs/adr")
	}
	codeRef := regexp.MustCompile("`([^`]+)`")
	for _, adr := range adrs {
		f, err := os.Open(adr)
		if err != nil {
			t.Fatal(err)
		}
		inSection := false
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			line := sc.Text()
			if strings.HasPrefix(line, "## ") {
				inSection = strings.TrimSpace(line) == "## Enforced by"
				continue
			}
			if !inSection || !strings.HasPrefix(line, "- ") {
				continue
			}
			m := codeRef.FindStringSubmatch(line)
			if m == nil {
				t.Errorf("%s: Enforced-by bullet %q names no `path`", filepath.Base(adr), line)
				continue
			}
			if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(m[1]))); err != nil {
				t.Errorf("%s: Enforced-by path %s does not exist; fix the ADR or restore the check", filepath.Base(adr), m[1])
			}
		}
		if err := sc.Err(); err != nil {
			t.Fatal(err)
		}
		_ = f.Close()
	}
}
```

The table follows the shared contracts, which are binding. It differs from design.md section 10 in two places; both are reported to the owner in the PR body:
- `rules` imports `toolcall`, because `rules.Evaluate` takes a `toolcall.Call`.
- `export` imports `denylist`, because `export.CompanySettings` takes `[]denylist.Entry`.

- [ ] **Step 3: Run archtest and watch the ADR check fail**

```bash
CGO_ENABLED=0 go test ./internal/archtest/
```

Expected: `FAIL`. `TestEveryPackageIsDeclared` and `TestImportBoundaries` pass. `TestADREnforcedByPathsExist` fails: ADR 0017 already lists `Makefile` target `check` and `.golangci.yml`, which do not exist yet.

- [ ] **Step 4: Write the Makefile**

`Makefile`:

```make
# Guard file (ADR 0017). `make check` is the single verify command for humans, agents and CI.
GO            ?= go
GOLANGCI_LINT ?= golangci-lint
GOVULNCHECK   ?= govulncheck
BIN           ?= bin/dwarpal
FUZZTIME      ?= 30s
DOCKER        ?= docker
IMAGE         ?= ghcr.io/pramodtkodag/dwarpal:dev
VERSION       ?= dev
COMMIT        ?= $(shell git rev-parse HEAD 2>/dev/null)
DATE          ?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ)

.PHONY: check fmt-check lint test race build vuln hooks fuzz docker-build docker-e2e

## check: everything CI runs; run before saying "done"
check: fmt-check lint test race build vuln

fmt-check:
	@out="$$(gofmt -l .)"; if [ -n "$$out" ]; then echo "gofmt needed on:"; echo "$$out"; exit 1; fi

lint:
	$(GOLANGCI_LINT) run ./...

## test: the suite as shipped, without cgo (ADR 0004)
test:
	CGO_ENABLED=0 $(GO) test ./...

## race: the race detector needs cgo; only tests use it, release builds never do
race:
	CGO_ENABLED=1 $(GO) test -race ./...

## build: static binary, no cgo (ADR 0004)
build:
	CGO_ENABLED=0 $(GO) build -trimpath -o $(BIN) ./cmd/dwarpal

vuln:
	$(GOVULNCHECK) ./...

## hooks: use the repo's git hooks (commit-msg rejects AI attribution)
hooks:
	git config core.hooksPath .githooks

## fuzz: run every fuzz target for FUZZTIME each (local only, not part of check)
fuzz:
	@for pkg in $$($(GO) list ./...); do \
		for target in $$($(GO) test -list '^Fuzz' $$pkg | grep '^Fuzz'); do \
			echo "fuzz $$pkg $$target"; \
			CGO_ENABLED=0 $(GO) test $$pkg -run '^$$' -fuzz "^$$target$$" -fuzztime $(FUZZTIME) || exit 1; \
		done; \
	done

## docker-build: the one image used locally, in CI and for release
docker-build:
	$(DOCKER) build --build-arg VERSION=$(VERSION) --build-arg COMMIT=$(COMMIT) --build-arg DATE=$(DATE) -t $(IMAGE) .

## docker-e2e: run the image with Compose over TLS, ingest the shared fixture, check health and rows
docker-e2e: docker-build
	DWARPAL_IMAGE=$(IMAGE) sh .github/scripts/docker-e2e.sh
```

- [ ] **Step 5: Write `.golangci.yml`**

`.golangci.yml`:

```yaml
# Guard file (ADR 0017). Changes need owner review; agents must not edit it.
version: "2"

run:
  go: "1.26"
  tests: true

linters:
  default: standard
  enable:
    - bodyclose
    - depguard
    - errorlint
    - forbidigo
    - gocyclo
    - gosec
    - misspell
    - nolintlint
  settings:
    gocyclo:
      min-complexity: 15
    nolintlint:
      require-explanation: true
      require-specific: true
    depguard:
      rules:
        banned-modules:
          list-mode: lax
          files:
            - $all
          deny:
            - pkg: github.com/mattn/go-sqlite3
              desc: cgo SQLite is banned (ADRs 0004, 0005); use modernc.org/sqlite in internal/store
            - pkg: github.com/marcboeker/go-duckdb
              desc: DuckDB needs cgo and a superseding ADR (ADR 0005 upgrade triggers)
            - pkg: github.com/duckdb/duckdb-go
              desc: DuckDB needs cgo and a superseding ADR (ADR 0005 upgrade triggers)
            - pkg: mvdan.cc/sh/v3/interp
              desc: Dwarpal parses shell and never executes it (ADR 0008); use mvdan.cc/sh/v3/syntax
            - pkg: github.com/sirupsen/logrus
              desc: use log/slog
            - pkg: go.uber.org/zap
              desc: use log/slog
            - pkg: github.com/rs/zerolog
              desc: use log/slog
            - pkg: io/ioutil
              desc: deprecated; use io and os
            - pkg: go.opentelemetry.io/proto/otlp/collector
              desc: pulls in gRPC; decode into go.opentelemetry.io/proto/otlp/logs/v1 LogsData instead
    forbidigo:
      analyze-types: true
      forbid:
        # [core] patterns apply to pure core packages only; shell paths are excluded below.
        - pattern: ^time\.(Now|Since|Until|Sleep|After|AfterFunc|Tick|NewTimer|NewTicker)$
          msg: "[core] core packages are pure: take time as a parameter (learn.Params.Now) instead of reading the clock"
        - pattern: ^os\.
          msg: "[core] core packages do no I/O: move this to config, store, ingest, jobs or cmd"
        - pattern: ^(rand|exec)\.
          msg: "[core] core packages are deterministic and never run processes"
        # Zero outbound network (design section 7), everywhere outside tests.
        - pattern: ^http\.(Get|Head|Post|PostForm|DefaultClient|DefaultTransport|Client|Transport|NewRequest|NewRequestWithContext)$
          msg: Dwarpal makes no outbound network calls; it only receives telemetry
        - pattern: ^(net|tls)\.(Dial|DialTimeout|DialTCP|DialUDP|DialIP|DialUnix|Dialer|DialWithDialer)$
          msg: Dwarpal makes no outbound network calls; it only receives telemetry
  exclusions:
    generated: strict
    presets:
      - std-error-handling
    rules:
      - path: ^(internal/(config|store|ingest|jobs|archtest)|cmd/dwarpal)/
        linters:
          - forbidigo
        text: \[core\]
      # The container healthcheck is the one loopback-only HTTP client (contracts, "Health").
      - path: ^cmd/dwarpal/healthcheck\.go$
        linters:
          - forbidigo
        text: no outbound network calls
      - path: _test\.go$
        linters:
          - forbidigo
          - gosec
          - gocyclo

formatters:
  enable:
    - gofmt
    - goimports
  settings:
    goimports:
      local-prefixes:
        - github.com/PramodTKodag/dwarpal
```

How the forbidigo bans apply:
- Messages tagged `[core]` (clock, `os`, `rand`, `exec`) apply only to core packages, because the shell paths are excluded by `text: \[core\]`.
- The outbound-network bans apply to all non-test code.
- `nolintlint` requires every `//nolint` to name the linter and give a reason, so exceptions stay visible in diffs.
- One file is exempt from the outbound-network ban: `cmd/dwarpal/healthcheck.go`, the loopback-only container health probe (Task 14). The exclusion matches that path and that message only. Checked: `http.DefaultClient` in `cmd/dwarpal/serve.go` is still flagged, and removing the exclusion flags `healthcheck.go`.

```bash
golangci-lint config verify && golangci-lint run ./...
```

Expected: no output from `config verify`, then `0 issues.`

- [ ] **Step 6: Write the `commit-msg` hook and enable it**

`.githooks/commit-msg`:

```sh
#!/bin/sh
# Guard file. Rejects AI attribution in commit messages (owner rule; docs/design.md section 10).
# Usage: commit-msg <message-file>. CI runs it over every commit message in a pull request.
set -eu

msg_file="$1"
pattern='^[[:space:]]*(assisted-by|generated-by|claude-session)[[:space:]]*:|^[[:space:]]*co-authored-by:.*(claude|anthropic|openai|copilot|chatgpt|gemini|cursor|codex)|generated (with|by) .*(claude|copilot|chatgpt|gemini|codex)|noreply@anthropic\.com'

if grep -Eiq -- "$pattern" "$msg_file"; then
	echo "commit-msg: AI attribution is not allowed in this repository:" >&2
	grep -Ein -- "$pattern" "$msg_file" >&2
	echo "Remove the line(s) above and commit again." >&2
	exit 1
fi
```

```bash
chmod +x .githooks/commit-msg
make hooks
for m in "feat: add ingest" \
         "feat: x\n\nCo-Authored-By: Claude <noreply@anthropic.com>" \
         "fix: y\n\nGenerated with [Claude Code](https://claude.com/claude-code)" \
         "docs: x\n\nAssisted-by: some tool" \
         "feat: parse Claude Code telemetry" \
         "chore: z\n\nCo-authored-by: Asha <asha@acme.example>"; do
  printf "$m\n" > /tmp/msg.txt
  if .githooks/commit-msg /tmp/msg.txt 2>/dev/null; then echo "PASS  | $(head -1 /tmp/msg.txt)"; else echo "BLOCK | $(head -1 /tmp/msg.txt)"; fi
done; rm /tmp/msg.txt
```

Expected:

```
PASS  | feat: add ingest
BLOCK | feat: x
BLOCK | fix: y
BLOCK | docs: x
PASS  | feat: parse Claude Code telemetry
PASS  | chore: z
```

Dwarpal's own commits mention Claude Code legitimately, so the hook bans attribution lines, not the product name.

- [ ] **Step 7: Write the CI workflow**

The action SHAs were resolved with `gh api repos/<owner>/<repo>/commits/<tag>` on 2026-12-08:

| Action | Tag | SHA |
|---|---|---|
| `actions/checkout` | v7.0.1 | `3d3c42e5aac5ba805825da76410c181273ba90b1` |
| `actions/setup-go` | v7.1.0 | `d8cbb8045d7f43706b9177cceb36c1f91a6644d5` |
| `golangci/golangci-lint-action` | v9.3.0 | `ba0d7d2ec06a0ea1cb5fa41b2e4a3ab91d21278a` |

Dependabot (already configured) keeps them current.

`.github/workflows/ci.yml`:

```yaml
# Guard file (ADR 0013, ADR 0017). The job name `check` is the required status check.
name: ci

on:
  pull_request:
  push:
    branches: [main]

permissions:
  contents: read

concurrency:
  group: ci-${{ github.ref }}
  cancel-in-progress: true

jobs:
  check:
    runs-on: ubuntu-latest
    timeout-minutes: 30
    steps:
      - uses: actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1 # v7.0.1
        with:
          fetch-depth: 0
          persist-credentials: false

      - uses: actions/setup-go@d8cbb8045d7f43706b9177cceb36c1f91a6644d5 # v7.1.0
        with:
          go-version: "1.26.x"
          check-latest: true

      - name: Install golangci-lint
        uses: golangci/golangci-lint-action@ba0d7d2ec06a0ea1cb5fa41b2e4a3ab91d21278a # v9.3.0
        with:
          version: v2.15.0
          install-only: true

      - name: Install govulncheck
        run: go install golang.org/x/vuln/cmd/govulncheck@v1.10.0

      - name: No AI attribution in commit messages
        if: github.event_name == 'pull_request'
        env:
          BASE_SHA: ${{ github.event.pull_request.base.sha }}
          HEAD_SHA: ${{ github.event.pull_request.head.sha }}
        run: |
          git log --format=%B "$BASE_SHA..$HEAD_SHA" > "$RUNNER_TEMP/commit-messages.txt"
          sh .githooks/commit-msg "$RUNNER_TEMP/commit-messages.txt"

      - name: make check
        run: make check

      - name: make docker-e2e
        run: make docker-e2e
```

Why the workflow looks like this:
- The job is named `check` because the week-4 ruleset makes `check` the required status check.
- `go-version: "1.26.x"` with `check-latest` keeps CI on the newest 1.26 patch.
- The PR SHAs pass through `env`, never interpolated into the script.
- `make docker-e2e` runs after `make check`. It builds the image and runs the container end-to-end test. The script is written in the next step and explained in Task 15.

- [ ] **Step 8: Write the container end-to-end script**

`.github/scripts/docker-e2e.sh`:

```sh
#!/bin/sh
# Guard file (ADR 0013, ADR 0017). Container end-to-end test for ingest, run by `make docker-e2e`
# and the CI job `check`. It uses only its own temp dir and a uniquely named Compose project,
# whose volume it removes on exit. It tests the locally built $DWARPAL_IMAGE and never pulls it.
#
# The container listens with TLS on ":4318", the shape operators must use: plain HTTP is allowed
# only on loopback, and in-container loopback is unreachable from the host. So this test
# generates a throwaway certificate, reaches the server from the host over verified TLS and lets
# `dwarpal healthcheck` verify the same certificate inside the container.
set -eu

ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
DWARPAL_IMAGE="${DWARPAL_IMAGE:-ghcr.io/pramodtkodag/dwarpal:dev}"
# Off the OTLP default 4318, which a developer's own collector often holds.
DWARPAL_PORT="${DWARPAL_PORT:-14318}"
export DWARPAL_IMAGE DWARPAL_PORT
WORK="$(mktemp -d)"
PROJECT="dwarpal-e2e-$$"
URL="https://127.0.0.1:$DWARPAL_PORT"

compose() {
	docker compose -p "$PROJECT" -f "$ROOT/compose.yaml" --project-directory "$WORK" "$@"
}
cleanup() {
	compose down --volumes --remove-orphans >/dev/null 2>&1 || true
	rm -rf "$WORK"
}
trap cleanup EXIT
fail() {
	echo "docker-e2e: FAIL: $*" >&2
	compose logs dwarpal >&2 || true
	exit 1
}

echo "docker-e2e: version"
docker run --rm "$DWARPAL_IMAGE" version | grep -Eq '^dwarpal [^ ]+ \([^ ]+, [^ ]+\)$' || fail "version line"

echo "docker-e2e: throwaway TLS certificate and config"
mkdir "$WORK/tls"
openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:prime256v1 -nodes -days 1 \
	-subj "/CN=dwarpal-e2e" -addext "subjectAltName=DNS:localhost,IP:127.0.0.1" \
	-keyout "$WORK/tls/key.pem" -out "$WORK/tls/cert.pem" 2>/dev/null
# Throwaway key: world-readable so the container's nonroot user (65532) can read the bind mount.
chmod 0644 "$WORK/tls/key.pem" "$WORK/tls/cert.pem"
cat > "$WORK/dwarpal.yaml" <<'YAML'
listen: ":4318"
data_dir: /var/lib/dwarpal
tls:
  cert_file: /etc/dwarpal/tls/cert.pem
  key_file: /etc/dwarpal/tls/key.pem
YAML
chmod 0644 "$WORK/dwarpal.yaml"

echo "docker-e2e: token create"
TOKEN="$(compose run --rm --pull never -T dwarpal token create)"
echo "$TOKEN" | grep -Eq '^dwp_[A-Za-z0-9_-]{43}$' || fail "token format"

echo "docker-e2e: serve until healthy"
compose up -d --no-build --pull never --wait --wait-timeout 90 || fail "container did not become healthy"
CONTAINER="$(compose ps -q dwarpal)"
[ "$(docker inspect -f '{{.State.Health.Status}}' "$CONTAINER")" = healthy ] || fail "health status"
compose exec -T dwarpal /dwarpal healthcheck || fail "manual healthcheck via exec"
[ "$(curl -sS --cacert "$WORK/tls/cert.pem" "$URL/healthz")" = ok ] || fail "GET /healthz"

post() {
	curl -sS -o /dev/null -w '%{http_code}' --cacert "$WORK/tls/cert.pem" \
		-H "Authorization: Bearer $1" -H 'Content-Type: application/json' \
		--data-binary "@$ROOT/testdata/traces/claude_code_tool_events.json" "$URL/v1/logs"
}
echo "docker-e2e: ingest"
[ "$(post "$TOKEN")" = 200 ] || fail "POST with token"
[ "$(post dwp_wrong)" = 401 ] || fail "POST with wrong token"
if compose logs dwarpal 2>&1 | grep -qF "$TOKEN"; then fail "token in logs"; fi

echo "docker-e2e: stored rows"
compose stop dwarpal >/dev/null
compose cp dwarpal:/var/lib/dwarpal "$WORK/data" >/dev/null
python3 -I - "$WORK/data/events.db" <<'PY' || fail "stored rows"
import sqlite3, sys
rows = sqlite3.connect(sys.argv[1]).execute(
    "SELECT tool_use_id, tool_name, repo, repo_path, decision, decision_source"
    " FROM tool_calls ORDER BY tool_use_id").fetchall()
want = [
    ("toolu_01", "Bash", "github.com/acme/frontend", "", "accept", "user_temporary"),
    ("toolu_02", "Edit", "github.com/acme/frontend", "src/app.ts", "accept", "config"),
    ("toolu_03", "Read", "github.com/acme/frontend", "", "reject", "user_reject"),
]
if rows != want:
    sys.exit(f"got {rows}")
PY
echo "docker-e2e: PASS"
```

```bash
chmod +x .github/scripts/docker-e2e.sh
```

It cannot pass until Task 15 adds the `Dockerfile` and `compose.yaml`.

- [ ] **Step 9: Write `AGENTS.md` and `CLAUDE.md`**

`AGENTS.md`:

```markdown
# Dwarpal agent rules

Dwarpal learns least-privilege Claude Code permission rules from OpenTelemetry tool-call events
and exports them as native settings files. Spec: `docs/design.md`. Decisions: `docs/adr/`.
Terms: `docs/glossary.md` (use them exactly).

## Verify

- `make check` runs gofmt, golangci-lint, `go test` (no cgo), `go test -race`, the
  `CGO_ENABLED=0` build and govulncheck. Run it before you say a task is done.
- One test: `go test ./internal/<pkg> -run <Name>`.
- Goldens: `go test ./internal/<pkg> -update`, only when the behavior change is intended.
  State the reason in the same PR. CI never runs `-update`.
- Container (needs Docker, run in CI after `check`): `make docker-e2e` builds the image and runs
  `.github/scripts/docker-e2e.sh`.
- Fuzz (local, not in `check`): `make fuzz FUZZTIME=30s`.
- First clone: `make hooks` (enables the `commit-msg` hook).

## Hard rules (each is enforced by a test or lint; do not edit the guard)

- Core packages are pure: no I/O, no `time.Now`, no randomness, no processes. Pass values in.
  Core: `toolcall`, `bashcmd`, `rules`, `redact`, `repopath`, `denylist`, `learn`, `replay`, `export`.
- Effects live only in shell packages: `config`, `store`, `ingest`, `jobs`, `cmd/dwarpal`.
- Import directions are fixed in `internal/archtest`. A new package must be added to its table
  by the owner. If archtest blocks you, stop and ask.
- Only `store` imports `database/sql`. Only `ingest` and `cmd/dwarpal` import `net/http`.
  Only `cmd/dwarpal` imports cobra. Only `jobs` runs processes (git).
- Interfaces are declared by the consumer, only for a seam with two real implementations.
  No `Repository`, `Service`, ports, `models`, `utils`, `common` or `helpers` packages.
- Separate types per boundary (wire event, `toolcall.Call`, settings JSON, config, rows);
  map them with plain functions. `store` accepts only `toolcall.Call`.
- Only `redact` reads raw event attributes. Never log or return in an error: commands, paths,
  tokens, emails or attribute values.
- Parse shell with `mvdan.cc/sh/v3/syntax`. Never import `interp` or `expand`.
- No outbound network calls. Dwarpal only receives telemetry.
- No cgo. Pure-Go SQLite only.
- Errors: `fmt.Errorf("<op>: %w", err)`. Sentinels: `var ErrX = errors.New("...")` in the owning package.
- Logging: `log/slog` only.
- New dependencies need an ADR. Versions are pinned in `docs/plans/2026-12-08-shared-contracts.md`.

## Guard files

Never edit these, by any tool, including shell commands:
`.golangci.yml`, `internal/archtest/`, `.github/`, `docs/adr/`, `Makefile`, `.githooks/`,
`.claude/settings.json`. If one blocks you, stop and ask the owner.

## Decisions

Accepted ADRs in `docs/adr/` are binding. If a task conflicts with one, stop and propose a
change to the task or a superseding ADR. Do not work around it.
Rule semantics: update the matcher conformance table first, then the matcher.

## Process

- TDD: write the failing test first, watch it fail, then make it pass.
- Keep diffs small. Reuse existing patterns before adding new ones.
- Conventional Commits: `feat:`, `fix:`, `test:`, `docs:`, `build:`, `ci:`, `chore:`.
- Work on a branch and open a pull request. Never push to `main`. Never merge.
- Commits and PRs carry no AI attribution: no `Co-Authored-By` for tools, no `Assisted-by`,
  no "Generated with" lines. The `commit-msg` hook and CI reject them.
- Never read or write `.env` files.
```

`CLAUDE.md`:

```markdown
@AGENTS.md
```

- [ ] **Step 10: Add `## Enforced by` sections to the ADRs**

These ADRs gain enforcement in this task:
- In ADRs 0004, 0005 and 0008, insert the block directly above `## Alternatives rejected`.
- ADRs 0011 and 0013 have no such heading, so append the block at the end of the file, after one blank line.

`docs/adr/0004-go-single-binary.md`:

```markdown
## Enforced by

- `Makefile` target `build` (`CGO_ENABLED=0`)
- `.golangci.yml` (depguard bans cgo drivers)
- `.github/workflows/ci.yml`
```

`docs/adr/0005-sqlite-pure-go.md`:

```markdown
## Enforced by

- `.golangci.yml` (depguard bans cgo SQLite and DuckDB drivers)
- `internal/archtest` (only `store` imports `database/sql`)
```

`docs/adr/0008-learning-safeguards.md`:

```markdown
## Enforced by

- `internal/archtest` (bans `mvdan.cc/sh/v3/interp` and `expand`)
- `.golangci.yml` (depguard bans `interp`)
```

`docs/adr/0011-cli-only.md`:

```markdown
## Enforced by

- `internal/archtest` (only `ingest` and `cmd/dwarpal` import `net/http`; only `cmd/dwarpal` imports cobra)
- `.golangci.yml` (forbidigo bans outbound HTTP clients and dialing)
```

`docs/adr/0013-testing-strategy.md`:

```markdown
## Enforced by

- `Makefile` target `check`
- `.github/workflows/ci.yml` (job `check`)
- `.github/scripts/docker-e2e.sh` (container end-to-end test)
```

In `docs/adr/0017-pure-core-package-by-feature.md`, extend the existing `## Enforced by` list so it reads:

```markdown
## Enforced by

- `internal/archtest`
- `.golangci.yml`
- `Makefile` target `check`
- `.github/CODEOWNERS`
- `.githooks/commit-msg`
- `.claude/settings.json`
```

ADRs 0002, 0007, 0012 and 0015 get their `## Enforced by` sections once their tests exist. The owner applies those in Task 16, because `docs/adr/` is denied to agents from Step 11 on.

- [ ] **Step 11: Write `.claude/settings.json` (last guard file)**

`.claude/settings.json`:

```json
{
  "$schema": "https://json.schemastore.org/claude-code-settings.json",
  "attribution": {
    "commit": "",
    "pr": ""
  },
  "permissions": {
    "deny": [
      "Edit(/.golangci.yml)",
      "Edit(/internal/archtest/**)",
      "Edit(/.github/**)",
      "Edit(/docs/adr/**)",
      "Edit(/Makefile)",
      "Edit(/.githooks/**)",
      "Edit(/.claude/settings.json)",
      "Read(**/.env)",
      "Read(**/.env.*)",
      "Edit(**/.env)",
      "Edit(**/.env.*)"
    ]
  }
}
```

What each part does:
- The `/` anchor in project settings resolves to the repo root.
- `Edit(...)` rules also cover Write.
- `attribution` with empty strings stops Claude Code from adding commit and PR trailers. The hook and CI remain the enforcement.
- Edit-deny rules do not stop shell writes. That gap is why CODEOWNERS and CI also guard these files (design.md section 10).

- [ ] **Step 12: Run the checks**

`make build` needs `cmd/dwarpal`, which arrives in Task 2, so run every other target:

```bash
make fmt-check lint test race vuln
```

Expected: `0 issues.`, `ok  github.com/PramodTKodag/dwarpal/internal/archtest` twice (once with `-race`), and `No vulnerabilities found.`

- [ ] **Step 13: Commit**

```bash
git add go.mod Makefile .golangci.yml internal/archtest .githooks .github/workflows .github/scripts AGENTS.md CLAUDE.md .claude/settings.json docs/adr
git commit -m "build: add guard rails (archtest, lint, make check, CI, commit-msg hook)"
```

---
## Task 2: CLI skeleton and `version`

**Files:**
- Create: `cmd/dwarpal/main.go`, `cmd/dwarpal/root.go`, `cmd/dwarpal/version.go`, `cmd/dwarpal/main_test.go`

**Contract (`cmd/dwarpal`):**
- `main` calls `run(ctx, args, getenv, stdin, stdout, stderr)`.
- Global flags are `--config` (default `dwarpal.yaml`, env `DWARPAL_CONFIG`) and `--log-level`.
- Config loads lazily, only in the commands that need it; `version` never loads config.
- `version.go` declares `version`, `commit` and `date`, set through `-ldflags`, with a fallback to `runtime/debug.ReadBuildInfo`.
- Output is exactly `dwarpal <version> (<commit>, <date>)`. When neither source has a commit or date, they print as `unknown`.

- [ ] **Step 1: Add cobra**

```bash
go get github.com/spf13/cobra@v1.10.2
```

- [ ] **Step 2: Write the failing test**

`cmd/dwarpal/main_test.go`:

```go
package main

import (
	"bytes"
	"context"
	"regexp"
	"runtime/debug"
	"strings"
	"sync"
	"testing"
)

// syncBuffer is a bytes.Buffer safe for a writer goroutine and a reader goroutine.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

type result struct {
	err    error
	stdout string
	stderr string
}

func runCLI(t *testing.T, env map[string]string, args ...string) result {
	t.Helper()
	var stdout, stderr syncBuffer
	err := run(context.Background(), args, func(k string) string { return env[k] }, strings.NewReader(""), &stdout, &stderr)
	return result{err: err, stdout: stdout.String(), stderr: stderr.String()}
}

func TestVersionNeverLoadsConfig(t *testing.T) {
	r := runCLI(t, map[string]string{"DWARPAL_CONFIG": "/nonexistent/dwarpal.yaml"}, "version")
	if r.err != nil {
		t.Fatalf("version: %v", r.err)
	}
	if !regexp.MustCompile(`^dwarpal \S+ \(\S+, \S+\)\n$`).MatchString(r.stdout) {
		t.Fatalf("version output %q", r.stdout)
	}
}

func TestVersionLine(t *testing.T) {
	info := &debug.BuildInfo{
		Main: debug.Module{Version: "v0.1.0"},
		Settings: []debug.BuildSetting{
			{Key: "vcs.revision", Value: "abc123"},
			{Key: "vcs.time", Value: "2026-12-08T10:00:00Z"},
		},
	}
	tests := []struct {
		name    string
		v, c, d string
		info    *debug.BuildInfo
		ok      bool
		want    string
	}{
		{"ldflags win", "1.2.3", "abc123", "2026-12-08T10:00:00Z", info, true, "dwarpal 1.2.3 (abc123, 2026-12-08T10:00:00Z)"},
		{"build info fallback", "dev", "", "", info, true, "dwarpal v0.1.0 (abc123, 2026-12-08T10:00:00Z)"},
		{"devel module", "dev", "", "", &debug.BuildInfo{Main: debug.Module{Version: "(devel)"}}, true, "dwarpal dev (unknown, unknown)"},
		{"no build info", "dev", "", "", nil, false, "dwarpal dev (unknown, unknown)"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := versionLine(tt.v, tt.c, tt.d, tt.info, tt.ok); got != tt.want {
				t.Fatalf("versionLine = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestUnknownCommandExitsOne(t *testing.T) {
	r := runCLI(t, nil, "frobnicate")
	if code(r.err) != 1 || !strings.HasPrefix(r.stderr, "dwarpal: ") {
		t.Fatalf("code %d, stderr %q", code(r.err), r.stderr)
	}
}

func TestGlobalFlagsParse(t *testing.T) {
	r := runCLI(t, nil, "--config", "x.yaml", "--log-level", "debug", "version")
	if r.err != nil {
		t.Fatalf("global flags: %v", r.err)
	}
}
```

- [ ] **Step 3: Run the test and watch it fail**

```bash
CGO_ENABLED=0 go test ./cmd/dwarpal/
```

Expected: build failure: `undefined: run`, `undefined: versionLine`, `undefined: code`.

- [ ] **Step 4: Implement**

`cmd/dwarpal/main.go`:

```go
// Command dwarpal learns least-privilege Claude Code permission rules from telemetry.
package main

import (
	"context"
	"fmt"
	"io"
	"os"
)

func main() {
	os.Exit(code(run(context.Background(), os.Args[1:], os.Getenv, os.Stdin, os.Stdout, os.Stderr)))
}

// run executes one CLI invocation. It writes the error, if any, to stderr and returns it.
func run(ctx context.Context, args []string, getenv func(string) string, stdin io.Reader, stdout, stderr io.Writer) error {
	root := newRootCmd(getenv, stdin, stdout, stderr)
	root.SetArgs(args)
	if err := root.ExecuteContext(ctx); err != nil {
		fmt.Fprintf(stderr, "dwarpal: %v\n", err)
		return err
	}
	return nil
}

// code maps a run error to the process exit code.
func code(err error) int {
	if err != nil {
		return 1
	}
	return 0
}
```

`cmd/dwarpal/root.go`:

```go
package main

import (
	"io"

	"github.com/spf13/cobra"
)

const (
	defaultConfigPath = "dwarpal.yaml"
	configEnv         = "DWARPAL_CONFIG"
)

// globals holds the persistent flags and the process environment shared by all commands.
type globals struct {
	configPath string
	logLevel   string
	getenv     func(string) string
	stdout     io.Writer
	stderr     io.Writer
	root       *cobra.Command
}

func newRootCmd(getenv func(string) string, stdin io.Reader, stdout, stderr io.Writer) *cobra.Command {
	g := &globals{getenv: getenv, stdout: stdout, stderr: stderr}
	root := &cobra.Command{
		Use:           "dwarpal",
		Short:         "Learn least-privilege Claude Code permission rules from telemetry",
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	root.SetIn(stdin)
	root.SetOut(stdout)
	root.SetErr(stderr)
	root.PersistentFlags().StringVar(&g.configPath, "config", defaultConfigPath,
		"path to dwarpal.yaml (env "+configEnv+")")
	root.PersistentFlags().StringVar(&g.logLevel, "log-level", "info", "debug, info, warn or error")
	g.root = root
	root.AddCommand(newVersionCmd(g))
	return root
}
```

`cmd/dwarpal/version.go`:

```go
package main

import (
	"fmt"
	"runtime/debug"

	"github.com/spf13/cobra"
)

// Set at release time with:
// -ldflags "-X main.version=… -X main.commit=… -X main.date=…"
var (
	version = "dev"
	commit  = ""
	date    = ""
)

func newVersionCmd(g *globals) *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print the dwarpal version",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			info, ok := debug.ReadBuildInfo()
			fmt.Fprintln(g.stdout, versionLine(version, commit, date, info, ok))
			return nil
		},
	}
}

// versionLine renders "dwarpal <version> (<commit>, <date>)". Values set by -ldflags win;
// otherwise it falls back to the module version, vcs.revision and vcs.time from build info.
func versionLine(v, c, d string, info *debug.BuildInfo, ok bool) string {
	if ok && info != nil {
		if v == "dev" && info.Main.Version != "" && info.Main.Version != "(devel)" {
			v = info.Main.Version
		}
		for _, s := range info.Settings {
			switch {
			case s.Key == "vcs.revision" && c == "":
				c = s.Value
			case s.Key == "vcs.time" && d == "":
				d = s.Value
			}
		}
	}
	if c == "" {
		c = "unknown"
	}
	if d == "" {
		d = "unknown"
	}
	return fmt.Sprintf("dwarpal %s (%s, %s)", v, c, d)
}
```

- [ ] **Step 5: Run the full check (the build target now exists)**

```bash
go mod tidy && make check
```

Expected: every target passes; `go test` prints `ok` for `cmd/dwarpal` and `internal/archtest`.

- [ ] **Step 6: Commit**

```bash
git add go.mod go.sum cmd/dwarpal
git commit -m "feat: add dwarpal CLI skeleton and version command"
```

---
## Task 3: `toolcall` — the keep-listed call record (core)

**Files:**
- Create: `internal/toolcall/toolcall.go`, `internal/toolcall/toolcall_test.go`

Beyond the contract, this task adds `ParseDecision` and `ParseDecisionSource`, which map unknown wire values to the zero value. `redact` uses them so that unknown strings never reach the store.

- [ ] **Step 1: Write the failing test**

`internal/toolcall/toolcall_test.go`:

```go
package toolcall

import (
	"errors"
	"testing"
)

func TestNormalizeRepoURL(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{"https", "https://github.com/Acme/Frontend", "github.com/acme/frontend"},
		{"https with .git", "https://github.com/acme/frontend.git", "github.com/acme/frontend"},
		{"https with credentials and port", "https://user:pa55@git.example.com:8443/acme/frontend.git", "git.example.com/acme/frontend"},
		{"https with query and fragment", "https://github.com/acme/frontend?x=1#y", "github.com/acme/frontend"},
		{"ssh url", "ssh://git@github.com/acme/frontend.git", "github.com/acme/frontend"},
		{"scp style", "git@github.com:acme/frontend.git", "github.com/acme/frontend"},
		{"gitlab subgroup", "https://gitlab.com/acme/platform/frontend", "gitlab.com/acme/platform/frontend"},
		{"trailing slash", "https://github.com/acme/frontend/", "github.com/acme/frontend"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := NormalizeRepoURL(tt.in)
			if err != nil {
				t.Fatalf("NormalizeRepoURL(%q) error: %v", tt.in, err)
			}
			if got != tt.want {
				t.Fatalf("NormalizeRepoURL(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestNormalizeRepoURLRejects(t *testing.T) {
	for _, in := range []string{"", "   ", "https://", "https://github.com/", "noscheme", ":acme/x", "https://github.com/acme/../x", "git@github.com:"} {
		if _, err := NormalizeRepoURL(in); !errors.Is(err, ErrInvalidRepoURL) {
			t.Errorf("NormalizeRepoURL(%q) err = %v, want ErrInvalidRepoURL", in, err)
		}
	}
}

func TestRepoName(t *testing.T) {
	if got := RepoName("github.com/acme/frontend"); got != "frontend" {
		t.Fatalf("RepoName = %q, want frontend", got)
	}
	if got := RepoName(""); got != "" {
		t.Fatalf("RepoName(\"\") = %q, want empty", got)
	}
}

func TestHumanApprovedAndRejected(t *testing.T) {
	tests := []struct {
		decision Decision
		source   DecisionSource
		approved bool
		rejected bool
	}{
		{DecisionAccept, SourceUserPermanent, true, false},
		{DecisionAccept, SourceUserTemporary, true, false},
		{DecisionAccept, SourceConfig, false, false},
		{DecisionAccept, SourceHook, false, false},
		{DecisionReject, SourceUserReject, false, true},
		{DecisionReject, SourceUserAbort, false, true},
		{DecisionReject, SourceHook, false, false},
		{DecisionUnknown, SourceUnknown, false, false},
	}
	for _, tt := range tests {
		c := Call{Decision: tt.decision, DecisionSource: tt.source}
		if got := c.HumanApproved(); got != tt.approved {
			t.Errorf("%s/%s HumanApproved = %v, want %v", tt.decision, tt.source, got, tt.approved)
		}
		if got := c.HumanRejected(); got != tt.rejected {
			t.Errorf("%s/%s HumanRejected = %v, want %v", tt.decision, tt.source, got, tt.rejected)
		}
	}
}

func TestParseDecisionAndSource(t *testing.T) {
	if ParseDecision("accept") != DecisionAccept || ParseDecision("reject") != DecisionReject || ParseDecision("maybe") != DecisionUnknown {
		t.Fatal("ParseDecision mapping wrong")
	}
	for _, s := range []string{"config", "hook", "user_permanent", "user_temporary", "user_abort", "user_reject"} {
		if ParseDecisionSource(s) != DecisionSource(s) {
			t.Errorf("ParseDecisionSource(%q) not recognized", s)
		}
	}
	if ParseDecisionSource("classifier") != SourceUnknown {
		t.Fatal("unknown source must map to SourceUnknown")
	}
}
```

- [ ] **Step 2: Run the test and watch it fail**

```bash
CGO_ENABLED=0 go test ./internal/toolcall/
```

Expected: build failure: `undefined: NormalizeRepoURL` (and the other names).

- [ ] **Step 3: Implement**

`internal/toolcall/toolcall.go`:

```go
// Package toolcall defines the keep-listed record of one Claude Code tool call.
package toolcall

import (
	"errors"
	"net/url"
	"strings"
	"time"
)

// Decision is the permission decision Claude Code reported for a call.
type Decision string

// Known decisions.
const (
	DecisionUnknown Decision = ""
	DecisionAccept  Decision = "accept"
	DecisionReject  Decision = "reject"
)

// DecisionSource says who or what made the decision.
type DecisionSource string

// Known decision sources.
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
	Repo           string // NormalizeRepoURL output, e.g. "github.com/acme/frontend"; "" if unknown
	ToolName       string // "Bash", "Read", "Edit", "WebFetch", "mcp__github__create_pr", ...
	Command        string // masked full_command (Bash only)
	FilePath       string // absolute path (file tools)
	RepoPath       string // repo-relative, no leading slash, "" when unresolved
	URLDomain      string // lowercased host (WebFetch)
	Decision       Decision
	DecisionSource DecisionSource
	PermissionMode string
}

// HumanApproved reports whether a person clicked "yes" on a permission prompt for this call.
func (c Call) HumanApproved() bool {
	return c.Decision == DecisionAccept &&
		(c.DecisionSource == SourceUserPermanent || c.DecisionSource == SourceUserTemporary)
}

// HumanRejected reports whether a person refused this call.
func (c Call) HumanRejected() bool {
	return c.Decision == DecisionReject &&
		(c.DecisionSource == SourceUserReject || c.DecisionSource == SourceUserAbort)
}

// ParseDecision returns the Decision for a known value, or DecisionUnknown.
func ParseDecision(s string) Decision {
	switch d := Decision(s); d {
	case DecisionAccept, DecisionReject:
		return d
	default:
		return DecisionUnknown
	}
}

// ParseDecisionSource returns the DecisionSource for a known value, or SourceUnknown.
func ParseDecisionSource(s string) DecisionSource {
	switch d := DecisionSource(s); d {
	case SourceConfig, SourceHook, SourceUserPermanent, SourceUserTemporary, SourceUserAbort, SourceUserReject:
		return d
	default:
		return SourceUnknown
	}
}

// ErrInvalidRepoURL is returned by NormalizeRepoURL for input it cannot parse.
var ErrInvalidRepoURL = errors.New("invalid repository url")

// NormalizeRepoURL maps https, ssh and scp-style remotes to "host/owner/name", lowercased,
// without ".git", credentials, port, query or fragment.
func NormalizeRepoURL(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", ErrInvalidRepoURL
	}
	var host, path string
	if strings.Contains(s, "://") {
		u, err := url.Parse(s)
		if err != nil || u.Hostname() == "" {
			return "", ErrInvalidRepoURL
		}
		host, path = u.Hostname(), u.Path
	} else {
		hostPart, rest, ok := strings.Cut(s, ":")
		if !ok || hostPart == "" {
			return "", ErrInvalidRepoURL
		}
		if i := strings.LastIndex(hostPart, "@"); i >= 0 {
			hostPart = hostPart[i+1:]
		}
		host, path = hostPart, rest
	}
	path = strings.TrimSuffix(strings.Trim(path, "/"), ".git")
	segments := strings.Split(strings.Trim(path, "/"), "/")
	for _, seg := range segments {
		if seg == "" || seg == "." || seg == ".." {
			return "", ErrInvalidRepoURL
		}
	}
	if host == "" || strings.ContainsAny(host, "/@ ") {
		return "", ErrInvalidRepoURL
	}
	return strings.ToLower(host + "/" + strings.Join(segments, "/")), nil
}

// RepoName returns the last path segment of a normalized repo ("frontend").
func RepoName(repo string) string {
	return repo[strings.LastIndex(repo, "/")+1:]
}
```

- [ ] **Step 4: Run the tests**

```bash
CGO_ENABLED=0 go test ./internal/toolcall/ && golangci-lint run ./internal/toolcall/ && CGO_ENABLED=0 go test ./internal/archtest/
```

Expected: `ok` for toolcall, `0 issues.`, `ok` for archtest.

- [ ] **Step 5: Commit**

```bash
git add internal/toolcall
git commit -m "feat: add toolcall record with repo URL normalization"
```

---
## Task 4: `config` — load and validate `dwarpal.yaml` (shell)

**Files:**
- Create: `internal/config/config.go`, `internal/config/config_test.go`

Beyond the contract, this task adds `Defaults()` (used by tests and by `ingest` server tests) and `IsLoopbackHost`.

What validation enforces:
- Strict YAML: unknown keys are errors.
- TLS needs both files or neither.
- Without TLS, plain HTTP is allowed only on the literal hosts `127.0.0.1`, `::1` and `localhost` ([ADR 0012](../adr/0012-tls-and-ingest-token.md)).
- `public_url` must use https unless its host is loopback.
- Every learning threshold has a minimum.
- A disabled built-in deny entry must have a reason ([ADR 0009](../adr/0009-curated-deny-list.md)).

**Docker caveat (the rule stays as is):**
- Inside a container, `127.0.0.1` is the container's own loopback, which nothing outside the container can reach.
- So a containerized Dwarpal that accepts telemetry must use TLS with `listen: ":4318"`.
- `compose.yaml` (Task 15) and the operator guide (Plan 4) state this. Never relax `Validate` for containers.

- [ ] **Step 1: Add dependencies**

```bash
go get go.yaml.in/yaml/v3@v3.0.6 github.com/google/go-cmp@v0.7.0
```

- [ ] **Step 2: Write the failing test**

`internal/config/config_test.go`:

```go
package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
)

func writeConfig(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "dwarpal.yaml")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestLoadAppliesDefaults(t *testing.T) {
	path := writeConfig(t, "listen: 127.0.0.1:4318\ndata_dir: /var/lib/dwarpal\n")
	got, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	want := Defaults()
	want.Listen = "127.0.0.1:4318"
	want.DataDir = "/var/lib/dwarpal"
	if diff := cmp.Diff(want, got); diff != "" {
		t.Fatalf("Load mismatch (-want +got):\n%s", diff)
	}
}

func TestLoadFullFile(t *testing.T) {
	path := writeConfig(t, `
listen: ":8443"
public_url: https://dwarpal.acme.internal:8443
tls:
  cert_file: /etc/dwarpal/tls.crt
  key_file: /etc/dwarpal/tls.key
data_dir: /var/lib/dwarpal
retention_days: 60
learn:
  window_days: 14
  min_developers: 2
  min_calls: 5
  min_files_for_dir_glob: 4
  company_floor_min_repos: 2
deny_list:
  extra_file: /etc/dwarpal/deny.yaml
  disable:
    - rule: "Bash(git push --force *)"
      reason: "release bot force-pushes tags"
`)
	got, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	want := Config{
		Listen:        ":8443",
		PublicURL:     "https://dwarpal.acme.internal:8443",
		TLS:           TLS{CertFile: "/etc/dwarpal/tls.crt", KeyFile: "/etc/dwarpal/tls.key"},
		DataDir:       "/var/lib/dwarpal",
		RetentionDays: 60,
		Learn:         Learn{WindowDays: 14, MinDevelopers: 2, MinCalls: 5, MinFilesForDirGlob: 4, CompanyFloorMinRepos: 2},
		DenyList: DenyList{
			ExtraFile: "/etc/dwarpal/deny.yaml",
			Disable:   []DisabledBuiltin{{Rule: "Bash(git push --force *)", Reason: "release bot force-pushes tags"}},
		},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Fatalf("Load mismatch (-want +got):\n%s", diff)
	}
}

func TestLoadRejectsUnknownKeys(t *testing.T) {
	path := writeConfig(t, "listen: 127.0.0.1:4318\ndata_dir: /d\nretention: 5\n")
	if _, err := Load(path); err == nil || !strings.Contains(err.Error(), "retention") {
		t.Fatalf("Load err = %v, want unknown-key error naming retention", err)
	}
}

func TestLoadMissingFile(t *testing.T) {
	if _, err := Load(filepath.Join(t.TempDir(), "absent.yaml")); err == nil {
		t.Fatal("Load of missing file: want error")
	}
}

func TestValidate(t *testing.T) {
	valid := func() Config {
		c := Defaults()
		c.Listen = "127.0.0.1:4318"
		c.DataDir = "/d"
		return c
	}
	tests := []struct {
		name    string
		mutate  func(*Config)
		wantErr string // "" means valid
	}{
		{"loopback plain http", func(*Config) {}, ""},
		{"ipv6 loopback", func(c *Config) { c.Listen = "[::1]:4318" }, ""},
		{"localhost", func(c *Config) { c.Listen = "localhost:4318" }, ""},
		{"tls on all interfaces", func(c *Config) {
			c.Listen = ":4318"
			c.TLS = TLS{CertFile: "c", KeyFile: "k"}
		}, ""},
		{"plain http on all interfaces", func(c *Config) { c.Listen = ":4318" }, "plain HTTP is allowed only on"},
		{"plain http on lan ip", func(c *Config) { c.Listen = "10.0.0.5:4318" }, "plain HTTP is allowed only on"},
		{"cert without key", func(c *Config) { c.TLS.CertFile = "c" }, "must be set together"},
		{"bad listen", func(c *Config) { c.Listen = "4318" }, "listen"},
		{"missing data dir", func(c *Config) { c.DataDir = "" }, "data_dir is required"},
		{"zero retention", func(c *Config) { c.RetentionDays = 0 }, "retention_days"},
		{"min developers zero", func(c *Config) { c.Learn.MinDevelopers = 0 }, "learn.min_developers"},
		{"dir glob one", func(c *Config) { c.Learn.MinFilesForDirGlob = 1 }, "learn.min_files_for_dir_glob"},
		{"floor one repo", func(c *Config) { c.Learn.CompanyFloorMinRepos = 1 }, "learn.company_floor_min_repos"},
		{"disable without reason", func(c *Config) {
			c.DenyList.Disable = []DisabledBuiltin{{Rule: "Bash(sudo *)"}}
		}, "reason is required"},
		{"https public url", func(c *Config) { c.PublicURL = "https://dwarpal.acme.internal" }, ""},
		{"http loopback public url", func(c *Config) { c.PublicURL = "http://127.0.0.1:4318" }, ""},
		{"http public url", func(c *Config) { c.PublicURL = "http://dwarpal.acme.internal" }, "must use https"},
		{"relative public url", func(c *Config) { c.PublicURL = "dwarpal.acme.internal" }, "not an absolute URL"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := valid()
			tt.mutate(&c)
			err := c.Validate()
			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("Validate: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("Validate err = %v, want containing %q", err, tt.wantErr)
			}
		})
	}
}
```

- [ ] **Step 3: Run the test and watch it fail**

```bash
CGO_ENABLED=0 go test ./internal/config/
```

Expected: build failure: `undefined: Load`, `undefined: Defaults`.

- [ ] **Step 4: Implement**

`internal/config/config.go`:

```go
// Package config loads and validates dwarpal.yaml.
package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"strings"

	"go.yaml.in/yaml/v3"
)

// Config is the operator configuration in dwarpal.yaml.
type Config struct {
	Listen        string   `yaml:"listen"`         // default ":4318"
	PublicURL     string   `yaml:"public_url"`     // https URL laptops send to; required by export
	TLS           TLS      `yaml:"tls"`            // both files or neither
	DataDir       string   `yaml:"data_dir"`       // required
	RetentionDays int      `yaml:"retention_days"` // default 90, min 1
	Learn         Learn    `yaml:"learn"`
	DenyList      DenyList `yaml:"deny_list"`
}

// TLS holds the server certificate and key paths.
type TLS struct {
	CertFile string `yaml:"cert_file"`
	KeyFile  string `yaml:"key_file"`
}

// Learn holds the learning thresholds.
type Learn struct {
	WindowDays           int `yaml:"window_days"`             // default 30
	MinDevelopers        int `yaml:"min_developers"`          // default 3, min 1
	MinCalls             int `yaml:"min_calls"`               // default 10, min 1
	MinFilesForDirGlob   int `yaml:"min_files_for_dir_glob"`  // default 5, min 2
	CompanyFloorMinRepos int `yaml:"company_floor_min_repos"` // default 3, min 2
}

// DenyList extends or trims the built-in deny list.
type DenyList struct {
	ExtraFile string            `yaml:"extra_file"`
	Disable   []DisabledBuiltin `yaml:"disable"`
}

// DisabledBuiltin turns off one built-in deny entry, with a mandatory reason.
type DisabledBuiltin struct {
	Rule   string `yaml:"rule"`
	Reason string `yaml:"reason"`
}

// Defaults returns a Config with every default applied and no required fields set.
func Defaults() Config {
	return Config{
		Listen:        ":4318",
		RetentionDays: 90,
		Learn: Learn{
			WindowDays:           30,
			MinDevelopers:        3,
			MinCalls:             10,
			MinFilesForDirGlob:   5,
			CompanyFloorMinRepos: 3,
		},
	}
}

// Load reads YAML from path (unknown keys are errors), applies defaults and validates.
func Load(path string) (Config, error) {
	raw, err := os.ReadFile(path) //nolint:gosec // G304: the operator chooses the config path
	if err != nil {
		return Config{}, fmt.Errorf("load config: %w", err)
	}
	cfg := Defaults()
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	dec.KnownFields(true)
	if err := dec.Decode(&cfg); err != nil && !errors.Is(err, io.EOF) {
		return Config{}, fmt.Errorf("load config %s: %w", path, err)
	}
	if err := cfg.Validate(); err != nil {
		return Config{}, fmt.Errorf("load config %s: %w", path, err)
	}
	return cfg, nil
}

// Validate checks required fields, minimums and the TLS/loopback rule.
func (c Config) Validate() error {
	var errs []error
	if c.DataDir == "" {
		errs = append(errs, errors.New("data_dir is required"))
	}
	if c.RetentionDays < 1 {
		errs = append(errs, errors.New("retention_days must be at least 1"))
	}
	errs = append(errs, c.Learn.validate()...)
	errs = append(errs, c.DenyList.validate()...)
	errs = append(errs, c.validateTransport()...)
	return errors.Join(errs...)
}

func (l Learn) validate() []error {
	var errs []error
	minimums := []struct {
		name  string
		value int
		min   int
	}{
		{"learn.window_days", l.WindowDays, 1},
		{"learn.min_developers", l.MinDevelopers, 1},
		{"learn.min_calls", l.MinCalls, 1},
		{"learn.min_files_for_dir_glob", l.MinFilesForDirGlob, 2},
		{"learn.company_floor_min_repos", l.CompanyFloorMinRepos, 2},
	}
	for _, m := range minimums {
		if m.value < m.min {
			errs = append(errs, fmt.Errorf("%s must be at least %d", m.name, m.min))
		}
	}
	return errs
}

func (d DenyList) validate() []error {
	var errs []error
	for i, item := range d.Disable {
		if strings.TrimSpace(item.Rule) == "" {
			errs = append(errs, fmt.Errorf("deny_list.disable[%d].rule is required", i))
		}
		if strings.TrimSpace(item.Reason) == "" {
			errs = append(errs, fmt.Errorf("deny_list.disable[%d].reason is required", i))
		}
	}
	return errs
}

func (c Config) validateTransport() []error {
	var errs []error
	hasCert, hasKey := c.TLS.CertFile != "", c.TLS.KeyFile != ""
	if hasCert != hasKey {
		errs = append(errs, errors.New("tls.cert_file and tls.key_file must be set together"))
	}
	host, _, err := net.SplitHostPort(c.Listen)
	if err != nil {
		errs = append(errs, fmt.Errorf("listen %q: %w", c.Listen, err))
	} else if !hasCert && !hasKey && !IsLoopbackHost(host) {
		errs = append(errs, fmt.Errorf("listen %q: plain HTTP is allowed only on 127.0.0.1, ::1 or localhost; set tls.cert_file and tls.key_file", c.Listen))
	}
	if c.PublicURL != "" {
		u, err := url.Parse(c.PublicURL)
		switch {
		case err != nil || u.Host == "":
			errs = append(errs, fmt.Errorf("public_url %q is not an absolute URL", c.PublicURL))
		case u.Scheme == "https":
		case u.Scheme == "http" && IsLoopbackHost(u.Hostname()):
		default:
			errs = append(errs, fmt.Errorf("public_url %q must use https unless the host is loopback", c.PublicURL))
		}
	}
	return errs
}

// IsLoopbackHost reports whether host is one of the literal loopback names.
func IsLoopbackHost(host string) bool {
	switch host {
	case "127.0.0.1", "::1", "localhost":
		return true
	default:
		return false
	}
}
```

- [ ] **Step 5: Run the tests**

```bash
go mod tidy && CGO_ENABLED=0 go test ./internal/config/ ./internal/archtest/ && golangci-lint run ./internal/config/
```

Expected: `ok` for both packages, `0 issues.`

- [ ] **Step 6: Commit**

```bash
git add go.mod go.sum internal/config
git commit -m "feat: add strict config loading with TLS and loopback validation"
```

---
## Task 5: `store` — open, permissions, WAL and migrations (shell)

**Files:**
- Create: `internal/store/store.go`, `internal/store/store_test.go`, `internal/store/migrations/events/00001_tool_calls.sql`, `internal/store/migrations/state/00001_secrets.sql`

How `Open` works:
- The DSN sets `busy_timeout(5000)`, `journal_mode(WAL)`, `foreign_keys(1)` and `_txlock=immediate`, so every `BeginTx` is `BEGIN IMMEDIATE` ([ADR 0005](../adr/0005-sqlite-pure-go.md)).
- Files are created with mode 0600 before SQLite opens them. SQLite gives the `-wal` and `-shm` files the database file's mode.
- On Windows the mode check is skipped, because Windows has no POSIX mode bits.
- SQLite `BUSY` and `LOCKED` errors map to `ErrBusy`.
- `Ping(ctx) error` pings both databases and never writes; `/healthz` uses it (Docker contract).

- [ ] **Step 1: Add dependencies**

```bash
go get modernc.org/sqlite@v1.64.0 github.com/pressly/goose/v3@v3.30.2
```

- [ ] **Step 2: Write the migrations**

`internal/store/migrations/events/00001_tool_calls.sql`:

```sql
-- +goose Up
CREATE TABLE tool_calls (
    tool_use_id     TEXT    NOT NULL PRIMARY KEY,
    occurred_at     INTEGER NOT NULL DEFAULT 0, -- unix nanoseconds, UTC; 0 = unknown
    user_key        TEXT    NOT NULL DEFAULT '',
    session_id      TEXT    NOT NULL DEFAULT '',
    repo            TEXT    NOT NULL DEFAULT '',
    tool_name       TEXT    NOT NULL DEFAULT '',
    command         TEXT    NOT NULL DEFAULT '',
    file_path       TEXT    NOT NULL DEFAULT '',
    repo_path       TEXT    NOT NULL DEFAULT '',
    url_domain      TEXT    NOT NULL DEFAULT '',
    decision        TEXT    NOT NULL DEFAULT '',
    decision_source TEXT    NOT NULL DEFAULT '',
    permission_mode TEXT    NOT NULL DEFAULT ''
) STRICT;

CREATE INDEX tool_calls_by_time ON tool_calls (occurred_at, tool_use_id);

-- +goose Down
DROP TABLE tool_calls;
```

`internal/store/migrations/state/00001_secrets.sql`:

```sql
-- +goose Up
CREATE TABLE secrets (
    name  TEXT NOT NULL PRIMARY KEY,
    value BLOB NOT NULL
) STRICT;

-- +goose Down
DROP TABLE secrets;
```

- [ ] **Step 3: Write the failing test**

`internal/store/store_test.go`:

```go
package store

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func openTestStore(t *testing.T) (*Store, string) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "data")
	st, err := Open(context.Background(), dir)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() {
		if err := st.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	})
	return st, dir
}

func TestOpenCreatesPrivateFiles(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX modes only")
	}
	_, dir := openTestStore(t)
	for path, want := range map[string]os.FileMode{
		dir:                            0o700,
		filepath.Join(dir, eventsFile): 0o600,
		filepath.Join(dir, stateFile):  0o600,
	} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatalf("stat %s: %v", path, err)
		}
		if got := info.Mode().Perm(); got != want {
			t.Errorf("%s mode = %04o, want %04o", filepath.Base(path), got, want)
		}
	}
}

func TestOpenIsIdempotent(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	for i := range 2 {
		st, err := Open(context.Background(), dir)
		if err != nil {
			t.Fatalf("Open #%d: %v", i+1, err)
		}
		if err := st.Close(); err != nil {
			t.Fatalf("Close #%d: %v", i+1, err)
		}
	}
}

func TestOpenUsesWAL(t *testing.T) {
	st, _ := openTestStore(t)
	var mode string
	if err := st.events.QueryRow(`PRAGMA journal_mode`).Scan(&mode); err != nil {
		t.Fatal(err)
	}
	if mode != "wal" {
		t.Fatalf("journal_mode = %q, want wal", mode)
	}
	var timeout int
	if err := st.state.QueryRow(`PRAGMA busy_timeout`).Scan(&timeout); err != nil {
		t.Fatal(err)
	}
	if timeout != 5000 {
		t.Fatalf("busy_timeout = %d, want 5000", timeout)
	}
}

func TestOpenRefusesInsecurePermissions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX modes only")
	}
	t.Run("dir", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "data")
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if _, err := Open(context.Background(), dir); !errors.Is(err, ErrInsecurePermissions) {
			t.Fatalf("Open err = %v, want ErrInsecurePermissions", err)
		}
	})
	t.Run("file", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "data")
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, eventsFile)
		if err := os.WriteFile(path, nil, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(path, 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := Open(context.Background(), dir); !errors.Is(err, ErrInsecurePermissions) {
			t.Fatalf("Open err = %v, want ErrInsecurePermissions", err)
		}
	})
}

func TestPing(t *testing.T) {
	st, _ := openTestStore(t)
	if err := st.Ping(context.Background()); err != nil {
		t.Fatalf("Ping on open store: %v", err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	if err := st.Ping(context.Background()); err == nil {
		t.Fatal("Ping on closed store: want error, got nil")
	}
}
```

- [ ] **Step 4: Run the test and watch it fail**

```bash
CGO_ENABLED=0 go test ./internal/store/
```

Expected: build failure: `undefined: Open`, `undefined: eventsFile`.

- [ ] **Step 5: Implement**

`internal/store/store.go`:

```go
// Package store persists tool calls (events.db) and server state (state.db) in SQLite.
package store

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"runtime"

	"github.com/pressly/goose/v3"
	"modernc.org/sqlite"
)

// Sentinel errors.
var (
	ErrBusy                = errors.New("store busy")
	ErrNotFound            = errors.New("not found")
	ErrInsecurePermissions = errors.New("insecure file permissions")
)

//go:embed migrations/events/*.sql migrations/state/*.sql
var migrations embed.FS

const (
	eventsFile = "events.db"
	stateFile  = "state.db"
	dirMode    = 0o700
	fileMode   = 0o600
)

// SQLite primary result codes for lock contention.
const (
	sqliteBusy   = 5
	sqliteLocked = 6
)

// Store holds the two SQLite databases.
type Store struct {
	events *sql.DB
	state  *sql.DB
}

// Open creates dataDir (0700) and events.db/state.db (0600) if missing, refuses
// group/world-accessible files or dir, sets WAL, busy_timeout=5000 and foreign_keys,
// and runs the embedded goose migrations.
func Open(ctx context.Context, dataDir string) (*Store, error) {
	if err := ensureDir(dataDir); err != nil {
		return nil, fmt.Errorf("open store: %w", err)
	}
	events, err := openDB(ctx, filepath.Join(dataDir, eventsFile), "migrations/events")
	if err != nil {
		return nil, fmt.Errorf("open store: %w", err)
	}
	state, err := openDB(ctx, filepath.Join(dataDir, stateFile), "migrations/state")
	if err != nil {
		_ = events.Close()
		return nil, fmt.Errorf("open store: %w", err)
	}
	return &Store{events: events, state: state}, nil
}

// Close closes both databases.
func (s *Store) Close() error {
	return errors.Join(s.events.Close(), s.state.Close())
}

// Ping checks that both databases answer. Health checks use it; it never writes.
func (s *Store) Ping(ctx context.Context) error {
	if err := errors.Join(s.events.PingContext(ctx), s.state.PingContext(ctx)); err != nil {
		return fmt.Errorf("ping store: %w", mapErr(err))
	}
	return nil
}

func ensureDir(dir string) error {
	if err := os.MkdirAll(dir, dirMode); err != nil {
		return fmt.Errorf("create data dir: %w", err)
	}
	return checkPrivate(dir)
}

func ensureFile(path string) error {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, fileMode) //nolint:gosec // G304: path is data_dir plus a fixed file name
	if err != nil {
		return fmt.Errorf("create %s: %w", filepath.Base(path), err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("create %s: %w", filepath.Base(path), err)
	}
	return checkPrivate(path)
}

// checkPrivate refuses paths readable or writable by group or others.
// Windows has no POSIX mode bits; there the ACLs of the data dir apply.
func checkPrivate(path string) error {
	if runtime.GOOS == "windows" {
		return nil
	}
	info, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("stat %s: %w", path, err)
	}
	if info.Mode().Perm()&0o077 != 0 {
		return fmt.Errorf("%w: %s has mode %04o; run chmod %s %s", ErrInsecurePermissions,
			path, info.Mode().Perm(), modeHint(info), path)
	}
	return nil
}

func modeHint(info fs.FileInfo) string {
	if info.IsDir() {
		return "700"
	}
	return "600"
}

func openDB(ctx context.Context, path, migrationDir string) (*sql.DB, error) {
	if err := ensureFile(path); err != nil {
		return nil, err
	}
	q := url.Values{}
	q.Add("_pragma", "busy_timeout(5000)")
	q.Add("_pragma", "journal_mode(WAL)")
	q.Add("_pragma", "foreign_keys(1)")
	q.Set("_txlock", "immediate")
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path)+"?"+q.Encode())
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", filepath.Base(path), err)
	}
	if err := migrate(ctx, db, migrationDir); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("migrate %s: %w", filepath.Base(path), err)
	}
	return db, nil
}

func migrate(ctx context.Context, db *sql.DB, dir string) error {
	sub, err := fs.Sub(migrations, dir)
	if err != nil {
		return err
	}
	provider, err := goose.NewProvider(goose.DialectSQLite3, db, sub, goose.WithDisableGlobalRegistry(true))
	if err != nil {
		return err
	}
	_, err = provider.Up(ctx)
	return mapErr(err)
}

// mapErr turns SQLite lock contention into ErrBusy and leaves other errors unchanged.
func mapErr(err error) error {
	var sqlErr *sqlite.Error
	if errors.As(err, &sqlErr) {
		switch sqlErr.Code() & 0xff {
		case sqliteBusy, sqliteLocked:
			return fmt.Errorf("%w: %w", ErrBusy, err)
		}
	}
	return err
}
```

- [ ] **Step 6: Run the tests**

```bash
go mod tidy && CGO_ENABLED=0 go test ./internal/store/ ./internal/archtest/ && golangci-lint run ./internal/store/
```

Expected: `ok` for both packages, `0 issues.`

- [ ] **Step 7: Commit**

```bash
git add go.mod go.sum internal/store
git commit -m "feat: add SQLite store with private files, WAL and embedded migrations"
```

---
## Task 6: `store` — tool calls (shell)

**Files:**
- Create: `internal/store/calls.go`, `internal/store/calls_test.go`

Merge rule: a `tool_decision` half and a `tool_result` half share `tool_use_id`.
- A non-empty field overwrites the stored value; an empty field keeps it (contract).
- `occurred_at` is the exception: it keeps the earliest non-zero time, so a call is dated by its decision even when the result arrives first.
- Times are stored as Unix nanoseconds; 0 means unknown.

- [ ] **Step 1: Write the failing test**

`internal/store/calls_test.go`:

```go
package store

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/PramodTKodag/dwarpal/internal/toolcall"
)

var t0 = time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)

func collect(t *testing.T, st *Store, since time.Time) []toolcall.Call {
	t.Helper()
	var got []toolcall.Call
	for c, err := range st.CallsSince(context.Background(), since) {
		if err != nil {
			t.Fatalf("CallsSince: %v", err)
		}
		got = append(got, c)
	}
	return got
}

func TestUpsertCallsMergesHalves(t *testing.T) {
	st, _ := openTestStore(t)
	ctx := context.Background()
	decision := toolcall.Call{
		ToolUseID:      "toolu_1",
		OccurredAt:     t0,
		UserKey:        "ab12",
		SessionID:      "s1",
		Repo:           "github.com/acme/frontend",
		ToolName:       "Bash",
		Command:        "npm test",
		Decision:       toolcall.DecisionAccept,
		DecisionSource: toolcall.SourceUserTemporary,
		PermissionMode: "default",
	}
	result := toolcall.Call{
		ToolUseID:      "toolu_1",
		OccurredAt:     t0.Add(2 * time.Second),
		ToolName:       "Bash",
		Command:        "npm test",
		Decision:       toolcall.DecisionAccept,
		DecisionSource: toolcall.SourceUserTemporary,
	}
	if err := st.UpsertCalls(ctx, []toolcall.Call{decision}); err != nil {
		t.Fatal(err)
	}
	if err := st.UpsertCalls(ctx, []toolcall.Call{result}); err != nil {
		t.Fatal(err)
	}
	got := collect(t, st, time.Time{})
	if diff := cmp.Diff([]toolcall.Call{decision}, got); diff != "" {
		t.Fatalf("merged call mismatch (-want +got):\n%s", diff)
	}
}

func TestUpsertCallsResultFirstThenDecision(t *testing.T) {
	st, _ := openTestStore(t)
	ctx := context.Background()
	result := toolcall.Call{ToolUseID: "toolu_2", OccurredAt: t0.Add(time.Second), ToolName: "Read",
		FilePath: "/home/riya/src/frontend/src/app.ts", RepoPath: "src/app.ts"}
	decision := toolcall.Call{ToolUseID: "toolu_2", OccurredAt: t0, ToolName: "Read",
		Decision: toolcall.DecisionAccept, DecisionSource: toolcall.SourceConfig}
	if err := st.UpsertCalls(ctx, []toolcall.Call{result}); err != nil {
		t.Fatal(err)
	}
	if err := st.UpsertCalls(ctx, []toolcall.Call{decision}); err != nil {
		t.Fatal(err)
	}
	want := []toolcall.Call{{ToolUseID: "toolu_2", OccurredAt: t0, ToolName: "Read",
		FilePath: "/home/riya/src/frontend/src/app.ts", RepoPath: "src/app.ts",
		Decision: toolcall.DecisionAccept, DecisionSource: toolcall.SourceConfig}}
	if diff := cmp.Diff(want, collect(t, st, time.Time{})); diff != "" {
		t.Fatalf("merged call mismatch (-want +got):\n%s", diff)
	}
}

func TestCallsSinceOrdersAndFilters(t *testing.T) {
	st, _ := openTestStore(t)
	calls := []toolcall.Call{
		{ToolUseID: "c", OccurredAt: t0.Add(time.Hour), ToolName: "Bash"},
		{ToolUseID: "b", OccurredAt: t0, ToolName: "Bash"},
		{ToolUseID: "a", OccurredAt: t0, ToolName: "Bash"},
		{ToolUseID: "old", OccurredAt: t0.Add(-time.Hour), ToolName: "Bash"},
	}
	if err := st.UpsertCalls(context.Background(), calls); err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, c := range collect(t, st, t0) {
		ids = append(ids, c.ToolUseID)
	}
	if diff := cmp.Diff([]string{"a", "b", "c"}, ids); diff != "" {
		t.Fatalf("order mismatch (-want +got):\n%s", diff)
	}
}

func TestCallsSinceStopsEarly(t *testing.T) {
	st, _ := openTestStore(t)
	var calls []toolcall.Call
	for i := range 5 {
		calls = append(calls, toolcall.Call{ToolUseID: fmt.Sprintf("t%d", i), OccurredAt: t0})
	}
	if err := st.UpsertCalls(context.Background(), calls); err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, err := range st.CallsSince(context.Background(), t0) {
		if err != nil {
			t.Fatal(err)
		}
		n++
		if n == 2 {
			break
		}
	}
	if n != 2 {
		t.Fatalf("iterated %d, want 2", n)
	}
}

func TestDeleteCallsBefore(t *testing.T) {
	st, _ := openTestStore(t)
	calls := []toolcall.Call{
		{ToolUseID: "old1", OccurredAt: t0.Add(-48 * time.Hour)},
		{ToolUseID: "old2", OccurredAt: t0.Add(-time.Nanosecond)},
		{ToolUseID: "edge", OccurredAt: t0},
		{ToolUseID: "new", OccurredAt: t0.Add(time.Hour)},
	}
	if err := st.UpsertCalls(context.Background(), calls); err != nil {
		t.Fatal(err)
	}
	n, err := st.DeleteCallsBefore(context.Background(), t0)
	if err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Fatalf("deleted %d, want 2", n)
	}
	if got := len(collect(t, st, time.Time{})); got != 2 {
		t.Fatalf("remaining %d, want 2", got)
	}
}

func TestUpsertCallsEmptyIsNoop(t *testing.T) {
	st, _ := openTestStore(t)
	if err := st.UpsertCalls(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
}
```

- [ ] **Step 2: Run the test and watch it fail**

```bash
CGO_ENABLED=0 go test ./internal/store/
```

Expected: build failure: `st.UpsertCalls undefined`, `st.CallsSince undefined`.

- [ ] **Step 3: Implement**

`internal/store/calls.go`:

```go
package store

import (
	"context"
	"fmt"
	"iter"
	"time"

	"github.com/PramodTKodag/dwarpal/internal/toolcall"
)

// upsertCall merges a call into tool_calls. A non-empty value overwrites, an empty one keeps
// the stored value. occurred_at keeps the earliest known time, so the decision half (sent
// first) fixes when the call happened and a later result half cannot move it.
const upsertCall = `
INSERT INTO tool_calls (tool_use_id, occurred_at, user_key, session_id, repo, tool_name, command,
    file_path, repo_path, url_domain, decision, decision_source, permission_mode)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (tool_use_id) DO UPDATE SET
    occurred_at     = CASE WHEN tool_calls.occurred_at = 0 THEN excluded.occurred_at
                           WHEN excluded.occurred_at = 0 THEN tool_calls.occurred_at
                           ELSE min(tool_calls.occurred_at, excluded.occurred_at) END,
    user_key        = coalesce(nullif(excluded.user_key, ''), tool_calls.user_key),
    session_id      = coalesce(nullif(excluded.session_id, ''), tool_calls.session_id),
    repo            = coalesce(nullif(excluded.repo, ''), tool_calls.repo),
    tool_name       = coalesce(nullif(excluded.tool_name, ''), tool_calls.tool_name),
    command         = coalesce(nullif(excluded.command, ''), tool_calls.command),
    file_path       = coalesce(nullif(excluded.file_path, ''), tool_calls.file_path),
    repo_path       = coalesce(nullif(excluded.repo_path, ''), tool_calls.repo_path),
    url_domain      = coalesce(nullif(excluded.url_domain, ''), tool_calls.url_domain),
    decision        = coalesce(nullif(excluded.decision, ''), tool_calls.decision),
    decision_source = coalesce(nullif(excluded.decision_source, ''), tool_calls.decision_source),
    permission_mode = coalesce(nullif(excluded.permission_mode, ''), tool_calls.permission_mode)`

const selectCallsSince = `
SELECT tool_use_id, occurred_at, user_key, session_id, repo, tool_name, command, file_path,
    repo_path, url_domain, decision, decision_source, permission_mode
FROM tool_calls
WHERE occurred_at >= ?
ORDER BY occurred_at, tool_use_id`

// UpsertCalls merges calls in one BEGIN IMMEDIATE transaction.
func (s *Store) UpsertCalls(ctx context.Context, calls []toolcall.Call) error {
	if len(calls) == 0 {
		return nil
	}
	tx, err := s.events.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("upsert calls: %w", mapErr(err))
	}
	defer func() { _ = tx.Rollback() }()
	stmt, err := tx.PrepareContext(ctx, upsertCall)
	if err != nil {
		return fmt.Errorf("upsert calls: %w", mapErr(err))
	}
	defer func() { _ = stmt.Close() }()
	for _, c := range calls {
		if _, err := stmt.ExecContext(ctx, c.ToolUseID, toNanos(c.OccurredAt), c.UserKey, c.SessionID,
			c.Repo, c.ToolName, c.Command, c.FilePath, c.RepoPath, c.URLDomain,
			string(c.Decision), string(c.DecisionSource), c.PermissionMode); err != nil {
			return fmt.Errorf("upsert calls: %w", mapErr(err))
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("upsert calls: %w", mapErr(err))
	}
	return nil
}

// CallsSince yields calls with occurred_at >= since, ordered by occurred_at then tool_use_id.
// On error it yields one (zero Call, err) pair and stops.
func (s *Store) CallsSince(ctx context.Context, since time.Time) iter.Seq2[toolcall.Call, error] {
	return func(yield func(toolcall.Call, error) bool) {
		rows, err := s.events.QueryContext(ctx, selectCallsSince, toNanos(since))
		if err != nil {
			yield(toolcall.Call{}, fmt.Errorf("calls since: %w", mapErr(err)))
			return
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var (
				c                        toolcall.Call
				nanos                    int64
				decision, decisionSource string
			)
			if err := rows.Scan(&c.ToolUseID, &nanos, &c.UserKey, &c.SessionID, &c.Repo, &c.ToolName,
				&c.Command, &c.FilePath, &c.RepoPath, &c.URLDomain, &decision, &decisionSource,
				&c.PermissionMode); err != nil {
				yield(toolcall.Call{}, fmt.Errorf("calls since: %w", err))
				return
			}
			c.OccurredAt = fromNanos(nanos)
			c.Decision = toolcall.Decision(decision)
			c.DecisionSource = toolcall.DecisionSource(decisionSource)
			if !yield(c, nil) {
				return
			}
		}
		if err := rows.Err(); err != nil {
			yield(toolcall.Call{}, fmt.Errorf("calls since: %w", mapErr(err)))
		}
	}
}

// DeleteCallsBefore deletes calls with occurred_at < cutoff and returns how many were removed.
func (s *Store) DeleteCallsBefore(ctx context.Context, cutoff time.Time) (int64, error) {
	res, err := s.events.ExecContext(ctx, `DELETE FROM tool_calls WHERE occurred_at < ?`, toNanos(cutoff))
	if err != nil {
		return 0, fmt.Errorf("delete calls: %w", mapErr(err))
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("delete calls: %w", err)
	}
	return n, nil
}

func toNanos(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.UnixNano()
}

func fromNanos(n int64) time.Time {
	if n == 0 {
		return time.Time{}
	}
	return time.Unix(0, n).UTC()
}
```

- [ ] **Step 4: Run the tests**

```bash
CGO_ENABLED=0 go test ./internal/store/ && golangci-lint run ./internal/store/
```

Expected: `ok`, `0 issues.`

- [ ] **Step 5: Commit**

```bash
git add internal/store
git commit -m "feat: store tool calls with half-event merge and history iterator"
```

---
## Task 7: `store` — HMAC key and ingest token hash (shell)

**Files:**
- Create: `internal/store/state.go`, `internal/store/state_test.go`

How it works:
- `HMACKey` generates 32 random bytes and inserts them with `ON CONFLICT DO NOTHING`, then reads the stored key back. Concurrent first calls therefore agree on one key.
- The token is stored only as its SHA-256 ([ADR 0012](../adr/0012-tls-and-ingest-token.md)).

- [ ] **Step 1: Write the failing test**

`internal/store/state_test.go`:

```go
package store

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"path/filepath"
	"testing"
)

func TestHMACKeyIsStableAcrossReopen(t *testing.T) {
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "data")
	st, err := Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	first, err := st.HMACKey(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(first) != 32 {
		t.Fatalf("key length = %d, want 32", len(first))
	}
	again, err := st.HMACKey(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	st, err = Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	reopened, err := st.HMACKey(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(first, again) || !bytes.Equal(first, reopened) {
		t.Fatal("HMACKey changed between calls")
	}
}

func TestIngestTokenHash(t *testing.T) {
	st, _ := openTestStore(t)
	ctx := context.Background()
	if _, err := st.IngestTokenHash(ctx); !errors.Is(err, ErrNotFound) {
		t.Fatalf("IngestTokenHash before set err = %v, want ErrNotFound", err)
	}
	first := sha256.Sum256([]byte("dwp_first"))
	second := sha256.Sum256([]byte("dwp_second"))
	for _, want := range [][32]byte{first, second} {
		if err := st.SetIngestTokenHash(ctx, want); err != nil {
			t.Fatal(err)
		}
		got, err := st.IngestTokenHash(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Fatalf("IngestTokenHash = %x, want %x", got, want)
		}
	}
}
```

- [ ] **Step 2: Run the test and watch it fail**

```bash
CGO_ENABLED=0 go test ./internal/store/
```

Expected: build failure: `st.HMACKey undefined`, `st.IngestTokenHash undefined`.

- [ ] **Step 3: Implement**

`internal/store/state.go`:

```go
package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
)

const (
	secretHMACKey         = "hmac_key"
	secretIngestTokenHash = "ingest_token_hash"
	hmacKeyBytes          = 32
)

// HMACKey returns the 32-byte pseudonym key, generating it with crypto/rand on first use.
func (s *Store) HMACKey(ctx context.Context) ([]byte, error) {
	fresh := make([]byte, hmacKeyBytes)
	if _, err := rand.Read(fresh); err != nil {
		return nil, fmt.Errorf("hmac key: %w", err)
	}
	if _, err := s.state.ExecContext(ctx,
		`INSERT INTO secrets (name, value) VALUES (?, ?) ON CONFLICT (name) DO NOTHING`,
		secretHMACKey, fresh); err != nil {
		return nil, fmt.Errorf("hmac key: %w", mapErr(err))
	}
	key, err := s.secret(ctx, secretHMACKey)
	if err != nil {
		return nil, fmt.Errorf("hmac key: %w", err)
	}
	if len(key) != hmacKeyBytes {
		return nil, fmt.Errorf("hmac key: stored key has %d bytes, want %d", len(key), hmacKeyBytes)
	}
	return key, nil
}

// SetIngestTokenHash stores (or replaces) the SHA-256 of the ingest token.
func (s *Store) SetIngestTokenHash(ctx context.Context, hash [32]byte) error {
	if _, err := s.state.ExecContext(ctx,
		`INSERT INTO secrets (name, value) VALUES (?, ?) ON CONFLICT (name) DO UPDATE SET value = excluded.value`,
		secretIngestTokenHash, hash[:]); err != nil {
		return fmt.Errorf("set ingest token hash: %w", mapErr(err))
	}
	return nil
}

// IngestTokenHash returns the stored token hash, or ErrNotFound if no token was created.
func (s *Store) IngestTokenHash(ctx context.Context) ([32]byte, error) {
	var hash [32]byte
	value, err := s.secret(ctx, secretIngestTokenHash)
	if err != nil {
		return hash, fmt.Errorf("ingest token hash: %w", err)
	}
	if len(value) != len(hash) {
		return hash, fmt.Errorf("ingest token hash: stored hash has %d bytes, want %d", len(value), len(hash))
	}
	copy(hash[:], value)
	return hash, nil
}

func (s *Store) secret(ctx context.Context, name string) ([]byte, error) {
	var value []byte
	err := s.state.QueryRowContext(ctx, `SELECT value FROM secrets WHERE name = ?`, name).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, mapErr(err)
	}
	return value, nil
}
```

- [ ] **Step 4: Run the tests**

```bash
CGO_ENABLED=0 go test ./internal/store/ && golangci-lint run ./internal/store/
```

Expected: `ok`, `0 issues.`

- [ ] **Step 5: Commit**

```bash
git add internal/store
git commit -m "feat: store HMAC pseudonym key and ingest token hash"
```

---
## Task 8: `repopath` — repo-relative paths (core)

**Files:**
- Create: `internal/repopath/repopath.go`, `internal/repopath/repopath_test.go`

The repo root is the last path segment equal to the repo name, compared case-insensitively ([ADR 0015](../adr/0015-repo-path-resolution.md)). design.md section 10 limits `repopath` to the standard library, so it derives the repo name inline, exactly as `toolcall.RepoName` does.

- [ ] **Step 1: Write the failing test**

`internal/repopath/repopath_test.go`:

```go
package repopath

import "testing"

func TestResolve(t *testing.T) {
	const repo = "github.com/acme/frontend"
	tests := []struct {
		name   string
		repo   string
		path   string
		want   string
		wantOK bool
	}{
		{"mac home", repo, "/Users/riya/src/frontend/src/app.ts", "src/app.ts", true},
		{"linux home", repo, "/home/riya/work/frontend/package.json", "package.json", true},
		{"case insensitive", repo, "/Users/riya/src/Frontend/src/app.ts", "src/app.ts", true},
		{"last segment wins", repo, "/home/riya/frontend/packages/frontend/src/a.ts", "src/a.ts", true},
		{"windows separators", repo, `C:\Users\riya\src\frontend\src\app.ts`, "src/app.ts", true},
		{"double slashes and dot", repo, "/home/riya/frontend//./src/a.ts", "src/a.ts", true},
		{"no match", repo, "/home/riya/work/backend/main.go", "", false},
		{"repo root itself", repo, "/home/riya/frontend", "", false},
		{"repo root with slash", repo, "/home/riya/frontend/", "", false},
		{"escapes root", repo, "/home/riya/frontend/../secrets/a", "", false},
		{"empty repo", "", "/home/riya/frontend/a", "", false},
		{"empty path", repo, "", "", false},
		{"prefix of name is not a match", repo, "/home/riya/frontend-old/src/a.ts", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := Resolve(tt.repo, tt.path)
			if got != tt.want || ok != tt.wantOK {
				t.Fatalf("Resolve(%q, %q) = (%q, %v), want (%q, %v)", tt.repo, tt.path, got, ok, tt.want, tt.wantOK)
			}
		})
	}
}
```

- [ ] **Step 2: Run the test and watch it fail**

```bash
CGO_ENABLED=0 go test ./internal/repopath/
```

Expected: build failure: `undefined: Resolve`.

- [ ] **Step 3: Implement**

`internal/repopath/repopath.go`:

```go
// Package repopath turns an absolute file path from telemetry into a repo-relative path (ADR 0015).
package repopath

import "strings"

// Resolve returns absPath relative to the repo root: the prefix ending at the LAST path segment
// equal to the repo name (the last segment of repo, as toolcall.RepoName returns), compared
// case-insensitively. ok=false if repo is empty, no segment matches, or the result would be
// empty or escape the root. Accepts "/" and "\" separators and returns "/"-separated output.
func Resolve(repo, absPath string) (rel string, ok bool) {
	name := repo[strings.LastIndex(repo, "/")+1:]
	if name == "" || absPath == "" {
		return "", false
	}
	segments := strings.Split(strings.ReplaceAll(absPath, `\`, "/"), "/")
	root := -1
	for i, seg := range segments {
		if strings.EqualFold(seg, name) {
			root = i
		}
	}
	if root < 0 {
		return "", false
	}
	var kept []string
	for _, seg := range segments[root+1:] {
		switch seg {
		case "", ".":
			continue
		case "..":
			return "", false
		default:
			kept = append(kept, seg)
		}
	}
	if len(kept) == 0 {
		return "", false
	}
	return strings.Join(kept, "/"), true
}
```

- [ ] **Step 4: Run the tests**

```bash
CGO_ENABLED=0 go test ./internal/repopath/ ./internal/archtest/ && golangci-lint run ./internal/repopath/
```

Expected: `ok` for both, `0 issues.`

- [ ] **Step 5: Commit**

```bash
git add internal/repopath
git commit -m "feat: resolve repo-relative paths by repository name"
```

---
## Task 9: `redact` — keep-list, masking and pseudonyms (core)

**Files:**
- Create: `internal/redact/mask.go`, `internal/redact/mask_test.go`, `internal/redact/redact.go`, `internal/redact/redact_test.go`

The keep-list ([ADR 0007](../adr/0007-privacy-by-keep-list.md)):
- JSON payloads decode into structs that name only kept keys: `full_command`, `mcp_server_name`, `mcp_tool_name`, `file_path`, `path` and `url`. File contents are never decoded.
- For WebFetch, only the lowercased host is kept.
- Commands and paths pass through `MaskSecrets`.
- The user pseudonym is the HMAC-SHA256 of the first present value of `user.email`, `user.account_uuid` or `user.id`, lowercased and trimmed.
- MCP calls become `mcp__<server>__<tool>`, with `.` and spaces replaced by `_` in the server name. When either part is missing, `ToolName` stays empty.
- Masking uses `regexp`. That is allowed: the never-regex rule in ADR 0008 covers parsing shell structure for learning, not secret masking.

Masking behavior:
- `MaskSecrets` also masks email addresses, because ADR 0007 says Dwarpal never holds developer emails.
- It keeps scp-style git remotes (`git@host:...`).

- [ ] **Step 1: Write the failing tests**

`internal/redact/mask_test.go`:

```go
package redact

import (
	"strings"
	"testing"
)

func TestMaskSecrets(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{"plain command", "npm run test -- --watch", "npm run test -- --watch"},
		{"github token", "gh auth login --with-token ghp_abcdefghijklmnopqrstuvwxyz0123456789", "gh auth login --with-token ***"},
		{"fine grained pat", "echo github_pat_11ABCDEFG0123456789_abcdefghijklmnop", "echo ***"},
		{"anthropic key", "curl -H x-api-key:sk-ant-api03-abcdefghijklmnopqrstuv", "curl -H x-api-key:***"},
		{"aws key id", "aws configure set aws_access_key_id AKIAIOSFODNN7EXAMPLE", "aws configure set aws_access_key_id ***"},
		{"slack token", "post xoxb-1234567890-abcdefghij", "post ***"},
		{"dwarpal token", "export X=dwp_abcdefghijklmnopqrstuvwxyz0123456789ABCDEFG", "export X=***"},
		{"jwt", "curl -d eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0In0.c2lnbmF0dXJlLXZhbHVl", "curl -d ***"},
		{"env assignment", "DATABASE_PASSWORD=hunter2 ./run.sh", "DATABASE_PASSWORD=*** ./run.sh"},
		{"quoted env assignment", `API_KEY="a b c" make`, "API_KEY=*** make"},
		{"lowercase assignment", "export my_token=abc123", "export my_token=***"},
		{"password flag equals", "mysql --password=hunter2 -u root", "mysql --password=*** -u root"},
		{"token flag space", "deploy --token abc123def", "deploy --token ***"},
		{"bearer header", `curl -H "Authorization: Bearer abcdefgh12345678" https://api.acme.io`, `curl -H "Authorization: Bearer ***" https://api.acme.io`},
		{"url credentials", "git clone https://riya:s3cret@github.com/acme/x.git", "git clone https://***@github.com/acme/x.git"},
		{"email", "git commit --author 'Riya <riya@acme.io>'", "git commit --author 'Riya <***>'"},
		{"scp remote kept", "git clone git@github.com:acme/frontend.git", "git clone git@github.com:acme/frontend.git"},
		{"private key", "echo '-----BEGIN RSA PRIVATE KEY-----\nMIIabc\n-----END RSA PRIVATE KEY-----' > k", "echo '***' > k"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := MaskSecrets(tt.in); got != tt.want {
				t.Fatalf("MaskSecrets(%q)\n got %q\nwant %q", tt.in, got, tt.want)
			}
		})
	}
}

const canaryToken = "ghp_CANARY0123456789abcdefghijklmnopqrstu"

func FuzzMaskSecrets(f *testing.F) {
	f.Add("", "")
	f.Add("curl -H 'Authorization: Bearer ", "' https://x")
	f.Add("TOKEN=", " make")
	f.Add("ghp_", "_x")
	f.Fuzz(func(t *testing.T, prefix, suffix string) {
		out := MaskSecrets(prefix + canaryToken + suffix)
		if strings.Contains(out, canaryToken) {
			t.Fatalf("canary token survived: %q", out)
		}
		if again := MaskSecrets(out); again != out {
			t.Fatalf("MaskSecrets not idempotent:\n once  %q\n twice %q", out, again)
		}
	})
}
```

`internal/redact/redact_test.go`:

```go
package redact

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/PramodTKodag/dwarpal/internal/toolcall"
)

var testKey = bytes.Repeat([]byte{7}, 32)

func newRedactor(t testing.TB) *Redactor {
	t.Helper()
	r, err := New(testKey)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func pseudonym(v string) string {
	mac := hmac.New(sha256.New, testKey)
	mac.Write([]byte(v))
	return hex.EncodeToString(mac.Sum(nil))
}

var t0 = time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)

func TestNewRejectsShortKey(t *testing.T) {
	if _, err := New(make([]byte, 31)); !errors.Is(err, ErrShortKey) {
		t.Fatalf("New err = %v, want ErrShortKey", err)
	}
}

func TestRedact(t *testing.T) {
	base := map[string]string{
		"user.email":              "Riya@Acme.io",
		"session.id":              "sess-1",
		"vcs.repository.url.full": "git@github.com:Acme/frontend.git",
		"permission_mode":         "default",
		"tool_use_id":             "toolu_1",
	}
	with := func(extra map[string]string) map[string]string {
		m := map[string]string{}
		for k, v := range base {
			m[k] = v
		}
		for k, v := range extra {
			m[k] = v
		}
		return m
	}
	common := toolcall.Call{
		ToolUseID:      "toolu_1",
		OccurredAt:     t0,
		UserKey:        pseudonym("riya@acme.io"),
		SessionID:      "sess-1",
		Repo:           "github.com/acme/frontend",
		PermissionMode: "default",
	}
	expect := func(f func(*toolcall.Call)) toolcall.Call {
		c := common
		f(&c)
		return c
	}
	tests := []struct {
		name  string
		attrs map[string]string
		want  toolcall.Call
	}{
		{
			name: "bash decision with secret",
			attrs: with(map[string]string{
				"event.name": "tool_decision", "tool_name": "Bash", "decision": "accept", "source": "user_temporary",
				"tool_parameters": `{"bash_command":"npm","full_command":"NPM_TOKEN=abc123 npm publish"}`,
			}),
			want: expect(func(c *toolcall.Call) {
				c.ToolName, c.Command = "Bash", "NPM_TOKEN=*** npm publish"
				c.Decision, c.DecisionSource = toolcall.DecisionAccept, toolcall.SourceUserTemporary
			}),
		},
		{
			name: "prefixed event name",
			attrs: with(map[string]string{
				"event.name": "claude_code.tool_decision", "tool_name": "Bash", "decision": "reject", "source": "user_reject",
				"tool_parameters": `{"full_command":"rm -rf build"}`,
			}),
			want: expect(func(c *toolcall.Call) {
				c.ToolName, c.Command = "Bash", "rm -rf build"
				c.Decision, c.DecisionSource = toolcall.DecisionReject, toolcall.SourceUserReject
			}),
		},
		{
			name: "edit result drops file contents",
			attrs: with(map[string]string{
				"event.name": "tool_result", "tool_name": "Edit", "decision_type": "accept", "decision_source": "config",
				"tool_input": `{"file_path":"/Users/riya/src/frontend/src/app.ts","old_string":"const a = 1","new_string":"const a = 2"}`,
			}),
			want: expect(func(c *toolcall.Call) {
				c.ToolName, c.FilePath = "Edit", "/Users/riya/src/frontend/src/app.ts"
				c.Decision, c.DecisionSource = toolcall.DecisionAccept, toolcall.SourceConfig
			}),
		},
		{
			name: "grep keeps search path only",
			attrs: with(map[string]string{
				"event.name": "tool_result", "tool_name": "Grep",
				"tool_input": `{"path":"/Users/riya/src/frontend/src","pattern":"password"}`,
			}),
			want: expect(func(c *toolcall.Call) { c.ToolName, c.FilePath = "Grep", "/Users/riya/src/frontend/src" }),
		},
		{
			name: "webfetch keeps lowercase host only",
			attrs: with(map[string]string{
				"event.name": "tool_result", "tool_name": "WebFetch",
				"tool_input": `{"url":"https://Docs.Example.com/private/path?token=abc","prompt":"summarize"}`,
			}),
			want: expect(func(c *toolcall.Call) { c.ToolName, c.URLDomain = "WebFetch", "docs.example.com" }),
		},
		{
			name: "mcp name from parameters",
			attrs: with(map[string]string{
				"event.name": "tool_decision", "tool_name": "mcp_tool", "decision": "accept", "source": "config",
				"tool_parameters": `{"mcp_server_name":"acme.github server","mcp_tool_name":"create_pr"}`,
			}),
			want: expect(func(c *toolcall.Call) {
				c.ToolName = "mcp__acme_github_server__create_pr"
				c.Decision, c.DecisionSource = toolcall.DecisionAccept, toolcall.SourceConfig
			}),
		},
		{
			name:  "mcp without parameters leaves name unknown",
			attrs: with(map[string]string{"event.name": "tool_result", "tool_name": "mcp_tool"}),
			want:  common,
		},
		{
			name: "account uuid when email absent",
			attrs: map[string]string{
				"event.name": "tool_result", "tool_use_id": "toolu_1", "tool_name": "Read",
				"user.account_uuid": "acc-42", "user.id": "dev-1",
				"tool_input": `{"file_path":"/x"}`,
			},
			want: toolcall.Call{ToolUseID: "toolu_1", OccurredAt: t0, UserKey: pseudonym("acc-42"), ToolName: "Read", FilePath: "/x"},
		},
		{
			name: "malformed json keeps the call",
			attrs: with(map[string]string{
				"event.name": "tool_result", "tool_name": "Bash", "tool_parameters": `{"full_command":`,
			}),
			want: expect(func(c *toolcall.Call) { c.ToolName = "Bash" }),
		},
		{
			name: "invalid repo url is dropped",
			attrs: with(map[string]string{
				"event.name": "tool_result", "tool_name": "Bash", "vcs.repository.url.full": "not a url",
			}),
			want: expect(func(c *toolcall.Call) { c.ToolName, c.Repo = "Bash", "" }),
		},
	}
	r := newRedactor(t)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := r.Redact(Event{Time: t0.In(time.FixedZone("IST", 19800)), Attributes: tt.attrs})
			if !ok {
				t.Fatal("Redact ok = false, want true")
			}
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Fatalf("Redact mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestRedactSkips(t *testing.T) {
	r := newRedactor(t)
	for name, attrs := range map[string]map[string]string{
		"other event":    {"event.name": "api_request", "tool_use_id": "t"},
		"user prompt":    {"event.name": "claude_code.user_prompt", "tool_use_id": "t"},
		"no event name":  {"tool_use_id": "t"},
		"no tool use id": {"event.name": "tool_result"},
		"blank tool use": {"event.name": "tool_result", "tool_use_id": "  "},
	} {
		if _, ok := r.Redact(Event{Time: t0, Attributes: attrs}); ok {
			t.Errorf("%s: ok = true, want false", name)
		}
	}
}

const (
	canaryEmail   = "canary.dev@acme.example"
	canaryContent = "CANARY_FILE_CONTENT_7f3a"
)

func FuzzRedact(f *testing.F) {
	f.Add("tool_result", "Edit", `{"file_path":"/a/frontend/b"}`, `{"full_command":"ls"}`)
	f.Add("tool_decision", "Bash", `{}`, `{"full_command":"TOKEN=x make"}`)
	f.Add("tool_decision", "mcp_tool", `{}`, `{"mcp_server_name":"a.b","mcp_tool_name":"c"}`)
	f.Fuzz(func(t *testing.T, eventName, toolName, input, params string) {
		r := newRedactor(t)
		attrs := map[string]string{
			"event.name":      eventName,
			"tool_use_id":     "toolu_fuzz",
			"tool_name":       toolName,
			"tool_input":      input,
			"tool_parameters": params,
			"user.email":      canaryEmail,
			"old_string":      canaryContent,
			"new_string":      canaryContent,
			"content":         canaryContent,
		}
		call, ok := r.Redact(Event{Time: t0, Attributes: attrs})
		if !ok {
			return
		}
		if call.ToolUseID != "toolu_fuzz" {
			t.Fatalf("ToolUseID = %q", call.ToolUseID)
		}
		if len(call.UserKey) != 64 {
			t.Fatalf("UserKey = %q, want 64 hex chars", call.UserKey)
		}
		if MaskSecrets(call.Command) != call.Command {
			t.Fatalf("Command not masked: %q", call.Command)
		}
		fuzzed := eventName + toolName + input + params
		fields := strings.Join([]string{call.UserKey, call.SessionID, call.Repo, call.ToolName,
			call.Command, call.FilePath, call.URLDomain, call.PermissionMode}, "\x00")
		if strings.Contains(fields, canaryEmail) {
			t.Fatalf("email leaked: %q", fields)
		}
		if !strings.Contains(fuzzed, canaryContent) && strings.Contains(fields, canaryContent) {
			t.Fatalf("file content leaked: %q", fields)
		}
	})
}
```

- [ ] **Step 2: Run the tests and watch them fail**

```bash
CGO_ENABLED=0 go test ./internal/redact/
```

Expected: build failure: `undefined: MaskSecrets`, `undefined: New`, `undefined: Event`.

- [ ] **Step 3: Implement**

`internal/redact/mask.go`:

```go
package redact

import (
	"regexp"
	"strings"
)

const masked = "***"

// tokenPatterns match well-known credential formats anywhere in a string.
var tokenPatterns = []*regexp.Regexp{
	regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY-----[\s\S]*?(-----END [A-Z ]*PRIVATE KEY-----|$)`),
	regexp.MustCompile(`(?:ghp|gho|ghu|ghs|ghr)_[A-Za-z0-9]{20,}`),
	regexp.MustCompile(`github_pat_[A-Za-z0-9_]{20,}`),
	regexp.MustCompile(`glpat-[A-Za-z0-9_-]{20,}`),
	regexp.MustCompile(`sk-[A-Za-z0-9_-]{20,}`),
	regexp.MustCompile(`xox[abposr]-[A-Za-z0-9-]{10,}`),
	regexp.MustCompile(`(?:AKIA|ASIA)[0-9A-Z]{16}`),
	regexp.MustCompile(`AIza[0-9A-Za-z_-]{35}`),
	regexp.MustCompile(`dwp_[A-Za-z0-9_-]{20,}`),
	regexp.MustCompile(`eyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}`),
}

// secretAssignment matches NAME=value where NAME looks like a credential variable.
var secretAssignment = regexp.MustCompile(
	`(?i)([A-Za-z0-9_]*(?:TOKEN|SECRET|PASSWORD|PASSWD|API_?KEY|ACCESS_?KEY|PRIVATE_?KEY|CREDENTIALS?)[A-Za-z0-9_]*=)("[^"]*"|'[^']*'|[^\s"']+)`)

// secretFlag matches --password=value, --token value and similar flags.
var secretFlag = regexp.MustCompile(
	`(?i)(--?(?:password|passwd|token|secret|api-key|apikey|access-key|private-key)(?:=|\s+))("[^"]*"|'[^']*'|[^\s"']+)`)

// authHeader matches HTTP authorization values.
var authHeader = regexp.MustCompile(`(?i)((?:authorization:\s*)?(?:bearer|basic|token)\s+)([A-Za-z0-9._~+/=-]{8,})`)

// urlCredentials matches user:password@ inside URLs.
var urlCredentials = regexp.MustCompile(`(://)[^/\s:@]+:[^/\s@]+@`)

// email matches email addresses. scp-style git remotes ("git@host:...") are kept.
var email = regexp.MustCompile(`[A-Za-z0-9._%+-]+@[A-Za-z0-9-]+(?:\.[A-Za-z0-9-]+)*\.[A-Za-z]{2,}`)

// MaskSecrets replaces secret-looking substrings and email addresses with "***".
func MaskSecrets(s string) string {
	for _, p := range tokenPatterns {
		s = p.ReplaceAllString(s, masked)
	}
	s = secretAssignment.ReplaceAllString(s, "${1}"+masked)
	s = secretFlag.ReplaceAllString(s, "${1}"+masked)
	s = authHeader.ReplaceAllString(s, "${1}"+masked)
	s = urlCredentials.ReplaceAllString(s, "${1}"+masked+"@")
	return email.ReplaceAllStringFunc(s, func(m string) string {
		if strings.HasPrefix(m, "git@") {
			return m
		}
		return masked
	})
}
```

`internal/redact/redact.go`:

```go
// Package redact applies the privacy keep-list (ADR 0007) to decoded telemetry events.
// It is the only package that reads raw event attributes.
package redact

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/url"
	"strings"
	"time"

	"github.com/PramodTKodag/dwarpal/internal/toolcall"
)

// Event is one decoded OTLP log record with resource attributes merged under record attributes.
// All attribute values are rendered as strings.
type Event struct {
	Time       time.Time
	Attributes map[string]string
}

// Redactor pseudonymizes users with a server-held HMAC key.
type Redactor struct {
	key []byte
}

// ErrShortKey is returned by New for keys shorter than 32 bytes.
var ErrShortKey = errors.New("hmac key must be at least 32 bytes")

// New returns a Redactor using a copy of hmacKey.
func New(hmacKey []byte) (*Redactor, error) {
	if len(hmacKey) < 32 {
		return nil, ErrShortKey
	}
	return &Redactor{key: append([]byte(nil), hmacKey...)}, nil
}

const (
	eventToolDecision = "tool_decision"
	eventToolResult   = "tool_result"
	eventNamePrefix   = "claude_code."
	mcpToolName       = "mcp_tool"
)

// toolParameters is the keep-list for the tool_parameters JSON attribute.
type toolParameters struct {
	FullCommand   string `json:"full_command"`
	MCPServerName string `json:"mcp_server_name"`
	MCPToolName   string `json:"mcp_tool_name"`
}

// toolInput is the keep-list for the tool_input JSON attribute. File contents
// (old_string, new_string, content) are never decoded.
type toolInput struct {
	FilePath string `json:"file_path"`
	Path     string `json:"path"`
	URL      string `json:"url"`
}

// Redact keeps only keep-listed fields, drops file contents, masks secrets and pseudonymizes
// the user. ok=false for non-tool events or a missing tool_use_id. Does not resolve RepoPath.
func (r *Redactor) Redact(ev Event) (call toolcall.Call, ok bool) {
	attrs := ev.Attributes
	name := strings.TrimPrefix(attrs["event.name"], eventNamePrefix)
	if name != eventToolDecision && name != eventToolResult {
		return toolcall.Call{}, false
	}
	call.ToolUseID = strings.TrimSpace(attrs["tool_use_id"])
	if call.ToolUseID == "" {
		return toolcall.Call{}, false
	}
	if !ev.Time.IsZero() {
		call.OccurredAt = ev.Time.UTC()
	}
	call.UserKey = r.userKey(attrs)
	call.SessionID = attrs["session.id"]
	if repo, err := toolcall.NormalizeRepoURL(attrs["vcs.repository.url.full"]); err == nil {
		call.Repo = repo
	}
	call.PermissionMode = attrs["permission_mode"]
	if name == eventToolDecision {
		call.Decision = toolcall.ParseDecision(attrs["decision"])
		call.DecisionSource = toolcall.ParseDecisionSource(attrs["source"])
	} else {
		call.Decision = toolcall.ParseDecision(attrs["decision_type"])
		call.DecisionSource = toolcall.ParseDecisionSource(attrs["decision_source"])
	}
	applyToolFields(&call, attrs["tool_name"], attrs["tool_parameters"], attrs["tool_input"])
	return call, true
}

func (r *Redactor) userKey(attrs map[string]string) string {
	for _, k := range []string{"user.email", "user.account_uuid", "user.id"} {
		if v := strings.ToLower(strings.TrimSpace(attrs[k])); v != "" {
			mac := hmac.New(sha256.New, r.key)
			mac.Write([]byte(v))
			return hex.EncodeToString(mac.Sum(nil))
		}
	}
	return ""
}

func applyToolFields(call *toolcall.Call, toolName, rawParams, rawInput string) {
	var params toolParameters
	var input toolInput
	// Malformed JSON leaves the zero value: the call is kept without tool details.
	_ = json.Unmarshal([]byte(rawParams), &params)
	_ = json.Unmarshal([]byte(rawInput), &input)

	switch toolName {
	case mcpToolName:
		call.ToolName = mcpRuleName(params.MCPServerName, params.MCPToolName)
	case "Bash":
		call.ToolName = toolName
		call.Command = MaskSecrets(params.FullCommand)
	case "Read", "Edit", "Write", "NotebookEdit", "MultiEdit":
		call.ToolName = toolName
		call.FilePath = MaskSecrets(input.FilePath)
	case "Grep", "Glob":
		call.ToolName = toolName
		call.FilePath = MaskSecrets(input.Path)
	case "WebFetch":
		call.ToolName = toolName
		call.URLDomain = urlDomain(input.URL)
	default:
		call.ToolName = toolName
	}
}

// mcpRuleName builds "mcp__<server>__<tool>"; "" when either part is missing.
func mcpRuleName(server, tool string) string {
	if server == "" || tool == "" {
		return ""
	}
	server = strings.NewReplacer(".", "_", " ", "_").Replace(server)
	return "mcp__" + server + "__" + tool
}

func urlDomain(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return ""
	}
	return strings.ToLower(u.Hostname())
}
```

- [ ] **Step 4: Run the tests and a short fuzz pass**

```bash
CGO_ENABLED=0 go test ./internal/redact/ ./internal/archtest/
CGO_ENABLED=0 go test ./internal/redact/ -run '^$' -fuzz '^FuzzMaskSecrets$' -fuzztime 20s
CGO_ENABLED=0 go test ./internal/redact/ -run '^$' -fuzz '^FuzzRedact$' -fuzztime 20s
golangci-lint run ./internal/redact/
```

Expected: `ok` for both packages, each fuzz run ends in `PASS`, then `0 issues.` If a fuzz run fails, Go writes the input under `internal/redact/testdata/fuzz/`. Fix the code, keep that file as a regression seed and commit it.

- [ ] **Step 5: Commit**

```bash
git add internal/redact
git commit -m "feat: add redaction keep-list, secret masking and HMAC pseudonyms"
```

---
## Task 10: `ingest.Decode` — OTLP/HTTP logs (shell)

**Files:**
- Create: `testdata/traces/claude_code_tool_events.json`, `internal/ingest/decode.go`, `internal/ingest/decode_test.go`

**Decode target:**
- `Decode` unmarshals into `logspb.LogsData` from `go.opentelemetry.io/proto/otlp/logs/v1`.
- The OTLP spec keeps that message wire-compatible with `ExportLogsServiceRequest`: both are `repeated ResourceLogs resource_logs = 1`, and the JSON field is `resourceLogs`.
- The `collector/logs/v1` package would pull gRPC and grpc-gateway into the binary, so `depguard` bans it.

**Decoding rules:**
- Resource attributes merge under record attributes.
- Scalar values render as strings; arrays, maps and bytes are dropped.
- If a record has no `event.name` attribute, the record's `EventName` field supplies it.
- Time is the record time, else the observed time.
- The raw body and the decompressed body are each capped at `MaxBodyBytes`.
- Errors never carry payload bytes.

The fixture uses the attribute shapes verified on Claude Code 2.1.337. It includes one non-tool event and one record that sets only the `eventName` field.

- [ ] **Step 1: Add dependencies**

```bash
go get go.opentelemetry.io/proto/otlp@v1.11.1 google.golang.org/protobuf@v1.36.12
```

- [ ] **Step 2: Write the shared fixture**

`testdata/traces/claude_code_tool_events.json`:

```json
{
  "resourceLogs": [
    {
      "resource": {
        "attributes": [
          {"key": "service.name", "value": {"stringValue": "claude-code"}},
          {"key": "user.email", "value": {"stringValue": "riya@acme.example"}},
          {"key": "user.account_uuid", "value": {"stringValue": "acc-0001"}},
          {"key": "vcs.repository.url.full", "value": {"stringValue": "git@github.com:acme/frontend.git"}}
        ]
      },
      "scopeLogs": [
        {
          "scope": {"name": "com.anthropic.claude_code.events"},
          "logRecords": [
            {
              "timeUnixNano": "1796202000000000000",
              "attributes": [
                {"key": "event.name", "value": {"stringValue": "tool_decision"}},
                {"key": "session.id", "value": {"stringValue": "sess-1"}},
                {"key": "tool_use_id", "value": {"stringValue": "toolu_01"}},
                {"key": "tool_name", "value": {"stringValue": "Bash"}},
                {"key": "decision", "value": {"stringValue": "accept"}},
                {"key": "source", "value": {"stringValue": "user_temporary"}},
                {"key": "permission_mode", "value": {"stringValue": "default"}},
                {"key": "tool_parameters", "value": {"stringValue": "{\"bash_command\":\"npm\",\"full_command\":\"npm test\"}"}}
              ]
            },
            {
              "timeUnixNano": "1796202002000000000",
              "attributes": [
                {"key": "event.name", "value": {"stringValue": "tool_result"}},
                {"key": "session.id", "value": {"stringValue": "sess-1"}},
                {"key": "tool_use_id", "value": {"stringValue": "toolu_01"}},
                {"key": "tool_name", "value": {"stringValue": "Bash"}},
                {"key": "success", "value": {"boolValue": true}},
                {"key": "duration_ms", "value": {"intValue": "1834"}},
                {"key": "decision_type", "value": {"stringValue": "accept"}},
                {"key": "decision_source", "value": {"stringValue": "user_temporary"}},
                {"key": "tool_parameters", "value": {"stringValue": "{\"bash_command\":\"npm\",\"full_command\":\"npm test\"}"}}
              ]
            },
            {
              "timeUnixNano": "1796202005000000000",
              "attributes": [
                {"key": "event.name", "value": {"stringValue": "claude_code.tool_result"}},
                {"key": "session.id", "value": {"stringValue": "sess-1"}},
                {"key": "tool_use_id", "value": {"stringValue": "toolu_02"}},
                {"key": "tool_name", "value": {"stringValue": "Edit"}},
                {"key": "decision_type", "value": {"stringValue": "accept"}},
                {"key": "decision_source", "value": {"stringValue": "config"}},
                {"key": "tool_input", "value": {"stringValue": "{\"file_path\":\"/Users/riya/src/frontend/src/app.ts\",\"old_string\":\"const a = 1\",\"new_string\":\"const a = 2\"}"}}
              ]
            },
            {
              "timeUnixNano": "1796202006000000000",
              "attributes": [
                {"key": "event.name", "value": {"stringValue": "api_request"}},
                {"key": "model", "value": {"stringValue": "claude-sonnet"}}
              ]
            },
            {
              "observedTimeUnixNano": "1796202007000000000",
              "eventName": "claude_code.tool_decision",
              "attributes": [
                {"key": "session.id", "value": {"stringValue": "sess-1"}},
                {"key": "tool_use_id", "value": {"stringValue": "toolu_03"}},
                {"key": "tool_name", "value": {"stringValue": "Read"}},
                {"key": "decision", "value": {"stringValue": "reject"}},
                {"key": "source", "value": {"stringValue": "user_reject"}}
              ]
            }
          ]
        }
      ]
    }
  ]
}
```

- [ ] **Step 3: Write the failing test**

`internal/ingest/decode_test.go`:

```go
package ingest

import (
	"bytes"
	"compress/gzip"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	logspb "go.opentelemetry.io/proto/otlp/logs/v1"
	resourcepb "go.opentelemetry.io/proto/otlp/resource/v1"
	"google.golang.org/protobuf/proto"

	"github.com/PramodTKodag/dwarpal/internal/redact"
)

var fixturePath = filepath.Join("..", "..", "testdata", "traces", "claude_code_tool_events.json")

func readFixture(t testing.TB) []byte {
	t.Helper()
	b, err := os.ReadFile(fixturePath)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func str(k, v string) *commonpb.KeyValue {
	return &commonpb.KeyValue{Key: k, Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: v}}}
}

func protoPayload(t testing.TB) []byte {
	t.Helper()
	data := &logspb.LogsData{ResourceLogs: []*logspb.ResourceLogs{{
		Resource: &resourcepb.Resource{Attributes: []*commonpb.KeyValue{
			str("user.email", "resource@acme.example"),
			str("session.id", "resource-session"),
		}},
		ScopeLogs: []*logspb.ScopeLogs{{LogRecords: []*logspb.LogRecord{{
			TimeUnixNano: 1796202000000000000,
			Attributes: []*commonpb.KeyValue{
				str("event.name", "tool_decision"),
				str("session.id", "record-session"),
				str("tool_use_id", "toolu_p"),
				{Key: "attempt", Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_IntValue{IntValue: 2}}},
				{Key: "ratio", Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_DoubleValue{DoubleValue: 0.5}}},
				{Key: "blob", Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_BytesValue{BytesValue: []byte("x")}}},
			},
		}}}},
	}}}
	b, err := proto.Marshal(data)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func gzipped(t testing.TB, b []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := zw.Write(b); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestDecodeProtobufMergesResourceUnderRecord(t *testing.T) {
	events, err := Decode("application/x-protobuf", "", bytes.NewReader(protoPayload(t)))
	if err != nil {
		t.Fatal(err)
	}
	want := []redact.Event{{
		Time: time.Unix(0, 1796202000000000000).UTC(),
		Attributes: map[string]string{
			"user.email":  "resource@acme.example",
			"session.id":  "record-session",
			"event.name":  "tool_decision",
			"tool_use_id": "toolu_p",
			"attempt":     "2",
			"ratio":       "0.5",
		},
	}}
	if diff := cmp.Diff(want, events); diff != "" {
		t.Fatalf("Decode mismatch (-want +got):\n%s", diff)
	}
}

func TestDecodeJSONFixture(t *testing.T) {
	events, err := Decode("application/json; charset=utf-8", "", bytes.NewReader(readFixture(t)))
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 5 {
		t.Fatalf("got %d events, want 5", len(events))
	}
	last := events[4]
	if last.Attributes["event.name"] != "claude_code.tool_decision" {
		t.Errorf("eventName field not mapped: %q", last.Attributes["event.name"])
	}
	if want := time.Unix(0, 1796202007000000000).UTC(); !last.Time.Equal(want) {
		t.Errorf("observed time fallback = %v, want %v", last.Time, want)
	}
	if got := events[1].Attributes["success"]; got != "true" {
		t.Errorf("bool attribute = %q, want true", got)
	}
	if got := events[0].Attributes["vcs.repository.url.full"]; got != "git@github.com:acme/frontend.git" {
		t.Errorf("resource attribute = %q", got)
	}
}

func TestDecodeGzip(t *testing.T) {
	events, err := Decode("application/x-protobuf", "gzip", bytes.NewReader(gzipped(t, protoPayload(t))))
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 {
		t.Fatalf("got %d events, want 1", len(events))
	}
}

func TestDecodeErrors(t *testing.T) {
	huge := bytes.Repeat([]byte{' '}, MaxBodyBytes+1)
	tests := []struct {
		name        string
		contentType string
		encoding    string
		body        []byte
		want        error
	}{
		{"text plain", "text/plain", "", []byte("{}"), ErrUnsupportedMediaType},
		{"missing content type", "", "", []byte("{}"), ErrUnsupportedMediaType},
		{"brotli", "application/json", "br", []byte("{}"), ErrUnsupportedMediaType},
		{"bad json", "application/json", "", []byte(`{"resourceLogs":`), ErrMalformed},
		{"bad protobuf", "application/x-protobuf", "", []byte{0xff, 0xff, 0xff}, ErrMalformed},
		{"bad gzip", "application/json", "gzip", []byte("not gzip"), ErrMalformed},
		{"raw too large", "application/json", "", huge, ErrTooLarge},
		{"gzip bomb", "application/json", "gzip", gzipped(t, huge), ErrTooLarge},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Decode(tt.contentType, tt.encoding, bytes.NewReader(tt.body))
			if !errors.Is(err, tt.want) {
				t.Fatalf("Decode err = %v, want %v", err, tt.want)
			}
		})
	}
}

func TestDecodeErrorsNeverEchoPayload(t *testing.T) {
	const canary = "CANARY_PAYLOAD_9d2c"
	_, err := Decode("application/json", "", strings.NewReader(`{"resourceLogs": "`+canary+`"}`))
	if err == nil || strings.Contains(err.Error(), canary) {
		t.Fatalf("Decode err = %v, must be non-nil and not contain payload", err)
	}
}

func FuzzDecode(f *testing.F) {
	f.Add("application/json", readFixture(f))
	f.Add("application/x-protobuf", protoPayload(f))
	f.Add("application/json", []byte(`{"resourceLogs":[{"scopeLogs":[{"logRecords":[{}]}]}]}`))
	f.Fuzz(func(t *testing.T, contentType string, body []byte) {
		events, err := Decode(contentType, "", bytes.NewReader(body))
		if err != nil {
			if !errors.Is(err, ErrMalformed) && !errors.Is(err, ErrUnsupportedMediaType) && !errors.Is(err, ErrTooLarge) {
				t.Fatalf("unexpected error class: %v", err)
			}
			return
		}
		for _, ev := range events {
			if ev.Attributes == nil {
				t.Fatal("event with nil attributes")
			}
		}
	})
}
```

- [ ] **Step 4: Run the test and watch it fail**

```bash
CGO_ENABLED=0 go test ./internal/ingest/
```

Expected: build failure: `undefined: Decode`, `undefined: MaxBodyBytes`.

- [ ] **Step 5: Implement**

`internal/ingest/decode.go`:

```go
// Package ingest receives Claude Code OTLP/HTTP log exports, authenticates them and stores
// redacted tool calls.
package ingest

import (
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"mime"
	"strconv"
	"strings"
	"time"

	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	logspb "go.opentelemetry.io/proto/otlp/logs/v1"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	"github.com/PramodTKodag/dwarpal/internal/redact"
)

// MaxBodyBytes caps the raw body and the decompressed body.
const MaxBodyBytes = 4 << 20

// Decode errors, mapped to HTTP status codes by the handler.
var (
	ErrUnsupportedMediaType = errors.New("unsupported media type") // 415
	ErrMalformed            = errors.New("malformed otlp payload") // 400
	ErrTooLarge             = errors.New("payload too large")      // 413
)

const (
	mediaProtobuf = "application/x-protobuf"
	mediaJSON     = "application/json"
)

// Decode parses an OTLP ExportLogsServiceRequest (protobuf or JSON per content type, gzip per
// Content-Encoding) into events. It decodes into logspb.LogsData, which the OTLP spec keeps
// wire-compatible with ExportLogsServiceRequest; this avoids the gRPC-bound collector package.
// Errors never include payload bytes.
func Decode(contentType, contentEncoding string, body io.Reader) ([]redact.Event, error) {
	media, err := mediaType(contentType)
	if err != nil {
		return nil, err
	}
	raw, err := readBody(contentEncoding, body)
	if err != nil {
		return nil, err
	}
	var data logspb.LogsData
	if media == mediaProtobuf {
		err = proto.Unmarshal(raw, &data)
	} else {
		err = protojson.UnmarshalOptions{DiscardUnknown: true}.Unmarshal(raw, &data)
	}
	if err != nil {
		return nil, fmt.Errorf("decode %s: %w", media, ErrMalformed)
	}
	return flatten(&data), nil
}

func mediaType(contentType string) (string, error) {
	media, _, err := mime.ParseMediaType(contentType)
	if err != nil {
		return "", fmt.Errorf("content type: %w", ErrUnsupportedMediaType)
	}
	switch media {
	case mediaProtobuf, mediaJSON:
		return media, nil
	default:
		return "", fmt.Errorf("content type %q: %w", media, ErrUnsupportedMediaType)
	}
}

func readBody(contentEncoding string, body io.Reader) ([]byte, error) {
	raw, err := readLimited(body)
	if err != nil {
		return nil, err
	}
	switch strings.ToLower(strings.TrimSpace(contentEncoding)) {
	case "", "identity":
		return raw, nil
	case "gzip":
		zr, err := gzip.NewReader(bytes.NewReader(raw))
		if err != nil {
			return nil, fmt.Errorf("gzip: %w", ErrMalformed)
		}
		defer func() { _ = zr.Close() }()
		return readLimited(zr)
	default:
		return nil, fmt.Errorf("content encoding: %w", ErrUnsupportedMediaType)
	}
}

func readLimited(r io.Reader) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, MaxBodyBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read body: %w", ErrMalformed)
	}
	if len(b) > MaxBodyBytes {
		return nil, ErrTooLarge
	}
	return b, nil
}

// flatten merges resource attributes under record attributes, one Event per log record.
func flatten(data *logspb.LogsData) []redact.Event {
	var events []redact.Event
	for _, rl := range data.GetResourceLogs() {
		resource := attributes(nil, rl.GetResource().GetAttributes())
		for _, sl := range rl.GetScopeLogs() {
			for _, rec := range sl.GetLogRecords() {
				attrs := attributes(resource, rec.GetAttributes())
				if _, ok := attrs["event.name"]; !ok && rec.GetEventName() != "" {
					attrs["event.name"] = rec.GetEventName()
				}
				events = append(events, redact.Event{Time: recordTime(rec), Attributes: attrs})
			}
		}
	}
	return events
}

func attributes(base map[string]string, kvs []*commonpb.KeyValue) map[string]string {
	out := make(map[string]string, len(base)+len(kvs))
	for k, v := range base {
		out[k] = v
	}
	for _, kv := range kvs {
		if s, ok := anyValueString(kv.GetValue()); ok {
			out[kv.GetKey()] = s
		}
	}
	return out
}

// anyValueString renders scalar values; arrays, maps and bytes are not on the keep-list.
func anyValueString(v *commonpb.AnyValue) (string, bool) {
	switch x := v.GetValue().(type) {
	case *commonpb.AnyValue_StringValue:
		return x.StringValue, true
	case *commonpb.AnyValue_IntValue:
		return strconv.FormatInt(x.IntValue, 10), true
	case *commonpb.AnyValue_BoolValue:
		return strconv.FormatBool(x.BoolValue), true
	case *commonpb.AnyValue_DoubleValue:
		return strconv.FormatFloat(x.DoubleValue, 'g', -1, 64), true
	default:
		return "", false
	}
}

func recordTime(rec *logspb.LogRecord) time.Time {
	nanos := rec.GetTimeUnixNano()
	if nanos == 0 {
		nanos = rec.GetObservedTimeUnixNano()
	}
	if nanos == 0 || nanos > uint64(1<<63-1) {
		return time.Time{}
	}
	return time.Unix(0, int64(nanos)).UTC()
}
```

- [ ] **Step 6: Run the tests, fuzz briefly, confirm gRPC stays out**

```bash
go mod tidy
CGO_ENABLED=0 go test ./internal/ingest/ ./internal/archtest/
CGO_ENABLED=0 go test ./internal/ingest/ -run '^$' -fuzz '^FuzzDecode$' -fuzztime 15s
golangci-lint run ./internal/ingest/
grep -c 'google.golang.org/grpc' go.sum || true
```

Expected: `ok` for both packages, fuzz `PASS`, `0 issues.`, and `0` from the final grep.

- [ ] **Step 7: Commit**

```bash
git add go.mod go.sum testdata internal/ingest
git commit -m "feat: decode OTLP/HTTP log exports (protobuf, JSON, gzip)"
```

---
## Task 11: `ingest` handler and privacy canary (shell)

**Files:**
- Create: `internal/ingest/handler.go`, `internal/ingest/handler_test.go`, `internal/ingest/privacy_test.go`

**Request handling:**
- The handler reads the token hash from the store on every request, so `token rotate` takes effect without a restart.
- The bearer token is hashed and compared with `subtle.ConstantTimeCompare`.
- No token created yet gives 401.
- Store failures give 503 with `Retry-After: 5`.
- Calls without a timestamp get the receive time.
- `GET` or `HEAD /healthz` needs no auth. It returns 200 `ok` when `store.Ping` succeeds and 503 with the status text otherwise; other methods get 405.

**What logs and responses contain:**
- Response bodies contain only the standard status text.
- Logs carry only status codes, counts and a busy flag.
- A successful response is an empty `ExportLogsServiceResponse`: no bytes for protobuf, `{}` for JSON.

**The privacy canary** ([ADR 0007](../adr/0007-privacy-by-keep-list.md) guard check):
- It plants a secret, an email, file contents and a private URL path.
- It sends them in good, unauthorized, wrong-type and truncated requests.
- It then scans the raw bytes of every file in the data dir, the captured logs and every response.

- [ ] **Step 1: Write the failing tests**

`internal/ingest/handler_test.go`:

```go
package ingest

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/PramodTKodag/dwarpal/internal/redact"
	"github.com/PramodTKodag/dwarpal/internal/store"
	"github.com/PramodTKodag/dwarpal/internal/toolcall"
)

const testToken = "dwp_test-token-0123456789abcdefghijklmnopqrstuv"

type fixture struct {
	store    *store.Store
	dataDir  string
	handler  http.Handler
	logs     *bytes.Buffer
	redactor *redact.Redactor
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	ctx := context.Background()
	dataDir := filepath.Join(t.TempDir(), "data")
	st, err := store.Open(ctx, dataDir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.SetIngestTokenHash(ctx, HashToken(testToken)); err != nil {
		t.Fatal(err)
	}
	key, err := st.HMACKey(ctx)
	if err != nil {
		t.Fatal(err)
	}
	r, err := redact.New(key)
	if err != nil {
		t.Fatal(err)
	}
	logs := &bytes.Buffer{}
	logger := slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	return &fixture{store: st, dataDir: dataDir, handler: NewHandler(st, r, logger), logs: logs, redactor: r}
}

func (f *fixture) post(t *testing.T, token, contentType string, body []byte) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, LogsPath, bytes.NewReader(body))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	req.Header.Set("Content-Type", contentType)
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	return rec
}

func (f *fixture) calls(t *testing.T) []toolcall.Call {
	t.Helper()
	var out []toolcall.Call
	for c, err := range f.store.CallsSince(context.Background(), time.Time{}) {
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, c)
	}
	return out
}

func TestHandlerStoresRedactedCalls(t *testing.T) {
	f := newFixture(t)
	rec := f.post(t, testToken, "application/json", readFixture(t))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body %q", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Content-Type"); got != "application/json" {
		t.Errorf("Content-Type = %q", got)
	}
	if got := rec.Body.String(); got != "{}" {
		t.Errorf("body = %q, want {}", got)
	}
	user, _ := f.redactor.Redact(redact.Event{Attributes: map[string]string{
		"event.name": "tool_result", "tool_use_id": "x", "user.email": "riya@acme.example",
	}})
	want := []toolcall.Call{
		{
			ToolUseID: "toolu_01", OccurredAt: time.Unix(0, 1796202000000000000).UTC(), UserKey: user.UserKey,
			SessionID: "sess-1", Repo: "github.com/acme/frontend", ToolName: "Bash", Command: "npm test",
			Decision: toolcall.DecisionAccept, DecisionSource: toolcall.SourceUserTemporary, PermissionMode: "default",
		},
		{
			ToolUseID: "toolu_02", OccurredAt: time.Unix(0, 1796202005000000000).UTC(), UserKey: user.UserKey,
			SessionID: "sess-1", Repo: "github.com/acme/frontend", ToolName: "Edit",
			FilePath: "/Users/riya/src/frontend/src/app.ts", RepoPath: "src/app.ts",
			Decision: toolcall.DecisionAccept, DecisionSource: toolcall.SourceConfig,
		},
		{
			ToolUseID: "toolu_03", OccurredAt: time.Unix(0, 1796202007000000000).UTC(), UserKey: user.UserKey,
			SessionID: "sess-1", Repo: "github.com/acme/frontend", ToolName: "Read",
			Decision: toolcall.DecisionReject, DecisionSource: toolcall.SourceUserReject,
		},
	}
	if diff := cmp.Diff(want, f.calls(t)); diff != "" {
		t.Fatalf("stored calls mismatch (-want +got):\n%s", diff)
	}
}

func TestHandlerProtobufSuccessBody(t *testing.T) {
	f := newFixture(t)
	rec := f.post(t, testToken, "application/x-protobuf", protoPayload(t))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	if rec.Body.Len() != 0 {
		t.Fatalf("protobuf success body = %q, want empty", rec.Body.Bytes())
	}
}

func TestHandlerStatuses(t *testing.T) {
	f := newFixture(t)
	fixtureBody := readFixture(t)
	tests := []struct {
		name        string
		method      string
		token       string
		contentType string
		body        []byte
		want        int
	}{
		{"no token", http.MethodPost, "", "application/json", fixtureBody, http.StatusUnauthorized},
		{"wrong token", http.MethodPost, "dwp_wrong", "application/json", fixtureBody, http.StatusUnauthorized},
		{"get", http.MethodGet, testToken, "application/json", nil, http.StatusMethodNotAllowed},
		{"bad media type", http.MethodPost, testToken, "text/plain", fixtureBody, http.StatusUnsupportedMediaType},
		{"malformed", http.MethodPost, testToken, "application/json", []byte("{"), http.StatusBadRequest},
		{"too large", http.MethodPost, testToken, "application/json", bytes.Repeat([]byte{' '}, MaxBodyBytes+1), http.StatusRequestEntityTooLarge},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(tt.method, LogsPath, bytes.NewReader(tt.body))
			if tt.token != "" {
				req.Header.Set("Authorization", "Bearer "+tt.token)
			}
			req.Header.Set("Content-Type", tt.contentType)
			rec := httptest.NewRecorder()
			f.handler.ServeHTTP(rec, req)
			if rec.Code != tt.want {
				t.Fatalf("status = %d, want %d", rec.Code, tt.want)
			}
		})
	}
	if got := f.calls(t); len(got) != 0 {
		t.Fatalf("rejected requests stored %d calls", len(got))
	}
}

func TestHandlerUnauthorizedWhenNoTokenCreated(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "data"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	r, err := redact.New(bytes.Repeat([]byte{1}, 32))
	if err != nil {
		t.Fatal(err)
	}
	h := NewHandler(st, r, slog.New(slog.NewTextHandler(io.Discard, nil)))
	req := httptest.NewRequest(http.MethodPost, LogsPath, bytes.NewReader(readFixture(t)))
	req.Header.Set("Authorization", "Bearer "+testToken)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
}

func TestHandlerStoreFailureIs503(t *testing.T) {
	f := newFixture(t)
	if err := f.store.Close(); err != nil {
		t.Fatal(err)
	}
	rec := f.post(t, testToken, "application/json", readFixture(t))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", rec.Code)
	}
}

func TestHealthz(t *testing.T) {
	f := newFixture(t)
	get := func(method string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		f.handler.ServeHTTP(rec, httptest.NewRequest(method, HealthPath, nil))
		return rec
	}

	rec := get(http.MethodGet)
	if rec.Code != http.StatusOK || rec.Body.String() != "ok\n" {
		t.Fatalf("GET healthz without auth = %d %q, want 200 \"ok\\n\"", rec.Code, rec.Body.String())
	}
	if rec := get(http.MethodHead); rec.Code != http.StatusOK {
		t.Fatalf("HEAD healthz = %d, want 200", rec.Code)
	}
	if rec := get(http.MethodPost); rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST healthz = %d, want 405", rec.Code)
	}

	if err := f.store.Close(); err != nil {
		t.Fatal(err)
	}
	rec = get(http.MethodGet)
	if rec.Code != http.StatusServiceUnavailable || rec.Body.String() != "Service Unavailable\n" {
		t.Fatalf("GET healthz on closed store = %d %q, want 503 with status text only", rec.Code, rec.Body.String())
	}
}
```

`internal/ingest/privacy_test.go`:

```go
package ingest

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Privacy canaries (ADR 0007): none of these may reach the database files, the logs or a
// response body.
const (
	canarySecret  = "ghp_CANARYsecret0123456789abcdefghijklmn"
	canaryEmail   = "canary.person@acme.example"
	canaryContent = "CANARY_FILE_BODY_51b7"
	canaryURLPath = "canary-private-path-3e9d"
)

func canaryPayload(t *testing.T) []byte {
	t.Helper()
	attr := func(k, v string) map[string]any {
		return map[string]any{"key": k, "value": map[string]any{"stringValue": v}}
	}
	record := func(id, tool string, extra ...map[string]any) map[string]any {
		attrs := []map[string]any{
			attr("event.name", "tool_result"), attr("tool_use_id", id), attr("tool_name", tool),
			attr("decision_type", "accept"), attr("decision_source", "config"),
		}
		return map[string]any{"timeUnixNano": "1796202000000000000", "attributes": append(attrs, extra...)}
	}
	payload := map[string]any{"resourceLogs": []any{map[string]any{
		"resource": map[string]any{"attributes": []any{
			attr("user.email", canaryEmail),
			attr("vcs.repository.url.full", "https://github.com/acme/frontend"),
		}},
		"scopeLogs": []any{map[string]any{"logRecords": []any{
			record("toolu_bash", "Bash",
				attr("tool_parameters", `{"full_command":"GH_TOKEN=`+canarySecret+` gh pr list --author `+canaryEmail+`"}`)),
			record("toolu_edit", "Edit",
				attr("tool_input", `{"file_path":"/Users/x/frontend/a.ts","old_string":"`+canaryContent+`","new_string":"`+canaryContent+`"}`)),
			record("toolu_write", "Write",
				attr("tool_input", `{"file_path":"/Users/x/frontend/b.ts","content":"`+canaryContent+`"}`)),
			record("toolu_fetch", "WebFetch",
				attr("tool_input", `{"url":"https://docs.acme.example/`+canaryURLPath+`?key=`+canarySecret+`"}`)),
			record("toolu_junk", "Bash", attr("prompt", canaryContent), attr("user.email", canaryEmail)),
		}}},
	}}}
	b, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestPrivacyCanariesNeverPersistOrLeak(t *testing.T) {
	f := newFixture(t)
	body := canaryPayload(t)
	var responses bytes.Buffer
	for _, req := range []struct {
		token, contentType string
		body               []byte
	}{
		{testToken, "application/json", body},
		{"dwp_wrong", "application/json", body},
		{testToken, "text/plain", body},
		{testToken, "application/json", body[:len(body)/2]},
	} {
		rec := f.post(t, req.token, req.contentType, req.body)
		responses.Write(rec.Body.Bytes())
		for k, v := range rec.Header() {
			responses.WriteString(k + strings.Join(v, ""))
		}
	}
	if got := len(f.calls(t)); got != 5 {
		t.Fatalf("stored %d calls, want 5", got)
	}
	if err := f.store.Close(); err != nil {
		t.Fatal(err)
	}
	var dbBytes bytes.Buffer
	entries, err := os.ReadDir(f.dataDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		b, err := os.ReadFile(filepath.Join(f.dataDir, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		dbBytes.Write(b)
	}
	if dbBytes.Len() == 0 {
		t.Fatal("no database bytes read")
	}
	sinks := map[string][]byte{
		"database files": dbBytes.Bytes(),
		"logs":           f.logs.Bytes(),
		"responses":      responses.Bytes(),
	}
	for sink, data := range sinks {
		for _, canary := range []string{canarySecret, canaryEmail, canaryContent, canaryURLPath} {
			if bytes.Contains(data, []byte(canary)) {
				t.Errorf("%s contain canary %q", sink, canary)
			}
		}
	}
	if !bytes.Contains(dbBytes.Bytes(), []byte("gh pr list")) {
		t.Error("database lacks the masked command; the canary check may be reading the wrong files")
	}
}
```

- [ ] **Step 2: Run the tests and watch them fail**

```bash
CGO_ENABLED=0 go test ./internal/ingest/
```

Expected: build failure: `undefined: NewHandler`, `undefined: HashToken`, `undefined: LogsPath`.

- [ ] **Step 3: Implement**

`internal/ingest/handler.go`:

```go
package ingest

import (
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/PramodTKodag/dwarpal/internal/redact"
	"github.com/PramodTKodag/dwarpal/internal/repopath"
	"github.com/PramodTKodag/dwarpal/internal/store"
	"github.com/PramodTKodag/dwarpal/internal/toolcall"
)

const (
	// LogsPath is the OTLP/HTTP logs endpoint.
	LogsPath = "/v1/logs"
	// HealthPath answers liveness probes without auth; the body never carries details.
	HealthPath = "/healthz"
)

// HashToken returns sha256 of the token string.
func HashToken(token string) [32]byte {
	return sha256.Sum256([]byte(token))
}

type handler struct {
	store    *store.Store
	redactor *redact.Redactor
	logger   *slog.Logger
	now      func() time.Time
}

// NewHandler serves POST /v1/logs: bearer auth (constant-time against the stored hash), decode,
// redact, repopath.Resolve, store.UpsertCalls. Status: 200/400/401/405/413/415/503.
// It also serves GET /healthz without auth: 200 "ok" when the store answers a ping, else 503.
func NewHandler(st *store.Store, r *redact.Redactor, logger *slog.Logger) http.Handler {
	h := &handler{store: st, redactor: r, logger: logger, now: time.Now}
	mux := http.NewServeMux()
	mux.Handle(LogsPath, h)
	mux.HandleFunc(HealthPath, h.health)
	return mux
}

func (h *handler) health(w http.ResponseWriter, req *http.Request) {
	if req.Method != http.MethodGet && req.Method != http.MethodHead {
		w.Header().Set("Allow", http.MethodGet+", "+http.MethodHead)
		writeStatus(w, http.StatusMethodNotAllowed)
		return
	}
	if err := h.store.Ping(req.Context()); err != nil {
		h.logger.Warn("health check failed: store did not answer", slog.Bool("busy", errors.Is(err, store.ErrBusy)))
		writeStatus(w, http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("ok\n"))
}

func (h *handler) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	if req.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeStatus(w, http.StatusMethodNotAllowed)
		return
	}
	if status := h.authenticate(req); status != http.StatusOK {
		h.logger.Warn("ingest rejected request", slog.Int("status", status))
		writeStatus(w, status)
		return
	}
	events, err := Decode(req.Header.Get("Content-Type"), req.Header.Get("Content-Encoding"), req.Body)
	if err != nil {
		status := decodeStatus(err)
		h.logger.Warn("ingest rejected payload", slog.Int("status", status))
		writeStatus(w, status)
		return
	}
	calls := h.toCalls(events)
	if err := h.store.UpsertCalls(req.Context(), calls); err != nil {
		h.logger.Error("ingest store write failed", slog.Bool("busy", errors.Is(err, store.ErrBusy)))
		w.Header().Set("Retry-After", "5")
		writeStatus(w, http.StatusServiceUnavailable)
		return
	}
	h.logger.Debug("ingested", slog.Int("events", len(events)), slog.Int("calls", len(calls)))
	writeSuccess(w, req.Header.Get("Content-Type"))
}

// authenticate returns 200 when the bearer token hashes to the stored hash.
func (h *handler) authenticate(req *http.Request) int {
	scheme, token, ok := strings.Cut(req.Header.Get("Authorization"), " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") || token == "" {
		return http.StatusUnauthorized
	}
	want, err := h.store.IngestTokenHash(req.Context())
	if errors.Is(err, store.ErrNotFound) {
		return http.StatusUnauthorized
	}
	if err != nil {
		h.logger.Error("ingest token lookup failed", slog.Bool("busy", errors.Is(err, store.ErrBusy)))
		return http.StatusServiceUnavailable
	}
	got := HashToken(strings.TrimSpace(token))
	if subtle.ConstantTimeCompare(got[:], want[:]) != 1 {
		return http.StatusUnauthorized
	}
	return http.StatusOK
}

func (h *handler) toCalls(events []redact.Event) []toolcall.Call {
	calls := make([]toolcall.Call, 0, len(events))
	received := h.now().UTC()
	for _, ev := range events {
		call, ok := h.redactor.Redact(ev)
		if !ok {
			continue
		}
		if call.OccurredAt.IsZero() {
			call.OccurredAt = received
		}
		if call.FilePath != "" {
			if rel, ok := repopath.Resolve(call.Repo, call.FilePath); ok {
				call.RepoPath = rel
			}
		}
		calls = append(calls, call)
	}
	return calls
}

func decodeStatus(err error) int {
	switch {
	case errors.Is(err, ErrUnsupportedMediaType):
		return http.StatusUnsupportedMediaType
	case errors.Is(err, ErrTooLarge):
		return http.StatusRequestEntityTooLarge
	default:
		return http.StatusBadRequest
	}
}

// writeStatus writes only the standard status text, never request data.
func writeStatus(w http.ResponseWriter, status int) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	_, _ = w.Write([]byte(http.StatusText(status) + "\n"))
}

// writeSuccess writes an empty ExportLogsServiceResponse in the request's encoding.
func writeSuccess(w http.ResponseWriter, contentType string) {
	media, _ := mediaType(contentType)
	w.Header().Set("Content-Type", media)
	w.WriteHeader(http.StatusOK)
	if media == mediaJSON {
		_, _ = w.Write([]byte("{}"))
	}
}
```

- [ ] **Step 4: Run the tests**

```bash
CGO_ENABLED=0 go test ./internal/ingest/ ./internal/archtest/ && golangci-lint run ./internal/ingest/
```

Expected: `ok` for both, `0 issues.`

- [ ] **Step 5: Prove the canary can fail**

Temporarily change `call.Command = MaskSecrets(params.FullCommand)` in `internal/redact/redact.go` to `call.Command = params.FullCommand`.

```bash
CGO_ENABLED=0 go test ./internal/ingest/ -run TestPrivacyCanaries
```

Expected: `FAIL` with `database files contain canary "ghp_CANARY..."` and the same for the email.

Revert the change with `git checkout internal/redact/redact.go`, rerun the command and expect `ok`.

- [ ] **Step 6: Commit**

```bash
git add internal/ingest
git commit -m "feat: add authenticated OTLP ingest handler with privacy canary test"
```

---
## Task 12: `ingest.Serve` and `dwarpal serve` (shell)

**Files:**
- Create: `internal/ingest/server.go`, `internal/ingest/server_test.go`, `cmd/dwarpal/serve.go`
- Modify: `cmd/dwarpal/root.go`, `cmd/dwarpal/main_test.go`

**Server behavior:**
- `Serve` re-validates the config, so plain HTTP off loopback is impossible even when a caller skips `config.Load`.
- TLS minimum is 1.2.
- Timeouts: read header 10 s, read 30 s, write 30 s, idle 120 s.
- Max header size is 64 KiB.
- The retention job runs at start and then every 24 h.
- Shutdown is graceful, within 10 s.
- The internal `serveOn` takes a listener so tests can use port 0.

**Command behavior:**
- `serve` logs JSON to stderr.
- It stops on SIGINT or SIGTERM.

- [ ] **Step 1: Write the failing tests**

`internal/ingest/server_test.go`:

```go
package ingest

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"io"
	"log/slog"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/PramodTKodag/dwarpal/internal/config"
	"github.com/PramodTKodag/dwarpal/internal/toolcall"
)

// selfSignedCert writes a cert/key pair for 127.0.0.1 and returns their paths and a pool trusting it.
func selfSignedCert(t *testing.T) (certFile, keyFile string, pool *x509.CertPool) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "dwarpal-test"},
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	certFile, keyFile = filepath.Join(dir, "tls.crt"), filepath.Join(dir, "tls.key")
	if err := os.WriteFile(certFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyFile, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}), 0o600); err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	pool = x509.NewCertPool()
	pool.AddCert(cert)
	return certFile, keyFile, pool
}

type running struct {
	url    string
	cancel context.CancelFunc
	done   chan error
}

func startServer(t *testing.T, f *fixture, cfg config.Config) *running {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	logger := slog.New(slog.NewJSONHandler(f.logs, nil))
	go func() { done <- serveOn(ctx, ln, cfg, f.store, logger) }()
	scheme := "http"
	if cfg.TLS.CertFile != "" {
		scheme = "https"
	}
	r := &running{url: scheme + "://" + ln.Addr().String() + LogsPath, cancel: cancel, done: done}
	t.Cleanup(func() { r.stop(t) })
	return r
}

func (r *running) stop(t *testing.T) {
	t.Helper()
	if r.cancel == nil {
		return
	}
	r.cancel()
	r.cancel = nil
	select {
	case err := <-r.done:
		if err != nil {
			t.Errorf("serveOn returned %v", err)
		}
	case <-time.After(shutdownTimeout + time.Second):
		t.Error("server did not stop in time")
	}
}

// postFixture posts the shared fixture and returns the status code and body.
func postFixture(t *testing.T, client *http.Client, url string) (int, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(readFixture(t)))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+testToken)
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, string(body)
}

// baseConfig keeps fixture calls (dated December 2026) out of reach of the retention job.
func baseConfig(f *fixture) config.Config {
	cfg := config.Defaults()
	cfg.Listen = "127.0.0.1:0"
	cfg.DataDir = f.dataDir
	cfg.RetentionDays = 100 * 365
	return cfg
}

func TestServeTLS(t *testing.T) {
	f := newFixture(t)
	certFile, keyFile, pool := selfSignedCert(t)
	cfg := baseConfig(f)
	cfg.TLS = config.TLS{CertFile: certFile, KeyFile: keyFile}
	srv := startServer(t, f, cfg)

	client := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool}}}
	if status, body := postFixture(t, client, srv.url); status != http.StatusOK {
		t.Fatalf("status = %d, body %q", status, body)
	}

	old := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{
		RootCAs: pool, MinVersion: tls.VersionTLS11, MaxVersion: tls.VersionTLS11,
	}}}
	req, _ := http.NewRequest(http.MethodPost, srv.url, nil)
	if resp, err := old.Do(req); err == nil {
		_ = resp.Body.Close()
		t.Fatal("TLS 1.1 handshake succeeded, want failure")
	}
	srv.stop(t)
	if got := len(f.calls(t)); got != 3 {
		t.Fatalf("stored %d calls, want 3", got)
	}
}

func TestServePlainLoopback(t *testing.T) {
	f := newFixture(t)
	srv := startServer(t, f, baseConfig(f))
	if status, body := postFixture(t, http.DefaultClient, srv.url); status != http.StatusOK {
		t.Fatalf("status = %d, body %q", status, body)
	}
}

func TestServeRefusesPlainHTTPOffLoopback(t *testing.T) {
	f := newFixture(t)
	cfg := baseConfig(f)
	cfg.Listen = ":0"
	err := Serve(context.Background(), cfg, f.store, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err == nil || !strings.Contains(err.Error(), "plain HTTP is allowed only on") {
		t.Fatalf("Serve err = %v, want loopback refusal", err)
	}
}

func TestServeRunsRetentionAtStart(t *testing.T) {
	f := newFixture(t)
	old := toolcall.Call{ToolUseID: "old", OccurredAt: time.Now().UTC().AddDate(0, 0, -91)}
	recent := toolcall.Call{ToolUseID: "recent", OccurredAt: time.Now().UTC().AddDate(0, 0, -1)}
	if err := f.store.UpsertCalls(context.Background(), []toolcall.Call{old, recent}); err != nil {
		t.Fatal(err)
	}
	cfg := baseConfig(f)
	cfg.RetentionDays = 90
	srv := startServer(t, f, cfg)
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if calls := f.calls(t); len(calls) == 1 && calls[0].ToolUseID == "recent" {
			srv.stop(t)
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("retention did not delete the old call; have %d calls", len(f.calls(t)))
}
```

In `cmd/dwarpal/main_test.go`, replace the import block with:

```go
import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"strings"
	"sync"
	"testing"
	"time"
)
```

and append:

```go
// writeConfig writes a loopback config with a fresh data dir and returns its path and the data dir.
func writeConfig(t *testing.T) (path, dataDir string) {
	t.Helper()
	dir := t.TempDir()
	dataDir = filepath.Join(dir, "data")
	path = filepath.Join(dir, "dwarpal.yaml")
	body := "listen: 127.0.0.1:0\ndata_dir: " + dataDir + "\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path, dataDir
}

func TestBadLogLevel(t *testing.T) {
	cfgPath, _ := writeConfig(t)
	r := runCLI(t, nil, "--config", cfgPath, "--log-level", "loud", "serve")
	if r.err == nil || !strings.Contains(r.err.Error(), "--log-level") {
		t.Fatalf("err = %v", r.err)
	}
}

func TestServeStopsOnContextCancel(t *testing.T) {
	cfgPath, _ := writeConfig(t)
	ctx, cancel := context.WithCancel(context.Background())
	var stdout, stderr syncBuffer
	done := make(chan error, 1)
	go func() {
		done <- run(ctx, []string{"--config", cfgPath, "serve"}, func(string) string { return "" },
			strings.NewReader(""), &stdout, &stderr)
	}()
	deadline := time.Now().Add(5 * time.Second)
	for !strings.Contains(stderr.String(), "dwarpal serving") {
		if time.Now().After(deadline) {
			cancel()
			t.Fatalf("server did not start; stderr %q", stderr.String())
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !strings.Contains(stderr.String(), "no ingest token yet") {
		t.Errorf("missing no-token warning; stderr %q", stderr.String())
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("serve returned %v", err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("serve did not stop")
	}
}
```

- [ ] **Step 2: Run the tests and watch them fail**

```bash
CGO_ENABLED=0 go test ./internal/ingest/ ./cmd/dwarpal/
```

Expected: build failure: `undefined: serveOn`, `undefined: Serve`, `undefined: shutdownTimeout`; `cmd/dwarpal` fails because `serve` is an unknown command.

- [ ] **Step 3: Implement**

`internal/ingest/server.go`:

```go
package ingest

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"time"

	"github.com/PramodTKodag/dwarpal/internal/config"
	"github.com/PramodTKodag/dwarpal/internal/redact"
	"github.com/PramodTKodag/dwarpal/internal/store"
)

const (
	shutdownTimeout = 10 * time.Second
	retentionEvery  = 24 * time.Hour
)

// Serve runs the HTTPS server (or HTTP on loopback only) with timeouts until ctx is done,
// plus the daily retention job. Graceful shutdown within 10s.
func Serve(ctx context.Context, cfg config.Config, st *store.Store, logger *slog.Logger) error {
	if err := cfg.Validate(); err != nil {
		return fmt.Errorf("serve: %w", err)
	}
	var lc net.ListenConfig
	ln, err := lc.Listen(ctx, "tcp", cfg.Listen)
	if err != nil {
		return fmt.Errorf("serve: %w", err)
	}
	return serveOn(ctx, ln, cfg, st, logger)
}

// serveOn serves on an existing listener; tests pass a listener on port 0.
func serveOn(ctx context.Context, ln net.Listener, cfg config.Config, st *store.Store, logger *slog.Logger) error {
	key, err := st.HMACKey(ctx)
	if err != nil {
		_ = ln.Close()
		return fmt.Errorf("serve: %w", err)
	}
	r, err := redact.New(key)
	if err != nil {
		_ = ln.Close()
		return fmt.Errorf("serve: %w", err)
	}
	if _, err := st.IngestTokenHash(ctx); errors.Is(err, store.ErrNotFound) {
		logger.Warn("no ingest token yet; every request gets 401 until you run: dwarpal token create")
	}

	srv := &http.Server{
		Handler:           NewHandler(st, r, logger),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    64 << 10,
		ErrorLog:          slog.NewLogLogger(logger.Handler(), slog.LevelWarn),
		TLSConfig:         &tls.Config{MinVersion: tls.VersionTLS12},
	}

	retentionCtx, stopRetention := context.WithCancel(ctx)
	defer stopRetention()
	go runRetention(retentionCtx, st, cfg.RetentionDays, logger)

	errc := make(chan error, 1)
	tlsOn := cfg.TLS.CertFile != ""
	go func() {
		if tlsOn {
			errc <- srv.ServeTLS(ln, cfg.TLS.CertFile, cfg.TLS.KeyFile)
		} else {
			errc <- srv.Serve(ln)
		}
	}()
	logger.Info("dwarpal serving", slog.String("addr", ln.Addr().String()), slog.Bool("tls", tlsOn),
		slog.String("path", LogsPath))

	select {
	case err := <-errc:
		return fmt.Errorf("serve: %w", err)
	case <-ctx.Done():
	}
	shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), shutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("serve: shutdown: %w", err)
	}
	if err := <-errc; err != nil && !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("serve: %w", err)
	}
	logger.Info("dwarpal stopped")
	return nil
}

// runRetention deletes calls older than retentionDays now and then once a day.
func runRetention(ctx context.Context, st *store.Store, retentionDays int, logger *slog.Logger) {
	ticker := time.NewTicker(retentionEvery)
	defer ticker.Stop()
	for {
		cutoff := time.Now().UTC().AddDate(0, 0, -retentionDays)
		n, err := st.DeleteCallsBefore(ctx, cutoff)
		switch {
		case err != nil && ctx.Err() == nil:
			logger.Error("retention cleanup failed", slog.String("error", err.Error()))
		case err == nil:
			logger.Info("retention cleanup", slog.Int64("deleted", n), slog.Int("retention_days", retentionDays))
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
```

`cmd/dwarpal/serve.go`:

```go
package main

import (
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/PramodTKodag/dwarpal/internal/ingest"
	"github.com/PramodTKodag/dwarpal/internal/store"
)

func newServeCmd(g *globals) *cobra.Command {
	return &cobra.Command{
		Use:   "serve",
		Short: "Receive Claude Code telemetry over OTLP/HTTP and store redacted tool calls",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			logger, err := g.logger(true)
			if err != nil {
				return err
			}
			cfg, err := g.loadConfig()
			if err != nil {
				return err
			}
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			st, err := store.Open(ctx, cfg.DataDir)
			if err != nil {
				return err
			}
			defer func() { _ = st.Close() }()
			if err := ingest.Serve(ctx, cfg, st, logger); err != nil {
				return fmt.Errorf("serve: %w", err)
			}
			return nil
		},
	}
}
```

Replace `cmd/dwarpal/root.go` with:

```go
package main

import (
	"fmt"
	"io"
	"log/slog"

	"github.com/spf13/cobra"

	"github.com/PramodTKodag/dwarpal/internal/config"
)

const (
	defaultConfigPath = "dwarpal.yaml"
	configEnv         = "DWARPAL_CONFIG"
)

// globals holds the persistent flags and the process environment shared by all commands.
type globals struct {
	configPath string
	logLevel   string
	getenv     func(string) string
	stdout     io.Writer
	stderr     io.Writer
	root       *cobra.Command
}

func newRootCmd(getenv func(string) string, stdin io.Reader, stdout, stderr io.Writer) *cobra.Command {
	g := &globals{getenv: getenv, stdout: stdout, stderr: stderr}
	root := &cobra.Command{
		Use:           "dwarpal",
		Short:         "Learn least-privilege Claude Code permission rules from telemetry",
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	root.SetIn(stdin)
	root.SetOut(stdout)
	root.SetErr(stderr)
	root.PersistentFlags().StringVar(&g.configPath, "config", defaultConfigPath,
		"path to dwarpal.yaml (env "+configEnv+")")
	root.PersistentFlags().StringVar(&g.logLevel, "log-level", "info", "debug, info, warn or error")
	g.root = root
	root.AddCommand(newServeCmd(g), newVersionCmd(g))
	return root
}

// loadConfig resolves the config path (flag, then DWARPAL_CONFIG, then default) and loads it.
func (g *globals) loadConfig() (config.Config, error) {
	path := g.configPath
	if !g.root.PersistentFlags().Changed("config") {
		if env := g.getenv(configEnv); env != "" {
			path = env
		}
	}
	return config.Load(path)
}

// logger returns a slog logger on stderr; JSON for the long-running server, text otherwise.
func (g *globals) logger(json bool) (*slog.Logger, error) {
	var level slog.Level
	if err := level.UnmarshalText([]byte(g.logLevel)); err != nil {
		return nil, fmt.Errorf("--log-level %q: want debug, info, warn or error", g.logLevel)
	}
	opts := &slog.HandlerOptions{Level: level}
	if json {
		return slog.New(slog.NewJSONHandler(g.stderr, opts)), nil
	}
	return slog.New(slog.NewTextHandler(g.stderr, opts)), nil
}
```

- [ ] **Step 4: Run the tests**

```bash
CGO_ENABLED=0 go test ./internal/ingest/ ./cmd/dwarpal/ ./internal/archtest/ && CGO_ENABLED=1 go test -race ./internal/ingest/ ./cmd/dwarpal/ && golangci-lint run ./...
```

Expected: `ok` for every package in both runs, `0 issues.`

- [ ] **Step 5: Commit**

```bash
git add internal/ingest cmd/dwarpal
git commit -m "feat: add dwarpal serve with TLS, loopback-only HTTP and retention"
```

---
## Task 13: `dwarpal token create` and `token rotate` (shell)

**Files:**
- Create: `cmd/dwarpal/token.go`
- Modify: `cmd/dwarpal/root.go`, `cmd/dwarpal/main_test.go`

**Token rules:**
- A token is `dwp_` + base64url (no padding) of 32 bytes from `crypto/rand`, 47 characters in total.
- It is printed once to stdout. stderr gets a reminder that never contains the token.
- `create` fails if a token exists. `rotate` replaces it, and the old token stops working on the next request.
- Only the hash is stored.

- [ ] **Step 1: Write the failing tests**

In `cmd/dwarpal/main_test.go`, replace the import block with:

```go
import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/PramodTKodag/dwarpal/internal/ingest"
	"github.com/PramodTKodag/dwarpal/internal/store"
)
```

and append:

```go
func storedTokenHash(t *testing.T, dataDir string) [32]byte {
	t.Helper()
	st, err := store.Open(context.Background(), dataDir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	h, err := st.IngestTokenHash(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return h
}

var tokenFormat = regexp.MustCompile(`^dwp_[A-Za-z0-9_-]{43}$`)

func TestTokenCreateAndRotate(t *testing.T) {
	cfgPath, dataDir := writeConfig(t)

	created := runCLI(t, nil, "--config", cfgPath, "token", "create")
	if created.err != nil {
		t.Fatalf("token create: %v (stderr %q)", created.err, created.stderr)
	}
	first := strings.TrimSpace(created.stdout)
	if !tokenFormat.MatchString(first) {
		t.Fatalf("token %q does not match %s", first, tokenFormat)
	}
	if strings.Contains(created.stderr, first) {
		t.Fatal("token leaked to stderr")
	}
	if storedTokenHash(t, dataDir) != ingest.HashToken(first) {
		t.Fatal("stored hash does not match printed token")
	}

	again := runCLI(t, nil, "--config", cfgPath, "token", "create")
	if !errors.Is(again.err, errTokenExists) {
		t.Fatalf("second create err = %v, want errTokenExists", again.err)
	}
	if code(again.err) != 1 || !strings.Contains(again.stderr, "token rotate") {
		t.Fatalf("second create: code %d, stderr %q", code(again.err), again.stderr)
	}

	rotated := runCLI(t, nil, "--config", cfgPath, "token", "rotate")
	if rotated.err != nil {
		t.Fatalf("token rotate: %v", rotated.err)
	}
	second := strings.TrimSpace(rotated.stdout)
	if second == first || !tokenFormat.MatchString(second) {
		t.Fatalf("rotated token %q invalid or unchanged", second)
	}
	if storedTokenHash(t, dataDir) != ingest.HashToken(second) {
		t.Fatal("stored hash does not match rotated token")
	}
}

func TestConfigFromEnvAndFlagPrecedence(t *testing.T) {
	cfgPath, _ := writeConfig(t)
	env := map[string]string{"DWARPAL_CONFIG": cfgPath}
	if r := runCLI(t, env, "token", "create"); r.err != nil {
		t.Fatalf("token create via env: %v", r.err)
	}
	missing := filepath.Join(t.TempDir(), "absent.yaml")
	r := runCLI(t, env, "--config", missing, "token", "rotate")
	if r.err == nil || !strings.Contains(r.err.Error(), "absent.yaml") {
		t.Fatalf("flag must win over env; err = %v", r.err)
	}
}
```

- [ ] **Step 2: Run the tests and watch them fail**

```bash
CGO_ENABLED=0 go test ./cmd/dwarpal/
```

Expected: build failure: `undefined: errTokenExists`.

- [ ] **Step 3: Implement**

`cmd/dwarpal/token.go`:

```go
package main

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"

	"github.com/spf13/cobra"

	"github.com/PramodTKodag/dwarpal/internal/ingest"
	"github.com/PramodTKodag/dwarpal/internal/store"
)

const tokenPrefix = "dwp_"

var errTokenExists = errors.New("an ingest token already exists; use `dwarpal token rotate` to replace it")

func newTokenCmd(g *globals) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "token",
		Short: "Manage the write-only ingest token",
		Args:  cobra.NoArgs,
	}
	cmd.AddCommand(
		&cobra.Command{
			Use:   "create",
			Short: "Create the ingest token (fails if one exists)",
			Args:  cobra.NoArgs,
			RunE:  func(c *cobra.Command, _ []string) error { return g.issueToken(c.Context(), false) },
		},
		&cobra.Command{
			Use:   "rotate",
			Short: "Replace the ingest token; the old one stops working at once",
			Args:  cobra.NoArgs,
			RunE:  func(c *cobra.Command, _ []string) error { return g.issueToken(c.Context(), true) },
		},
	)
	return cmd
}

// issueToken stores the hash of a new token and prints the token once to stdout.
func (g *globals) issueToken(ctx context.Context, replace bool) error {
	cfg, err := g.loadConfig()
	if err != nil {
		return err
	}
	st, err := store.Open(ctx, cfg.DataDir)
	if err != nil {
		return err
	}
	defer func() { _ = st.Close() }()
	if !replace {
		_, err := st.IngestTokenHash(ctx)
		switch {
		case err == nil:
			return errTokenExists
		case !errors.Is(err, store.ErrNotFound):
			return fmt.Errorf("token: %w", err)
		}
	}
	token, err := newToken()
	if err != nil {
		return err
	}
	if err := st.SetIngestTokenHash(ctx, ingest.HashToken(token)); err != nil {
		return fmt.Errorf("token: %w", err)
	}
	fmt.Fprintln(g.stdout, token)
	fmt.Fprintln(g.stderr, "Save this token now; dwarpal stores only its hash and cannot show it again.")
	return nil
}

// newToken returns "dwp_" + base64url(32 random bytes).
func newToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("token: %w", err)
	}
	return tokenPrefix + base64.RawURLEncoding.EncodeToString(b), nil
}
```

In `cmd/dwarpal/root.go`, register the command:

```go
	root.AddCommand(newServeCmd(g), newTokenCmd(g), newVersionCmd(g))
```

- [ ] **Step 4: Run the tests**

```bash
CGO_ENABLED=0 go test ./cmd/dwarpal/ && golangci-lint run ./cmd/...
```

Expected: `ok`, `0 issues.`

- [ ] **Step 5: Commit**

```bash
git add cmd/dwarpal
git commit -m "feat: add token create and rotate commands"
```

---
## Task 14: `dwarpal healthcheck` (shell)

**Files:**
- Create: `cmd/dwarpal/healthcheck.go`, `cmd/dwarpal/healthcheck_test.go`
- Modify: `cmd/dwarpal/root.go`

**What the command does** (Docker contract, "Health"):
- It loads config, then GETs `/healthz` on the loopback form of `listen` and exits 0 or 1.
- Wildcard hosts (`""`, `0.0.0.0`, `::`) become `127.0.0.1`, and loopback hosts stay as they are. Any other host is refused, so the probe never leaves the machine.

**TLS verification:**
- The command trusts the certificates in `tls.cert_file`. Go accepts a leaf found in the root pool, so CA-issued certificates work too.
- `ServerName` is chosen in this order: `127.0.0.1` when the certificate has that IP, then `localhost`, then the first DNS name.
- Verification is never skipped, and an expired certificate fails the check.

**Client settings:**
- It uses its own `http.Transport`, which has no proxy (the zero value ignores `HTTP_PROXY`).
- Redirects are not followed, keep-alives are off and the timeout is 5 s.

**Scope:**
- This file is Dwarpal's only HTTP client. Task 1's `.golangci.yml` exempts exactly this file from the outbound-network ban.
- The tests serve the real `ingest` handler with `httptest`. `/healthz` never redacts, so the handler gets a nil redactor.

- [ ] **Step 1: Write the failing test**

`cmd/dwarpal/healthcheck_test.go`:

```go
package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"io"
	"log/slog"
	"math/big"
	"net"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/PramodTKodag/dwarpal/internal/config"
	"github.com/PramodTKodag/dwarpal/internal/ingest"
	"github.com/PramodTKodag/dwarpal/internal/store"
)

// testCert returns a self-signed server certificate for the given names and its PEM file.
func testCert(t *testing.T, dnsNames []string, ips []net.IP) (tls.Certificate, string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(time.Now().UnixNano()),
		Subject:      pkix.Name{CommonName: "dwarpal-healthcheck-test"},
		DNSNames:     dnsNames,
		IPAddresses:  ips,
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	certFile := filepath.Join(t.TempDir(), "tls.crt")
	if err := os.WriteFile(certFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600); err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, certFile
}

func TestLoopbackHost(t *testing.T) {
	tests := []struct {
		listenHost, want string
		wantErr          bool
	}{
		{"", "127.0.0.1", false},
		{"0.0.0.0", "127.0.0.1", false},
		{"::", "127.0.0.1", false},
		{"127.0.0.1", "127.0.0.1", false},
		{"::1", "::1", false},
		{"localhost", "localhost", false},
		{"10.0.0.5", "", true},
		{"dwarpal.acme.example", "", true},
	}
	for _, tt := range tests {
		got, err := loopbackHost(tt.listenHost)
		if (err != nil) != tt.wantErr || got != tt.want {
			t.Errorf("loopbackHost(%q) = %q, %v; want %q, error %v", tt.listenHost, got, err, tt.want, tt.wantErr)
		}
	}
}

func TestServerName(t *testing.T) {
	loopback := []net.IP{net.ParseIP("127.0.0.1")}
	tests := []struct {
		name    string
		dns     []string
		ips     []net.IP
		want    string
		wantErr bool
	}{
		{"loopback IP wins", []string{"dwarpal.acme.example", "localhost"}, loopback, "127.0.0.1", false},
		{"localhost next", []string{"dwarpal.acme.example", "localhost"}, nil, "localhost", false},
		{"first DNS name", []string{"dwarpal.acme.example", "ingest.acme.example"}, nil, "dwarpal.acme.example", false},
		{"no usable name", nil, []net.IP{net.ParseIP("10.0.0.5")}, "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cert, _ := testCert(t, tt.dns, tt.ips)
			leaf, err := x509.ParseCertificate(cert.Certificate[0])
			if err != nil {
				t.Fatal(err)
			}
			got, err := serverName(leaf)
			if (err != nil) != tt.wantErr || got != tt.want {
				t.Fatalf("serverName = %q, %v; want %q, error %v", got, err, tt.want, tt.wantErr)
			}
		})
	}
}

func TestNewHealthTargetPlainHTTP(t *testing.T) {
	cfg := config.Defaults()
	cfg.Listen = "127.0.0.1:4318"
	got, err := newHealthTarget(cfg)
	if err != nil || got.url != "http://127.0.0.1:4318/healthz" || got.tls != nil {
		t.Fatalf("newHealthTarget = %+v, %v", got, err)
	}
}

// healthServer serves the real ingest handler and returns the store so tests can break it.
// /healthz never redacts, so the handler gets no redactor.
func healthServer(t *testing.T, cert *tls.Certificate) (*httptest.Server, *store.Store) {
	t.Helper()
	st, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "data"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	srv := httptest.NewUnstartedServer(ingest.NewHandler(st, nil, slog.New(slog.NewTextHandler(io.Discard, nil))))
	if cert != nil {
		srv.TLS = &tls.Config{Certificates: []tls.Certificate{*cert}, MinVersion: tls.VersionTLS12}
		srv.StartTLS()
	} else {
		srv.Start()
	}
	t.Cleanup(srv.Close)
	return srv, st
}

// writeHealthConfig writes a config whose listen address is the test server's address.
func writeHealthConfig(t *testing.T, srv *httptest.Server, certFile string) string {
	t.Helper()
	body := "listen: " + srv.Listener.Addr().String() + "\ndata_dir: " + filepath.Join(t.TempDir(), "unused") + "\n"
	if certFile != "" {
		body += "tls:\n  cert_file: " + certFile + "\n  key_file: " + filepath.Join(t.TempDir(), "unused.key") + "\n"
	}
	path := filepath.Join(t.TempDir(), "dwarpal.yaml")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestHealthcheckCommand(t *testing.T) {
	loopback := []net.IP{net.ParseIP("127.0.0.1")}
	serverCert, serverCertFile := testCert(t, []string{"dwarpal.acme.example"}, loopback)
	_, otherCertFile := testCert(t, []string{"dwarpal.acme.example"}, loopback)

	t.Run("TLS healthy", func(t *testing.T) {
		srv, _ := healthServer(t, &serverCert)
		r := runCLI(t, nil, "--config", writeHealthConfig(t, srv, serverCertFile), "healthcheck")
		if r.err != nil || code(r.err) != 0 {
			t.Fatalf("healthcheck: %v (stderr %q)", r.err, r.stderr)
		}
	})
	t.Run("TLS untrusted certificate fails", func(t *testing.T) {
		srv, _ := healthServer(t, &serverCert)
		r := runCLI(t, nil, "--config", writeHealthConfig(t, srv, otherCertFile), "healthcheck")
		if code(r.err) != 1 || !strings.Contains(r.stderr, "certificate") {
			t.Fatalf("healthcheck with wrong trust: code %d, stderr %q", code(r.err), r.stderr)
		}
	})
	t.Run("plain HTTP on loopback healthy", func(t *testing.T) {
		srv, _ := healthServer(t, nil)
		r := runCLI(t, nil, "--config", writeHealthConfig(t, srv, ""), "healthcheck")
		if r.err != nil {
			t.Fatalf("healthcheck: %v", r.err)
		}
	})
	t.Run("store down fails", func(t *testing.T) {
		srv, st := healthServer(t, nil)
		if err := st.Close(); err != nil {
			t.Fatal(err)
		}
		r := runCLI(t, nil, "--config", writeHealthConfig(t, srv, ""), "healthcheck")
		if code(r.err) != 1 || !strings.Contains(r.stderr, "status 503") {
			t.Fatalf("healthcheck with store down: code %d, stderr %q", code(r.err), r.stderr)
		}
	})
	t.Run("nothing listening fails", func(t *testing.T) {
		srv, _ := healthServer(t, nil)
		path := writeHealthConfig(t, srv, "")
		srv.Close()
		if r := runCLI(t, nil, "--config", path, "healthcheck"); code(r.err) != 1 {
			t.Fatalf("healthcheck with no server: code %d", code(r.err))
		}
	})
}
```

- [ ] **Step 2: Run the test and watch it fail**

```bash
CGO_ENABLED=0 go test ./cmd/dwarpal/
```

Expected: build failure: `undefined: loopbackHost`, `undefined: serverName`, `undefined: newHealthTarget`.

- [ ] **Step 3: Implement**

`cmd/dwarpal/healthcheck.go`:

```go
package main

// This file holds Dwarpal's only HTTP client: a loopback GET of /healthz for container health
// checks. .golangci.yml exempts this one file from the outbound-network ban.

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"slices"
	"time"

	"github.com/spf13/cobra"

	"github.com/PramodTKodag/dwarpal/internal/config"
	"github.com/PramodTKodag/dwarpal/internal/ingest"
)

const healthTimeout = 5 * time.Second

var errNoServerName = errors.New("tls.cert_file has no DNS name and no 127.0.0.1 address")

func newHealthcheckCmd(g *globals) *cobra.Command {
	return &cobra.Command{
		Use:   "healthcheck",
		Short: "Exit 0 when the local dwarpal serve answers /healthz, else 1",
		Long: "Probes /healthz on the loopback form of listen. With TLS it verifies the server " +
			"certificate against tls.cert_file; it never skips verification.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := g.loadConfig()
			if err != nil {
				return err
			}
			target, err := newHealthTarget(cfg)
			if err != nil {
				return fmt.Errorf("healthcheck: %w", err)
			}
			ctx, cancel := context.WithTimeout(cmd.Context(), healthTimeout)
			defer cancel()
			if err := target.probe(ctx); err != nil {
				return fmt.Errorf("healthcheck: %w", err)
			}
			return nil
		},
	}
}

// healthTarget is the loopback URL of /healthz and, with TLS, the verifying client config.
type healthTarget struct {
	url string
	tls *tls.Config
}

func newHealthTarget(cfg config.Config) (healthTarget, error) {
	host, port, err := net.SplitHostPort(cfg.Listen)
	if err != nil {
		return healthTarget{}, fmt.Errorf("listen %q: %w", cfg.Listen, err)
	}
	host, err = loopbackHost(host)
	if err != nil {
		return healthTarget{}, err
	}
	addr := net.JoinHostPort(host, port)
	if cfg.TLS.CertFile == "" {
		return healthTarget{url: "http://" + addr + ingest.HealthPath}, nil
	}
	tlsConfig, err := verifyingTLSConfig(cfg.TLS.CertFile)
	if err != nil {
		return healthTarget{}, err
	}
	return healthTarget{url: "https://" + addr + ingest.HealthPath, tls: tlsConfig}, nil
}

// loopbackHost maps the listen host to the address the probe dials: wildcard hosts become
// 127.0.0.1, loopback hosts stay. Any other host is refused, so the probe never leaves the machine.
func loopbackHost(host string) (string, error) {
	switch {
	case host == "" || host == "0.0.0.0" || host == "::":
		return "127.0.0.1", nil
	case config.IsLoopbackHost(host):
		return host, nil
	default:
		return "", fmt.Errorf("listen host %q is neither a wildcard nor loopback; healthcheck probes loopback only", host)
	}
}

// verifyingTLSConfig trusts the certificates in the server's own cert file and names the server
// by the leaf certificate's loopback identity, so verification is real.
func verifyingTLSConfig(certFile string) (*tls.Config, error) {
	raw, err := os.ReadFile(certFile) //nolint:gosec // G304: the operator chooses the cert path
	if err != nil {
		return nil, fmt.Errorf("read tls.cert_file: %w", err)
	}
	pool := x509.NewCertPool()
	var leaf *x509.Certificate
	for block, rest := pem.Decode(raw); block != nil; block, rest = pem.Decode(rest) {
		if block.Type != "CERTIFICATE" {
			continue
		}
		cert, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			return nil, fmt.Errorf("parse tls.cert_file: %w", err)
		}
		if leaf == nil {
			leaf = cert
		}
		pool.AddCert(cert)
	}
	if leaf == nil {
		return nil, errors.New("tls.cert_file holds no PEM certificate")
	}
	name, err := serverName(leaf)
	if err != nil {
		return nil, err
	}
	return &tls.Config{RootCAs: pool, ServerName: name, MinVersion: tls.VersionTLS12}, nil
}

// serverName prefers 127.0.0.1, then localhost, then the first DNS name in the certificate.
func serverName(leaf *x509.Certificate) (string, error) {
	if slices.ContainsFunc(leaf.IPAddresses, func(ip net.IP) bool { return ip.Equal(net.IPv4(127, 0, 0, 1)) }) {
		return "127.0.0.1", nil
	}
	if slices.Contains(leaf.DNSNames, "localhost") {
		return "localhost", nil
	}
	if len(leaf.DNSNames) > 0 {
		return leaf.DNSNames[0], nil
	}
	return "", errNoServerName
}

// probe GETs the health URL without proxies, redirects or keep-alives and wants 200.
func (t healthTarget) probe(ctx context.Context) error {
	client := &http.Client{
		Transport: &http.Transport{TLSClientConfig: t.tls, DisableKeepAlives: true},
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, t.url, nil)
	if err != nil {
		return fmt.Errorf("build request: %w", err)
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("GET %s: %w", t.url, err)
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<10))
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("GET %s: status %d", t.url, resp.StatusCode)
	}
	return nil
}
```

In `cmd/dwarpal/root.go`, register the command:

```go
	root.AddCommand(newServeCmd(g), newTokenCmd(g), newHealthcheckCmd(g), newVersionCmd(g))
```

- [ ] **Step 4: Run the tests and the lint scope check**

```bash
CGO_ENABLED=0 go test ./cmd/dwarpal/ && CGO_ENABLED=1 go test -race ./cmd/dwarpal/ && golangci-lint run ./...
```

Expected: `ok` twice, `0 issues.`

- [ ] **Step 5: Commit**

```bash
git add cmd/dwarpal
git commit -m "feat: add healthcheck command with verified loopback TLS probe"
```

---
## Task 15: Docker image and Compose (shell)

**Files:**
- Create: `Dockerfile`, `.dockerignore`, `compose.yaml`

**Image:**
- The build stage runs on `$BUILDPLATFORM` and cross-compiles with `GOOS=$TARGETOS GOARCH=$TARGETARCH`, so multi-arch builds never emulate.
- The build image `golang:1.26` at the pinned digest ships go1.26.11 and sets `GOTOOLCHAIN=local`, matching `go.mod`.
- The runtime is distroless `static-debian13:nonroot` with `USER nonroot` (65532). It contains no shell and no package manager.
- `/var/lib/dwarpal` is created owned by 65532 with mode 0700.
  - `COPY --chmod=0700` is required: a plain `COPY` of a directory creates the target as 0755, and `store.Open` then refuses it with `ErrInsecurePermissions`.
  - A new named volume copies this owner and mode on first mount.
- `.dockerignore` keeps `.git`, `.env*`, keys, certs, databases, `dwarpal.yaml` and `tls/` out of the build context.

**Compose:**
- The service uses the contract's hardening: `read_only`, `cap_drop: [ALL]`, `no-new-privileges` and `restart: unless-stopped`.
- It has both `image: ${DWARPAL_IMAGE:-ghcr.io/pramodtkodag/dwarpal:dev}` and `build: .`. `make docker-build` tags that same default name.
- The host port defaults to 4318, the OTLP/HTTP port; `DWARPAL_PORT` overrides it. This came up during verification: a local collector (Jaeger) already held host port 4318.
- The health check polls every 2 s during a 30 s start period, then every 30 s, so `up --wait` returns within seconds.

**Why compose.yaml says TLS is required:**
- `config.Validate` allows plain HTTP only on loopback. Inside a container, loopback cannot be reached from the host or any laptop.
- A container that receives telemetry therefore listens on `:4318` with TLS.
- The rule is not weakened for containers.

**How the e2e test reaches the server, and why** (`.github/scripts/docker-e2e.sh`, from Task 1):
- Chosen: TLS with a throwaway certificate generated by `openssl` (SANs `localhost` and `127.0.0.1`).
  - The container listens on `:4318` with TLS, the only shape that works for operators.
  - The host reaches it through the published port with `curl --cacert`, so verification is real.
  - `dwarpal healthcheck` verifies the same certificate inside the container.
- Rejected: plain HTTP on in-container `127.0.0.1`, with curl run from a sidecar sharing the network namespace. It would:
  - test a configuration no operator can use;
  - skip the TLS listener and the healthcheck's certificate checks;
  - need a second, unpinned curl image, since distroless has no curl.

**What the e2e test checks:**
1. `version` prints the contract line.
2. `docker compose run --rm dwarpal token create` prints a well-formed token.
3. `up --wait` reaches `healthy`, and `docker compose exec dwarpal /dwarpal healthcheck` exits 0.
4. `GET /healthz` returns `ok`.
5. The shared fixture POST returns 200; a wrong token returns 401.
6. The token never appears in the container logs.
7. After a graceful stop, which checkpoints the WAL, `docker compose cp` copies the data dir out. `python3`'s stdlib `sqlite3` then asserts the exact three rows.

**Isolation and cleanup:**
- The test uses its own temp dir and a Compose project named `dwarpal-e2e-<pid>`. On exit it runs `docker compose down --volumes` for that project only, then removes the temp dir.
- It runs the locally built image with `--pull never`.

**Manual health check:** run `docker compose exec dwarpal /dwarpal healthcheck`, never `run --rm`. A one-off container has its own loopback, where nothing listens.

**Export output:** export output goes to `<out>/export-<timestamp>/`. That is Plan 3's code; Plan 1 does not touch export.

- [ ] **Step 1: Watch the e2e test fail (no Dockerfile yet)**

```bash
make docker-e2e
```

Expected: `docker build` fails: `failed to read dockerfile: open Dockerfile: no such file or directory`.

- [ ] **Step 2: Write the image and Compose files**

`Dockerfile`:

```dockerfile
# syntax=docker/dockerfile:1
# One image for local runs, CI and release (shared contracts, "Docker").

FROM --platform=$BUILDPLATFORM golang:1.26@sha256:dd1390438221f8eeb6ac8d2c298a22a55a7212a09d2e66bee100f6103e036d62 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
# Cross-compile on the build platform; never emulate the target.
ARG TARGETOS
ARG TARGETARCH
# DATE is RFC 3339 UTC, e.g. 2026-12-08T10:00:00Z.
ARG VERSION=dev
ARG COMMIT=
ARG DATE=
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath \
      -ldflags "-X main.version=${VERSION} -X main.commit=${COMMIT} -X main.date=${DATE}" \
      -o /out/dwarpal ./cmd/dwarpal \
 && mkdir -p /out/data \
 && chmod 0700 /out/data

FROM gcr.io/distroless/static-debian13:nonroot@sha256:8ce6dd87e9823c5b48dcfb2c8604714ccb351ce59607327bcc4957448da279b5
COPY --from=build /out/dwarpal /dwarpal
COPY --from=build --chown=65532:65532 --chmod=0700 /out/data /var/lib/dwarpal
ENV DWARPAL_CONFIG=/etc/dwarpal/dwarpal.yaml
USER nonroot
EXPOSE 4318
VOLUME /var/lib/dwarpal
ENTRYPOINT ["/dwarpal"]
CMD ["serve"]
```

`.dockerignore`:

```text
# Keep secrets, runtime data and build output out of the build context.
.git
.github
.claude
bin
dist
dwarpal-out
tls
dwarpal.yaml
**/*.db
**/*.db-wal
**/*.db-shm
**/*.pem
**/*.key
**/.env
**/.env.*
```

`compose.yaml`:

```yaml
# Dwarpal ingest server.
#
# TLS is required here. dwarpal serves plain HTTP only on a loopback address (ADR 0012), and
# loopback inside a container cannot be reached from outside it. So listen on ":4318" with TLS:
#
#   ./dwarpal.yaml   listen: ":4318"
#                    data_dir: /var/lib/dwarpal
#                    tls:
#                      cert_file: /etc/dwarpal/tls/cert.pem
#                      key_file: /etc/dwarpal/tls/key.pem
#   ./tls/           cert.pem and key.pem, readable by uid 65532 (the image's nonroot user), e.g.
#                    sudo chown 65532:65532 tls/key.pem && chmod 0400 tls/key.pem
#
# Operators:     DWARPAL_IMAGE=<release image> docker compose pull && docker compose up -d --no-build
# Contributors:  docker compose up --build
# First token:   docker compose run --rm dwarpal token create
# Health:        docker compose exec dwarpal /dwarpal healthcheck
#                (exec, not run: a one-off container has its own loopback, where nothing listens)
services:
  dwarpal:
    image: ${DWARPAL_IMAGE:-ghcr.io/pramodtkodag/dwarpal:dev}
    build: .
    command: ["serve"]
    ports:
      # Host port defaults to 4318, the OTLP/HTTP port; set DWARPAL_PORT if a local collector holds it.
      - "${DWARPAL_PORT:-4318}:4318"
    volumes:
      - dwarpal-data:/var/lib/dwarpal
      - ./dwarpal.yaml:/etc/dwarpal/dwarpal.yaml:ro
      - ./tls:/etc/dwarpal/tls:ro
    read_only: true
    cap_drop: [ALL]
    security_opt: ["no-new-privileges:true"]
    restart: unless-stopped
    healthcheck:
      test: ["CMD", "/dwarpal", "healthcheck"]
      interval: 30s
      timeout: 10s
      retries: 3
      start_period: 30s
      start_interval: 2s

volumes:
  dwarpal-data:
```

- [ ] **Step 3: Run the container end-to-end test**

```bash
make docker-e2e
```

Expected: build output, then `docker-e2e: version`, `throwaway TLS certificate and config`, `token create`, `serve until healthy`, `ingest`, `stored rows`, and finally `docker-e2e: PASS`. Afterwards `docker volume ls -q | grep dwarpal-e2e` prints nothing. If host port 14318 is taken, run `DWARPAL_PORT=<free port> make docker-e2e`.

- [ ] **Step 4: Check the cross-compiled image and the version metadata**

```bash
docker buildx build --platform linux/amd64 --load \
  --build-arg VERSION=1.2.3 --build-arg COMMIT=abc123 --build-arg DATE=2026-12-08T10:00:00Z \
  -t dwarpal-xbuild:amd64 .
docker image inspect -f '{{.Architecture}}' dwarpal-xbuild:amd64
docker run --rm --platform linux/amd64 dwarpal-xbuild:amd64 version
docker rmi dwarpal-xbuild:amd64
```

Expected: `amd64`, then exactly `dwarpal 1.2.3 (abc123, 2026-12-08T10:00:00Z)`. On an arm64 machine the build is native Go cross-compilation; only the final `docker run` uses emulation.

- [ ] **Step 5: Commit**

```bash
git add Dockerfile .dockerignore compose.yaml
git commit -m "build: add distroless Docker image and hardened Compose service"
```

---
## Task 16: End-to-end run, full check and pull request

**Files:** none created. This task runs the real binary.

- [ ] **Step 1: Full check, including the container test CI runs**

```bash
make check && make docker-e2e
```

Expected: every `check` target passes, ending with `No vulnerabilities found.`, then `docker-e2e: PASS`.

- [ ] **Step 2: Run the binary end to end**

```bash
E="$(mktemp -d)"
printf 'listen: 127.0.0.1:14318\ndata_dir: %s/data\n' "$E" > "$E/dwarpal.yaml"
./bin/dwarpal version
TOKEN="$(./bin/dwarpal --config "$E/dwarpal.yaml" token create)"
echo "token length: ${#TOKEN}"
./bin/dwarpal --config "$E/dwarpal.yaml" serve 2> "$E/serve.log" &
SERVE_PID=$!
sleep 1
curl -sS -o /dev/null -w '%{http_code}\n' \
  -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  --data-binary @testdata/traces/claude_code_tool_events.json http://127.0.0.1:14318/v1/logs
curl -sS -o /dev/null -w '%{http_code}\n' \
  -H 'Authorization: Bearer dwp_wrong' -H 'Content-Type: application/json' \
  --data-binary @testdata/traces/claude_code_tool_events.json http://127.0.0.1:14318/v1/logs
kill -TERM "$SERVE_PID"; wait "$SERVE_PID"
cat "$E/serve.log"
sqlite3 "$E/data/events.db" 'SELECT tool_use_id, tool_name, repo, repo_path, decision, decision_source FROM tool_calls ORDER BY tool_use_id'
ls -l "$E/data"
rm -rf "$E"
```

Expected:
- `version` prints `dwarpal dev (<commit>, <date>)`, with the commit and date taken from git build info.
- `token create` prints `Save this token now; dwarpal stores only its hash and cannot show it again.` on stderr, then the script prints `token length: 47`.
- The first `curl` prints `200`; the second prints `401`.
- `serve.log` holds JSON lines: `dwarpal serving` (`"tls":false`), `retention cleanup`, `ingest rejected request` (`"status":401`) and `dwarpal stopped`.
- The `sqlite3` query prints:

```
toolu_01|Bash|github.com/acme/frontend||accept|user_temporary
toolu_02|Edit|github.com/acme/frontend|src/app.ts|accept|config
toolu_03|Read|github.com/acme/frontend||reject|user_reject
```

- The data dir lists `events.db` and `state.db` with mode `-rw-------`. `-wal` and `-shm` files may also appear, with the same mode.

- [ ] **Step 3: Push and open the pull request**

```bash
git push -u origin feat/plan-1-foundation-and-ingest
gh pr create --base main --title "Plan 1: foundation and ingest" --body-file - <<'EOF'
## Summary
- Guard rails: `make check`, archtest import table, golangci-lint (forbidigo, depguard, gocyclo), `commit-msg` hook, CI job `check`, AGENTS.md, Claude Code edit-deny on guard files.
- `toolcall`, `config`, `store` (calls and state), `repopath`, `redact`, `ingest` (decode, handler, server).
- `dwarpal serve`, `dwarpal token create|rotate`, `dwarpal healthcheck`, `dwarpal version`; `GET /healthz`.
- Distroless nonroot `Dockerfile` (cross-compiling, digest-pinned), hardened `compose.yaml`, `make docker-build`, `make docker-e2e`; CI runs the container e2e over TLS.

## Verification
- `make check` and `make docker-e2e` pass locally.
- End-to-end: real binary, token, `curl` of the shared fixture → 200, wrong token → 401, three calls stored with repo-relative paths, files 0600.
- Privacy canary test fails when masking is removed (checked by hand, then reverted).

## Owner-applied guard edits
`docs/adr/` is edit-denied to agents. Please add these `## Enforced by` sections (above `## Alternatives rejected`); `internal/archtest` then checks every path exists:

(paste the four blocks from Plan 1, Task 16, Step 3)

## Notes for the owner
- archtest follows the shared contracts where they extend design.md section 10: `rules` → `toolcall`, `export` → `denylist`.
- `make check` runs tests twice: `CGO_ENABLED=0` (contract) and `CGO_ENABLED=1 -race` (the race detector needs cgo). Builds stay `CGO_ENABLED=0`.
- `go.mod` pins `toolchain go1.26.11`; go1.26.5 fails govulncheck.
- The container e2e uses TLS with a throwaway `openssl` cert: plain HTTP is loopback-only, so TLS is the only reachable container setup.
EOF
gh pr checks --watch
```

Replace the placeholder line in the body with these four blocks:

`docs/adr/0002-opentelemetry-ingest.md`:

```markdown
## Enforced by

- `internal/ingest/decode_test.go` (protobuf, JSON and gzip decoding; size limits; fuzz target)
- `internal/ingest/server_test.go`
```

`docs/adr/0007-privacy-by-keep-list.md`:

```markdown
## Enforced by

- `internal/ingest/privacy_test.go` (planted secret, email and file content never reach the database, logs or responses)
- `internal/redact` (keep-list, masking, pseudonym and fuzz tests)
- `internal/ingest/server_test.go` (retention job)
```

`docs/adr/0012-tls-and-ingest-token.md`:

```markdown
## Enforced by

- `internal/config/config_test.go` (TLS both-or-neither; plain HTTP only on loopback)
- `internal/ingest/server_test.go` (TLS 1.2 minimum)
- `internal/ingest/handler_test.go` (bearer token checked against the stored hash)
- `cmd/dwarpal/healthcheck_test.go` (the healthcheck verifies the server certificate and probes loopback only)
```

`docs/adr/0015-repo-path-resolution.md`:

```markdown
## Enforced by

- `internal/repopath/repopath_test.go`
```

Expected: `gh pr create` prints the PR URL, and `gh pr checks` reports `check` as passing. Report the URL and check status to the owner. Do not merge.

---

## Self-review against the contracts

| Contract item | Where |
|---|---|
| `toolcall` types, consts, `HumanApproved`, `HumanRejected`, `NormalizeRepoURL`, `ErrInvalidRepoURL`, `RepoName` | Task 3 |
| `config.Config` fields, YAML tags, defaults, `Load` (strict), `Validate` rules | Task 4 |
| `store.Open`, modes, WAL, `busy_timeout`, `foreign_keys`, goose migrations, `ErrBusy`, `ErrNotFound`, `ErrInsecurePermissions` | Task 5 |
| `UpsertCalls` (one `BEGIN IMMEDIATE` transaction, merge), `CallsSince` (`iter.Seq2`, ordered), `DeleteCallsBefore` | Task 6 |
| `HMACKey`, `SetIngestTokenHash`, `IngestTokenHash` | Task 7 |
| `repopath.Resolve` | Task 8 |
| `redact.Event`, `New`, `ErrShortKey`, `Redact`, `MaskSecrets` | Task 9 |
| `ingest.MaxBodyBytes`, `Decode`, three errors | Task 10 |
| `ingest.NewHandler`, statuses, `HashToken` | Task 11 |
| `ingest.Serve`, TLS or loopback, retention, 10 s shutdown | Task 12 |
| `store.Ping`, `GET /healthz` (no auth, 200 `ok` / 503) | Tasks 5, 11 |
| `dwarpal healthcheck` (loopback, verified TLS, exit 0/1, forbidigo exception scoped to one file) | Tasks 1, 14 |
| Docker: Dockerfile (digests, cross-compile, nonroot, 0700 data dir, ldflags), `compose.yaml`, CI container e2e | Tasks 1, 15 |
| `cmd/dwarpal` `main` and `run`, global flags, lazy config, `version` metadata, tokens, exit codes 0 and 1 | Tasks 2, 12, 13, 14 |
| Guard checks: archtest, forbidigo, depguard, `CGO_ENABLED=0`, canary, `commit-msg` and CI grep | Tasks 1, 11 |

Exit code 2 (replay not passed or over-broad rules) arrives with `replay` and `export` in Plan 3, which extends `code()`.
