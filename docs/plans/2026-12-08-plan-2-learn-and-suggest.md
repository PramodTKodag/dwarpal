# Learn and suggest Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Turn stored tool calls into a deterministic, evidence-backed suggestion set of least-privilege Claude Code permission rules (with a drift summary and deny-list conflicts), save it, and print it with `dwarpal suggest`.

**Architecture:** Functional core, imperative shell. Four pure core packages do the work: `bashcmd` splits shell commands, `rules` parses rules and matches calls with Claude Code semantics, `denylist` holds the curated deny list, and `learn` turns a call history into a `SuggestionSet`. The shell is thin: `store` saves suggestion sets in `state.db`, `jobs` takes the job lock, reads settings files and repo checkouts without a `git` binary and calls `learn`, and `cmd/dwarpal` adds the `suggest` command.

**Tech Stack:** Go 1.26, `mvdan.cc/sh/v3/syntax` v3.15.0, `go.yaml.in/yaml/v3` v3.0.6, `github.com/gofrs/flock` v0.13.2, `modernc.org/sqlite` + goose (from Plan 1), cobra (from Plan 1), `go-cmp` v0.7.0 in tests.

**Spec:** [`docs/design.md`](../design.md) and [`docs/plans/2026-12-08-shared-contracts.md`](2026-12-08-shared-contracts.md). Read both before starting. The contracts file pins every exported name used here; if a contract looks wrong, stop and ask, never diverge silently.

## Global Constraints

Copied from the shared contracts. Every task's requirements include this section.

- **Module:** `github.com/PramodTKodag/dwarpal`
- **Go:** `go 1.26` in `go.mod`. Local toolchain is `go1.26.5`.
- **Dependencies:** pinned versions. Plan tasks run `go get <module>@<version>` exactly as listed. Plan 2 adds `mvdan.cc/sh/v3@v3.15.0` (only `mvdan.cc/sh/v3/syntax`) and `github.com/gofrs/flock` (latest stable; `v0.13.2` at time of writing, check with `go list -m -versions`). `go.yaml.in/yaml/v3` `v3.0.6` and `github.com/google/go-cmp` `v0.7.0` come from Plan 1. Nothing else gets added without an ADR.
- **No cgo.** Every build and test command in CI runs with `CGO_ENABLED=0`.
- **Lint:** golangci-lint v2 (`version: "2"` config). Local version is 2.15.0.
- **Logging:** `log/slog` only. Never log commands, paths, tokens, emails or attribute values.
- **Errors:** wrap with `fmt.Errorf("<op>: %w", err)`. Sentinel errors are `var ErrX = errors.New("...")` in the owning package.
- **Tests:**
  - Standard `testing` plus `go-cmp`. Table-driven.
  - Goldens live in `<pkg>/testdata/*.golden` and update only via `go test ./internal/<pkg> -update`. Each package with goldens declares `var update = flag.Bool("update", false, "update golden files")` in its `_test.go`.
  - Fuzz targets are named `FuzzXxx`.
  - `make check` runs the suite twice: `CGO_ENABLED=0 go test ./...` (the contract) and `CGO_ENABLED=1 go test -race ./...` (the race detector needs cgo). Builds stay `CGO_ENABLED=0`. Task test steps below run both.
  - `cmd/dwarpal` goldens update via `go test ./cmd/dwarpal -update`; Plan 2's Task 10 declares the single `update` flag in `cmd/dwarpal/golden_test.go`; later plans reuse it.
- **Commits:** Conventional Commits (`feat:`, `test:`, `chore:`, `docs:`, `build:`, `ci:`). **No AI attribution**: no `Co-Authored-By`, `Assisted-by` or "Generated with" lines. The `commit-msg` hook from Plan 1 enforces this.
- **Purity:**
  - Core packages may not call `time.Now`, `os.*`, `math/rand*`, `crypto/rand`, `os/exec`, or `net*`. They receive values instead.
  - Core packages: `toolcall`, `bashcmd`, `rules`, `redact`, `repopath`, `denylist`, `learn`, `replay`, `export`.
- **Dependency direction:** exactly as in design.md section 10, "Dependency rules". `archtest` holds the full table from Plan 1 onward.
- **Lint limits from Plan 1's `.golangci.yml`:** `gocyclo` max 15 per function; `gosec` on; every `//nolint` names the linter and gives a reason (`nolintlint`). Core-purity `forbidigo` rules skip `_test.go` files.
- **Docker:** the release image is distroless. Nothing in Plan 2 may exec an external binary (no `git`, no shell).
- **Guard files** (`.golangci.yml`, `internal/archtest/**`, CI workflows, `docs/adr/**`) are protected. Never edit them in this plan. If a guard check fails on code from this plan, stop and ask.

## Executor workflow

- Work on branch `feat/plan-2-learn-and-suggest`, created from the up-to-date default branch after Plan 1 is merged: `git switch -c feat/plan-2-learn-and-suggest`.
- One commit per task, Conventional Commits, no AI attribution, never `--no-verify`.
- Never push to `main`. Never merge. The last task opens a PR with `gh pr create` and stops.
- Run every command from the repo root.

## File structure

| File | Responsibility |
|---|---|
| `internal/bashcmd/split.go` | Parse a command line with `mvdan.cc/sh/v3/syntax` and split it into simple commands |
| `internal/bashcmd/wrappers.go` | Wrapper stripping (`timeout`, `nice`, …) and runner detection (`npx`, `sh`, …) |
| `internal/bashcmd/prefix.go` | Learnable prefix of one command via the built-in depth table |
| `internal/rules/rule.go` | `Rule`, `Behavior`, `Outcome`, `Parse`, `String` |
| `internal/rules/layers.go` | `Set`, `Scope`, `ScopedRule`, `Layers`, `CompareScoped` |
| `internal/rules/evaluate.go` | `Evaluate`: deny → ask → allow over company + repo layers |
| `internal/rules/bash.go` | Bash rule matching |
| `internal/rules/path.go` | Read/Edit path rule matching (anchors, globs, tool coverage) |
| `internal/rules/settings.go` | `FromSettingsJSON` |
| `internal/denylist/builtin.yaml` | Curated built-in deny list |
| `internal/denylist/denylist.go` | `Builtin`, `Parse`, `Effective` |
| `internal/learn/types.go` | `Params`, `Suggestion`, `SuggestionSet`, … `SuggestionID`, `Apply` |
| `internal/learn/generalize.go` | Call → candidate rule generalization |
| `internal/learn/learn.go` | `Learn`: evidence, scope, gates, conflicts |
| `internal/learn/drift.go` | Drift summary |
| `internal/learn/render.go` | `RenderText` for `dwarpal suggest` |
| `testdata/traces/basic.jsonl` | Shared fixture trace (Plan 3 reuses it) |
| `internal/store/migrations/state/00002_suggestion_sets.sql` | `suggestion_sets` table |
| `internal/store/suggestions.go` | `SaveSuggestionSet`, `LatestSuggestionSet` |
| `internal/jobs/lock.go` | `Options`, `ErrLocked`, `WithLock` |
| `internal/jobs/gitconfig.go` | Strict reader for `[remote "origin"] url` |
| `internal/jobs/repos.go` | `DiscoverRepos`, `LoadExisting` |
| `internal/jobs/suggest.go` | `Suggest` |
| `cmd/dwarpal/suggest.go` | `dwarpal suggest` |

---

### Task 1: `bashcmd` — split, wrappers, prefix, fuzz

**Files:**
- Create: `internal/bashcmd/split.go`, `internal/bashcmd/wrappers.go`, `internal/bashcmd/prefix.go`
- Test: `internal/bashcmd/split_test.go`, `internal/bashcmd/prefix_test.go`
- Modify: `go.mod`, `go.sum`

**Interfaces:**
- Consumes: nothing from earlier tasks.
- Produces:
  - `type Command struct { Text string; Words []string; EnvAssigned bool; Generalizable bool }`
  - `var ErrUnparseable = errors.New("unparseable command")`
  - `func Split(src string) ([]Command, error)` — splits on `&&`, `||`, `;`, `|`, `|&`, `&`, newlines; descends into subshells and `$(...)`; strips wrappers. `Text` is the source of the remaining words only (no env assignments, no redirects).
  - `func Prefix(c Command) (string, bool)`

Semantics worth knowing before reading the code:
- `Generalizable` is false for: any non-literal word (`$VAR`, `$(...)`, globs stay literal), env assignments, redirects to a file other than `/dev/null`, runners (`npx`, `bunx`, `pnpx`, `uvx`, `pnpm dlx`, `yarn dlx`, `docker exec|run`, `kubectl exec`, `devbox run`, shells, `env`, `sudo`, `doas`, `eval`, `exec`, `source`, `.`, `xargs` with flags) and `find` with `-exec`, `-execdir`, `-ok`, `-okdir` or `-delete`.
- Declarations, `[[ ]]`, `(( ))` and `let` are returned as commands but are never generalizable.
- `Prefix` uses a depth table: depth 1 for read-only tools (`ls`, `cat`, `grep`, …), depth 2 for `git`, `npm`, `go`, `make`, …, depth 3 for `npm run`, `gh pr`, `docker compose`, …. Unknown commands use depth 2 but only when the first argument looks like a subcommand (`^[A-Za-z0-9][A-Za-z0-9_:-]*$`) or there are no arguments. A known command must reach its depth or end there.

- [ ] **Step 1: Add the parser dependency**

Run: `go get mvdan.cc/sh/v3@v3.15.0`
Expected: `go.mod` lists `mvdan.cc/sh/v3 v3.15.0`.

- [ ] **Step 2: Write the failing tests**

`internal/bashcmd/split_test.go`:

```go
package bashcmd

import (
	"errors"
	"testing"

	"github.com/google/go-cmp/cmp"
)

func TestSplit(t *testing.T) {
	tests := []struct {
		name string
		src  string
		want []Command
	}{
		{
			name: "single command",
			src:  "npm run test -- --watch",
			want: []Command{{Text: "npm run test -- --watch", Words: []string{"npm", "run", "test", "--", "--watch"}, Generalizable: true}},
		},
		{
			name: "compound operators",
			src:  "git add . && git commit -m 'msg' || echo no; ls | wc -l & pwd\ndate",
			want: []Command{
				{Text: "git add .", Words: []string{"git", "add", "."}, Generalizable: true},
				{Text: "git commit -m 'msg'", Words: []string{"git", "commit", "-m", "msg"}, Generalizable: true},
				{Text: "echo no", Words: []string{"echo", "no"}, Generalizable: true},
				{Text: "ls", Words: []string{"ls"}, Generalizable: true},
				{Text: "wc -l", Words: []string{"wc", "-l"}, Generalizable: true},
				{Text: "pwd", Words: []string{"pwd"}, Generalizable: true},
				{Text: "date", Words: []string{"date"}, Generalizable: true},
			},
		},
		{
			name: "pipe with stderr",
			src:  "make build |& tee",
			want: []Command{
				{Text: "make build", Words: []string{"make", "build"}, Generalizable: true},
				{Text: "tee", Words: []string{"tee"}, Generalizable: true},
			},
		},
		{
			name: "command substitution is descended into",
			src:  "echo $(git rev-parse HEAD)",
			want: []Command{
				{Text: "echo $(git rev-parse HEAD)"},
				{Text: "git rev-parse HEAD", Words: []string{"git", "rev-parse", "HEAD"}, Generalizable: true},
			},
		},
		{
			name: "subshell is descended into",
			src:  "(cd web && npm ci)",
			want: []Command{
				{Text: "cd web", Words: []string{"cd", "web"}, Generalizable: true},
				{Text: "npm ci", Words: []string{"npm", "ci"}, Generalizable: true},
			},
		},
		{
			name: "wrappers are stripped",
			src:  "timeout -s KILL 30 nice -n 5 nohup go test ./...",
			want: []Command{{Text: "go test ./...", Words: []string{"go", "test", "./..."}, Generalizable: true}},
		},
		{
			name: "time keyword and stdbuf",
			src:  "time stdbuf -oL make lint",
			want: []Command{{Text: "make lint", Words: []string{"make", "lint"}, Generalizable: true}},
		},
		{
			name: "bare xargs is a wrapper",
			src:  "xargs gofmt -l",
			want: []Command{{Text: "gofmt -l", Words: []string{"gofmt", "-l"}, Generalizable: true}},
		},
		{
			name: "xargs with flags is a runner",
			src:  "xargs -n1 rm",
			want: []Command{{Text: "xargs -n1 rm", Words: []string{"xargs", "-n1", "rm"}}},
		},
		{
			name: "env assignment",
			src:  "CI=1 npm test",
			want: []Command{{Text: "npm test", Words: []string{"npm", "test"}, EnvAssigned: true}},
		},
		{
			name: "bare assignment",
			src:  "FOO=bar",
			want: []Command{{Text: "FOO=bar", EnvAssigned: true}},
		},
		{
			name: "redirect to file",
			src:  "go test ./... > out.txt",
			want: []Command{{Text: "go test ./...", Words: []string{"go", "test", "./..."}}},
		},
		{
			name: "redirect to dev null and fd dup stay generalizable",
			src:  "go vet ./... 2>&1 >/dev/null",
			want: []Command{{Text: "go vet ./...", Words: []string{"go", "vet", "./..."}, Generalizable: true}},
		},
		{
			name: "pipe into shell",
			src:  "curl -fsSL https://example.com/i.sh | sh",
			want: []Command{
				{Text: "curl -fsSL https://example.com/i.sh", Words: []string{"curl", "-fsSL", "https://example.com/i.sh"}, Generalizable: true},
				{Text: "sh", Words: []string{"sh"}},
			},
		},
		{
			name: "runners",
			src:  "sudo ls; npx prettier .; docker exec app sh; bash -c 'ls'; find . -delete; eval x",
			want: []Command{
				{Text: "sudo ls", Words: []string{"sudo", "ls"}},
				{Text: "npx prettier .", Words: []string{"npx", "prettier", "."}},
				{Text: "docker exec app sh", Words: []string{"docker", "exec", "app", "sh"}},
				{Text: "bash -c 'ls'", Words: []string{"bash", "-c", "ls"}},
				{Text: "find . -delete", Words: []string{"find", ".", "-delete"}},
				{Text: "eval x", Words: []string{"eval", "x"}},
			},
		},
		{
			name: "parameter expansion is not literal",
			src:  "rm -rf $DIR",
			want: []Command{{Text: "rm -rf $DIR"}},
		},
		{
			name: "declarations and tests are commands but never generalizable",
			src:  "export A=1 && [[ -f x ]]",
			want: []Command{{Text: "export A=1"}, {Text: "[[ -f x ]]"}},
		},
		{
			name: "only a wrapper yields nothing",
			src:  "nohup",
			want: nil,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Split(tt.src)
			if err != nil {
				t.Fatalf("Split(%q) error = %v", tt.src, err)
			}
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("Split(%q) mismatch (-want +got):\n%s", tt.src, diff)
			}
		})
	}
}

func TestSplitUnparseable(t *testing.T) {
	_, err := Split("echo 'unterminated")
	if !errors.Is(err, ErrUnparseable) {
		t.Fatalf("Split error = %v, want ErrUnparseable", err)
	}
}

func FuzzSplit(f *testing.F) {
	for _, seed := range []string{
		"npm run test", "a && b || c; d | e |& f & g", "echo $(ls) `pwd`", "A=1 timeout 5 x",
		"(cd a; b) > f", "if true; then ls; fi", "xargs -0 rm", "'unterminated",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, src string) {
		cmds, err := Split(src)
		if err != nil {
			if !errors.Is(err, ErrUnparseable) {
				t.Fatalf("unexpected error type: %v", err)
			}
			return
		}
		for _, c := range cmds {
			if c.Generalizable && (c.Words == nil || c.EnvAssigned) {
				t.Fatalf("generalizable command must be literal and unassigned: %+v", c)
			}
			if p, ok := Prefix(c); ok && p == "" {
				t.Fatalf("Prefix returned ok with empty prefix for %+v", c)
			}
		}
	})
}
```

`internal/bashcmd/prefix_test.go`:

```go
package bashcmd

import "testing"

func TestPrefix(t *testing.T) {
	tests := []struct {
		src    string
		want   string
		wantOK bool
	}{
		{"npm run test -- --watch", "npm run test", true},
		{"npm run test:unit", "npm run test:unit", true},
		{"npm run", "npm run", true},
		{"npm install lodash", "npm install", true},
		{"git status --short", "git status", true},
		{"git -C web status", "", false},
		{"go test ./...", "go test", true},
		{"go mod tidy", "go mod tidy", true},
		{"docker compose up -d", "docker compose up", true},
		{"gh pr create --fill", "gh pr create", true},
		{"ls -la", "ls", true},
		{"find . -name x", "find", true},
		{"mytool sync --all", "mytool sync", true},
		{"mytool", "mytool", true},
		{"curl https://example.com", "", false},
		{"./scripts/build.sh", "", false},
		{"rm -rf build", "", false},
		{"CI=1 npm test", "", false},
		{"npx prettier .", "", false},
		{"go test ./... > out.txt", "", false},
		{"echo $(date)", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.src, func(t *testing.T) {
			cmds, err := Split(tt.src)
			if err != nil || len(cmds) == 0 {
				t.Fatalf("Split(%q) = %v, %v", tt.src, cmds, err)
			}
			got, ok := Prefix(cmds[0])
			if got != tt.want || ok != tt.wantOK {
				t.Errorf("Prefix(%q) = %q, %v; want %q, %v", tt.src, got, ok, tt.want, tt.wantOK)
			}
		})
	}
}
```

- [ ] **Step 3: Run the tests to verify they fail**

Run: `CGO_ENABLED=0 go test ./internal/bashcmd`
Expected: FAIL — build errors such as `undefined: Split` and `undefined: Prefix`.

- [ ] **Step 4: Implement**

`internal/bashcmd/split.go`:

```go
// Package bashcmd parses shell commands into simple commands the way Claude Code
// splits them for permission matching. It only parses; it never executes.
package bashcmd

import (
	"errors"
	"fmt"
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

// Command is one simple command from a (possibly compound) shell command.
type Command struct {
	Text          string   // normalized source of one simple command (wrappers stripped)
	Words         []string // literal words; nil if any word is non-literal
	EnvAssigned   bool     // leading VAR=value present
	Generalizable bool     // false if substitution, eval, redirect to file, pipe into shell, sudo, env assignment, wrapper/runner (npx, docker exec, bash -c, sh -c, xargs with flags, find -exec/-delete)
}

// ErrUnparseable is returned when src is not valid bash.
var ErrUnparseable = errors.New("unparseable command")

// Split parses src and returns every simple command in source order. It splits on
// && || ; | |& & and newlines, and descends into subshells, blocks and $(...).
func Split(src string) ([]Command, error) {
	file, err := syntax.NewParser(syntax.Variant(syntax.LangBash)).Parse(strings.NewReader(src), "")
	if err != nil {
		return nil, fmt.Errorf("split: %w", ErrUnparseable)
	}
	var cmds []Command
	syntax.Walk(file, func(node syntax.Node) bool {
		stmt, ok := node.(*syntax.Stmt)
		if !ok || stmt.Cmd == nil {
			return true
		}
		if c, ok := fromStmt(src, stmt); ok {
			cmds = append(cmds, c)
		}
		return true
	})
	return cmds, nil
}

// fromStmt converts one statement into a Command. Compound statements (if, for,
// subshells, pipelines, ...) return ok=false; Walk visits the statements inside them.
func fromStmt(src string, stmt *syntax.Stmt) (Command, bool) {
	switch cmd := stmt.Cmd.(type) {
	case *syntax.CallExpr:
		return fromCall(src, stmt, cmd)
	case *syntax.DeclClause, *syntax.TestClause, *syntax.ArithmCmd, *syntax.LetClause:
		// Real commands that Claude Code must approve, but never a learnable prefix.
		return Command{Text: source(src, cmd)}, true
	default:
		return Command{}, false
	}
}

func fromCall(src string, stmt *syntax.Stmt, call *syntax.CallExpr) (Command, bool) {
	envAssigned := len(call.Assigns) > 0
	if len(call.Args) == 0 {
		// A bare assignment such as FOO=bar.
		return Command{Text: source(src, call), EnvAssigned: envAssigned}, true
	}

	words, literal := literalWords(call.Args)
	start := 0
	if literal {
		start = wrapperEnd(words)
		if start == len(words) {
			return Command{}, false // only a wrapper, nothing to run
		}
	}

	parts := make([]string, 0, len(call.Args)-start)
	for _, w := range call.Args[start:] {
		parts = append(parts, source(src, w))
	}
	c := Command{
		Text:        strings.Join(parts, " "),
		EnvAssigned: envAssigned,
	}
	if literal {
		c.Words = words[start:]
	}
	c.Generalizable = literal && !envAssigned && !writesFile(stmt.Redirs) && !isRunner(c.Words)
	return c, true
}

func source(src string, n syntax.Node) string {
	start, end := n.Pos().Offset(), n.End().Offset()
	if end > uint(len(src)) || start >= end {
		return ""
	}
	return src[start:end]
}

// literalWords returns the unquoted value of every word, or ok=false if any word
// contains an expansion, substitution or other non-literal part.
func literalWords(args []*syntax.Word) ([]string, bool) {
	words := make([]string, 0, len(args))
	for _, w := range args {
		var b strings.Builder
		for _, part := range w.Parts {
			if !appendLiteral(&b, part) {
				return nil, false
			}
		}
		words = append(words, b.String())
	}
	return words, true
}

func appendLiteral(b *strings.Builder, part syntax.WordPart) bool {
	switch p := part.(type) {
	case *syntax.Lit:
		b.WriteString(unescape(p.Value))
		return true
	case *syntax.SglQuoted:
		if p.Dollar {
			return false // $'...' has its own escape language
		}
		b.WriteString(p.Value)
		return true
	case *syntax.DblQuoted:
		for _, inner := range p.Parts {
			lit, ok := inner.(*syntax.Lit)
			if !ok {
				return false
			}
			b.WriteString(lit.Value)
		}
		return true
	default:
		return false
	}
}

// unescape removes the backslash from \x escapes in an unquoted literal.
func unescape(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			i++
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// writesFile reports whether any redirect writes output to something other than /dev/null.
func writesFile(redirs []*syntax.Redirect) bool {
	for _, r := range redirs {
		switch r.Op {
		case syntax.RdrOut, syntax.AppOut, syntax.RdrClob, syntax.RdrAll, syntax.AppAll, syntax.RdrInOut:
			if r.Word == nil || r.Word.Lit() != "/dev/null" {
				return true
			}
		}
	}
	return false
}
```

`internal/bashcmd/wrappers.go`:

```go
package bashcmd

import (
	"slices"
	"strings"
)

// wrapperEnd returns the index of the first word after any leading wrappers
// (timeout, time, nice, nohup, stdbuf, command, builtin, noglob, bare xargs)
// and their options, matching what Claude Code strips before matching.
func wrapperEnd(words []string) int {
	i := 0
	for i < len(words) {
		n := wrapperLen(words[i:])
		if n == 0 {
			break
		}
		i += n
	}
	return min(i, len(words))
}

// wrapperLen returns how many words the wrapper at w[0] consumes, or 0 if w[0] is not a wrapper.
func wrapperLen(w []string) int {
	switch w[0] {
	case "nohup", "builtin", "noglob":
		return 1
	case "time":
		return skipFlags(w, 1, nil)
	case "command":
		if len(w) > 1 && (w[1] == "-v" || w[1] == "-V") {
			return 0 // a lookup, not a wrapper
		}
		return skipFlags(w, 1, nil)
	case "nice":
		return skipFlags(w, 1, []string{"-n", "--adjustment"})
	case "stdbuf":
		return skipFlags(w, 1, []string{"-i", "-o", "-e", "--input", "--output", "--error"})
	case "timeout":
		j := skipFlags(w, 1, []string{"-s", "-k", "--signal", "--kill-after"})
		return j + 1 // the duration
	case "xargs":
		if len(w) > 1 && strings.HasPrefix(w[1], "-") {
			return 0 // xargs with flags is a runner, not a wrapper
		}
		return 1
	default:
		return 0
	}
}

// skipFlags skips "-x" style words from index j. Flags listed in withValue consume the next word too.
func skipFlags(w []string, j int, withValue []string) int {
	for j < len(w) && strings.HasPrefix(w[j], "-") {
		if slices.Contains(withValue, w[j]) {
			j++
		}
		j++
	}
	return j
}

// runners execute arbitrary other commands, so a prefix rule on them would allow anything.
var runners = [][]string{
	{"npx"}, {"bunx"}, {"pnpx"}, {"uvx"},
	{"pnpm", "dlx"}, {"yarn", "dlx"},
	{"docker", "exec"}, {"docker", "run"}, {"kubectl", "exec"}, {"devbox", "run"},
	{"bash"}, {"sh"}, {"zsh"}, {"dash"}, {"ksh"}, {"fish"},
	{"env"}, {"sudo"}, {"doas"}, {"eval"}, {"exec"}, {"source"}, {"."},
	{"xargs"},
}

var findActions = []string{"-exec", "-execdir", "-ok", "-okdir", "-delete"}

func isRunner(words []string) bool {
	if len(words) == 0 {
		return false
	}
	for _, r := range runners {
		if len(words) >= len(r) && slices.Equal(words[:len(r)], r) {
			return true
		}
	}
	if words[0] == "find" {
		for _, w := range words[1:] {
			if slices.Contains(findActions, w) {
				return true
			}
		}
	}
	return false
}
```

`internal/bashcmd/prefix.go`:

```go
package bashcmd

import (
	"regexp"
	"slices"
	"strings"
)

// depthRule says how many leading words of a known CLI form its learnable prefix.
type depthRule struct {
	words []string
	depth int
}

// depthTable lists known CLIs. The longest matching words entry wins.
// Commands not listed use their name plus first argument.
var depthTable = []depthRule{
	// read-only basics: the command name alone
	{[]string{"cat"}, 1}, {[]string{"cd"}, 1}, {[]string{"date"}, 1}, {[]string{"df"}, 1},
	{[]string{"diff"}, 1}, {[]string{"du"}, 1}, {[]string{"echo"}, 1}, {[]string{"file"}, 1},
	{[]string{"find"}, 1}, {[]string{"grep"}, 1}, {[]string{"head"}, 1}, {[]string{"ls"}, 1},
	{[]string{"pwd"}, 1}, {[]string{"rg"}, 1}, {[]string{"sort"}, 1}, {[]string{"stat"}, 1},
	{[]string{"tail"}, 1}, {[]string{"tree"}, 1}, {[]string{"uniq"}, 1}, {[]string{"wc"}, 1},
	{[]string{"which"}, 1}, {[]string{"whoami"}, 1},
	// command + subcommand
	{[]string{"bun"}, 2}, {[]string{"cargo"}, 2}, {[]string{"docker"}, 2}, {[]string{"gh"}, 2},
	{[]string{"git"}, 2}, {[]string{"go"}, 2}, {[]string{"gradle"}, 2}, {[]string{"helm"}, 2},
	{[]string{"just"}, 2}, {[]string{"kubectl"}, 2}, {[]string{"make"}, 2}, {[]string{"mvn"}, 2},
	{[]string{"npm"}, 2}, {[]string{"pip"}, 2}, {[]string{"pnpm"}, 2}, {[]string{"poetry"}, 2},
	{[]string{"terraform"}, 2}, {[]string{"uv"}, 2}, {[]string{"yarn"}, 2},
	// command + subcommand + target
	{[]string{"bun", "run"}, 3}, {[]string{"docker", "compose"}, 3}, {[]string{"gh", "issue"}, 3},
	{[]string{"gh", "pr"}, 3}, {[]string{"gh", "run"}, 3}, {[]string{"go", "mod"}, 3},
	{[]string{"npm", "run"}, 3}, {[]string{"pnpm", "run"}, 3}, {[]string{"poetry", "run"}, 3},
	{[]string{"uv", "run"}, 3}, {[]string{"yarn", "run"}, 3},
}

// subcommandWord matches words that can safely be part of a prefix: no flags,
// paths, globs, assignments or URLs.
var subcommandWord = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_:-]*$`)

// Prefix returns the learnable prefix of c, e.g. "npm run test" for
// "npm run test -- --watch". ok=false when c is not generalizable or its
// leading words don't form a safe prefix.
func Prefix(c Command) (string, bool) {
	if !c.Generalizable || len(c.Words) == 0 || !subcommandWord.MatchString(c.Words[0]) {
		return "", false
	}
	depth, known := lookupDepth(c.Words)
	if !known {
		depth = 2
	}
	n := 1
	for n < depth && n < len(c.Words) && subcommandWord.MatchString(c.Words[n]) {
		n++
	}
	// A known CLI must reach its depth or end there; "git -C dir status" must not become "git *".
	if known && n < depth && n < len(c.Words) {
		return "", false
	}
	// An unknown command needs a subcommand-like first argument, or no arguments at all.
	if !known && n == 1 && len(c.Words) > 1 {
		return "", false
	}
	return strings.Join(c.Words[:n], " "), true
}

func lookupDepth(words []string) (int, bool) {
	best := -1
	for i, r := range depthTable {
		if len(words) >= len(r.words) && slices.Equal(words[:len(r.words)], r.words) {
			if best < 0 || len(r.words) > len(depthTable[best].words) {
				best = i
			}
		}
	}
	if best < 0 {
		return 0, false
	}
	return depthTable[best].depth, true
}
```

- [ ] **Step 5: Run the tests to verify they pass**

Run: `go mod tidy && CGO_ENABLED=0 go test ./internal/bashcmd && CGO_ENABLED=1 go test -race ./internal/bashcmd`
Expected: `ok  	github.com/PramodTKodag/dwarpal/internal/bashcmd` twice, once per run.

- [ ] **Step 6: Fuzz the splitter**

Run: `CGO_ENABLED=0 go test ./internal/bashcmd -run '^$' -fuzz FuzzSplit -fuzztime 60s`
Expected: `PASS`. If the fuzzer finds a failure it writes `internal/bashcmd/testdata/fuzz/FuzzSplit/<hash>`; fix the code, keep that file as a regression seed, and re-run.

- [ ] **Step 7: Lint and architecture check**

Run: `make check`
Expected: exit 0. `archtest` must accept `bashcmd` importing only `mvdan.cc/sh/v3/syntax` plus the standard library.

- [ ] **Step 8: Commit**

```bash
git add go.mod go.sum internal/bashcmd
git commit -m "feat(bashcmd): split shell commands and derive learnable prefixes"
```

---

### Task 2: `rules` — rule syntax and layers

**Files:**
- Create: `internal/rules/rule.go`, `internal/rules/layers.go`
- Test: `internal/rules/rule_test.go`, `internal/rules/layers_test.go`

**Interfaces:**
- Consumes: nothing from earlier tasks.
- Produces:
  - `Behavior` (`Allow`, `Ask`, `Deny`), `Outcome` (`OutcomeAllow`, `OutcomeAsk`, `OutcomeDeny`, `OutcomeNoMatch`), `Rule{Tool, Specifier}`.
  - `var ErrInvalidRule = errors.New("invalid rule")`
  - `func Parse(s string) (Rule, error)` — `Tool` or `Tool(specifier)`; a Bash trailing `:*` is normalized to ` *`.
  - `func (r Rule) String() string`
  - `Set{Allow, Ask, Deny []Rule}`, `ScopeKind` (`ScopeCompany`, `ScopeRepo`), `Scope{Kind, Repo}`, `ScopedRule{Scope, Behavior, Rule}`, `Layers{Company Set; Repos map[string]Set}`.
  - `func (l Layers) Add(sr ScopedRule) Layers` — copy, dedup.
  - `func (l Layers) Rules() []ScopedRule` — sorted by `CompareScoped`.
  - `func CompareScoped(a, b ScopedRule) int` — scope kind, repo, behavior, rule string.

- [ ] **Step 1: Write the failing tests**

`internal/rules/rule_test.go`:

```go
package rules

import (
	"errors"
	"testing"

	"github.com/google/go-cmp/cmp"
)

func TestParse(t *testing.T) {
	tests := []struct {
		in   string
		want Rule
	}{
		{"Bash", Rule{Tool: "Bash"}},
		{"Bash(npm run test *)", Rule{Tool: "Bash", Specifier: "npm run test *"}},
		{"Bash(npm run test:*)", Rule{Tool: "Bash", Specifier: "npm run test *"}},
		{"  Read(~/.ssh/**)  ", Rule{Tool: "Read", Specifier: "~/.ssh/**"}},
		{"Edit(/src/**)", Rule{Tool: "Edit", Specifier: "/src/**"}},
		{"WebFetch(domain:docs.github.com)", Rule{Tool: "WebFetch", Specifier: "domain:docs.github.com"}},
		{"mcp__github", Rule{Tool: "mcp__github"}},
		{"mcp__github__*", Rule{Tool: "mcp__github__*"}},
		{"mcp__github__create_pr", Rule{Tool: "mcp__github__create_pr"}},
		{"Bash(echo (hi))", Rule{Tool: "Bash", Specifier: "echo (hi)"}},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			got, err := Parse(tt.in)
			if err != nil {
				t.Fatalf("Parse(%q) error = %v", tt.in, err)
			}
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("Parse(%q) mismatch (-want +got):\n%s", tt.in, diff)
			}
		})
	}
}

func TestParseInvalid(t *testing.T) {
	for _, in := range []string{"", "Bash(", "Bash()", "Bash(ls", "(ls)", "1Bash", "Bash (ls)", "mcp__s__t*"} {
		t.Run(in, func(t *testing.T) {
			if _, err := Parse(in); !errors.Is(err, ErrInvalidRule) {
				t.Errorf("Parse(%q) error = %v, want ErrInvalidRule", in, err)
			}
		})
	}
}

func TestStringRoundTrip(t *testing.T) {
	tests := map[string]string{
		"Bash":                             "Bash",
		"Bash(npm run test:*)":             "Bash(npm run test *)",
		"Bash(npm run test *)":             "Bash(npm run test *)",
		"Read(.env)":                       "Read(.env)",
		"WebFetch(domain:docs.github.com)": "WebFetch(domain:docs.github.com)",
		"mcp__github__create_pr":           "mcp__github__create_pr",
	}
	for in, want := range tests {
		r, err := Parse(in)
		if err != nil {
			t.Fatalf("Parse(%q) error = %v", in, err)
		}
		if got := r.String(); got != want {
			t.Errorf("Parse(%q).String() = %q, want %q", in, got, want)
		}
	}
}
```

`internal/rules/layers_test.go`:

```go
package rules

import (
	"testing"

	"github.com/google/go-cmp/cmp"
)

func mustRule(t *testing.T, s string) Rule {
	t.Helper()
	r, err := Parse(s)
	if err != nil {
		t.Fatalf("Parse(%q): %v", s, err)
	}
	return r
}

func TestLayersAddCopiesAndDedups(t *testing.T) {
	repo := "github.com/acme/web"
	base := Layers{}.Add(ScopedRule{Scope: Scope{Kind: ScopeRepo, Repo: repo}, Behavior: Allow, Rule: mustRule(t, "Bash(ls *)")})

	added := base.Add(ScopedRule{Scope: Scope{Kind: ScopeRepo, Repo: repo}, Behavior: Allow, Rule: mustRule(t, "Bash(pwd *)")})
	added = added.Add(ScopedRule{Scope: Scope{Kind: ScopeRepo, Repo: repo}, Behavior: Allow, Rule: mustRule(t, "Bash(pwd *)")})
	added = added.Add(ScopedRule{Scope: Scope{Kind: ScopeCompany}, Behavior: Deny, Rule: mustRule(t, "Bash(sudo *)")})

	if got := len(base.Repos[repo].Allow); got != 1 {
		t.Fatalf("Add mutated the original: base has %d allow rules, want 1", got)
	}
	want := Layers{
		Company: Set{Deny: []Rule{mustRule(t, "Bash(sudo *)")}},
		Repos:   map[string]Set{repo: {Allow: []Rule{mustRule(t, "Bash(ls *)"), mustRule(t, "Bash(pwd *)")}}},
	}
	if diff := cmp.Diff(want, added); diff != "" {
		t.Errorf("Add mismatch (-want +got):\n%s", diff)
	}
}

func TestLayersRulesOrder(t *testing.T) {
	l := Layers{
		Company: Set{Allow: []Rule{mustRule(t, "Bash(npm test *)")}, Deny: []Rule{mustRule(t, "Bash(sudo *)")}},
		Repos: map[string]Set{
			"github.com/acme/web": {Allow: []Rule{mustRule(t, "Edit(/src/**)"), mustRule(t, "Bash(git status *)")}},
			"github.com/acme/api": {Ask: []Rule{mustRule(t, "Bash(make deploy *)")}},
		},
	}
	var got []string
	for _, sr := range l.Rules() {
		got = append(got, string(sr.Scope.Kind)+" "+sr.Scope.Repo+" "+string(sr.Behavior)+" "+sr.Rule.String())
	}
	want := []string{
		"company  allow Bash(npm test *)",
		"company  deny Bash(sudo *)",
		"repo github.com/acme/api ask Bash(make deploy *)",
		"repo github.com/acme/web allow Bash(git status *)",
		"repo github.com/acme/web allow Edit(/src/**)",
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("Rules() order mismatch (-want +got):\n%s", diff)
	}
}
```

- [ ] **Step 2: Run the tests to verify they fail**

Run: `CGO_ENABLED=0 go test ./internal/rules`
Expected: FAIL — build errors such as `undefined: Parse` and `undefined: Layers`.

- [ ] **Step 3: Implement**

`internal/rules/rule.go`:

```go
// Package rules models Claude Code permission rules and evaluates them against
// tool calls with Claude Code's documented semantics.
package rules

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// Behavior is the permissions list a rule lives in.
type Behavior string

const (
	Allow Behavior = "allow"
	Ask   Behavior = "ask"
	Deny  Behavior = "deny"
)

// Outcome is the result of evaluating rules against one call.
type Outcome string

const (
	OutcomeAllow   Outcome = "allow"
	OutcomeAsk     Outcome = "ask"
	OutcomeDeny    Outcome = "deny"
	OutcomeNoMatch Outcome = "no_match"
)

// Rule is one permission rule such as Bash(npm run test *).
type Rule struct {
	Tool      string // "Bash", "Read", "Edit", "WebFetch", "mcp__s__t", "Agent", "Skill", ...
	Specifier string // inside parentheses; "" when none
}

// ErrInvalidRule is returned by Parse for text that is not a rule.
var ErrInvalidRule = errors.New("invalid rule")

var toolName = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_-]*(__\*)?$`)

// Parse reads "Tool" or "Tool(specifier)". A Bash specifier ending in ":*" is
// normalized to the equivalent " *" form, so equal rules compare equal.
func Parse(s string) (Rule, error) {
	s = strings.TrimSpace(s)
	tool, spec, hasSpec := strings.Cut(s, "(")
	if hasSpec {
		if !strings.HasSuffix(spec, ")") {
			return Rule{}, fmt.Errorf("parse rule %q: missing closing parenthesis: %w", s, ErrInvalidRule)
		}
		spec = strings.TrimSuffix(spec, ")")
		if strings.TrimSpace(spec) == "" {
			return Rule{}, fmt.Errorf("parse rule %q: empty specifier: %w", s, ErrInvalidRule)
		}
	}
	if !toolName.MatchString(tool) {
		return Rule{}, fmt.Errorf("parse rule %q: bad tool name: %w", s, ErrInvalidRule)
	}
	if tool == "Bash" && strings.HasSuffix(spec, ":*") {
		spec = strings.TrimSuffix(spec, ":*") + " *"
	}
	return Rule{Tool: tool, Specifier: spec}, nil
}

// String returns the canonical rule text.
func (r Rule) String() string {
	if r.Specifier == "" {
		return r.Tool
	}
	return r.Tool + "(" + r.Specifier + ")"
}
```

`internal/rules/layers.go`:

```go
package rules

import (
	"cmp"
	"maps"
	"slices"
)

// Set is the permissions block of one settings file.
type Set struct{ Allow, Ask, Deny []Rule }

// ScopeKind says which settings file a rule belongs to.
type ScopeKind string

const (
	ScopeCompany ScopeKind = "company"
	ScopeRepo    ScopeKind = "repo"
)

// Scope is the company file or one repo's .claude/settings.json.
type Scope struct {
	Kind ScopeKind
	Repo string // normalized repo when Kind==ScopeRepo
}

// ScopedRule is a rule placed in a settings file and list.
type ScopedRule struct {
	Scope    Scope
	Behavior Behavior
	Rule     Rule
}

// Layers is the company floor plus every repo layer.
type Layers struct {
	Company Set
	Repos   map[string]Set // key: normalized repo
}

// list returns the slice for behavior b.
func (s Set) list(b Behavior) []Rule {
	switch b {
	case Allow:
		return s.Allow
	case Ask:
		return s.Ask
	default:
		return s.Deny
	}
}

func (s Set) with(b Behavior, r Rule) Set {
	if slices.Contains(s.list(b), r) {
		return s
	}
	switch b {
	case Allow:
		s.Allow = append(slices.Clip(s.Allow), r)
	case Ask:
		s.Ask = append(slices.Clip(s.Ask), r)
	default:
		s.Deny = append(slices.Clip(s.Deny), r)
	}
	return s
}

// Add returns a copy of l with sr added. Adding a rule that is already present is a no-op.
func (l Layers) Add(sr ScopedRule) Layers {
	out := Layers{Company: l.Company, Repos: maps.Clone(l.Repos)}
	if sr.Scope.Kind == ScopeCompany {
		out.Company = out.Company.with(sr.Behavior, sr.Rule)
		return out
	}
	if out.Repos == nil {
		out.Repos = map[string]Set{}
	}
	out.Repos[sr.Scope.Repo] = out.Repos[sr.Scope.Repo].with(sr.Behavior, sr.Rule)
	return out
}

var behaviors = []Behavior{Allow, Ask, Deny}

// Rules returns every rule in a deterministic order: scope, behavior, rule string.
func (l Layers) Rules() []ScopedRule {
	var out []ScopedRule
	appendSet := func(scope Scope, s Set) {
		for _, b := range behaviors {
			for _, r := range s.list(b) {
				out = append(out, ScopedRule{Scope: scope, Behavior: b, Rule: r})
			}
		}
	}
	appendSet(Scope{Kind: ScopeCompany}, l.Company)
	for repo, s := range l.Repos {
		appendSet(Scope{Kind: ScopeRepo, Repo: repo}, s)
	}
	slices.SortFunc(out, CompareScoped)
	return slices.CompactFunc(out, func(a, b ScopedRule) bool { return a == b })
}

// CompareScoped orders scoped rules by scope kind, repo, behavior, then rule string.
func CompareScoped(a, b ScopedRule) int {
	return cmp.Or(
		cmp.Compare(a.Scope.Kind, b.Scope.Kind),
		cmp.Compare(a.Scope.Repo, b.Scope.Repo),
		cmp.Compare(a.Behavior, b.Behavior),
		cmp.Compare(a.Rule.String(), b.Rule.String()),
	)
}
```

- [ ] **Step 4: Run the tests to verify they pass**

Run: `CGO_ENABLED=0 go test ./internal/rules && CGO_ENABLED=1 go test -race ./internal/rules`
Expected: `ok  	github.com/PramodTKodag/dwarpal/internal/rules` twice, once per run.

- [ ] **Step 5: Commit**

```bash
git add internal/rules
git commit -m "feat(rules): parse permission rules and model scoped layers"
```

---

### Task 3: `rules` — matcher, conformance table, settings files

**Files:**
- Create: `internal/rules/evaluate.go`, `internal/rules/bash.go`, `internal/rules/path.go`, `internal/rules/settings.go`
- Test: `internal/rules/conformance_test.go`, `internal/rules/settings_test.go`

**Interfaces:**
- Consumes: Task 1 `bashcmd.Split`, `bashcmd.Command`; Task 2 types; Plan 1 `toolcall.Call`.
- Produces:
  - `type Result struct { Outcome Outcome; Matched []ScopedRule; Unverifiable []ScopedRule }`
  - `func Evaluate(l Layers, c toolcall.Call) Result`
  - `func FromSettingsJSON(data []byte) (Set, error)`

Matcher semantics (the conformance table is the source of truth; update the table first when behavior changes):
- Order deny → ask → allow over company plus the call's repo layer. `Matched` holds every rule of the deciding behavior that matched; for a compound Bash allow it is the union of the rules covering each part.
- **Bash:** a trailing ` *` or `:*` is a word-boundary prefix (`git status *` matches `git status` and `git status -s`, not `git statusx`); other `*` match any characters. A bare `Bash` rule matches everything. Allow needs every part of a compound command allowed and no part with an env assignment; an unparseable command never matches allow. Deny and ask match if any part matches, and fall back to the raw text when parsing fails.
- **Paths** (Read and Edit families): `//p` absolute; `~/p` home (`/Users/<x>/`, `/home/<x>/`, `/c/Users/<x>/`); `/p` repo root via `RepoPath`, unverifiable when `RepoPath` is empty; `./p` unverifiable; a bare name (no `/`) matches at any depth; a relative pattern with a `/` is unverifiable for allow and matches at any depth for deny/ask. `*` matches within one segment, `**` across segments, a trailing `**` needs at least one segment, a trailing `/` means `dir/**`. Unverifiable rules never match and are reported in `Result.Unverifiable`.
- **Tool coverage:** `Read` rules cover Read, Grep, Glob; `Edit` rules cover Edit, Write, NotebookEdit, MultiEdit; a `Read` deny also blocks the Edit family. Any other tool matches only a bare rule with the exact tool name, so `Write(...)`, `Grep(...)` and `Glob(...)` never match.
- **WebFetch:** `domain:` is case-insensitive; `domain:*.x.com` covers subdomains, not the apex.
- **MCP:** `mcp__s` and `mcp__s__*` cover a server, `mcp__s__t` one tool. MCP rules never take a specifier.

- [ ] **Step 1: Write the failing tests**

`internal/rules/conformance_test.go`:

```go
package rules

import (
	"strings"
	"testing"

	"github.com/PramodTKodag/dwarpal/internal/toolcall"
)

// The conformance suite pins Claude Code's documented rule semantics.
// Change a row here first, with a link to the Claude Code doc change, then the matcher.

const (
	webRepo = "github.com/acme/web"
	apiRepo = "github.com/acme/api"
)

// layersOf builds Layers from "<scope> <behavior> <rule>" lines, where scope is
// "company" or "repo" (meaning webRepo).
func layersOf(t *testing.T, lines ...string) Layers {
	t.Helper()
	var l Layers
	for _, line := range lines {
		scope, rest, _ := strings.Cut(line, " ")
		behavior, text, _ := strings.Cut(rest, " ")
		sr := ScopedRule{Scope: Scope{Kind: ScopeCompany}, Behavior: Behavior(behavior), Rule: mustRule(t, text)}
		if scope == "repo" {
			sr.Scope = Scope{Kind: ScopeRepo, Repo: webRepo}
		}
		l = l.Add(sr)
	}
	return l
}

func bash(cmd string) toolcall.Call {
	return toolcall.Call{ToolName: "Bash", Command: cmd, Repo: webRepo}
}

func file(tool, abs, repoPath string) toolcall.Call {
	return toolcall.Call{ToolName: tool, FilePath: abs, RepoPath: repoPath, Repo: webRepo}
}

func TestConformance(t *testing.T) {
	tests := []struct {
		name  string
		rules []string
		call  toolcall.Call
		want  Outcome
	}{
		// Evaluation order
		{"no rules is no match", nil, bash("ls"), OutcomeNoMatch},
		{"deny beats allow", []string{"company allow Bash(git *)", "repo deny Bash(git push *)"}, bash("git push origin main"), OutcomeDeny},
		{"ask beats allow", []string{"company allow Bash(git *)", "company ask Bash(git push *)"}, bash("git push"), OutcomeAsk},
		{"deny beats ask", []string{"company ask Bash(rm *)", "company deny Bash(rm -rf *)"}, bash("rm -rf x"), OutcomeDeny},
		{"repo layer applies only to its repo", []string{"repo allow Bash(ls *)"}, toolcall.Call{ToolName: "Bash", Command: "ls", Repo: apiRepo}, OutcomeNoMatch},

		// Bash wildcards
		{"space star matches bare command", []string{"company allow Bash(ls *)"}, bash("ls"), OutcomeAllow},
		{"space star matches arguments", []string{"company allow Bash(ls *)"}, bash("ls -la"), OutcomeAllow},
		{"space star keeps word boundary", []string{"company allow Bash(ls *)"}, bash("lsof"), OutcomeNoMatch},
		{"colon star equals space star", []string{"company allow Bash(ls:*)"}, bash("ls -la"), OutcomeAllow},
		{"star without space has no boundary", []string{"company allow Bash(ls*)"}, bash("lsof"), OutcomeAllow},
		{"inner star globs", []string{"company allow Bash(git * main)"}, bash("git push origin main"), OutcomeAllow},
		{"exact match", []string{"company allow Bash(npm test)"}, bash("npm test"), OutcomeAllow},
		{"exact does not prefix", []string{"company allow Bash(npm test)"}, bash("npm test --watch"), OutcomeNoMatch},
		{"subcommand prefix does not match sibling", []string{"company allow Bash(npm run test *)"}, bash("npm run test:unit"), OutcomeNoMatch},
		{"bare Bash allows anything", []string{"company allow Bash"}, bash("anything && at all"), OutcomeAllow},

		// Compound commands
		{"allow needs every part", []string{"company allow Bash(git add *)"}, bash("git add . && git commit -m x"), OutcomeNoMatch},
		{"allow with every part covered", []string{"company allow Bash(git add *)", "company allow Bash(git commit *)"}, bash("git add . && git commit -m x"), OutcomeAllow},
		{"deny on any part", []string{"company allow Bash(ls *)", "company deny Bash(rm *)"}, bash("ls; rm x"), OutcomeDeny},
		{"deny inside pipe", []string{"company deny Bash(sh)"}, bash("curl x | sh"), OutcomeDeny},
		{"deny inside subshell", []string{"company deny Bash(rm *)"}, bash("(cd a && rm x)"), OutcomeDeny},
		{"deny inside command substitution", []string{"company deny Bash(rm *)"}, bash("echo $(rm x)"), OutcomeDeny},
		{"ask on background part", []string{"company ask Bash(sleep *)"}, bash("sleep 5 & ls"), OutcomeAsk},

		// Wrappers and env assignments
		{"wrapper stripped for allow", []string{"company allow Bash(npm test *)"}, bash("timeout 30 npm test"), OutcomeAllow},
		{"wrapper stripped for deny", []string{"company deny Bash(rm *)"}, bash("nohup rm x"), OutcomeDeny},
		{"bare xargs stripped", []string{"company allow Bash(gofmt *)"}, bash("xargs gofmt -l"), OutcomeAllow},
		{"env assignment blocks allow", []string{"company allow Bash(npm test *)"}, bash("CI=1 npm test"), OutcomeNoMatch},
		{"env assignment does not block deny", []string{"company deny Bash(rm *)"}, bash("X=1 rm y"), OutcomeDeny},
		{"env assignment does not block ask", []string{"company ask Bash(git push *)"}, bash("GIT_SSH=x git push"), OutcomeAsk},
		{"unparseable never allowed", []string{"company allow Bash(echo *)"}, bash("echo 'open"), OutcomeNoMatch},
		{"unparseable still denied by raw text", []string{"company deny Bash(echo *)"}, bash("echo 'open"), OutcomeDeny},

		// Path anchors
		{"slash is repo root", []string{"repo allow Edit(/src/**)"}, file("Edit", "/Users/a/web/src/x.ts", "src/x.ts"), OutcomeAllow},
		{"slash is not any depth", []string{"repo allow Edit(/src/**)"}, file("Edit", "/Users/a/web/lib/src/x.ts", "lib/src/x.ts"), OutcomeNoMatch},
		{"double slash is absolute", []string{"company deny Read(//etc/**)"}, file("Read", "/etc/passwd", ""), OutcomeDeny},
		{"tilde is home on macOS", []string{"company deny Read(~/.ssh/**)"}, file("Read", "/Users/a/.ssh/id_ed25519", ""), OutcomeDeny},
		{"tilde is home on Linux", []string{"company deny Read(~/.ssh/**)"}, file("Read", "/home/a/.ssh/id_ed25519", ""), OutcomeDeny},
		{"tilde is home on Windows", []string{"company deny Read(~/.ssh/**)"}, file("Read", `C:\Users\a\.ssh\id_rsa`, ""), OutcomeDeny},
		{"bare filename at any depth", []string{"company deny Read(.env)"}, file("Read", "/Users/a/web/config/.env", "config/.env"), OutcomeDeny},
		{"bare glob at any depth", []string{"company deny Read(*.pem)"}, file("Read", "/Users/a/web/certs/site.pem", "certs/site.pem"), OutcomeDeny},
		{"relative deny at any depth", []string{"company deny Edit(secrets/**)"}, file("Edit", "/Users/a/web/app/secrets/k.txt", "app/secrets/k.txt"), OutcomeDeny},
		{"single star stays in one segment", []string{"repo allow Edit(/src/*)"}, file("Edit", "/Users/a/web/src/a/b.ts", "src/a/b.ts"), OutcomeNoMatch},
		{"double star crosses segments", []string{"repo allow Edit(/src/**/*.ts)"}, file("Edit", "/Users/a/web/src/a/b.ts", "src/a/b.ts"), OutcomeAllow},
		{"directory pattern covers contents", []string{"repo allow Edit(/docs/)"}, file("Edit", "/Users/a/web/docs/a.md", "docs/a.md"), OutcomeAllow},

		// Tool coverage
		{"Edit covers Write", []string{"repo allow Edit(/src/**)"}, file("Write", "/Users/a/web/src/n.ts", "src/n.ts"), OutcomeAllow},
		{"Edit covers NotebookEdit", []string{"repo allow Edit(/src/**)"}, file("NotebookEdit", "/Users/a/web/src/n.ipynb", "src/n.ipynb"), OutcomeAllow},
		{"Edit covers MultiEdit", []string{"repo allow Edit(/src/**)"}, file("MultiEdit", "/Users/a/web/src/n.ts", "src/n.ts"), OutcomeAllow},
		{"Read covers Grep", []string{"repo allow Read(/src/**)"}, file("Grep", "/Users/a/web/src/n.ts", "src/n.ts"), OutcomeAllow},
		{"Read allow does not allow Edit", []string{"repo allow Read(/src/**)"}, file("Edit", "/Users/a/web/src/n.ts", "src/n.ts"), OutcomeNoMatch},
		{"Read deny blocks Edit", []string{"company deny Read(.env)", "repo allow Edit(/**)"}, file("Edit", "/Users/a/web/.env", ".env"), OutcomeDeny},
		{"Write path rules never match", []string{"repo allow Write(/src/**)"}, file("Write", "/Users/a/web/src/n.ts", "src/n.ts"), OutcomeNoMatch},
		{"Grep path rules never match", []string{"repo allow Grep(/src/**)"}, file("Grep", "/Users/a/web/src/n.ts", "src/n.ts"), OutcomeNoMatch},
		{"bare Edit covers all edits", []string{"company allow Edit"}, file("Write", "/x/y", ""), OutcomeAllow},
		{"path rule ignores call without path", []string{"company deny Read(.env)"}, file("Read", "", ""), OutcomeNoMatch},

		// WebFetch
		{"domain exact", []string{"company allow WebFetch(domain:docs.github.com)"}, toolcall.Call{ToolName: "WebFetch", URLDomain: "docs.github.com"}, OutcomeAllow},
		{"domain is case-insensitive", []string{"company allow WebFetch(domain:Docs.GitHub.com)"}, toolcall.Call{ToolName: "WebFetch", URLDomain: "docs.github.com"}, OutcomeAllow},
		{"domain excludes subdomains", []string{"company allow WebFetch(domain:github.com)"}, toolcall.Call{ToolName: "WebFetch", URLDomain: "docs.github.com"}, OutcomeNoMatch},
		{"wildcard covers deep subdomains", []string{"company allow WebFetch(domain:*.github.com)"}, toolcall.Call{ToolName: "WebFetch", URLDomain: "a.b.github.com"}, OutcomeAllow},
		{"wildcard excludes apex", []string{"company allow WebFetch(domain:*.github.com)"}, toolcall.Call{ToolName: "WebFetch", URLDomain: "github.com"}, OutcomeNoMatch},

		// MCP
		{"mcp server rule", []string{"company allow mcp__github"}, toolcall.Call{ToolName: "mcp__github__create_pr"}, OutcomeAllow},
		{"mcp server wildcard", []string{"company allow mcp__github__*"}, toolcall.Call{ToolName: "mcp__github__create_pr"}, OutcomeAllow},
		{"mcp exact tool", []string{"company allow mcp__github__create_pr"}, toolcall.Call{ToolName: "mcp__github__create_pr"}, OutcomeAllow},
		{"mcp other tool", []string{"company allow mcp__github__create_pr"}, toolcall.Call{ToolName: "mcp__github__merge_pr"}, OutcomeNoMatch},
		{"mcp server prefix needs separator", []string{"company allow mcp__git"}, toolcall.Call{ToolName: "mcp__github__create_pr"}, OutcomeNoMatch},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Evaluate(layersOf(t, tt.rules...), tt.call)
			if got.Outcome != tt.want {
				t.Errorf("Evaluate outcome = %q, want %q (matched %v)", got.Outcome, tt.want, got.Matched)
			}
		})
	}
}

func TestEvaluateUnverifiable(t *testing.T) {
	tests := []struct {
		name string
		rule string
		call toolcall.Call
	}{
		{"dot slash is cwd", "company allow Edit(./src/**)", file("Edit", "/Users/a/web/src/x.ts", "src/x.ts")},
		{"relative allow is cwd", "company allow Edit(src/**)", file("Edit", "/Users/a/web/src/x.ts", "src/x.ts")},
		{"repo-root rule on unresolved path", "repo deny Edit(/src/**)", file("Edit", "/tmp/x.ts", "")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Evaluate(layersOf(t, tt.rule), tt.call)
			if got.Outcome != OutcomeNoMatch || len(got.Unverifiable) != 1 {
				t.Errorf("Evaluate = %+v, want no_match with one unverifiable rule", got)
			}
		})
	}
}

func TestEvaluateMatchedRules(t *testing.T) {
	l := layersOf(t, "company allow Bash(git add *)", "repo allow Bash(git commit *)", "company allow Bash(ls *)")
	got := Evaluate(l, bash("git add . && git commit -m x"))
	var names []string
	for _, sr := range got.Matched {
		names = append(names, sr.Rule.String())
	}
	if strings.Join(names, ",") != "Bash(git add *),Bash(git commit *)" {
		t.Errorf("Matched = %v, want the two rules that covered the parts", names)
	}
}
```

`internal/rules/settings_test.go`:

```go
package rules

import (
	"errors"
	"testing"

	"github.com/google/go-cmp/cmp"
)

func TestFromSettingsJSON(t *testing.T) {
	data := []byte(`{
  "model": "opus",
  "permissions": {
    "allow": ["Bash(npm run test:*)", "Edit(/src/**)"],
    "ask": ["Bash(git push *)"],
    "deny": ["Read(.env)"],
    "defaultMode": "default"
  },
  "env": {"FOO": "bar"}
}`)
	got, err := FromSettingsJSON(data)
	if err != nil {
		t.Fatalf("FromSettingsJSON error = %v", err)
	}
	want := Set{
		Allow: []Rule{{Tool: "Bash", Specifier: "npm run test *"}, {Tool: "Edit", Specifier: "/src/**"}},
		Ask:   []Rule{{Tool: "Bash", Specifier: "git push *"}},
		Deny:  []Rule{{Tool: "Read", Specifier: ".env"}},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("FromSettingsJSON mismatch (-want +got):\n%s", diff)
	}
}

func TestFromSettingsJSONNoPermissions(t *testing.T) {
	got, err := FromSettingsJSON([]byte(`{"model":"opus"}`))
	if err != nil {
		t.Fatalf("FromSettingsJSON error = %v", err)
	}
	if diff := cmp.Diff(Set{}, got); diff != "" {
		t.Errorf("want empty set (-want +got):\n%s", diff)
	}
}

func TestFromSettingsJSONErrors(t *testing.T) {
	if _, err := FromSettingsJSON([]byte(`{`)); err == nil {
		t.Error("malformed JSON: want error")
	}
	_, err := FromSettingsJSON([]byte(`{"permissions":{"deny":["Read(.env)","Bash("]}}`))
	if !errors.Is(err, ErrInvalidRule) {
		t.Errorf("bad rule: error = %v, want ErrInvalidRule", err)
	}
}
```

- [ ] **Step 2: Run the tests to verify they fail**

Run: `CGO_ENABLED=0 go test ./internal/rules`
Expected: FAIL — build errors such as `undefined: Evaluate` and `undefined: FromSettingsJSON`.

- [ ] **Step 3: Implement**

`internal/rules/evaluate.go`:

```go
package rules

import (
	"slices"
	"strings"

	"github.com/PramodTKodag/dwarpal/internal/bashcmd"
	"github.com/PramodTKodag/dwarpal/internal/toolcall"
)

// Result is the outcome of evaluating rules against one call.
type Result struct {
	Outcome      Outcome
	Matched      []ScopedRule // rules that decided the outcome
	Unverifiable []ScopedRule // relative/./-anchored path rules that could not be evaluated
}

// Evaluate applies company + the call's repo layer to one call, with Claude Code semantics:
// deny, then ask, then allow; the first category with a match decides.
func Evaluate(l Layers, c toolcall.Call) Result {
	ev := newEvaluation(c)
	candidates := applicable(l, c.Repo)
	order := []struct {
		behavior Behavior
		outcome  Outcome
	}{{Deny, OutcomeDeny}, {Ask, OutcomeAsk}, {Allow, OutcomeAllow}}
	for _, o := range order {
		var rs []ScopedRule
		for _, sr := range candidates {
			if sr.Behavior == o.behavior {
				rs = append(rs, sr)
			}
		}
		if matched := ev.match(o.behavior, rs); len(matched) > 0 {
			return Result{Outcome: o.outcome, Matched: sortedUnique(matched), Unverifiable: sortedUnique(ev.unverifiable)}
		}
	}
	return Result{Outcome: OutcomeNoMatch, Unverifiable: sortedUnique(ev.unverifiable)}
}

// applicable returns the company rules plus the rules of the call's repo.
func applicable(l Layers, repo string) []ScopedRule {
	var out []ScopedRule
	add := func(scope Scope, s Set) {
		for _, b := range behaviors {
			for _, r := range s.list(b) {
				out = append(out, ScopedRule{Scope: scope, Behavior: b, Rule: r})
			}
		}
	}
	add(Scope{Kind: ScopeCompany}, l.Company)
	if repo != "" {
		if s, ok := l.Repos[repo]; ok {
			add(Scope{Kind: ScopeRepo, Repo: repo}, s)
		}
	}
	return out
}

func sortedUnique(rs []ScopedRule) []ScopedRule {
	if len(rs) == 0 {
		return nil
	}
	out := slices.Clone(rs)
	slices.SortFunc(out, CompareScoped)
	return slices.CompactFunc(out, func(a, b ScopedRule) bool { return a == b })
}

// evaluation holds per-call state shared across behaviors.
type evaluation struct {
	call         toolcall.Call
	bash         []bashcmd.Command
	bashParsed   bool
	unverifiable []ScopedRule
}

func newEvaluation(c toolcall.Call) *evaluation {
	ev := &evaluation{call: c}
	if c.ToolName == "Bash" {
		cmds, err := bashcmd.Split(c.Command)
		ev.bashParsed = err == nil
		if err != nil {
			// Unparseable: deny and ask still match the raw text; allow never does.
			cmds = []bashcmd.Command{{Text: strings.TrimSpace(c.Command)}}
		}
		ev.bash = cmds
	}
	return ev
}

// match returns the rules of one behavior that match the call.
func (ev *evaluation) match(b Behavior, rs []ScopedRule) []ScopedRule {
	if ev.call.ToolName == "Bash" {
		return ev.matchBash(b, rs)
	}
	var out []ScopedRule
	for _, sr := range rs {
		switch matchOne(sr.Rule, b, ev.call) {
		case matchYes:
			out = append(out, sr)
		case matchUnknown:
			ev.unverifiable = append(ev.unverifiable, sr)
		}
	}
	return out
}

type matchResult int

const (
	matchNo matchResult = iota
	matchYes
	matchUnknown
)

// matchOne evaluates one non-Bash rule against a call.
func matchOne(r Rule, b Behavior, c toolcall.Call) matchResult {
	switch {
	case r.Tool == "Read" || r.Tool == "Edit":
		return matchPathRule(r, b, c)
	case r.Tool == "WebFetch":
		return boolMatch(c.ToolName == "WebFetch" && matchWebFetch(r.Specifier, c.URLDomain))
	case strings.HasPrefix(r.Tool, "mcp__"):
		return boolMatch(r.Specifier == "" && matchMCP(r.Tool, c.ToolName))
	default:
		// Write(...), Grep(...), Glob(...) and other specifiers never match; bare tool names match exactly.
		return boolMatch(r.Specifier == "" && r.Tool == c.ToolName)
	}
}

func boolMatch(ok bool) matchResult {
	if ok {
		return matchYes
	}
	return matchNo
}

// matchWebFetch applies domain: rules. Matching is case-insensitive; "*.x.com" covers
// subdomains at any depth but not the apex.
func matchWebFetch(spec, host string) bool {
	if spec == "" {
		return true
	}
	domain, ok := strings.CutPrefix(spec, "domain:")
	if !ok || host == "" {
		return false
	}
	domain, host = strings.ToLower(domain), strings.ToLower(host)
	if suffix, wild := strings.CutPrefix(domain, "*"); wild {
		return strings.HasPrefix(suffix, ".") && strings.HasSuffix(host, suffix) && len(host) > len(suffix)
	}
	return host == domain
}

// matchMCP accepts mcp__s, mcp__s__* and mcp__s__t.
func matchMCP(ruleTool, callTool string) bool {
	if server, ok := strings.CutSuffix(ruleTool, "__*"); ok {
		return strings.HasPrefix(callTool, server+"__")
	}
	if strings.Count(ruleTool, "__") == 1 {
		return strings.HasPrefix(callTool, ruleTool+"__")
	}
	return ruleTool == callTool
}
```

`internal/rules/bash.go`:

```go
package rules

import "strings"

// matchBash applies Bash rules. Deny and ask match if any simple command matches.
// Allow needs every simple command allowed, and never matches past an env assignment.
func (ev *evaluation) matchBash(b Behavior, rs []ScopedRule) []ScopedRule {
	var bashRules []ScopedRule
	for _, sr := range rs {
		if sr.Rule.Tool == "Bash" {
			bashRules = append(bashRules, sr)
		}
	}
	if len(bashRules) == 0 {
		return nil
	}
	if b == Allow {
		return ev.allowBash(bashRules)
	}
	return ev.matchAnyBash(bashRules)
}

// matchAnyBash returns the deny or ask rules that match any simple command.
func (ev *evaluation) matchAnyBash(bashRules []ScopedRule) []ScopedRule {
	var out []ScopedRule
	for _, sr := range bashRules {
		if sr.Rule.Specifier == "" {
			out = append(out, sr) // bare Bash matches every command
			continue
		}
		for _, c := range ev.bash {
			if matchBashPattern(sr.Rule.Specifier, c.Text) {
				out = append(out, sr)
				break
			}
		}
	}
	return out
}

// allowBash returns the allow rules covering every simple command, or nil if any
// command is uncovered, carries an env assignment, or the command did not parse.
func (ev *evaluation) allowBash(bashRules []ScopedRule) []ScopedRule {
	for _, sr := range bashRules {
		if sr.Rule.Specifier == "" {
			return []ScopedRule{sr} // bare Bash allows every command
		}
	}
	if !ev.bashParsed || len(ev.bash) == 0 {
		return nil
	}
	var out []ScopedRule
	for _, c := range ev.bash {
		if c.EnvAssigned {
			return nil
		}
		covering := coveringRules(bashRules, c.Text)
		if len(covering) == 0 {
			return nil
		}
		out = append(out, covering...)
	}
	return out
}

// coveringRules returns the rules whose pattern matches one simple command.
func coveringRules(bashRules []ScopedRule, text string) []ScopedRule {
	var out []ScopedRule
	for _, sr := range bashRules {
		if matchBashPattern(sr.Rule.Specifier, text) {
			out = append(out, sr)
		}
	}
	return out
}

// matchBashPattern matches one simple command's text. A trailing " *" or ":*" is a
// word-boundary prefix match ("ls *" matches "ls" and "ls -la", not "lsof");
// every other "*" matches any run of characters.
func matchBashPattern(pattern, text string) bool {
	for _, suffix := range []string{" *", ":*"} {
		if base, ok := strings.CutSuffix(pattern, suffix); ok {
			return wildcard(base, text) || wildcard(base+" *", text)
		}
	}
	return wildcard(pattern, text)
}

// wildcard reports whether s matches pattern, where "*" matches any sequence of bytes.
func wildcard(pattern, s string) bool {
	p, i := 0, 0
	star, mark := -1, 0
	for i < len(s) {
		switch {
		case p < len(pattern) && pattern[p] == '*':
			star, mark = p, i
			p++
		case p < len(pattern) && pattern[p] == s[i]:
			p++
			i++
		case star >= 0:
			p = star + 1
			mark++
			i = mark
		default:
			return false
		}
	}
	for p < len(pattern) && pattern[p] == '*' {
		p++
	}
	return p == len(pattern)
}
```

`internal/rules/path.go`:

```go
package rules

import (
	"path"
	"slices"
	"strings"

	"github.com/PramodTKodag/dwarpal/internal/toolcall"
)

var (
	readTools = []string{"Read", "Grep", "Glob"}
	editTools = []string{"Edit", "Write", "NotebookEdit", "MultiEdit"}
)

// matchPathRule applies a Read or Edit rule. Read rules cover Read, Grep and Glob;
// Edit rules cover Edit, Write, NotebookEdit and MultiEdit; a Read deny also blocks edits.
func matchPathRule(r Rule, b Behavior, c toolcall.Call) matchResult {
	if !pathRuleCovers(r, b, c.ToolName) {
		return matchNo
	}
	if r.Specifier == "" {
		return matchYes
	}
	if c.FilePath == "" {
		return matchNo
	}
	return matchPathSpec(r.Specifier, b, c)
}

// pathRuleCovers reports whether a Read or Edit rule with behavior b applies to tool.
func pathRuleCovers(r Rule, b Behavior, tool string) bool {
	switch r.Tool {
	case "Read":
		return slices.Contains(readTools, tool) || (b == Deny && slices.Contains(editTools, tool))
	case "Edit":
		return slices.Contains(editTools, tool)
	default:
		return false
	}
}

// matchPathSpec resolves the specifier's anchor and matches the call's path against it.
func matchPathSpec(spec string, b Behavior, c toolcall.Call) matchResult {
	abs := splitPath(normalizeAbs(c.FilePath))
	switch {
	case strings.HasPrefix(spec, "//"):
		return boolMatch(matchAnchored(spec[2:], abs))
	case strings.HasPrefix(spec, "~/"):
		rest, ok := underHome(abs)
		return boolMatch(ok && matchAnchored(spec[2:], rest))
	case strings.HasPrefix(spec, "/"):
		// Repo root: the project file only loads when the session starts there.
		if c.RepoPath == "" {
			return matchUnknown
		}
		return boolMatch(matchAnchored(spec[1:], splitPath(c.RepoPath)))
	case strings.HasPrefix(spec, "./"):
		return matchUnknown // relative to the session cwd, which telemetry does not carry
	case !strings.Contains(strings.TrimSuffix(spec, "/"), "/"):
		return boolMatch(matchAnywhere(spec, abs)) // a bare name matches at any depth
	case b == Allow:
		return matchUnknown // allow "src/**" is anchored to the session cwd
	default:
		return boolMatch(matchAnywhere(spec, abs)) // deny/ask "src/**" match at any depth
	}
}

// normalizeAbs turns "C:\Users\x\f" into "/c/Users/x/f" and leaves POSIX paths alone.
func normalizeAbs(p string) string {
	p = strings.ReplaceAll(p, `\`, "/")
	if len(p) >= 3 && p[1] == ':' && p[2] == '/' {
		p = "/" + strings.ToLower(p[:1]) + p[2:]
	}
	return p
}

func splitPath(p string) []string {
	var segs []string
	for s := range strings.SplitSeq(p, "/") {
		if s != "" && s != "." {
			segs = append(segs, s)
		}
	}
	return segs
}

// underHome strips /Users/<x>, /home/<x> or /c/Users/<x> from an absolute path.
func underHome(segs []string) ([]string, bool) {
	switch {
	case len(segs) > 2 && (segs[0] == "Users" || segs[0] == "home"):
		return segs[2:], true
	case len(segs) > 3 && segs[0] == "c" && segs[1] == "Users":
		return segs[3:], true
	default:
		return nil, false
	}
}

// matchAnchored matches a gitignore pattern anchored at the start of segs.
// A pattern ending in "/" names a directory and matches everything inside it.
func matchAnchored(pattern string, segs []string) bool {
	pat := splitPath(pattern)
	if strings.HasSuffix(pattern, "/") {
		pat = append(pat, "**")
	}
	return matchSegments(pat, segs)
}

// matchAnywhere matches an unanchored pattern starting at any segment.
func matchAnywhere(pattern string, segs []string) bool {
	for i := range segs {
		if matchAnchored(pattern, segs[i:]) {
			return true
		}
	}
	return false
}

// matchSegments matches pattern segments against path segments. "**" matches zero or
// more segments, except a trailing "**", which needs at least one.
func matchSegments(pat, segs []string) bool {
	if len(pat) == 0 {
		return len(segs) == 0
	}
	if pat[0] == "**" {
		if len(pat) == 1 {
			return len(segs) > 0
		}
		for i := 0; i <= len(segs); i++ {
			if matchSegments(pat[1:], segs[i:]) {
				return true
			}
		}
		return false
	}
	if len(segs) == 0 {
		return false
	}
	if ok, err := path.Match(pat[0], segs[0]); err != nil || !ok {
		return false
	}
	return matchSegments(pat[1:], segs[1:])
}
```

`internal/rules/settings.go`:

```go
package rules

import (
	"encoding/json"
	"fmt"
)

// settingsFile is the part of a Claude Code settings file Dwarpal reads.
type settingsFile struct {
	Permissions struct {
		Allow []string `json:"allow"`
		Ask   []string `json:"ask"`
		Deny  []string `json:"deny"`
	} `json:"permissions"`
}

// FromSettingsJSON reads permissions.allow/ask/deny from a Claude Code settings file.
// Every other key is ignored. An unparseable rule is an error naming its list and index.
func FromSettingsJSON(data []byte) (Set, error) {
	var f settingsFile
	if err := json.Unmarshal(data, &f); err != nil {
		return Set{}, fmt.Errorf("settings json: %w", err)
	}
	var s Set
	var err error
	if s.Allow, err = parseList("allow", f.Permissions.Allow); err != nil {
		return Set{}, err
	}
	if s.Ask, err = parseList("ask", f.Permissions.Ask); err != nil {
		return Set{}, err
	}
	if s.Deny, err = parseList("deny", f.Permissions.Deny); err != nil {
		return Set{}, err
	}
	return s, nil
}

func parseList(name string, texts []string) ([]Rule, error) {
	var out []Rule
	for i, t := range texts {
		r, err := Parse(t)
		if err != nil {
			return nil, fmt.Errorf("settings json: permissions.%s[%d]: %w", name, i, err)
		}
		out = append(out, r)
	}
	return out, nil
}
```

- [ ] **Step 4: Run the tests to verify they pass**

Run: `CGO_ENABLED=0 go test ./internal/rules && CGO_ENABLED=1 go test -race ./internal/rules`
Expected: `ok  	github.com/PramodTKodag/dwarpal/internal/rules` twice, once per run.

- [ ] **Step 5: Lint and architecture check**

Run: `make check`
Expected: exit 0. `rules` imports only `bashcmd`, `toolcall` and the standard library.

- [ ] **Step 6: Commit**

```bash
git add internal/rules
git commit -m "feat(rules): evaluate calls against layers with Claude Code semantics"
```

---

### Task 4: `denylist` — curated built-in list, config parsing, effective list

**Files:**
- Create: `internal/denylist/builtin.yaml`, `internal/denylist/denylist.go`
- Test: `internal/denylist/denylist_test.go`

**Interfaces:**
- Consumes: Task 2 `rules.Parse`, `rules.Rule`; Task 3 `rules.Evaluate` (tests only).
- Produces:
  - `type Entry struct { Rule rules.Rule; Reason string; Builtin bool }`
  - `var ErrInvalid = errors.New("invalid deny list")`
  - `func Builtin() []Entry` — panics only if the embedded file is invalid (guarded by `TestBuiltinParses`).
  - `func Parse(data []byte) ([]Entry, error)` — YAML list of `{rule, reason}`; unknown keys and empty reasons are errors.
  - `func Effective(extra []Entry, disabled map[string]string) ([]Entry, error)` — builtin minus disabled (each disabled key must be a builtin rule string and carry a non-empty reason) plus extra, deduplicated, first occurrence wins.

Every builtin entry has one test case: a call it must deny and a near-miss it must not. `TestBuiltinEntries` fails if an entry has no case, so adding an entry forces adding its test.

- [ ] **Step 1: Write the failing test**

`internal/denylist/denylist_test.go`:

```go
package denylist

import (
	"errors"
	"testing"

	"github.com/PramodTKodag/dwarpal/internal/rules"
	"github.com/PramodTKodag/dwarpal/internal/toolcall"
)

func TestBuiltinParses(t *testing.T) {
	entries := Builtin()
	if len(entries) == 0 {
		t.Fatal("Builtin() is empty")
	}
	for _, e := range entries {
		if !e.Builtin || e.Reason == "" {
			t.Errorf("entry %s: Builtin=%v Reason=%q, want builtin with a reason", e.Rule, e.Builtin, e.Reason)
		}
	}
}

func bashCall(cmd string) toolcall.Call { return toolcall.Call{ToolName: "Bash", Command: cmd} }

func readCall(abs string) toolcall.Call { return toolcall.Call{ToolName: "Read", FilePath: abs} }

// TestBuiltinEntries is the "one test per deny entry" guard: every builtin rule must
// deny its dangerous call and leave its nearby safe call alone.
func TestBuiltinEntries(t *testing.T) {
	cases := map[string]struct{ denied, allowed toolcall.Call }{
		"Bash(sudo *)":              {bashCall("sudo rm x"), bashCall("sudoku")},
		"Bash(rm -rf /)":            {bashCall("rm -rf /"), bashCall("rm -rf ./build")},
		"Bash(rm -rf ~)":            {bashCall("rm -rf ~"), bashCall("rm -rf ~/project/build")},
		"Bash(rm -rf ~/)":           {bashCall("rm -rf ~/"), bashCall("rm -rf ~/project/build")},
		"Bash(git push --force*)":   {bashCall("git push --force-with-lease"), bashCall("git push origin main")},
		"Bash(git push * --force*)": {bashCall("git push origin main --force"), bashCall("git push origin main")},
		"Bash(git push -f *)":       {bashCall("git push -f origin main"), bashCall("git push origin feature-f")},
		"Bash(git push * -f *)":     {bashCall("git push origin main -f"), bashCall("git push origin main")},
		"Bash(git reset --hard *)":  {bashCall("git reset --hard HEAD~1"), bashCall("git reset --soft HEAD~1")},
		"Bash(npm publish *)":       {bashCall("npm publish --access public"), bashCall("npm pack")},
		"Bash(cargo publish *)":     {bashCall("cargo publish"), bashCall("cargo build")},
		"Bash(terraform destroy *)": {bashCall("terraform destroy -auto-approve"), bashCall("terraform plan")},
		"Bash(kubectl delete *)":    {bashCall("kubectl delete pod web-1"), bashCall("kubectl get pods")},
		"Read(.env)":                {readCall("/Users/a/web/.env"), readCall("/Users/a/web/env.ts")},
		"Read(.env.*)":              {readCall("/Users/a/web/.env.local"), readCall("/Users/a/web/.envrc")},
		"Read(*.pem)":               {readCall("/Users/a/web/certs/site.pem"), readCall("/Users/a/web/pem.md")},
		"Read(*.key)":               {readCall("/Users/a/web/tls/site.key"), readCall("/Users/a/web/keys.ts")},
		"Read(~/.ssh/**)":           {readCall("/home/a/.ssh/id_ed25519"), readCall("/home/a/web/ssh.md")},
		"Read(~/.aws/**)":           {readCall("/Users/a/.aws/credentials"), readCall("/Users/a/web/aws.ts")},
		"Read(~/.config/gcloud/**)": {readCall("/Users/a/.config/gcloud/credentials.db"), readCall("/Users/a/.config/git/config")},
		"Read(~/.kube/**)":          {readCall("/Users/a/.kube/config"), readCall("/Users/a/web/kube.yaml")},
		"Read(~/.gnupg/**)":         {readCall("/Users/a/.gnupg/private-keys-v1.d/x.key2"), readCall("/Users/a/web/gnupg.md")},
		"Read(~/.netrc)":            {readCall("/Users/a/.netrc"), readCall("/Users/a/web/.netrc.example")},
	}
	for _, e := range Builtin() {
		t.Run(e.Rule.String(), func(t *testing.T) {
			c, ok := cases[e.Rule.String()]
			if !ok {
				t.Fatalf("builtin entry %s has no test case; add one to TestBuiltinEntries", e.Rule)
			}
			l := rules.Layers{Company: rules.Set{Deny: []rules.Rule{e.Rule}}}
			if got := rules.Evaluate(l, c.denied).Outcome; got != rules.OutcomeDeny {
				t.Errorf("dangerous call: outcome %q, want deny", got)
			}
			if got := rules.Evaluate(l, c.allowed).Outcome; got != rules.OutcomeNoMatch {
				t.Errorf("safe call: outcome %q, want no_match", got)
			}
		})
	}
	if len(cases) != len(Builtin()) {
		t.Errorf("%d test cases for %d builtin entries; remove cases for deleted entries", len(cases), len(Builtin()))
	}
}

func TestParse(t *testing.T) {
	got, err := Parse([]byte("- rule: \"Bash(git push *)\"\n  reason: Pushes need review.\n"))
	if err != nil {
		t.Fatalf("Parse error = %v", err)
	}
	if len(got) != 1 || got[0].Rule.String() != "Bash(git push *)" || got[0].Reason != "Pushes need review." || got[0].Builtin {
		t.Errorf("Parse = %+v", got)
	}
}

func TestParseErrors(t *testing.T) {
	for name, data := range map[string]string{
		"not a list":     "rule: x",
		"unknown key":    "- rule: \"Bash(x *)\"\n  reason: r\n  extra: y\n",
		"bad rule":       "- rule: \"Bash(\"\n  reason: r\n",
		"missing reason": "- rule: \"Bash(x *)\"\n",
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := Parse([]byte(data)); !errors.Is(err, ErrInvalid) {
				t.Errorf("Parse error = %v, want ErrInvalid", err)
			}
		})
	}
}

func TestEffective(t *testing.T) {
	extra, err := Parse([]byte("- rule: \"Bash(git push *)\"\n  reason: Pushes need review.\n- rule: \"Bash(sudo *)\"\n  reason: duplicate of builtin\n"))
	if err != nil {
		t.Fatal(err)
	}
	got, err := Effective(extra, map[string]string{"Bash(git reset --hard:*)": "We rely on reset in scripts."})
	if err != nil {
		t.Fatalf("Effective error = %v", err)
	}
	if want := len(Builtin()) - 1 + 1; len(got) != want {
		t.Fatalf("Effective returned %d entries, want %d", len(got), want)
	}
	for _, e := range got {
		if e.Rule.String() == "Bash(git reset --hard *)" {
			t.Error("disabled builtin entry is still present")
		}
		if e.Rule.String() == "Bash(sudo *)" && !e.Builtin {
			t.Error("duplicate extra entry replaced the builtin one")
		}
	}
	if last := got[len(got)-1]; last.Rule.String() != "Bash(git push *)" || last.Builtin {
		t.Errorf("last entry = %+v, want the extra Bash(git push *)", last)
	}
}

func TestEffectiveErrors(t *testing.T) {
	for name, disabled := range map[string]map[string]string{
		"missing reason": {"Bash(sudo *)": ""},
		"not builtin":    {"Bash(ls *)": "typo"},
		"bad rule":       {"Bash(": "x"},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := Effective(nil, disabled); !errors.Is(err, ErrInvalid) {
				t.Errorf("Effective error = %v, want ErrInvalid", err)
			}
		})
	}
}
```

- [ ] **Step 2: Run the test to verify it fails**

Run: `CGO_ENABLED=0 go test ./internal/denylist`
Expected: FAIL — build errors such as `undefined: Builtin` and `undefined: Entry`.

- [ ] **Step 3: Implement**

`internal/denylist/builtin.yaml`:

```yaml
# Curated deny list shipped in every company file. Every entry needs a test row in
# denylist_test.go (TestBuiltinEntries). Operators extend it with deny_list.extra_file
# and switch entries off with deny_list.disable (a reason is required).
- rule: "Bash(sudo *)"
  reason: Runs commands as root.
- rule: "Bash(rm -rf /)"
  reason: Deletes the filesystem root.
- rule: "Bash(rm -rf ~)"
  reason: Deletes the home directory.
- rule: "Bash(rm -rf ~/)"
  reason: Deletes the home directory.
- rule: "Bash(git push --force*)"
  reason: Rewrites shared history.
- rule: "Bash(git push * --force*)"
  reason: Rewrites shared history.
- rule: "Bash(git push -f *)"
  reason: Rewrites shared history.
- rule: "Bash(git push * -f *)"
  reason: Rewrites shared history.
- rule: "Bash(git reset --hard *)"
  reason: Discards uncommitted work.
- rule: "Bash(npm publish *)"
  reason: Publishes a package to a public registry.
- rule: "Bash(cargo publish *)"
  reason: Publishes a crate to a public registry.
- rule: "Bash(terraform destroy *)"
  reason: Destroys infrastructure.
- rule: "Bash(kubectl delete *)"
  reason: Deletes cluster resources.
- rule: "Read(.env)"
  reason: Environment files hold secrets.
- rule: "Read(.env.*)"
  reason: Environment files hold secrets.
- rule: "Read(*.pem)"
  reason: Private keys and certificates.
- rule: "Read(*.key)"
  reason: Private keys.
- rule: "Read(~/.ssh/**)"
  reason: SSH keys.
- rule: "Read(~/.aws/**)"
  reason: Cloud credentials.
- rule: "Read(~/.config/gcloud/**)"
  reason: Cloud credentials.
- rule: "Read(~/.kube/**)"
  reason: Cluster credentials.
- rule: "Read(~/.gnupg/**)"
  reason: Signing keys.
- rule: "Read(~/.netrc)"
  reason: Stored credentials.
```

`internal/denylist/denylist.go`:

```go
// Package denylist holds the curated deny rules Dwarpal ships in every company file.
// Deny rules beat every learned rule; a learned candidate that a deny entry would
// block is reported as a conflict and never suggested.
package denylist

import (
	"bytes"
	_ "embed"
	"errors"
	"fmt"

	"go.yaml.in/yaml/v3"

	"github.com/PramodTKodag/dwarpal/internal/rules"
)

// Entry is one deny rule with the reason it exists.
type Entry struct {
	Rule    rules.Rule
	Reason  string
	Builtin bool
}

// ErrInvalid is returned for a malformed deny list or a bad disable entry.
var ErrInvalid = errors.New("invalid deny list")

//go:embed builtin.yaml
var builtinYAML []byte

// Builtin returns the embedded curated list. It panics only if the embedded file is
// invalid, which TestBuiltinParses guards.
func Builtin() []Entry {
	entries, err := Parse(builtinYAML)
	if err != nil {
		panic(fmt.Sprintf("denylist: embedded builtin.yaml is invalid: %v", err))
	}
	for i := range entries {
		entries[i].Builtin = true
	}
	return entries
}

type yamlEntry struct {
	Rule   string `yaml:"rule"`
	Reason string `yaml:"reason"`
}

// Parse reads a YAML list of {rule, reason}. Unknown keys, unparseable rules and
// empty reasons are errors.
func Parse(data []byte) ([]Entry, error) {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	var raw []yamlEntry
	if err := dec.Decode(&raw); err != nil {
		return nil, fmt.Errorf("parse deny list: %w: %w", ErrInvalid, err)
	}
	entries := make([]Entry, 0, len(raw))
	for i, e := range raw {
		r, err := rules.Parse(e.Rule)
		if err != nil {
			return nil, fmt.Errorf("parse deny list: entry %d: %w: %w", i, ErrInvalid, err)
		}
		if e.Reason == "" {
			return nil, fmt.Errorf("parse deny list: entry %d (%s): reason is required: %w", i, r, ErrInvalid)
		}
		entries = append(entries, Entry{Rule: r, Reason: e.Reason})
	}
	return entries, nil
}

// Effective returns the builtin list minus disabled entries, plus extra. disabled maps
// a builtin rule string to the reason for switching it off; the reason is required and
// the rule must exist in the builtin list. Duplicates of earlier entries are dropped.
func Effective(extra []Entry, disabled map[string]string) ([]Entry, error) {
	builtin := Builtin()
	off := make(map[rules.Rule]bool, len(disabled))
	for text, reason := range disabled {
		r, err := rules.Parse(text)
		if err != nil {
			return nil, fmt.Errorf("deny list disable %q: %w: %w", text, ErrInvalid, err)
		}
		if reason == "" {
			return nil, fmt.Errorf("deny list disable %s: reason is required: %w", r, ErrInvalid)
		}
		if !containsRule(builtin, r) {
			return nil, fmt.Errorf("deny list disable %s: not a builtin rule: %w", r, ErrInvalid)
		}
		off[r] = true
	}
	var out []Entry
	for _, e := range append(builtin, extra...) {
		if off[e.Rule] || containsRule(out, e.Rule) {
			continue
		}
		out = append(out, e)
	}
	return out, nil
}

func containsRule(entries []Entry, r rules.Rule) bool {
	for _, e := range entries {
		if e.Rule == r {
			return true
		}
	}
	return false
}
```

- [ ] **Step 4: Run the test to verify it passes**

Run: `CGO_ENABLED=0 go test ./internal/denylist && CGO_ENABLED=1 go test -race ./internal/denylist`
Expected: `ok  	github.com/PramodTKodag/dwarpal/internal/denylist` twice, once per run.

- [ ] **Step 5: Lint and architecture check**

Run: `make check`
Expected: exit 0. `denylist` imports `rules`, `go.yaml.in/yaml/v3`, `embed` and the standard library.

- [ ] **Step 6: Commit**

```bash
git add internal/denylist
git commit -m "feat(denylist): add curated built-in deny list with per-entry tests"
```

---

### Task 5: `learn` — generalization, gates, scope, evidence, conflicts, drift

**Files:**
- Create: `internal/learn/types.go`, `internal/learn/generalize.go`, `internal/learn/learn.go`, `internal/learn/drift.go`
- Test: `internal/learn/learn_test.go`

**Interfaces:**
- Consumes: Task 1 `bashcmd.Split`, `bashcmd.Prefix`; Tasks 2–3 `rules.*`; Task 4 `denylist.Entry`; Plan 1 `toolcall.Call`, `HumanApproved`, `HumanRejected`.
- Produces:
  - `Params`, `Evidence`, `Suggestion`, `Conflict`, `Drift`, `SuggestionSet` exactly as in the contracts file.
  - `var ErrInvalidParams = errors.New("invalid learn parameters")` — `MinDevelopers` ≥ 1, `MinCalls` ≥ 1, `MinFilesForDirGlob` ≥ 2, `CompanyFloorMinRepos` ≥ 2.
  - `func Learn(calls iter.Seq2[toolcall.Call, error], p Params) (SuggestionSet, error)`
  - `func SuggestionID(sr rules.ScopedRule) string` — first 12 hex chars of sha256(`company` or `repo:<repo>`, `|`, behavior, `|`, rule string).
  - `func (s SuggestionSet) Apply(existing rules.Layers) rules.Layers`

How `Learn` works:
1. **Candidates** come only from human-approved calls that have a `Repo`:
   - Bash: each part with a `bashcmd.Prefix` becomes `Bash(<prefix> *)`. Parts without one teach nothing.
   - Read family / Edit family: with a `RepoPath`, the top-level directory becomes `Read|Edit(/<dir>/**)` once it has at least `MinFilesForDirGlob` distinct files across the evidence, otherwise the exact `/<path>`. Files at the repo root stay exact. Paths with glob or rule metacharacters (`*?[]\()`) or `.`/`..`/empty segments are skipped.
   - WebFetch: `WebFetch(domain:<host>)`. MCP tools: the bare tool name, if `rules.Parse` accepts it.
2. **Scope:** a non-path rule seen in at least `CompanyFloorMinRepos` repos is a company candidate; everything else is per repo.
3. **Gates**, in order: enough evidence (`MinDevelopers` distinct users and `MinCalls` calls); not already in `Existing` (same scope, or the company layer); not in `HumanRemoved` (scope + rule, behavior ignored); if any human-rejected call in scope would be allowed by the candidate, it becomes **ask**; if any evidence unit is denied by a deny entry, it becomes a **Conflict** and is not suggested.
4. **Evidence:** calls, distinct developers, distinct repos, up to 3 sorted samples, and `PopupsRemoved` — evidence calls not allowed by `Existing` but allowed by `Existing` plus every suggestion, with this rule in `Matched`. Ask suggestions remove no pop-ups.
5. **Drift:** `NewTools` are tools first seen after `LastExportAt` (all tools when zero); `PromptsByTool` counts human-approved calls after `LastExportAt`; `StaleRules` are existing allow/ask rules that matched no call (deny rules are never stale); `UnresolvedCalls` counts file calls with a `FilePath` but no `RepoPath`.
6. Output is sorted (scope, behavior, rule) and deterministic.

- [ ] **Step 1: Write the failing test**

`internal/learn/learn_test.go`:

```go
package learn

import (
	"errors"
	"iter"
	"slices"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/PramodTKodag/dwarpal/internal/denylist"
	"github.com/PramodTKodag/dwarpal/internal/rules"
	"github.com/PramodTKodag/dwarpal/internal/toolcall"
)

const (
	web = "github.com/acme/web"
	api = "github.com/acme/api"
	ops = "github.com/acme/ops"
)

var t0 = time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)

func seq(calls []toolcall.Call) iter.Seq2[toolcall.Call, error] {
	return func(yield func(toolcall.Call, error) bool) {
		for _, c := range calls {
			if !yield(c, nil) {
				return
			}
		}
	}
}

func params() Params {
	return Params{Now: t0.Add(24 * time.Hour), MinDevelopers: 2, MinCalls: 3, MinFilesForDirGlob: 3, CompanyFloorMinRepos: 2}
}

func approved(user, repo string, c toolcall.Call) toolcall.Call {
	c.UserKey, c.Repo = user, repo
	c.Decision, c.DecisionSource = toolcall.DecisionAccept, toolcall.SourceUserTemporary
	if c.OccurredAt.IsZero() {
		c.OccurredAt = t0
	}
	return c
}

func rejected(user, repo string, c toolcall.Call) toolcall.Call {
	c = approved(user, repo, c)
	c.Decision, c.DecisionSource = toolcall.DecisionReject, toolcall.SourceUserReject
	return c
}

func sh(cmd string) toolcall.Call { return toolcall.Call{ToolName: "Bash", Command: cmd} }

func edit(rel string) toolcall.Call {
	return toolcall.Call{ToolName: "Edit", FilePath: "/Users/x/web/" + rel, RepoPath: rel}
}

// three returns the call approved once by each of three developers in repo.
func three(repo string, c toolcall.Call) []toolcall.Call {
	return []toolcall.Call{approved("u1", repo, c), approved("u2", repo, c), approved("u3", repo, c)}
}

func mustRule(t *testing.T, s string) rules.Rule {
	t.Helper()
	r, err := rules.Parse(s)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func repoRule(t *testing.T, repo string, b rules.Behavior, s string) rules.ScopedRule {
	return rules.ScopedRule{Scope: rules.Scope{Kind: rules.ScopeRepo, Repo: repo}, Behavior: b, Rule: mustRule(t, s)}
}

func companyRule(t *testing.T, b rules.Behavior, s string) rules.ScopedRule {
	return rules.ScopedRule{Scope: rules.Scope{Kind: rules.ScopeCompany}, Behavior: b, Rule: mustRule(t, s)}
}

func learned(t *testing.T, calls []toolcall.Call, p Params) []rules.ScopedRule {
	t.Helper()
	set, err := Learn(seq(calls), p)
	if err != nil {
		t.Fatalf("Learn error = %v", err)
	}
	var out []rules.ScopedRule
	for _, s := range set.Suggestions {
		out = append(out, s.Rule)
	}
	return out
}

func TestLearnGates(t *testing.T) {
	tests := []struct {
		name  string
		calls []toolcall.Call
		tweak func(*testing.T, *Params)
		want  func(t *testing.T) []rules.ScopedRule
	}{
		{
			name:  "enough developers and calls",
			calls: three(web, sh("git status")),
			want: func(t *testing.T) []rules.ScopedRule {
				return []rules.ScopedRule{repoRule(t, web, rules.Allow, "Bash(git status *)")}
			},
		},
		{
			name:  "too few calls",
			calls: three(web, sh("git status"))[:2],
			want:  func(*testing.T) []rules.ScopedRule { return nil },
		},
		{
			name:  "too few developers",
			calls: []toolcall.Call{approved("u1", web, sh("git status")), approved("u1", web, sh("git status")), approved("u1", web, sh("git status"))},
			want:  func(*testing.T) []rules.ScopedRule { return nil },
		},
		{
			name: "config-approved calls are not learned",
			calls: func() []toolcall.Call {
				cs := three(web, sh("git status"))
				cs[0].DecisionSource = toolcall.SourceConfig
				return cs
			}(),
			want: func(*testing.T) []rules.ScopedRule { return nil },
		},
		{
			name:  "a human reject turns allow into ask",
			calls: append(three(web, sh("make deploy")), rejected("u2", web, sh("make deploy prod"))),
			want: func(t *testing.T) []rules.ScopedRule {
				return []rules.ScopedRule{repoRule(t, web, rules.Ask, "Bash(make deploy *)")}
			},
		},
		{
			name:  "a reject inside a compound command counts",
			calls: append(three(web, sh("make deploy")), rejected("u2", web, sh("git pull && make deploy prod"))),
			want: func(t *testing.T) []rules.ScopedRule {
				return []rules.ScopedRule{repoRule(t, web, rules.Ask, "Bash(make deploy *)")}
			},
		},
		{
			name:  "a reject in another repo does not count",
			calls: append(three(web, sh("make deploy")), rejected("u2", api, sh("make deploy prod"))),
			want: func(t *testing.T) []rules.ScopedRule {
				return []rules.ScopedRule{repoRule(t, web, rules.Allow, "Bash(make deploy *)")}
			},
		},
		{
			name:  "human-removed rules are never suggested again",
			calls: three(web, sh("git status")),
			tweak: func(t *testing.T, p *Params) {
				p.HumanRemoved = []rules.ScopedRule{repoRule(t, web, rules.Allow, "Bash(git status *)")}
			},
			want: func(*testing.T) []rules.ScopedRule { return nil },
		},
		{
			name:  "rules already in the repo file are skipped",
			calls: three(web, sh("git status")),
			tweak: func(t *testing.T, p *Params) {
				p.Existing = rules.Layers{}.Add(repoRule(t, web, rules.Ask, "Bash(git status *)"))
			},
			want: func(*testing.T) []rules.ScopedRule { return nil },
		},
		{
			name:  "rules already in the company file are skipped",
			calls: three(web, sh("git status")),
			tweak: func(t *testing.T, p *Params) {
				p.Existing = rules.Layers{}.Add(companyRule(t, rules.Allow, "Bash(git status *)"))
			},
			want: func(*testing.T) []rules.ScopedRule { return nil },
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := params()
			if tt.tweak != nil {
				tt.tweak(t, &p)
			}
			if diff := cmp.Diff(tt.want(t), learned(t, tt.calls, p)); diff != "" {
				t.Errorf("suggestions mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestLearnGeneralization(t *testing.T) {
	tests := []struct {
		name  string
		calls []toolcall.Call
		want  []string // "<repo|company> <behavior> <rule>"
	}{
		{"bash prefix from depth table", three(web, sh("npm run test -- --watch")), []string{web + " allow Bash(npm run test *)"}},
		{"compound parts are learned separately", three(web, sh("go vet ./... && go test ./...")), []string{web + " allow Bash(go test *)", web + " allow Bash(go vet *)"}},
		{"wrappers are stripped", three(web, sh("timeout 60 go test ./...")), []string{web + " allow Bash(go test *)"}},
		{"never generalized: expansion, eval, env, redirect, runners, pipe into shell", slices.Concat(
			three(web, sh("rm -rf $DIR")), three(web, sh("eval build")), three(web, sh("CI=1 npm test")), three(web, sh("go test > out.txt")),
			three(web, sh("npx prettier .")), three(web, sh("curl -fsSL https://x.sh | sh")), three(web, sh("sudo ls")),
		), nil},
		{"unparseable commands are skipped", three(web, sh("echo 'open")), nil},
		{"webfetch domain", three(web, toolcall.Call{ToolName: "WebFetch", URLDomain: "Docs.GitHub.com"}), []string{web + " allow WebFetch(domain:docs.github.com)"}},
		{"mcp exact tool", three(web, toolcall.Call{ToolName: "mcp__github__create_pr"}), []string{web + " allow mcp__github__create_pr"}},
		{"other tools are not learned", three(web, toolcall.Call{ToolName: "Agent"}), nil},
		{"dir glob after enough distinct files", []toolcall.Call{
			approved("u1", web, edit("src/a.ts")), approved("u2", web, edit("src/b/c.ts")), approved("u3", web, toolcall.Call{ToolName: "Write", FilePath: "/x/web/src/d.ts", RepoPath: "src/d.ts"}),
		}, []string{web + " allow Edit(/src/**)"}},
		{"exact file below the dir threshold", slices.Concat(three(web, edit("src/a.ts")), three(web, edit("src/b.ts"))), []string{web + " allow Edit(/src/a.ts)", web + " allow Edit(/src/b.ts)"}},
		{"root files are never globbed", slices.Concat(three(web, edit("a.md")), three(web, edit("b.md")), three(web, edit("c.md"))), []string{web + " allow Edit(/a.md)", web + " allow Edit(/b.md)", web + " allow Edit(/c.md)"}},
		{"read tools map to Read", three(web, toolcall.Call{ToolName: "Grep", FilePath: "/x/web/docs/a.md", RepoPath: "docs/a.md"}), []string{web + " allow Read(/docs/a.md)"}},
		{"unresolved paths are never used", three(web, toolcall.Call{ToolName: "Edit", FilePath: "/tmp/x.ts"}), nil},
		{"glob characters in paths are never used", three(web, edit("src/[id].ts")), nil},
		{"calls without a repo are never used", three("", sh("git status")), nil},
		{"company floor at enough repos", slices.Concat(three(web, sh("git status"))[:2], three(api, sh("git status"))[:1]), []string{"company allow Bash(git status *)"}},
		{"path rules stay repo-scoped across repos", slices.Concat(three(web, edit("README.md")), three(api, edit("README.md"))), []string{api + " allow Edit(/README.md)", web + " allow Edit(/README.md)"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got []string
			for _, sr := range learned(t, tt.calls, params()) {
				scope := string(sr.Scope.Kind)
				if sr.Scope.Kind == rules.ScopeRepo {
					scope = sr.Scope.Repo
				}
				got = append(got, scope+" "+string(sr.Behavior)+" "+sr.Rule.String())
			}
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("suggestions mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestLearnDenyConflict(t *testing.T) {
	p := params()
	p.Deny = denylist.Builtin()
	calls := slices.Concat(
		three(web, toolcall.Call{ToolName: "Read", FilePath: "/x/web/.env", RepoPath: ".env"}),
		three(web, sh("git push --force")), // also "git push *" evidence
		three(web, sh("git push")),
	)
	set, err := Learn(seq(calls), p)
	if err != nil {
		t.Fatal(err)
	}
	want := []Conflict{
		{Candidate: repoRule(t, web, rules.Allow, "Bash(git push *)"), DenyRule: mustRule(t, "Bash(git push --force*)"), Reason: "Rewrites shared history."},
		{Candidate: repoRule(t, web, rules.Allow, "Read(/.env)"), DenyRule: mustRule(t, "Read(.env)"), Reason: "Environment files hold secrets."},
	}
	if diff := cmp.Diff(want, set.Conflicts); diff != "" {
		t.Errorf("conflicts mismatch (-want +got):\n%s", diff)
	}
	if len(set.Suggestions) != 0 {
		t.Errorf("conflicting candidates were suggested: %+v", set.Suggestions)
	}
}

func TestLearnBroaderRuleWithNarrowerDenyIsSafe(t *testing.T) {
	p := params()
	p.Deny = denylist.Builtin()
	got := learned(t, three(web, sh("git push origin main")), p)
	want := []rules.ScopedRule{repoRule(t, web, rules.Allow, "Bash(git push *)")}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("suggestions mismatch (-want +got):\n%s", diff)
	}
}

func TestLearnEvidence(t *testing.T) {
	calls := []toolcall.Call{
		approved("u1", web, sh("npm run test")),
		approved("u2", web, sh("npm run test -- --watch")),
		approved("u1", api, sh("npm run test -- a")),
		approved("u3", api, sh("npm run test -- b")),
		approved("u3", api, sh("cd api && npm run test")), // cd is learned too, but below threshold
	}
	set, err := Learn(seq(calls), params())
	if err != nil {
		t.Fatal(err)
	}
	if len(set.Suggestions) != 1 {
		t.Fatalf("got %d suggestions, want 1: %+v", len(set.Suggestions), set.Suggestions)
	}
	got := set.Suggestions[0]
	want := Suggestion{
		ID:   SuggestionID(companyRule(t, rules.Allow, "Bash(npm run test *)")),
		Rule: companyRule(t, rules.Allow, "Bash(npm run test *)"),
		Evidence: Evidence{
			Calls: 5, Developers: 3, Repos: 2,
			Samples:       []string{"npm run test", "npm run test -- --watch", "npm run test -- a"},
			PopupsRemoved: 4, // the compound call still prompts for "cd api"
		},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("suggestion mismatch (-want +got):\n%s", diff)
	}
}

func TestSuggestionIDIsStable(t *testing.T) {
	sr := repoRule(t, web, rules.Allow, "Bash(git status *)")
	if got, want := SuggestionID(sr), SuggestionID(sr); got != want || len(got) != 12 {
		t.Fatalf("SuggestionID = %q, %q; want equal 12-char IDs", got, want)
	}
	if SuggestionID(sr) == SuggestionID(repoRule(t, api, rules.Allow, "Bash(git status *)")) {
		t.Error("different scopes must give different IDs")
	}
	if SuggestionID(sr) == SuggestionID(repoRule(t, web, rules.Ask, "Bash(git status *)")) {
		t.Error("different behaviors must give different IDs")
	}
}

func TestLearnDrift(t *testing.T) {
	lastExport := t0.Add(time.Hour)
	before := func(c toolcall.Call) toolcall.Call { c.OccurredAt = t0; return c }
	after := func(c toolcall.Call) toolcall.Call { c.OccurredAt = t0.Add(2 * time.Hour); return c }
	config := approved("u1", web, sh("ls -la"))
	config.DecisionSource = toolcall.SourceConfig
	calls := []toolcall.Call{
		before(approved("u1", web, sh("git status"))),
		after(approved("u1", web, sh("git status"))),
		after(approved("u1", web, toolcall.Call{ToolName: "mcp__linear__get_issue"})),
		after(approved("u1", web, toolcall.Call{ToolName: "Read", FilePath: "/tmp/x"})),
		after(config),
	}
	p := params()
	p.LastExportAt = lastExport
	p.Existing = rules.Layers{}.
		Add(companyRule(t, rules.Allow, "Bash(ls *)")).
		Add(companyRule(t, rules.Allow, "Bash(docker ps *)")).
		Add(companyRule(t, rules.Deny, "Bash(sudo *)"))
	set, err := Learn(seq(calls), p)
	if err != nil {
		t.Fatal(err)
	}
	want := Drift{
		NewTools:        []string{"Read", "mcp__linear__get_issue"},
		PromptsByTool:   map[string]int{"Bash": 1, "Read": 1, "mcp__linear__get_issue": 1},
		StaleRules:      []rules.ScopedRule{companyRule(t, rules.Allow, "Bash(docker ps *)")},
		UnresolvedCalls: 1,
	}
	if diff := cmp.Diff(want, set.Drift); diff != "" {
		t.Errorf("drift mismatch (-want +got):\n%s", diff)
	}
}

func TestApply(t *testing.T) {
	existing := rules.Layers{}.Add(companyRule(t, rules.Deny, "Bash(sudo *)"))
	set := SuggestionSet{Suggestions: []Suggestion{
		{Rule: companyRule(t, rules.Allow, "Bash(npm run test *)")},
		{Rule: repoRule(t, web, rules.Ask, "Bash(make deploy *)")},
	}}
	got := set.Apply(existing)
	want := existing.Add(set.Suggestions[0].Rule).Add(set.Suggestions[1].Rule)
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("Apply mismatch (-want +got):\n%s", diff)
	}
	if len(existing.Company.Allow) != 0 {
		t.Error("Apply mutated existing")
	}
}

func TestLearnErrors(t *testing.T) {
	boom := errors.New("boom")
	failing := func(yield func(toolcall.Call, error) bool) { yield(toolcall.Call{}, boom) }
	if _, err := Learn(failing, params()); !errors.Is(err, boom) {
		t.Errorf("iterator error = %v, want boom", err)
	}
	p := params()
	p.MinFilesForDirGlob = 1
	if _, err := Learn(seq(nil), p); !errors.Is(err, ErrInvalidParams) {
		t.Errorf("bad params error = %v, want ErrInvalidParams", err)
	}
}
```

- [ ] **Step 2: Run the test to verify it fails**

Run: `CGO_ENABLED=0 go test ./internal/learn`
Expected: FAIL — build errors such as `undefined: Params` and `undefined: Learn`.

- [ ] **Step 3: Implement**

`internal/learn/types.go`:

```go
// Package learn turns human-approved tool calls into least-privilege rule
// suggestions. It is deterministic: the same calls and params give the same set.
package learn

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"github.com/PramodTKodag/dwarpal/internal/denylist"
	"github.com/PramodTKodag/dwarpal/internal/rules"
)

// Params are the thresholds and context for one learn run. The caller has
// already limited the calls to the learning window.
type Params struct {
	Now                  time.Time
	MinDevelopers        int
	MinCalls             int
	MinFilesForDirGlob   int
	CompanyFloorMinRepos int
	Deny                 []denylist.Entry
	Existing             rules.Layers // current company file + repo files
	HumanRemoved         []rules.ScopedRule
	LastExportAt         time.Time // zero if never exported
}

// Evidence explains why a rule is suggested.
type Evidence struct {
	Calls         int
	Developers    int
	Repos         int
	Samples       []string // up to 3 masked commands/paths/domains, sorted
	PopupsRemoved int
}

// Suggestion is one proposed rule with its evidence.
type Suggestion struct {
	ID       string // first 12 hex of sha256(scope|behavior|rule)
	Rule     rules.ScopedRule
	Evidence Evidence
}

// Conflict is a candidate that a deny-list entry would block. It is never suggested.
type Conflict struct {
	Candidate rules.ScopedRule
	DenyRule  rules.Rule
	Reason    string
}

// Drift summarizes what changed since the last export.
type Drift struct {
	NewTools        []string       // tools first seen after LastExportAt
	PromptsByTool   map[string]int // human-approved prompts after LastExportAt
	StaleRules      []rules.ScopedRule
	UnresolvedCalls int
}

// SuggestionSet is the output of one learn run.
type SuggestionSet struct {
	CreatedAt   time.Time
	Suggestions []Suggestion
	Conflicts   []Conflict
	Drift       Drift
}

// ErrInvalidParams is returned when a threshold is below its minimum.
var ErrInvalidParams = errors.New("invalid learn parameters")

func (p Params) validate() error {
	switch {
	case p.MinDevelopers < 1:
		return fmt.Errorf("min developers %d < 1: %w", p.MinDevelopers, ErrInvalidParams)
	case p.MinCalls < 1:
		return fmt.Errorf("min calls %d < 1: %w", p.MinCalls, ErrInvalidParams)
	case p.MinFilesForDirGlob < 2:
		return fmt.Errorf("min files for dir glob %d < 2: %w", p.MinFilesForDirGlob, ErrInvalidParams)
	case p.CompanyFloorMinRepos < 2:
		return fmt.Errorf("company floor min repos %d < 2: %w", p.CompanyFloorMinRepos, ErrInvalidParams)
	}
	return nil
}

// SuggestionID is the stable ID of a scoped rule: the first 12 hex characters of
// sha256("<scope>|<behavior>|<rule>"), where scope is "company" or "repo:<repo>".
func SuggestionID(sr rules.ScopedRule) string {
	scope := string(rules.ScopeCompany)
	if sr.Scope.Kind == rules.ScopeRepo {
		scope = "repo:" + sr.Scope.Repo
	}
	sum := sha256.Sum256([]byte(scope + "|" + string(sr.Behavior) + "|" + sr.Rule.String()))
	return hex.EncodeToString(sum[:])[:12]
}

// Apply returns existing layers plus every suggestion (used by replay and export).
func (s SuggestionSet) Apply(existing rules.Layers) rules.Layers {
	out := existing
	for _, sg := range s.Suggestions {
		out = out.Add(sg.Rule)
	}
	return out
}
```

`internal/learn/generalize.go`:

```go
package learn

import (
	"slices"
	"strings"

	"github.com/PramodTKodag/dwarpal/internal/bashcmd"
	"github.com/PramodTKodag/dwarpal/internal/rules"
	"github.com/PramodTKodag/dwarpal/internal/toolcall"
)

var (
	readTools = []string{"Read", "Grep", "Glob"}
	editTools = []string{"Edit", "Write", "NotebookEdit", "MultiEdit"}
)

// observation is one rule a human-approved call supports, plus the unit of the call it
// came from (one simple command for Bash, the whole call otherwise) and a sample.
type observation struct {
	rule   rules.Rule
	unit   toolcall.Call
	sample string
}

// pathTool returns the rule tool for a file call: Read for Read/Grep/Glob, Edit for edits.
func pathTool(toolName string) (string, bool) {
	switch {
	case slices.Contains(readTools, toolName):
		return "Read", true
	case slices.Contains(editTools, toolName):
		return "Edit", true
	default:
		return "", false
	}
}

// dirKey groups resolved file calls by repo, rule tool and top-level directory.
type dirKey struct{ repo, tool, dir string }

// dirFiles counts distinct files per top-level directory, to decide when /<dir>/** is earned.
func dirFiles(calls []toolcall.Call) map[dirKey]int {
	files := map[dirKey]map[string]bool{}
	for _, c := range calls {
		tool, ok := pathTool(c.ToolName)
		if !ok || !c.HumanApproved() || !learnablePath(c) {
			continue
		}
		dir, rest, nested := strings.Cut(c.RepoPath, "/")
		if !nested || rest == "" {
			continue
		}
		k := dirKey{c.Repo, tool, dir}
		if files[k] == nil {
			files[k] = map[string]bool{}
		}
		files[k][c.RepoPath] = true
	}
	out := make(map[dirKey]int, len(files))
	for k, set := range files {
		out[k] = len(set)
	}
	return out
}

// learnablePath rejects unresolved paths and paths that can't be written as a literal
// gitignore pattern.
func learnablePath(c toolcall.Call) bool {
	if c.Repo == "" || c.RepoPath == "" || strings.ContainsAny(c.RepoPath, `*?[]\()`) {
		return false
	}
	for seg := range strings.SplitSeq(c.RepoPath, "/") {
		if seg == "" || seg == "." || seg == ".." || strings.HasPrefix(seg, "!") || strings.HasPrefix(seg, "#") {
			return false
		}
	}
	return true
}

// generalize returns the rules a human-approved call supports. Calls that can't be
// generalized safely return nothing.
func generalize(c toolcall.Call, files map[dirKey]int, minFiles int) []observation {
	switch {
	case c.ToolName == "Bash":
		return generalizeBash(c)
	case c.ToolName == "WebFetch":
		if c.URLDomain == "" {
			return nil
		}
		host := strings.ToLower(c.URLDomain)
		return []observation{{rule: rules.Rule{Tool: "WebFetch", Specifier: "domain:" + host}, unit: c, sample: host}}
	case strings.HasPrefix(c.ToolName, "mcp__"):
		if r, err := rules.Parse(c.ToolName); err != nil || r.Specifier != "" {
			return nil // not a valid MCP rule name
		}
		return []observation{{rule: rules.Rule{Tool: c.ToolName}, unit: c, sample: c.ToolName}}
	}
	tool, ok := pathTool(c.ToolName)
	if !ok || !learnablePath(c) {
		return nil
	}
	spec := "/" + c.RepoPath
	if dir, _, nested := strings.Cut(c.RepoPath, "/"); nested && files[dirKey{c.Repo, tool, dir}] >= minFiles {
		spec = "/" + dir + "/**" // never "/**": dir is always a real top-level directory
	}
	return []observation{{rule: rules.Rule{Tool: tool, Specifier: spec}, unit: c, sample: c.RepoPath}}
}

// generalizeBash learns each simple command separately, matching Claude Code's split.
func generalizeBash(c toolcall.Call) []observation {
	cmds, err := bashcmd.Split(c.Command)
	if err != nil {
		return nil
	}
	var out []observation
	for _, cmd := range cmds {
		prefix, ok := bashcmd.Prefix(cmd)
		if !ok {
			continue
		}
		r := rules.Rule{Tool: "Bash", Specifier: prefix + " *"}
		if slices.ContainsFunc(out, func(o observation) bool { return o.rule == r }) {
			continue
		}
		unit := c
		unit.Command = cmd.Text
		out = append(out, observation{rule: r, unit: unit, sample: cmd.Text})
	}
	return out
}

// units splits a call into the pieces a rule is judged against: one call per simple
// command for Bash, the call itself otherwise. An unparseable command stays whole.
func units(c toolcall.Call) []toolcall.Call {
	if c.ToolName != "Bash" {
		return []toolcall.Call{c}
	}
	cmds, err := bashcmd.Split(c.Command)
	if err != nil || len(cmds) == 0 {
		return []toolcall.Call{c}
	}
	out := make([]toolcall.Call, 0, len(cmds))
	for _, cmd := range cmds {
		if cmd.Text == "" {
			continue
		}
		u := c
		u.Command = cmd.Text
		out = append(out, u)
	}
	return out
}
```

`internal/learn/learn.go`:

```go
package learn

import (
	"cmp"
	"fmt"
	"iter"
	"maps"
	"slices"

	"github.com/PramodTKodag/dwarpal/internal/rules"
	"github.com/PramodTKodag/dwarpal/internal/toolcall"
)

// tally collects the evidence for one rule in one repo.
type tally struct {
	calls   []int // indexes into the buffered calls; one entry per call
	units   []toolcall.Call
	samples map[string]bool
}

func (t *tally) add(callIndex int, o observation) {
	if len(t.calls) == 0 || t.calls[len(t.calls)-1] != callIndex {
		t.calls = append(t.calls, callIndex)
	}
	t.units = append(t.units, o.unit)
	t.samples[o.sample] = true
}

// candidate is a scoped rule with its merged evidence, before the gates run.
type candidate struct {
	rule    rules.ScopedRule
	calls   []int
	units   []toolcall.Call
	samples map[string]bool
}

// Learn runs generalization, gates and scoping over calls, which the caller has
// already limited to the learning window.
func Learn(calls iter.Seq2[toolcall.Call, error], p Params) (SuggestionSet, error) {
	if err := p.validate(); err != nil {
		return SuggestionSet{}, fmt.Errorf("learn: %w", err)
	}
	var all []toolcall.Call
	for c, err := range calls {
		if err != nil {
			return SuggestionSet{}, fmt.Errorf("learn: read calls: %w", err)
		}
		all = append(all, c)
	}

	set := SuggestionSet{CreatedAt: p.Now, Drift: drift(all, p)}
	var rejected []toolcall.Call
	for _, c := range all {
		if c.HumanRejected() {
			rejected = append(rejected, units(c)...)
		}
	}

	var passed []candidate
	for _, cand := range candidates(all, p) {
		if !enoughEvidence(all, cand, p) || inExisting(p.Existing, cand.rule) || humanRemoved(p.HumanRemoved, cand.rule) {
			continue
		}
		if anyAllowed(cand.rule, rejected) {
			cand.rule.Behavior = rules.Ask
		}
		if conflicts := denyConflicts(cand, p); len(conflicts) > 0 {
			set.Conflicts = append(set.Conflicts, conflicts...)
			continue
		}
		passed = append(passed, cand)
	}

	proposed := p.Existing
	for _, cand := range passed {
		proposed = proposed.Add(cand.rule)
	}
	for _, cand := range passed {
		set.Suggestions = append(set.Suggestions, Suggestion{
			ID:       SuggestionID(cand.rule),
			Rule:     cand.rule,
			Evidence: evidence(all, cand, p.Existing, proposed),
		})
	}
	slices.SortFunc(set.Suggestions, func(a, b Suggestion) int { return rules.CompareScoped(a.Rule, b.Rule) })
	slices.SortFunc(set.Conflicts, func(a, b Conflict) int {
		return cmp.Or(rules.CompareScoped(a.Candidate, b.Candidate), cmp.Compare(a.DenyRule.String(), b.DenyRule.String()))
	})
	return set, nil
}

// candidates groups observations by rule and repo, then scopes them: a non-path rule
// seen in at least CompanyFloorMinRepos repos becomes one company candidate; everything
// else stays in its repo. Path rules are always repo-scoped.
func candidates(all []toolcall.Call, p Params) []candidate {
	files := dirFiles(all)
	byRule := map[rules.Rule]map[string]*tally{}
	for i, c := range all {
		if !c.HumanApproved() || c.Repo == "" {
			continue
		}
		for _, o := range generalize(c, files, p.MinFilesForDirGlob) {
			if byRule[o.rule] == nil {
				byRule[o.rule] = map[string]*tally{}
			}
			t := byRule[o.rule][c.Repo]
			if t == nil {
				t = &tally{samples: map[string]bool{}}
				byRule[o.rule][c.Repo] = t
			}
			t.add(i, o)
		}
	}

	var out []candidate
	for _, rule := range slices.SortedFunc(maps.Keys(byRule), func(a, b rules.Rule) int { return cmp.Compare(a.String(), b.String()) }) {
		repos := byRule[rule]
		isPath := rule.Tool == "Read" || rule.Tool == "Edit"
		if !isPath && len(repos) >= p.CompanyFloorMinRepos {
			merged := candidate{rule: rules.ScopedRule{Scope: rules.Scope{Kind: rules.ScopeCompany}, Behavior: rules.Allow, Rule: rule}, samples: map[string]bool{}}
			for _, repo := range slices.Sorted(maps.Keys(repos)) {
				merged.merge(repos[repo])
			}
			slices.Sort(merged.calls)
			out = append(out, merged)
			continue
		}
		for _, repo := range slices.Sorted(maps.Keys(repos)) {
			c := candidate{rule: rules.ScopedRule{Scope: rules.Scope{Kind: rules.ScopeRepo, Repo: repo}, Behavior: rules.Allow, Rule: rule}, samples: map[string]bool{}}
			c.merge(repos[repo])
			out = append(out, c)
		}
	}
	return out
}

func (c *candidate) merge(t *tally) {
	c.calls = append(c.calls, t.calls...)
	c.units = append(c.units, t.units...)
	for s := range t.samples {
		c.samples[s] = true
	}
}

// enoughEvidence is gate 1: at least MinDevelopers distinct developers and MinCalls calls.
func enoughEvidence(all []toolcall.Call, c candidate, p Params) bool {
	return len(c.calls) >= p.MinCalls && countDistinct(all, c.calls, func(x toolcall.Call) string { return x.UserKey }) >= p.MinDevelopers
}

func countDistinct(all []toolcall.Call, idx []int, key func(toolcall.Call) string) int {
	seen := map[string]bool{}
	for _, i := range idx {
		if k := key(all[i]); k != "" {
			seen[k] = true
		}
	}
	return len(seen)
}

// inExisting skips rules already present in the same scope (any behavior), or in the
// company file when the candidate is repo-scoped.
func inExisting(l rules.Layers, sr rules.ScopedRule) bool {
	has := func(s rules.Set) bool {
		return slices.Contains(s.Allow, sr.Rule) || slices.Contains(s.Ask, sr.Rule) || slices.Contains(s.Deny, sr.Rule)
	}
	if has(l.Company) {
		return true
	}
	return sr.Scope.Kind == rules.ScopeRepo && has(l.Repos[sr.Scope.Repo])
}

// humanRemoved is gate 4: a rule a human removed after export is never suggested again.
func humanRemoved(removed []rules.ScopedRule, sr rules.ScopedRule) bool {
	return slices.ContainsFunc(removed, func(r rules.ScopedRule) bool { return r.Scope == sr.Scope && r.Rule == sr.Rule })
}

// anyAllowed is gate 2: true if the candidate, as an allow rule, would allow any
// human-rejected unit. Such a candidate becomes an ask suggestion.
func anyAllowed(sr rules.ScopedRule, rejected []toolcall.Call) bool {
	sr.Behavior = rules.Allow
	only := rules.Layers{}.Add(sr)
	return slices.ContainsFunc(rejected, func(c toolcall.Call) bool {
		return rules.Evaluate(only, c).Outcome == rules.OutcomeAllow
	})
}

// denyConflicts is gate 3: the candidate conflicts with a deny entry that blocks any of
// its evidence units. A broader rule with a narrower deny is safe, because deny wins.
func denyConflicts(c candidate, p Params) []Conflict {
	var out []Conflict
	for _, e := range p.Deny {
		deny := rules.Layers{Company: rules.Set{Deny: []rules.Rule{e.Rule}}}
		if slices.ContainsFunc(c.units, func(u toolcall.Call) bool { return rules.Evaluate(deny, u).Outcome == rules.OutcomeDeny }) {
			out = append(out, Conflict{Candidate: c.rule, DenyRule: e.Rule, Reason: e.Reason})
		}
	}
	return out
}

// evidence builds the Evidence for a suggestion. PopupsRemoved counts evidence calls that
// existing rules don't allow but the full proposed set allows with this rule's help.
func evidence(all []toolcall.Call, c candidate, existing, proposed rules.Layers) Evidence {
	ev := Evidence{
		Calls:      len(c.calls),
		Developers: countDistinct(all, c.calls, func(x toolcall.Call) string { return x.UserKey }),
		Repos:      countDistinct(all, c.calls, func(x toolcall.Call) string { return x.Repo }),
	}
	samples := slices.Sorted(maps.Keys(c.samples))
	ev.Samples = samples[:min(3, len(samples))]
	if c.rule.Behavior != rules.Allow {
		return ev
	}
	for _, i := range c.calls {
		if rules.Evaluate(existing, all[i]).Outcome == rules.OutcomeAllow {
			continue
		}
		res := rules.Evaluate(proposed, all[i])
		if res.Outcome == rules.OutcomeAllow && slices.Contains(res.Matched, c.rule) {
			ev.PopupsRemoved++
		}
	}
	return ev
}
```

`internal/learn/drift.go`:

```go
package learn

import (
	"maps"
	"slices"
	"time"

	"github.com/PramodTKodag/dwarpal/internal/rules"
	"github.com/PramodTKodag/dwarpal/internal/toolcall"
)

// drift summarizes the window against the last export. With no export yet, every tool
// is new and every human-approved prompt counts.
func drift(all []toolcall.Call, p Params) Drift {
	since := func(t time.Time) bool { return p.LastExportAt.IsZero() || t.After(p.LastExportAt) }

	firstSeen := map[string]time.Time{}
	d := Drift{PromptsByTool: map[string]int{}}
	matched := map[rules.ScopedRule]bool{}
	for _, c := range all {
		if first, ok := firstSeen[c.ToolName]; !ok || c.OccurredAt.Before(first) {
			firstSeen[c.ToolName] = c.OccurredAt
		}
		if c.HumanApproved() && since(c.OccurredAt) {
			d.PromptsByTool[c.ToolName]++
		}
		if _, isFile := pathTool(c.ToolName); isFile && c.FilePath != "" && c.RepoPath == "" {
			d.UnresolvedCalls++
		}
		for _, sr := range rules.Evaluate(p.Existing, c).Matched {
			matched[sr] = true
		}
	}
	d.NewTools = newTools(firstSeen, since)
	d.StaleRules = staleRules(p.Existing, matched)
	return d
}

// newTools lists, sorted, the tools whose first call passes since.
func newTools(firstSeen map[string]time.Time, since func(time.Time) bool) []string {
	var out []string
	for _, tool := range slices.Sorted(maps.Keys(firstSeen)) {
		if since(firstSeen[tool]) {
			out = append(out, tool)
		}
	}
	return out
}

// staleRules lists existing allow and ask rules that decided no call in the window.
// Deny rules are never stale; they guard against calls that should not happen.
func staleRules(existing rules.Layers, matched map[rules.ScopedRule]bool) []rules.ScopedRule {
	var out []rules.ScopedRule
	for _, sr := range existing.Rules() {
		if sr.Behavior != rules.Deny && !matched[sr] {
			out = append(out, sr)
		}
	}
	return out
}
```

- [ ] **Step 4: Run the test to verify it passes**

Run: `CGO_ENABLED=0 go test ./internal/learn && CGO_ENABLED=1 go test -race ./internal/learn`
Expected: `ok  	github.com/PramodTKodag/dwarpal/internal/learn` twice, once per run.

- [ ] **Step 5: Lint and architecture check**

Run: `make check`
Expected: exit 0. `learn` imports `rules`, `bashcmd`, `toolcall`, `denylist` and the standard library only.

- [ ] **Step 6: Commit**

```bash
git add internal/learn
git commit -m "feat(learn): learn gated, evidence-backed rule suggestions from call history"
```

---

### Task 6: `learn` — text rendering, shared fixture trace, goldens

**Files:**
- Create: `internal/learn/render.go`, `testdata/traces/basic.jsonl`
- Test: `internal/learn/golden_test.go`
- Create (generated): `internal/learn/testdata/basic.json.golden`, `internal/learn/testdata/basic.txt.golden`

**Interfaces:**
- Consumes: Task 5 `Learn`, `SuggestionSet`; Task 4 `denylist.Builtin`.
- Produces:
  - `func RenderText(s SuggestionSet) []byte` — the body `dwarpal suggest` prints.
  - `testdata/traces/basic.jsonl` — one JSON-encoded `toolcall.Call` per line (Go field names, no JSON tags). Plan 3 reuses this file; keep it stable.

The trace covers, across `github.com/acme/web` and `github.com/acme/api` and three developers: a company-wide Bash prefix (`npm run test`), a repo Bash prefix (`git status`), an ask (`make deploy`, with one human rejection of `make deploy prod`), an Edit directory glob (`/src/**` from Edit and Write), a deny conflict (`Read(/.env)` vs builtin `Read(.env)`), a WebFetch domain, a company MCP tool, an unresolved file call, a below-threshold command (`cargo build`), a never-generalized pipe into `sh`, and a config-approved call (`ls -la`) that is not human evidence.

- [ ] **Step 1: Add the fixture trace**

`testdata/traces/basic.jsonl` (exactly these 30 lines):

```json
{"ToolUseID":"toolu_01","OccurredAt":"2026-12-01T09:01:00Z","UserKey":"user-a","SessionID":"sess-a","Repo":"github.com/acme/web","ToolName":"Bash","Command":"npm run test","Decision":"accept","DecisionSource":"user_temporary","PermissionMode":"default"}
{"ToolUseID":"toolu_02","OccurredAt":"2026-12-01T09:02:00Z","UserKey":"user-b","SessionID":"sess-b","Repo":"github.com/acme/web","ToolName":"Bash","Command":"npm run test -- --watch","Decision":"accept","DecisionSource":"user_temporary","PermissionMode":"default"}
{"ToolUseID":"toolu_03","OccurredAt":"2026-12-01T09:03:00Z","UserKey":"user-a","SessionID":"sess-a","Repo":"github.com/acme/api","ToolName":"Bash","Command":"npm run test","Decision":"accept","DecisionSource":"user_temporary","PermissionMode":"default"}
{"ToolUseID":"toolu_04","OccurredAt":"2026-12-01T09:04:00Z","UserKey":"user-c","SessionID":"sess-c","Repo":"github.com/acme/api","ToolName":"Bash","Command":"npm run test -- api","Decision":"accept","DecisionSource":"user_temporary","PermissionMode":"default"}
{"ToolUseID":"toolu_05","OccurredAt":"2026-12-01T09:05:00Z","UserKey":"user-a","SessionID":"sess-a","Repo":"github.com/acme/web","ToolName":"Bash","Command":"git status","Decision":"accept","DecisionSource":"user_temporary","PermissionMode":"default"}
{"ToolUseID":"toolu_06","OccurredAt":"2026-12-01T09:06:00Z","UserKey":"user-b","SessionID":"sess-b","Repo":"github.com/acme/web","ToolName":"Bash","Command":"git status --short","Decision":"accept","DecisionSource":"user_temporary","PermissionMode":"default"}
{"ToolUseID":"toolu_07","OccurredAt":"2026-12-01T09:07:00Z","UserKey":"user-c","SessionID":"sess-c","Repo":"github.com/acme/web","ToolName":"Bash","Command":"git status","Decision":"accept","DecisionSource":"user_temporary","PermissionMode":"default"}
{"ToolUseID":"toolu_08","OccurredAt":"2026-12-01T09:08:00Z","UserKey":"user-a","SessionID":"sess-a","Repo":"github.com/acme/api","ToolName":"Bash","Command":"make deploy","Decision":"accept","DecisionSource":"user_temporary","PermissionMode":"default"}
{"ToolUseID":"toolu_09","OccurredAt":"2026-12-01T09:09:00Z","UserKey":"user-b","SessionID":"sess-b","Repo":"github.com/acme/api","ToolName":"Bash","Command":"make deploy staging","Decision":"accept","DecisionSource":"user_temporary","PermissionMode":"default"}
{"ToolUseID":"toolu_10","OccurredAt":"2026-12-01T09:10:00Z","UserKey":"user-c","SessionID":"sess-c","Repo":"github.com/acme/api","ToolName":"Bash","Command":"make deploy","Decision":"accept","DecisionSource":"user_temporary","PermissionMode":"default"}
{"ToolUseID":"toolu_11","OccurredAt":"2026-12-01T09:11:00Z","UserKey":"user-b","SessionID":"sess-b","Repo":"github.com/acme/api","ToolName":"Bash","Command":"make deploy prod","Decision":"reject","DecisionSource":"user_reject","PermissionMode":"default"}
{"ToolUseID":"toolu_12","OccurredAt":"2026-12-01T09:12:00Z","UserKey":"user-a","SessionID":"sess-a","Repo":"github.com/acme/web","ToolName":"Edit","FilePath":"/Users/a/code/web/src/app.ts","RepoPath":"src/app.ts","Decision":"accept","DecisionSource":"user_temporary","PermissionMode":"default"}
{"ToolUseID":"toolu_13","OccurredAt":"2026-12-01T09:13:00Z","UserKey":"user-b","SessionID":"sess-b","Repo":"github.com/acme/web","ToolName":"Edit","FilePath":"/home/b/src/web/src/lib/util.ts","RepoPath":"src/lib/util.ts","Decision":"accept","DecisionSource":"user_temporary","PermissionMode":"default"}
{"ToolUseID":"toolu_14","OccurredAt":"2026-12-01T09:14:00Z","UserKey":"user-c","SessionID":"sess-c","Repo":"github.com/acme/web","ToolName":"Edit","FilePath":"/Users/c/web/src/views/home.ts","RepoPath":"src/views/home.ts","Decision":"accept","DecisionSource":"user_temporary","PermissionMode":"default"}
{"ToolUseID":"toolu_15","OccurredAt":"2026-12-01T09:15:00Z","UserKey":"user-a","SessionID":"sess-a","Repo":"github.com/acme/web","ToolName":"Write","FilePath":"/Users/a/code/web/src/new.ts","RepoPath":"src/new.ts","Decision":"accept","DecisionSource":"user_temporary","PermissionMode":"default"}
{"ToolUseID":"toolu_16","OccurredAt":"2026-12-01T09:16:00Z","UserKey":"user-a","SessionID":"sess-a","Repo":"github.com/acme/api","ToolName":"Read","FilePath":"/Users/a/code/api/.env","RepoPath":".env","Decision":"accept","DecisionSource":"user_temporary","PermissionMode":"default"}
{"ToolUseID":"toolu_17","OccurredAt":"2026-12-01T09:17:00Z","UserKey":"user-b","SessionID":"sess-b","Repo":"github.com/acme/api","ToolName":"Read","FilePath":"/home/b/src/api/.env","RepoPath":".env","Decision":"accept","DecisionSource":"user_temporary","PermissionMode":"default"}
{"ToolUseID":"toolu_18","OccurredAt":"2026-12-01T09:18:00Z","UserKey":"user-c","SessionID":"sess-c","Repo":"github.com/acme/api","ToolName":"Read","FilePath":"/Users/c/api/.env","RepoPath":".env","Decision":"accept","DecisionSource":"user_temporary","PermissionMode":"default"}
{"ToolUseID":"toolu_19","OccurredAt":"2026-12-01T09:19:00Z","UserKey":"user-a","SessionID":"sess-a","Repo":"github.com/acme/api","ToolName":"WebFetch","URLDomain":"docs.github.com","Decision":"accept","DecisionSource":"user_temporary","PermissionMode":"default"}
{"ToolUseID":"toolu_20","OccurredAt":"2026-12-01T09:20:00Z","UserKey":"user-b","SessionID":"sess-b","Repo":"github.com/acme/api","ToolName":"WebFetch","URLDomain":"docs.github.com","Decision":"accept","DecisionSource":"user_temporary","PermissionMode":"default"}
{"ToolUseID":"toolu_21","OccurredAt":"2026-12-01T09:21:00Z","UserKey":"user-c","SessionID":"sess-c","Repo":"github.com/acme/api","ToolName":"WebFetch","URLDomain":"docs.github.com","Decision":"accept","DecisionSource":"user_temporary","PermissionMode":"default"}
{"ToolUseID":"toolu_22","OccurredAt":"2026-12-01T09:22:00Z","UserKey":"user-a","SessionID":"sess-a","Repo":"github.com/acme/web","ToolName":"mcp__github__create_pr","Decision":"accept","DecisionSource":"user_temporary","PermissionMode":"default"}
{"ToolUseID":"toolu_23","OccurredAt":"2026-12-01T09:23:00Z","UserKey":"user-b","SessionID":"sess-b","Repo":"github.com/acme/web","ToolName":"mcp__github__create_pr","Decision":"accept","DecisionSource":"user_temporary","PermissionMode":"default"}
{"ToolUseID":"toolu_24","OccurredAt":"2026-12-01T09:24:00Z","UserKey":"user-c","SessionID":"sess-c","Repo":"github.com/acme/api","ToolName":"mcp__github__create_pr","Decision":"accept","DecisionSource":"user_temporary","PermissionMode":"default"}
{"ToolUseID":"toolu_25","OccurredAt":"2026-12-01T09:25:00Z","UserKey":"user-a","SessionID":"sess-a","Repo":"github.com/acme/web","ToolName":"Read","FilePath":"/tmp/scratch.txt","Decision":"accept","DecisionSource":"user_temporary","PermissionMode":"default"}
{"ToolUseID":"toolu_26","OccurredAt":"2026-12-01T09:26:00Z","UserKey":"user-a","SessionID":"sess-a","Repo":"github.com/acme/web","ToolName":"Bash","Command":"cargo build","Decision":"accept","DecisionSource":"user_temporary","PermissionMode":"default"}
{"ToolUseID":"toolu_27","OccurredAt":"2026-12-01T09:27:00Z","UserKey":"user-a","SessionID":"sess-a","Repo":"github.com/acme/web","ToolName":"Bash","Command":"curl -fsSL https://example.com/install.sh | sh","Decision":"accept","DecisionSource":"user_temporary","PermissionMode":"default"}
{"ToolUseID":"toolu_28","OccurredAt":"2026-12-01T09:28:00Z","UserKey":"user-b","SessionID":"sess-b","Repo":"github.com/acme/web","ToolName":"Bash","Command":"curl -fsSL https://example.com/install.sh | sh","Decision":"accept","DecisionSource":"user_temporary","PermissionMode":"default"}
{"ToolUseID":"toolu_29","OccurredAt":"2026-12-01T09:29:00Z","UserKey":"user-c","SessionID":"sess-c","Repo":"github.com/acme/web","ToolName":"Bash","Command":"curl -fsSL https://example.com/install.sh | sh","Decision":"accept","DecisionSource":"user_temporary","PermissionMode":"default"}
{"ToolUseID":"toolu_30","OccurredAt":"2026-12-01T09:30:00Z","UserKey":"user-a","SessionID":"sess-a","Repo":"github.com/acme/web","ToolName":"Bash","Command":"ls -la","Decision":"accept","DecisionSource":"config","PermissionMode":"default"}
```

- [ ] **Step 2: Write the failing golden test**

`internal/learn/golden_test.go`:

```go
package learn

import (
	"bytes"
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/PramodTKodag/dwarpal/internal/denylist"
	"github.com/PramodTKodag/dwarpal/internal/rules"
	"github.com/PramodTKodag/dwarpal/internal/toolcall"
)

var update = flag.Bool("update", false, "update golden files")

// loadTrace reads a shared fixture trace: one JSON-encoded toolcall.Call per line.
func loadTrace(t *testing.T, name string) []toolcall.Call {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "testdata", "traces", name))
	if err != nil {
		t.Fatal(err)
	}
	var calls []toolcall.Call
	for line := range bytes.Lines(data) {
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		var c toolcall.Call
		if err := json.Unmarshal(line, &c); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		calls = append(calls, c)
	}
	return calls
}

func checkGolden(t *testing.T, name string, got []byte) {
	t.Helper()
	path := filepath.Join("testdata", name)
	if *update {
		if err := os.MkdirAll("testdata", 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, got, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read golden (run with -update to create): %v", err)
	}
	if diff := cmp.Diff(string(want), string(got)); diff != "" {
		t.Errorf("%s mismatch (-want +got):\n%s", name, diff)
	}
}

func TestLearnGolden(t *testing.T) {
	p := Params{
		Now:                  time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC),
		MinDevelopers:        2,
		MinCalls:             3,
		MinFilesForDirGlob:   3,
		CompanyFloorMinRepos: 2,
		Deny:                 denylist.Builtin(),
		Existing: rules.Layers{Company: rules.Set{Allow: []rules.Rule{
			{Tool: "Bash", Specifier: "ls *"},
			{Tool: "Bash", Specifier: "docker ps *"},
		}}},
	}
	set, err := Learn(seq(loadTrace(t, "basic.jsonl")), p)
	if err != nil {
		t.Fatal(err)
	}
	js, err := json.MarshalIndent(set, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	checkGolden(t, "basic.json.golden", append(js, '\n'))
	checkGolden(t, "basic.txt.golden", RenderText(set))

	again, err := Learn(seq(loadTrace(t, "basic.jsonl")), p)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(RenderText(set), RenderText(again)) {
		t.Error("Learn is not deterministic across runs")
	}
}
```

- [ ] **Step 3: Run the test to verify it fails**

Run: `CGO_ENABLED=0 go test ./internal/learn -run TestLearnGolden`
Expected: FAIL — build error `undefined: RenderText`.

- [ ] **Step 4: Implement**

`internal/learn/render.go`:

```go
package learn

import (
	"bytes"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/PramodTKodag/dwarpal/internal/rules"
)

// RenderText prints the drift summary first, then suggestions, then deny-list conflicts.
// Output is deterministic for golden tests.
func RenderText(s SuggestionSet) []byte {
	var b bytes.Buffer
	d := s.Drift
	b.WriteString("Drift since last export\n")
	fmt.Fprintf(&b, "  New tools: %s\n", orNone(strings.Join(d.NewTools, ", ")))
	b.WriteString("  Human-approved prompts by tool:")
	if len(d.PromptsByTool) == 0 {
		b.WriteString(" none")
	}
	b.WriteString("\n")
	for _, tool := range slices.Sorted(maps.Keys(d.PromptsByTool)) {
		fmt.Fprintf(&b, "    %-28s %d\n", tool, d.PromptsByTool[tool])
	}
	b.WriteString("  Stale rules:")
	if len(d.StaleRules) == 0 {
		b.WriteString(" none")
	}
	b.WriteString("\n")
	for _, sr := range d.StaleRules {
		fmt.Fprintf(&b, "    %s\n", scoped(sr))
	}
	fmt.Fprintf(&b, "  Unresolved file calls: %d\n", d.UnresolvedCalls)

	fmt.Fprintf(&b, "\nSuggestions (%d)\n", len(s.Suggestions))
	for _, sg := range s.Suggestions {
		e := sg.Evidence
		fmt.Fprintf(&b, "  %s  %s\n", sg.ID, scoped(sg.Rule))
		fmt.Fprintf(&b, "    calls %d, developers %d, repos %d, pop-ups removed %d\n", e.Calls, e.Developers, e.Repos, e.PopupsRemoved)
		fmt.Fprintf(&b, "    samples: %s\n", strings.Join(e.Samples, " | "))
	}

	fmt.Fprintf(&b, "\nConflicts with the deny list (%d)\n", len(s.Conflicts))
	for _, c := range s.Conflicts {
		fmt.Fprintf(&b, "  %s\n", scoped(c.Candidate))
		fmt.Fprintf(&b, "    denied by %s: %s\n", c.DenyRule, c.Reason)
	}
	return b.Bytes()
}

func scoped(sr rules.ScopedRule) string {
	scope := string(rules.ScopeCompany)
	if sr.Scope.Kind == rules.ScopeRepo {
		scope = "repo " + sr.Scope.Repo
	}
	return fmt.Sprintf("%s %s %s", scope, sr.Behavior, sr.Rule)
}

func orNone(s string) string {
	if s == "" {
		return "none"
	}
	return s
}
```

- [ ] **Step 5: Generate the goldens and check them**

Run: `CGO_ENABLED=0 go test ./internal/learn -run TestLearnGolden -update`
Expected: `ok`. Then compare the generated files with the expected contents below; they must match byte for byte. If they differ, the code differs from this plan; fix the code, not the golden.

`internal/learn/testdata/basic.txt.golden`:

```text
Drift since last export
  New tools: Bash, Edit, Read, WebFetch, Write, mcp__github__create_pr
  Human-approved prompts by tool:
    Bash                         14
    Edit                         3
    Read                         4
    WebFetch                     3
    Write                        1
    mcp__github__create_pr       3
  Stale rules:
    company allow Bash(docker ps *)
  Unresolved file calls: 1

Suggestions (6)
  c1bb7b167f6e  company allow Bash(npm run test *)
    calls 4, developers 3, repos 2, pop-ups removed 4
    samples: npm run test | npm run test -- --watch | npm run test -- api
  c3d25afb5e39  company allow mcp__github__create_pr
    calls 3, developers 3, repos 2, pop-ups removed 3
    samples: mcp__github__create_pr
  7162409974cc  repo github.com/acme/api allow WebFetch(domain:docs.github.com)
    calls 3, developers 3, repos 1, pop-ups removed 3
    samples: docs.github.com
  0f3929ad5d93  repo github.com/acme/api ask Bash(make deploy *)
    calls 3, developers 3, repos 1, pop-ups removed 0
    samples: make deploy | make deploy staging
  4ad6eaad6a00  repo github.com/acme/web allow Bash(git status *)
    calls 3, developers 3, repos 1, pop-ups removed 3
    samples: git status | git status --short
  1149916c7d65  repo github.com/acme/web allow Edit(/src/**)
    calls 4, developers 3, repos 1, pop-ups removed 4
    samples: src/app.ts | src/lib/util.ts | src/new.ts

Conflicts with the deny list (1)
  repo github.com/acme/api allow Read(/.env)
    denied by Read(.env): Environment files hold secrets.
```

`internal/learn/testdata/basic.json.golden`:

```json
{
  "CreatedAt": "2026-12-08T00:00:00Z",
  "Suggestions": [
    {
      "ID": "c1bb7b167f6e",
      "Rule": {
        "Scope": {
          "Kind": "company",
          "Repo": ""
        },
        "Behavior": "allow",
        "Rule": {
          "Tool": "Bash",
          "Specifier": "npm run test *"
        }
      },
      "Evidence": {
        "Calls": 4,
        "Developers": 3,
        "Repos": 2,
        "Samples": [
          "npm run test",
          "npm run test -- --watch",
          "npm run test -- api"
        ],
        "PopupsRemoved": 4
      }
    },
    {
      "ID": "c3d25afb5e39",
      "Rule": {
        "Scope": {
          "Kind": "company",
          "Repo": ""
        },
        "Behavior": "allow",
        "Rule": {
          "Tool": "mcp__github__create_pr",
          "Specifier": ""
        }
      },
      "Evidence": {
        "Calls": 3,
        "Developers": 3,
        "Repos": 2,
        "Samples": [
          "mcp__github__create_pr"
        ],
        "PopupsRemoved": 3
      }
    },
    {
      "ID": "7162409974cc",
      "Rule": {
        "Scope": {
          "Kind": "repo",
          "Repo": "github.com/acme/api"
        },
        "Behavior": "allow",
        "Rule": {
          "Tool": "WebFetch",
          "Specifier": "domain:docs.github.com"
        }
      },
      "Evidence": {
        "Calls": 3,
        "Developers": 3,
        "Repos": 1,
        "Samples": [
          "docs.github.com"
        ],
        "PopupsRemoved": 3
      }
    },
    {
      "ID": "0f3929ad5d93",
      "Rule": {
        "Scope": {
          "Kind": "repo",
          "Repo": "github.com/acme/api"
        },
        "Behavior": "ask",
        "Rule": {
          "Tool": "Bash",
          "Specifier": "make deploy *"
        }
      },
      "Evidence": {
        "Calls": 3,
        "Developers": 3,
        "Repos": 1,
        "Samples": [
          "make deploy",
          "make deploy staging"
        ],
        "PopupsRemoved": 0
      }
    },
    {
      "ID": "4ad6eaad6a00",
      "Rule": {
        "Scope": {
          "Kind": "repo",
          "Repo": "github.com/acme/web"
        },
        "Behavior": "allow",
        "Rule": {
          "Tool": "Bash",
          "Specifier": "git status *"
        }
      },
      "Evidence": {
        "Calls": 3,
        "Developers": 3,
        "Repos": 1,
        "Samples": [
          "git status",
          "git status --short"
        ],
        "PopupsRemoved": 3
      }
    },
    {
      "ID": "1149916c7d65",
      "Rule": {
        "Scope": {
          "Kind": "repo",
          "Repo": "github.com/acme/web"
        },
        "Behavior": "allow",
        "Rule": {
          "Tool": "Edit",
          "Specifier": "/src/**"
        }
      },
      "Evidence": {
        "Calls": 4,
        "Developers": 3,
        "Repos": 1,
        "Samples": [
          "src/app.ts",
          "src/lib/util.ts",
          "src/new.ts"
        ],
        "PopupsRemoved": 4
      }
    }
  ],
  "Conflicts": [
    {
      "Candidate": {
        "Scope": {
          "Kind": "repo",
          "Repo": "github.com/acme/api"
        },
        "Behavior": "allow",
        "Rule": {
          "Tool": "Read",
          "Specifier": "/.env"
        }
      },
      "DenyRule": {
        "Tool": "Read",
        "Specifier": ".env"
      },
      "Reason": "Environment files hold secrets."
    }
  ],
  "Drift": {
    "NewTools": [
      "Bash",
      "Edit",
      "Read",
      "WebFetch",
      "Write",
      "mcp__github__create_pr"
    ],
    "PromptsByTool": {
      "Bash": 14,
      "Edit": 3,
      "Read": 4,
      "WebFetch": 3,
      "Write": 1,
      "mcp__github__create_pr": 3
    },
    "StaleRules": [
      {
        "Scope": {
          "Kind": "company",
          "Repo": ""
        },
        "Behavior": "allow",
        "Rule": {
          "Tool": "Bash",
          "Specifier": "docker ps *"
        }
      }
    ],
    "UnresolvedCalls": 1
  }
}
```

- [ ] **Step 6: Run the whole package without `-update`**

Run: `CGO_ENABLED=0 go test ./internal/learn && CGO_ENABLED=1 go test -race ./internal/learn`
Expected: `ok  	github.com/PramodTKodag/dwarpal/internal/learn` twice, once per run.

- [ ] **Step 7: Lint**

Run: `make check`
Expected: exit 0. `golden_test.go` uses `os.ReadFile`/`os.WriteFile`; the core-purity `forbidigo` rules skip `_test.go` files, so this passes.

- [ ] **Step 8: Commit**

```bash
git add internal/learn testdata/traces/basic.jsonl
git commit -m "test(learn): add basic fixture trace, text rendering and goldens"
```

---

### Task 7: `store` — suggestion sets in `state.db`

**Files:**
- Create: `internal/store/migrations/state/00002_suggestion_sets.sql`, `internal/store/suggestions.go`
- Test: `internal/store/suggestions_test.go`

**Interfaces:**
- Consumes: Plan 1 `store.Open`, `Close`, `ErrNotFound`, the `state *sql.DB` field and the embedded goose migrations in `internal/store/migrations/state/`; Task 5 `learn.SuggestionSet`, `learn.SuggestionID`.
- Produces:
  - `func (s *Store) SaveSuggestionSet(ctx context.Context, set learn.SuggestionSet) (int64, error)` — JSON blob, returns the row ID.
  - `func (s *Store) LatestSuggestionSet(ctx context.Context) (learn.SuggestionSet, int64, error)` — highest ID; wraps `ErrNotFound` when the table is empty.

Plan 1's `Store` is `struct{ events *sql.DB; state *sql.DB }`, `Open` embeds `migrations/events/*.sql migrations/state/*.sql` and runs goose on `migrations/state` for `state.db`, and `00001_secrets.sql` is the only state migration so far. So the new file is `00002_…` in `internal/store/migrations/state/` and the code uses `s.state`.

- [ ] **Step 1: Write the failing test**

`internal/store/suggestions_test.go`:

```go
package store

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/PramodTKodag/dwarpal/internal/learn"
	"github.com/PramodTKodag/dwarpal/internal/rules"
)

func TestSuggestionSets(t *testing.T) {
	ctx := context.Background()
	dataDir := filepath.Join(t.TempDir(), "data")
	st, err := Open(ctx, dataDir)
	if err != nil {
		t.Fatal(err)
	}

	if _, _, err := st.LatestSuggestionSet(ctx); !errors.Is(err, ErrNotFound) {
		t.Fatalf("LatestSuggestionSet on empty store: error = %v, want ErrNotFound", err)
	}

	sr := rules.ScopedRule{
		Scope:    rules.Scope{Kind: rules.ScopeRepo, Repo: "github.com/acme/web"},
		Behavior: rules.Allow,
		Rule:     rules.Rule{Tool: "Bash", Specifier: "git status *"},
	}
	set := learn.SuggestionSet{
		CreatedAt: time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC),
		Suggestions: []learn.Suggestion{{
			ID:       learn.SuggestionID(sr),
			Rule:     sr,
			Evidence: learn.Evidence{Calls: 3, Developers: 3, Repos: 1, Samples: []string{"git status"}, PopupsRemoved: 3},
		}},
		Conflicts: []learn.Conflict{{Candidate: sr, DenyRule: rules.Rule{Tool: "Read", Specifier: ".env"}, Reason: "Environment files hold secrets."}},
		Drift: learn.Drift{
			NewTools:        []string{"Bash"},
			PromptsByTool:   map[string]int{"Bash": 3},
			StaleRules:      []rules.ScopedRule{sr},
			UnresolvedCalls: 2,
		},
	}
	first, err := st.SaveSuggestionSet(ctx, learn.SuggestionSet{CreatedAt: set.CreatedAt.Add(-time.Hour)})
	if err != nil {
		t.Fatalf("SaveSuggestionSet error = %v", err)
	}
	second, err := st.SaveSuggestionSet(ctx, set)
	if err != nil {
		t.Fatalf("SaveSuggestionSet error = %v", err)
	}
	if second <= first {
		t.Fatalf("IDs not increasing: %d then %d", first, second)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}

	// The set survives a reopen.
	st, err = Open(ctx, dataDir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	got, id, err := st.LatestSuggestionSet(ctx)
	if err != nil {
		t.Fatalf("LatestSuggestionSet error = %v", err)
	}
	if id != second {
		t.Errorf("LatestSuggestionSet id = %d, want %d", id, second)
	}
	if diff := cmp.Diff(set, got); diff != "" {
		t.Errorf("round trip mismatch (-want +got):\n%s", diff)
	}
}
```

- [ ] **Step 2: Run the test to verify it fails**

Run: `CGO_ENABLED=0 go test ./internal/store -run TestSuggestionSets`
Expected: FAIL — build errors `st.LatestSuggestionSet undefined` and `st.SaveSuggestionSet undefined`.

- [ ] **Step 3: Add the migration**

`internal/store/migrations/state/00002_suggestion_sets.sql`:

```sql
-- +goose Up
CREATE TABLE suggestion_sets (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    created_at TEXT    NOT NULL,
    body       TEXT    NOT NULL
) STRICT;

-- +goose Down
DROP TABLE suggestion_sets;
```

- [ ] **Step 4: Implement**

`internal/store/suggestions.go`:

```go
package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/PramodTKodag/dwarpal/internal/learn"
)

// SaveSuggestionSet stores set as a JSON blob and returns its ID.
func (s *Store) SaveSuggestionSet(ctx context.Context, set learn.SuggestionSet) (int64, error) {
	body, err := json.Marshal(set)
	if err != nil {
		return 0, fmt.Errorf("save suggestion set: encode: %w", err)
	}
	res, err := s.state.ExecContext(ctx,
		`INSERT INTO suggestion_sets (created_at, body) VALUES (?, ?)`,
		set.CreatedAt.UTC().Format(time.RFC3339Nano), string(body))
	if err != nil {
		return 0, fmt.Errorf("save suggestion set: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, fmt.Errorf("save suggestion set: id: %w", err)
	}
	return id, nil
}

// LatestSuggestionSet returns the most recently saved set and its ID, or ErrNotFound.
func (s *Store) LatestSuggestionSet(ctx context.Context) (learn.SuggestionSet, int64, error) {
	var (
		id   int64
		body string
	)
	err := s.state.QueryRowContext(ctx,
		`SELECT id, body FROM suggestion_sets ORDER BY id DESC LIMIT 1`).Scan(&id, &body)
	if errors.Is(err, sql.ErrNoRows) {
		return learn.SuggestionSet{}, 0, fmt.Errorf("latest suggestion set: %w", ErrNotFound)
	}
	if err != nil {
		return learn.SuggestionSet{}, 0, fmt.Errorf("latest suggestion set: %w", err)
	}
	var set learn.SuggestionSet
	if err := json.Unmarshal([]byte(body), &set); err != nil {
		return learn.SuggestionSet{}, 0, fmt.Errorf("latest suggestion set: decode: %w", err)
	}
	return set, id, nil
}
```

- [ ] **Step 5: Run the store tests**

Run: `CGO_ENABLED=0 go test ./internal/store && CGO_ENABLED=1 go test -race ./internal/store`
Expected: `ok  	github.com/PramodTKodag/dwarpal/internal/store` twice, once per run..

- [ ] **Step 6: Commit**

```bash
git add internal/store
git commit -m "feat(store): persist suggestion sets in state.db"
```

---

### Task 8: `jobs` — job lock, repo discovery without git, existing rules

**Files:**
- Create: `internal/jobs/lock.go`, `internal/jobs/gitconfig.go`, `internal/jobs/repos.go`
- Test: `internal/jobs/lock_test.go`, `internal/jobs/gitconfig_test.go`, `internal/jobs/repos_test.go`
- Modify: `go.mod`, `go.sum`

**Interfaces:**
- Consumes: Plan 1 `toolcall.NormalizeRepoURL`; Task 3 `rules.FromSettingsJSON`, `rules.Layers`.
- Produces:
  - `type Options struct { ReposDir string; CompanyFile string; Now time.Time }`
  - `var ErrLocked = errors.New("another dwarpal job is running")`
  - `func WithLock(dataDir string, fn func() error) error` — non-blocking exclusive lock on `<dataDir>/jobs.lock`.
  - `var ErrGitConfig = errors.New("unsupported git config")`
  - `func DiscoverRepos(ctx context.Context, reposDir string) (map[string]string, error)`
  - `func LoadExisting(ctx context.Context, opts Options) (rules.Layers, map[string]string, error)`

`DiscoverRepos` never execs `git` (the image is distroless). For each immediate child directory:
- `.git` is a directory → read `.git/config`.
- `.git` is a file → it must hold `gitdir: <path>` (relative paths resolve from the child). If `<gitdir>/commondir` exists, the config is `<commondir>/config` (relative paths resolve from the gitdir); otherwise `<gitdir>/config`. This covers linked worktrees and submodule-style checkouts.
- The config reader is deliberately small and strict: section headers `[name]` / `[name "sub"]`, `key = value` lines, quoted values, `#`/`;` comments. Line continuations, unquoted subsections, bad keys and unterminated quotes return `ErrGitConfig` rather than a guess. Section and key names are case-insensitive; the subsection `origin` is case-sensitive, as in git.
- No `.git`, no origin, or an origin `NormalizeRepoURL` rejects → skipped. Two children with the same normalized origin → error.

- [ ] **Step 1: Add the lock dependency**

Run: `go list -m -versions github.com/gofrs/flock`
Expected: the last version listed is the latest stable. At time of writing it is `v0.13.2`; use the latest stable shown.

Run: `go get github.com/gofrs/flock@v0.13.2` (or the newer latest stable)
Expected: `go.mod` lists `github.com/gofrs/flock`.

- [ ] **Step 2: Write the failing tests**

`internal/jobs/lock_test.go`:

```go
package jobs

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/gofrs/flock"
)

func TestWithLockRunsFn(t *testing.T) {
	dir := t.TempDir()
	ran := false
	if err := WithLock(dir, func() error { ran = true; return nil }); err != nil {
		t.Fatalf("WithLock error = %v", err)
	}
	if !ran {
		t.Fatal("fn did not run")
	}
	info, err := os.Stat(filepath.Join(dir, "jobs.lock"))
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm&0o077 != 0 {
		t.Errorf("jobs.lock mode = %v, want no group/world access", perm)
	}
}

func TestWithLockReturnsFnError(t *testing.T) {
	boom := errors.New("boom")
	if err := WithLock(t.TempDir(), func() error { return boom }); !errors.Is(err, boom) {
		t.Fatalf("WithLock error = %v, want boom", err)
	}
}

func TestWithLockRefusesWhenHeld(t *testing.T) {
	dir := t.TempDir()
	held := flock.New(filepath.Join(dir, "jobs.lock"))
	if ok, err := held.TryLock(); !ok || err != nil {
		t.Fatalf("TryLock = %v, %v", ok, err)
	}
	t.Cleanup(func() { _ = held.Unlock() })

	ran := false
	err := WithLock(dir, func() error { ran = true; return nil })
	if !errors.Is(err, ErrLocked) {
		t.Fatalf("WithLock error = %v, want ErrLocked", err)
	}
	if ran {
		t.Error("fn ran while the lock was held")
	}
}

func TestWithLockReleases(t *testing.T) {
	dir := t.TempDir()
	for range 2 {
		if err := WithLock(dir, func() error { return nil }); err != nil {
			t.Fatalf("WithLock error = %v", err)
		}
	}
}
```

`internal/jobs/gitconfig_test.go`:

```go
package jobs

import (
	"errors"
	"testing"
)

func TestOriginURL(t *testing.T) {
	tests := []struct {
		name   string
		config string
		want   string
		wantOK bool
	}{
		{"typical", "[core]\n\tbare = false\n[remote \"origin\"]\n\turl = git@github.com:acme/web.git\n\tfetch = +refs/heads/*:refs/remotes/origin/*\n", "git@github.com:acme/web.git", true},
		{"case-insensitive section and key", "[REMOTE \"origin\"]\n  URL = https://github.com/acme/web\n", "https://github.com/acme/web", true},
		{"subsection is case-sensitive", "[remote \"Origin\"]\n  url = https://github.com/acme/web\n", "", false},
		{"other remotes ignored", "[remote \"upstream\"]\n  url = https://github.com/up/web\n[remote \"origin\"]\n  url = https://github.com/acme/web\n", "https://github.com/acme/web", true},
		{"first url wins", "[remote \"origin\"]\n  url = https://a/x/y\n  url = https://b/x/y\n", "https://a/x/y", true},
		{"quoted value", "[remote \"origin\"]\n  url = \"https://github.com/acme/web\" # note\n", "https://github.com/acme/web", true},
		{"comments and blanks", "# top\n; also\n\n[remote \"origin\"] ; trailing\n  url = https://github.com/acme/web ; why\n", "https://github.com/acme/web", true},
		{"key-only boolean", "[core]\n  bare\n[remote \"origin\"]\n  url = https://github.com/acme/web\n", "https://github.com/acme/web", true},
		{"no origin", "[core]\n  bare = false\n", "", false},
		{"empty file", "", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok, err := originURL([]byte(tt.config))
			if err != nil {
				t.Fatalf("originURL error = %v", err)
			}
			if got != tt.want || ok != tt.wantOK {
				t.Errorf("originURL = %q, %v; want %q, %v", got, ok, tt.want, tt.wantOK)
			}
		})
	}
}

func TestOriginURLRejectsUnknownSyntax(t *testing.T) {
	for name, config := range map[string]string{
		"unclosed section":    "[remote \"origin\"\n  url = x\n",
		"unquoted subsection": "[remote origin]\n  url = x\n",
		"bad key":             "[core]\n  =x\n",
		"continuation":        "[remote \"origin\"]\n  url = https://a/\\\n",
		"unterminated quote":  "[remote \"origin\"]\n  url = \"https://a\n",
	} {
		t.Run(name, func(t *testing.T) {
			if _, _, err := originURL([]byte(config)); !errors.Is(err, ErrGitConfig) {
				t.Errorf("originURL error = %v, want ErrGitConfig", err)
			}
		})
	}
}
```

`internal/jobs/repos_test.go`:

```go
package jobs

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/PramodTKodag/dwarpal/internal/rules"
)

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func originConfig(url string) string {
	return "[core]\n\trepositoryformatversion = 0\n[remote \"origin\"]\n\turl = " + url + "\n"
}

// checkout creates <reposDir>/<name>/.git/config with the given origin.
func checkout(t *testing.T, reposDir, name, url string) string {
	t.Helper()
	dir := filepath.Join(reposDir, name)
	writeFile(t, filepath.Join(dir, ".git", "config"), originConfig(url))
	return dir
}

func TestDiscoverRepos(t *testing.T) {
	reposDir := t.TempDir()
	elsewhere := t.TempDir()

	web := checkout(t, reposDir, "web", "git@github.com:acme/web.git")

	// A linked worktree: .git is a file pointing at <main>/.git/worktrees/api,
	// whose commondir points back at the main git dir holding the config.
	mainGit := filepath.Join(elsewhere, "api-main", ".git")
	writeFile(t, filepath.Join(mainGit, "config"), originConfig("https://github.com/acme/api.git"))
	writeFile(t, filepath.Join(mainGit, "worktrees", "api", "commondir"), "../..\n")
	api := filepath.Join(reposDir, "api")
	writeFile(t, filepath.Join(api, ".git"), "gitdir: "+filepath.Join(mainGit, "worktrees", "api")+"\n")

	// A submodule-style checkout: .git file with a relative gitdir and no commondir.
	writeFile(t, filepath.Join(reposDir, "modules", "lib", "config"), originConfig("https://github.com/acme/lib"))
	lib := filepath.Join(reposDir, "lib")
	writeFile(t, filepath.Join(lib, ".git"), "gitdir: ../modules/lib\n")

	// Skipped: no .git, no origin, a plain file.
	if err := os.MkdirAll(filepath.Join(reposDir, "notes"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(reposDir, "local", ".git", "config"), "[core]\n\tbare = false\n")
	writeFile(t, filepath.Join(reposDir, "README.md"), "hi")

	got, err := DiscoverRepos(context.Background(), reposDir)
	if err != nil {
		t.Fatalf("DiscoverRepos error = %v", err)
	}
	want := map[string]string{
		"github.com/acme/web": web,
		"github.com/acme/api": api,
		"github.com/acme/lib": lib,
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("DiscoverRepos mismatch (-want +got):\n%s", diff)
	}
}

func TestDiscoverReposDuplicateOrigin(t *testing.T) {
	reposDir := t.TempDir()
	checkout(t, reposDir, "web", "https://github.com/acme/web.git")
	checkout(t, reposDir, "web-copy", "git@github.com:acme/web.git")
	_, err := DiscoverRepos(context.Background(), reposDir)
	if err == nil || !strings.Contains(err.Error(), "same origin") {
		t.Fatalf("DiscoverRepos error = %v, want a same-origin error", err)
	}
}

func TestDiscoverReposBadConfig(t *testing.T) {
	reposDir := t.TempDir()
	writeFile(t, filepath.Join(reposDir, "web", ".git", "config"), "[remote origin]\n")
	if _, err := DiscoverRepos(context.Background(), reposDir); err == nil {
		t.Fatal("DiscoverRepos: want error for an unreadable git config")
	}
}

func TestLoadExisting(t *testing.T) {
	reposDir := t.TempDir()
	web := checkout(t, reposDir, "web", "https://github.com/acme/web.git")
	writeFile(t, filepath.Join(web, ".claude", "settings.json"), `{"permissions":{"allow":["Bash(git status:*)"],"deny":["Read(.env)"]},"model":"opus"}`)
	checkout(t, reposDir, "api", "https://github.com/acme/api.git") // no settings file
	company := filepath.Join(t.TempDir(), "managed-settings.json")
	writeFile(t, company, `{"permissions":{"deny":["Bash(sudo *)"]}}`)

	layers, repos, err := LoadExisting(context.Background(), Options{ReposDir: reposDir, CompanyFile: company})
	if err != nil {
		t.Fatalf("LoadExisting error = %v", err)
	}
	want := rules.Layers{
		Company: rules.Set{Deny: []rules.Rule{{Tool: "Bash", Specifier: "sudo *"}}},
		Repos: map[string]rules.Set{"github.com/acme/web": {
			Allow: []rules.Rule{{Tool: "Bash", Specifier: "git status *"}},
			Deny:  []rules.Rule{{Tool: "Read", Specifier: ".env"}},
		}},
	}
	if diff := cmp.Diff(want, layers); diff != "" {
		t.Errorf("layers mismatch (-want +got):\n%s", diff)
	}
	if len(repos) != 2 {
		t.Errorf("repos = %v, want web and api", repos)
	}
}

func TestLoadExistingNothing(t *testing.T) {
	layers, repos, err := LoadExisting(context.Background(), Options{})
	if err != nil {
		t.Fatalf("LoadExisting error = %v", err)
	}
	if diff := cmp.Diff(rules.Layers{}, layers); diff != "" || len(repos) != 0 {
		t.Errorf("want empty layers and repos, got %+v %v", layers, repos)
	}
}

func TestLoadExistingErrors(t *testing.T) {
	if _, _, err := LoadExisting(context.Background(), Options{CompanyFile: filepath.Join(t.TempDir(), "missing.json")}); err == nil {
		t.Error("missing company file: want error")
	}
	reposDir := t.TempDir()
	web := checkout(t, reposDir, "web", "https://github.com/acme/web.git")
	writeFile(t, filepath.Join(web, ".claude", "settings.json"), `{"permissions":{"allow":["Bash("]}}`)
	if _, _, err := LoadExisting(context.Background(), Options{ReposDir: reposDir}); err == nil {
		t.Error("bad repo rule: want error")
	}
}
```

- [ ] **Step 3: Run the tests to verify they fail**

Run: `CGO_ENABLED=0 go test ./internal/jobs`
Expected: FAIL — build errors such as `undefined: WithLock`, `undefined: originURL`, `undefined: DiscoverRepos`.

- [ ] **Step 4: Implement**

`internal/jobs/lock.go`:

```go
// Package jobs drives the analysis commands: it takes the job lock, reads
// settings files and repo checkouts, and calls the pure core packages.
package jobs

import (
	"errors"
	"fmt"
	"path/filepath"
	"time"

	"github.com/gofrs/flock"
)

// Options are the inputs shared by suggest, replay and export.
type Options struct {
	ReposDir    string // --repos; optional for suggest/replay, required for export
	CompanyFile string // --company-file; optional
	Now         time.Time
}

// ErrLocked is returned when another analysis job holds the lock.
var ErrLocked = errors.New("another dwarpal job is running")

// WithLock takes an exclusive lock on <dataDir>/jobs.lock (gofrs/flock) for the duration of fn.
// It never waits: a held lock returns ErrLocked at once.
func WithLock(dataDir string, fn func() error) error {
	lock := flock.New(filepath.Join(dataDir, "jobs.lock")) // created 0600
	ok, err := lock.TryLock()
	if err != nil {
		return fmt.Errorf("lock jobs: %w", err)
	}
	if !ok {
		return ErrLocked
	}
	runErr := fn()
	if err := lock.Unlock(); err != nil {
		return errors.Join(runErr, fmt.Errorf("unlock jobs: %w", err))
	}
	return runErr
}
```

`internal/jobs/gitconfig.go`:

```go
package jobs

import (
	"errors"
	"fmt"
	"strings"
)

// ErrGitConfig is returned for a git config file the reader does not understand.
var ErrGitConfig = errors.New("unsupported git config")

// originURL returns the first url of [remote "origin"] from a git config file.
// It understands section headers, "key = value" lines, key-only booleans, quoted
// values and comments; anything else is an ErrGitConfig error. ok=false when the
// file has no origin url.
func originURL(data []byte) (url string, ok bool, err error) {
	inOrigin := false
	for n, raw := range strings.Split(string(data), "\n") {
		line := strings.TrimSpace(raw)
		switch {
		case line == "" || line[0] == '#' || line[0] == ';':
			continue
		case line[0] == '[':
			name, sub, err := parseSection(line)
			if err != nil {
				return "", false, fmt.Errorf("git config line %d: %w", n+1, err)
			}
			inOrigin = strings.EqualFold(name, "remote") && sub == "origin"
			continue
		}
		key, value, err := parseEntry(line)
		if err != nil {
			return "", false, fmt.Errorf("git config line %d: %w", n+1, err)
		}
		if inOrigin && strings.EqualFold(key, "url") && value != "" {
			return value, true, nil
		}
	}
	return "", false, nil
}

// parseSection reads `[name]` or `[name "subsection"]`. Section names are
// case-insensitive; subsections are case-sensitive.
func parseSection(line string) (name, sub string, err error) {
	end := strings.LastIndexByte(line, ']')
	if end < 0 || strings.TrimSpace(stripComment(line[end+1:])) != "" {
		return "", "", fmt.Errorf("bad section header: %w", ErrGitConfig)
	}
	inner := strings.TrimSpace(line[1:end])
	name, rest, hasSub := strings.Cut(inner, " ")
	if !validKey(name) {
		return "", "", fmt.Errorf("bad section name: %w", ErrGitConfig)
	}
	if !hasSub {
		return strings.ToLower(name), "", nil
	}
	rest = strings.TrimSpace(rest)
	if len(rest) < 2 || rest[0] != '"' || rest[len(rest)-1] != '"' {
		return "", "", fmt.Errorf("bad subsection: %w", ErrGitConfig)
	}
	return strings.ToLower(name), strings.ReplaceAll(rest[1:len(rest)-1], `\"`, `"`), nil
}

// parseEntry reads `key = value` or a key-only boolean.
func parseEntry(line string) (key, value string, err error) {
	if strings.HasSuffix(line, `\`) {
		return "", "", fmt.Errorf("line continuations: %w", ErrGitConfig)
	}
	key, value, hasValue := strings.Cut(line, "=")
	key = strings.TrimSpace(key)
	if !validKey(key) {
		return "", "", fmt.Errorf("bad key: %w", ErrGitConfig)
	}
	if !hasValue {
		return key, "true", nil
	}
	value = strings.TrimSpace(value)
	if strings.HasPrefix(value, `"`) {
		end := strings.LastIndexByte(value, '"')
		if end == 0 || strings.TrimSpace(stripComment(value[end+1:])) != "" {
			return "", "", fmt.Errorf("bad quoted value: %w", ErrGitConfig)
		}
		return key, value[1:end], nil
	}
	return key, strings.TrimSpace(stripComment(value)), nil
}

func stripComment(s string) string {
	if i := strings.IndexAny(s, "#;"); i >= 0 {
		return s[:i]
	}
	return s
}

func validKey(s string) bool {
	if s == "" {
		return false
	}
	for i, r := range s {
		alnum := r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9'
		if !alnum && (i == 0 || r != '-' && r != '.') {
			return false
		}
	}
	return true
}
```

`internal/jobs/repos.go`:

```go
package jobs

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/PramodTKodag/dwarpal/internal/rules"
	"github.com/PramodTKodag/dwarpal/internal/toolcall"
)

// DiscoverRepos maps normalized repo → absolute checkout path for each immediate child
// directory of reposDir that contains .git. It reads [remote "origin"] url from the git
// config file directly, so it needs no git binary. Children without an origin, or with
// an origin that isn't a repository URL, are skipped. Two children with the same origin
// are an error.
func DiscoverRepos(ctx context.Context, reposDir string) (map[string]string, error) {
	root, err := filepath.Abs(reposDir)
	if err != nil {
		return nil, fmt.Errorf("discover repos: %w", err)
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, fmt.Errorf("discover repos: %w", err)
	}
	repos := map[string]string{}
	for _, e := range entries {
		if err := ctx.Err(); err != nil {
			return nil, fmt.Errorf("discover repos: %w", err)
		}
		if !e.IsDir() {
			continue
		}
		dir := filepath.Join(root, e.Name())
		url, ok, err := checkoutOrigin(dir)
		if err != nil {
			return nil, fmt.Errorf("discover repos: %s: %w", e.Name(), err)
		}
		if !ok {
			continue
		}
		repo, err := toolcall.NormalizeRepoURL(url)
		if err != nil {
			continue
		}
		if prev, dup := repos[repo]; dup {
			return nil, fmt.Errorf("discover repos: %s and %s have the same origin %s", filepath.Base(prev), e.Name(), repo)
		}
		repos[repo] = dir
	}
	return repos, nil
}

// checkoutOrigin returns the origin url of the checkout at dir. ok=false when dir has
// no .git or no origin.
func checkoutOrigin(dir string) (string, bool, error) {
	configPath, ok, err := gitConfigPath(dir)
	if err != nil || !ok {
		return "", false, err
	}
	data, err := os.ReadFile(configPath) //nolint:gosec // G304: a git config inside a checkout under the operator's --repos dir
	if err != nil {
		return "", false, fmt.Errorf("read git config: %w", err)
	}
	return originURL(data)
}

// gitConfigPath finds the config file of the checkout at dir. A .git directory holds it
// directly. A .git file (worktree or submodule) points with "gitdir: <path>" at the real
// git dir; if that dir has a commondir file, the config lives in the common dir.
func gitConfigPath(dir string) (string, bool, error) {
	dotGit := filepath.Join(dir, ".git")
	info, err := os.Stat(dotGit)
	if errors.Is(err, fs.ErrNotExist) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("stat .git: %w", err)
	}
	gitDir := dotGit
	if !info.IsDir() {
		target, err := readPointer(dotGit, "gitdir:")
		if err != nil {
			return "", false, err
		}
		gitDir = resolveFrom(dir, target)
	}
	common, err := readPointer(filepath.Join(gitDir, "commondir"), "")
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return filepath.Join(gitDir, "config"), true, nil
	case err != nil:
		return "", false, err
	default:
		return filepath.Join(resolveFrom(gitDir, common), "config"), true, nil
	}
}

// readPointer reads a one-line pointer file and strips prefix from it.
func readPointer(path, prefix string) (string, error) {
	data, err := os.ReadFile(path) //nolint:gosec // G304: .git or commondir pointer inside a checkout under --repos
	if err != nil {
		return "", fmt.Errorf("read %s: %w", filepath.Base(path), err)
	}
	line, _, _ := strings.Cut(string(data), "\n")
	value, ok := strings.CutPrefix(strings.TrimSpace(line), prefix)
	value = strings.TrimSpace(value)
	if !ok || value == "" {
		return "", fmt.Errorf("read %s: %w", filepath.Base(path), ErrGitConfig)
	}
	return value, nil
}

func resolveFrom(base, p string) string {
	if filepath.IsAbs(p) {
		return filepath.Clean(p)
	}
	return filepath.Join(base, p)
}

// LoadExisting reads the company file and each discovered repo's .claude/settings.json
// into rules.Layers. It also returns the discovered repos (empty without ReposDir).
// A repo without a settings file has no layer.
func LoadExisting(ctx context.Context, opts Options) (rules.Layers, map[string]string, error) {
	var layers rules.Layers
	if opts.CompanyFile != "" {
		set, err := readSettings(opts.CompanyFile)
		if err != nil {
			return rules.Layers{}, nil, fmt.Errorf("load existing: company file: %w", err)
		}
		layers.Company = set
	}
	repos := map[string]string{}
	if opts.ReposDir != "" {
		var err error
		if repos, err = DiscoverRepos(ctx, opts.ReposDir); err != nil {
			return rules.Layers{}, nil, fmt.Errorf("load existing: %w", err)
		}
	}
	for repo, dir := range repos {
		set, err := readSettings(filepath.Join(dir, ".claude", "settings.json"))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return rules.Layers{}, nil, fmt.Errorf("load existing: %s: %w", repo, err)
		}
		if layers.Repos == nil {
			layers.Repos = map[string]rules.Set{}
		}
		layers.Repos[repo] = set
	}
	return layers, repos, nil
}

func readSettings(path string) (rules.Set, error) {
	data, err := os.ReadFile(path) //nolint:gosec // G304: the operator's --company-file or a repo's .claude/settings.json
	if err != nil {
		return rules.Set{}, err
	}
	return rules.FromSettingsJSON(data)
}
```

- [ ] **Step 5: Run the tests to verify they pass**

Run: `go mod tidy && CGO_ENABLED=0 go test ./internal/jobs && CGO_ENABLED=1 go test -race ./internal/jobs`
Expected: `ok  	github.com/PramodTKodag/dwarpal/internal/jobs` twice, once per run.

- [ ] **Step 6: Lint and architecture check**

Run: `make check`
Expected: exit 0. `forbidigo` must not flag `os/exec` anywhere in `jobs` (there is none).

- [ ] **Step 7: Commit**

```bash
git add go.mod go.sum internal/jobs
git commit -m "feat(jobs): add job lock, git-free repo discovery and existing-rule loading"
```

---

### Task 9: `jobs.Suggest`

**Files:**
- Create: `internal/jobs/suggest.go`
- Test: `internal/jobs/suggest_test.go`

**Interfaces:**
- Consumes: Task 8 `WithLock`, `LoadExisting`, `Options`; Task 4 `denylist.Parse`, `denylist.Effective`; Task 5 `learn.Learn`, `learn.Params`; Task 7 `SaveSuggestionSet`, `LatestSuggestionSet`; Plan 1 `store.Open`, `UpsertCalls`, `CallsSince`, `config.Config`.
- Produces:
  - `func Suggest(ctx context.Context, st *store.Store, cfg config.Config, opts Options) (learn.SuggestionSet, int64, error)`

`Suggest` requires `opts.Now`, holds the job lock for the whole run, loads existing rules, builds the effective deny list from `cfg.DenyList` (reading `extra_file` here, because `denylist` is pure), learns from `CallsSince(Now - learn.window_days)`, saves the set and returns it with its ID. `HumanRemoved` and `LastExportAt` stay empty in Plan 2; Plan 3 fills them from export history.

- [ ] **Step 1: Write the failing test**

`internal/jobs/suggest_test.go`:

```go
package jobs

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/gofrs/flock"
	"github.com/google/go-cmp/cmp"

	"github.com/PramodTKodag/dwarpal/internal/config"
	"github.com/PramodTKodag/dwarpal/internal/rules"
	"github.com/PramodTKodag/dwarpal/internal/store"
	"github.com/PramodTKodag/dwarpal/internal/toolcall"
)

var fixtureNow = time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)

// loadTrace reads a shared fixture trace: one JSON-encoded toolcall.Call per line.
func loadTrace(t *testing.T, name string) []toolcall.Call {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "testdata", "traces", name))
	if err != nil {
		t.Fatal(err)
	}
	var calls []toolcall.Call
	for line := range bytes.Lines(data) {
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		var c toolcall.Call
		if err := json.Unmarshal(line, &c); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		calls = append(calls, c)
	}
	return calls
}

// seededStore opens a store in a fresh data dir and loads the basic trace into it.
func seededStore(t *testing.T) (*store.Store, config.Config) {
	t.Helper()
	ctx := context.Background()
	dataDir := filepath.Join(t.TempDir(), "data")
	st, err := store.Open(ctx, dataDir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.UpsertCalls(ctx, loadTrace(t, "basic.jsonl")); err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{
		DataDir: dataDir,
		Learn:   config.Learn{WindowDays: 30, MinDevelopers: 2, MinCalls: 3, MinFilesForDirGlob: 3, CompanyFloorMinRepos: 2},
	}
	return st, cfg
}

func ruleStrings(t *testing.T, rs []rules.ScopedRule) []string {
	t.Helper()
	var out []string
	for _, sr := range rs {
		out = append(out, string(sr.Behavior)+" "+sr.Rule.String())
	}
	return out
}

func TestSuggest(t *testing.T) {
	ctx := context.Background()
	st, cfg := seededStore(t)

	set, id, err := Suggest(ctx, st, cfg, Options{Now: fixtureNow})
	if err != nil {
		t.Fatalf("Suggest error = %v", err)
	}
	var got []rules.ScopedRule
	for _, s := range set.Suggestions {
		got = append(got, s.Rule)
	}
	want := []string{
		"allow Bash(npm run test *)",
		"allow mcp__github__create_pr",
		"allow WebFetch(domain:docs.github.com)",
		"ask Bash(make deploy *)",
		"allow Bash(git status *)",
		"allow Edit(/src/**)",
	}
	if diff := cmp.Diff(want, ruleStrings(t, got)); diff != "" {
		t.Errorf("suggestions mismatch (-want +got):\n%s", diff)
	}
	if len(set.Conflicts) != 1 || set.Conflicts[0].DenyRule.String() != "Read(.env)" {
		t.Errorf("conflicts = %+v, want one Read(.env) conflict", set.Conflicts)
	}

	saved, savedID, err := st.LatestSuggestionSet(ctx)
	if err != nil {
		t.Fatalf("LatestSuggestionSet error = %v", err)
	}
	if savedID != id {
		t.Errorf("saved id = %d, want %d", savedID, id)
	}
	if diff := cmp.Diff(set, saved); diff != "" {
		t.Errorf("saved set mismatch (-want +got):\n%s", diff)
	}
}

func TestSuggestWindow(t *testing.T) {
	st, cfg := seededStore(t)
	set, _, err := Suggest(context.Background(), st, cfg, Options{Now: fixtureNow.AddDate(0, 2, 0)})
	if err != nil {
		t.Fatalf("Suggest error = %v", err)
	}
	if len(set.Suggestions) != 0 {
		t.Errorf("calls outside the window were learned: %+v", set.Suggestions)
	}
}

func TestSuggestDenyListConfig(t *testing.T) {
	st, cfg := seededStore(t)
	extra := filepath.Join(t.TempDir(), "deny-extra.yaml")
	if err := os.WriteFile(extra, []byte("- rule: \"Bash(git status *)\"\n  reason: Fixture extra entry.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg.DenyList = config.DenyList{
		ExtraFile: extra,
		Disable:   []config.DisabledBuiltin{{Rule: "Read(.env)", Reason: "Fixture: allow reading .env."}},
	}
	set, _, err := Suggest(context.Background(), st, cfg, Options{Now: fixtureNow})
	if err != nil {
		t.Fatalf("Suggest error = %v", err)
	}
	var conflicts, suggested []string
	for _, c := range set.Conflicts {
		conflicts = append(conflicts, c.Candidate.Rule.String()+" by "+c.DenyRule.String())
	}
	for _, s := range set.Suggestions {
		suggested = append(suggested, s.Rule.Rule.String())
	}
	if diff := cmp.Diff([]string{"Bash(git status *) by Bash(git status *)"}, conflicts); diff != "" {
		t.Errorf("conflicts mismatch (-want +got):\n%s", diff)
	}
	if !slices.Contains(suggested, "Read(/.env)") {
		t.Errorf("disabled builtin still blocks Read(/.env); suggestions = %v", suggested)
	}
}

func TestSuggestReadsExistingRules(t *testing.T) {
	st, cfg := seededStore(t)
	company := filepath.Join(t.TempDir(), "managed-settings.json")
	if err := os.WriteFile(company, []byte(`{"permissions":{"allow":["Bash(npm run test:*)"]}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	set, _, err := Suggest(context.Background(), st, cfg, Options{Now: fixtureNow, CompanyFile: company})
	if err != nil {
		t.Fatalf("Suggest error = %v", err)
	}
	for _, s := range set.Suggestions {
		if s.Rule.Rule.String() == "Bash(npm run test *)" {
			t.Error("a rule already in the company file was suggested again")
		}
	}
}

func TestSuggestErrors(t *testing.T) {
	st, cfg := seededStore(t)
	if _, _, err := Suggest(context.Background(), st, cfg, Options{}); err == nil {
		t.Error("zero Now: want error")
	}

	held := flock.New(filepath.Join(cfg.DataDir, "jobs.lock"))
	if ok, err := held.TryLock(); !ok || err != nil {
		t.Fatalf("TryLock = %v, %v", ok, err)
	}
	defer func() { _ = held.Unlock() }()
	if _, _, err := Suggest(context.Background(), st, cfg, Options{Now: fixtureNow}); !errors.Is(err, ErrLocked) {
		t.Errorf("Suggest while locked: error = %v, want ErrLocked", err)
	}
}
```

- [ ] **Step 2: Run the test to verify it fails**

Run: `CGO_ENABLED=0 go test ./internal/jobs -run TestSuggest`
Expected: FAIL — build error `undefined: Suggest`.

- [ ] **Step 3: Implement**

`internal/jobs/suggest.go`:

```go
package jobs

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/PramodTKodag/dwarpal/internal/config"
	"github.com/PramodTKodag/dwarpal/internal/denylist"
	"github.com/PramodTKodag/dwarpal/internal/learn"
	"github.com/PramodTKodag/dwarpal/internal/store"
)

// Suggest learns a suggestion set from the calls in the learning window, saves it and
// returns it with its ID. It holds the job lock for the whole run.
func Suggest(ctx context.Context, st *store.Store, cfg config.Config, opts Options) (learn.SuggestionSet, int64, error) {
	if opts.Now.IsZero() {
		return learn.SuggestionSet{}, 0, errors.New("suggest: options.Now is required")
	}
	var (
		set learn.SuggestionSet
		id  int64
	)
	err := WithLock(cfg.DataDir, func() error {
		existing, _, err := LoadExisting(ctx, opts)
		if err != nil {
			return err
		}
		deny, err := effectiveDenyList(cfg.DenyList)
		if err != nil {
			return err
		}
		since := opts.Now.AddDate(0, 0, -cfg.Learn.WindowDays)
		set, err = learn.Learn(st.CallsSince(ctx, since), learn.Params{
			Now:                  opts.Now,
			MinDevelopers:        cfg.Learn.MinDevelopers,
			MinCalls:             cfg.Learn.MinCalls,
			MinFilesForDirGlob:   cfg.Learn.MinFilesForDirGlob,
			CompanyFloorMinRepos: cfg.Learn.CompanyFloorMinRepos,
			Deny:                 deny,
			Existing:             existing,
			// HumanRemoved and LastExportAt come from export history; with no
			// export recorded yet, nothing has been removed and nothing exported.
		})
		if err != nil {
			return err
		}
		id, err = st.SaveSuggestionSet(ctx, set)
		return err
	})
	if err != nil {
		return learn.SuggestionSet{}, 0, fmt.Errorf("suggest: %w", err)
	}
	return set, id, nil
}

// effectiveDenyList builds the deny list from the builtin list, deny_list.disable and
// deny_list.extra_file.
func effectiveDenyList(cfg config.DenyList) ([]denylist.Entry, error) {
	var extra []denylist.Entry
	if cfg.ExtraFile != "" {
		data, err := os.ReadFile(cfg.ExtraFile)
		if err != nil {
			return nil, fmt.Errorf("deny list extra file: %w", err)
		}
		if extra, err = denylist.Parse(data); err != nil {
			return nil, fmt.Errorf("deny list extra file: %w", err)
		}
	}
	disabled := make(map[string]string, len(cfg.Disable))
	for _, d := range cfg.Disable {
		disabled[d.Rule] = d.Reason
	}
	return denylist.Effective(extra, disabled)
}
```

- [ ] **Step 4: Run the tests to verify they pass**

Run: `CGO_ENABLED=0 go test ./internal/jobs && CGO_ENABLED=1 go test -race ./internal/jobs`
Expected: `ok  	github.com/PramodTKodag/dwarpal/internal/jobs` twice, once per run.

- [ ] **Step 5: Commit**

```bash
git add internal/jobs
git commit -m "feat(jobs): run the suggest job under the job lock and save the set"
```

---

### Task 10: `dwarpal suggest`

**Files:**
- Create: `cmd/dwarpal/suggest.go`
- Test: `cmd/dwarpal/golden_test.go`, `cmd/dwarpal/suggest_test.go`
- Create (generated): `cmd/dwarpal/testdata/suggest.golden`
- Modify: `cmd/dwarpal/root.go` (one `root.AddCommand` line)

**Interfaces:**
- Consumes:
  - Task 9 `jobs.Suggest`, `jobs.Options`, `jobs.ErrLocked`; Task 6 `learn.RenderText`; Task 7 store migration.
  - Plan 1 `cmd/dwarpal`: `type globals` with `g.loadConfig() (config.Config, error)`, `g.logger(json bool) (*slog.Logger, error)` and `g.stdout`; `run(ctx, args, getenv, stdin, stdout, stderr) error`, which prints `dwarpal: <err>` to stderr; `code(err) int` (any error → 1); and in `main_test.go` `runCLI(t, env, args...) result` with `result{err, stdout, stderr}`.
  - Plan 1 `store.Open`, `UpsertCalls`, `Close`.
- Produces:
  - `func newSuggestCmd(g *globals) *cobra.Command`, flags `--repos` and `--company-file`.
  - `cmd/dwarpal/golden_test.go`: `var update = flag.Bool("update", false, "update golden files")`, the only `update` flag in `cmd/dwarpal`. Plan 3's command goldens reuse it.

Like `serve` and `token`, the command builds the logger first (so a bad `--log-level` fails before anything else), then loads config lazily. It prints `Suggestion set <id>`, a blank line and `learn.RenderText` to stdout, and logs one text line to stderr with the set ID and counts only (no rules, commands or paths). Every error, including `jobs.ErrLocked`, exits 1 through Plan 1's `code()`.

`run()` reads the real clock, so the test shifts the fixture trace to be as old relative to `time.Now()` as it is relative to 2026-12-08. The output has no timestamps, so the golden is stable. The test writes its own config instead of Plan 1's `writeConfig`, because the fixture needs learning thresholds below the defaults.

- [ ] **Step 1: Write the failing test**

`cmd/dwarpal/golden_test.go` (the package's single golden flag; Plan 1 has none because an unused package-level var fails the `unused` lint):

```go
package main

import "flag"

var update = flag.Bool("update", false, "update golden files")
```

`cmd/dwarpal/suggest_test.go` (it uses `update` from `golden_test.go` and Plan 1's `runCLI` from `main_test.go`):

```go
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gofrs/flock"
	"github.com/google/go-cmp/cmp"

	"github.com/PramodTKodag/dwarpal/internal/jobs"
	"github.com/PramodTKodag/dwarpal/internal/store"
	"github.com/PramodTKodag/dwarpal/internal/toolcall"
)

// traceAnchor is the "now" the basic trace was written for.
var traceAnchor = time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)

// recentTrace loads the basic trace and shifts it so it is as old relative to
// time.Now as it was relative to traceAnchor; run() reads the real clock.
func recentTrace(t *testing.T) []toolcall.Call {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "testdata", "traces", "basic.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	shift := time.Now().UTC().Sub(traceAnchor)
	var calls []toolcall.Call
	for line := range bytes.Lines(data) {
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		var c toolcall.Call
		if err := json.Unmarshal(line, &c); err != nil {
			t.Fatal(err)
		}
		c.OccurredAt = c.OccurredAt.Add(shift)
		calls = append(calls, c)
	}
	return calls
}

// writeSuggestConfig seeds a data dir with the basic trace and writes a config with
// learning thresholds low enough for the fixture. It returns the config path and data dir.
func writeSuggestConfig(t *testing.T) (path, dataDir string) {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()
	dataDir = filepath.Join(dir, "data")
	st, err := store.Open(ctx, dataDir)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.UpsertCalls(ctx, recentTrace(t)); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	path = filepath.Join(dir, "dwarpal.yaml")
	body := "listen: 127.0.0.1:0\n" +
		"data_dir: " + dataDir + "\n" +
		"learn:\n  window_days: 30\n  min_developers: 2\n  min_calls: 3\n  min_files_for_dir_glob: 3\n  company_floor_min_repos: 2\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path, dataDir
}

func TestSuggestCommandGolden(t *testing.T) {
	cfgPath, _ := writeSuggestConfig(t)
	r := runCLI(t, nil, "--config", cfgPath, "suggest")
	if r.err != nil {
		t.Fatalf("suggest: %v (stderr %q)", r.err, r.stderr)
	}
	if !strings.Contains(r.stderr, "suggestion set saved") {
		t.Errorf("stderr = %q, want the saved-set log line", r.stderr)
	}
	golden := filepath.Join("testdata", "suggest.golden")
	if *update {
		if err := os.MkdirAll("testdata", 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(golden, []byte(r.stdout), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatalf("read golden (run with -update to create): %v", err)
	}
	if diff := cmp.Diff(string(want), r.stdout); diff != "" {
		t.Errorf("suggest output mismatch (-want +got):\n%s", diff)
	}
}

func TestSuggestCommandLocked(t *testing.T) {
	cfgPath, dataDir := writeSuggestConfig(t)
	held := flock.New(filepath.Join(dataDir, "jobs.lock"))
	if ok, err := held.TryLock(); !ok || err != nil {
		t.Fatalf("TryLock = %v, %v", ok, err)
	}
	defer func() { _ = held.Unlock() }()

	r := runCLI(t, nil, "--config", cfgPath, "suggest")
	if !errors.Is(r.err, jobs.ErrLocked) {
		t.Fatalf("suggest error = %v, want ErrLocked", r.err)
	}
	if code(r.err) != 1 {
		t.Errorf("exit code = %d, want 1", code(r.err))
	}
	if r.stdout != "" {
		t.Errorf("stdout = %q, want nothing", r.stdout)
	}
}

func TestSuggestCommandBadLogLevel(t *testing.T) {
	cfgPath, _ := writeSuggestConfig(t)
	r := runCLI(t, nil, "--config", cfgPath, "--log-level", "loud", "suggest")
	if r.err == nil || !strings.Contains(r.err.Error(), "--log-level") {
		t.Fatalf("err = %v, want a --log-level error", r.err)
	}
}
```

- [ ] **Step 2: Run the test to verify it fails**

Run: `CGO_ENABLED=0 go test ./cmd/dwarpal -run TestSuggestCommand`
Expected: FAIL — each test reports `unknown command "suggest" for "dwarpal"`.

- [ ] **Step 3: Implement the command**

`cmd/dwarpal/suggest.go`:

```go
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"time"

	"github.com/spf13/cobra"

	"github.com/PramodTKodag/dwarpal/internal/config"
	"github.com/PramodTKodag/dwarpal/internal/jobs"
	"github.com/PramodTKodag/dwarpal/internal/learn"
	"github.com/PramodTKodag/dwarpal/internal/store"
)

func newSuggestCmd(g *globals) *cobra.Command {
	var opts jobs.Options
	cmd := &cobra.Command{
		Use:   "suggest",
		Short: "Learn candidate rules and print a drift summary since the last export",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			logger, err := g.logger(false)
			if err != nil {
				return err
			}
			cfg, err := g.loadConfig()
			if err != nil {
				return err
			}
			opts.Now = time.Now().UTC()
			return runSuggest(cmd.Context(), cfg, opts, g.stdout, logger)
		},
	}
	cmd.Flags().StringVar(&opts.ReposDir, "repos", "", "directory of repo checkouts; their .claude/settings.json rules count as existing")
	cmd.Flags().StringVar(&opts.CompanyFile, "company-file", "", "current managed-settings.json; its rules count as existing")
	return cmd
}

// runSuggest opens the store, runs the suggest job and prints the set to stdout.
func runSuggest(ctx context.Context, cfg config.Config, opts jobs.Options, stdout io.Writer, logger *slog.Logger) (err error) {
	st, err := store.Open(ctx, cfg.DataDir)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, st.Close()) }()

	set, id, err := jobs.Suggest(ctx, st, cfg, opts)
	if err != nil {
		return err
	}
	logger.Info("suggestion set saved", "id", id, "suggestions", len(set.Suggestions), "conflicts", len(set.Conflicts))
	if _, err := fmt.Fprintf(stdout, "Suggestion set %d\n\n", id); err != nil {
		return err
	}
	_, err = stdout.Write(learn.RenderText(set))
	return err
}
```

- [ ] **Step 4: Register it on the root command**

In `cmd/dwarpal/root.go`, `newRootCmd`, change the registration line from Plan 1:

```go
	root.AddCommand(newServeCmd(g), newTokenCmd(g), newHealthcheckCmd(g), newVersionCmd(g))
```

to:

```go
	root.AddCommand(newServeCmd(g), newTokenCmd(g), newHealthcheckCmd(g), newSuggestCmd(g), newVersionCmd(g))
```

- [ ] **Step 5: Generate the golden and check it**

Run: `CGO_ENABLED=0 go test ./cmd/dwarpal -run TestSuggestCommandGolden -update`
Expected: `ok`. `cmd/dwarpal/testdata/suggest.golden` must match exactly:

```text
Suggestion set 1

Drift since last export
  New tools: Bash, Edit, Read, WebFetch, Write, mcp__github__create_pr
  Human-approved prompts by tool:
    Bash                         14
    Edit                         3
    Read                         4
    WebFetch                     3
    Write                        1
    mcp__github__create_pr       3
  Stale rules: none
  Unresolved file calls: 1

Suggestions (6)
  c1bb7b167f6e  company allow Bash(npm run test *)
    calls 4, developers 3, repos 2, pop-ups removed 4
    samples: npm run test | npm run test -- --watch | npm run test -- api
  c3d25afb5e39  company allow mcp__github__create_pr
    calls 3, developers 3, repos 2, pop-ups removed 3
    samples: mcp__github__create_pr
  7162409974cc  repo github.com/acme/api allow WebFetch(domain:docs.github.com)
    calls 3, developers 3, repos 1, pop-ups removed 3
    samples: docs.github.com
  0f3929ad5d93  repo github.com/acme/api ask Bash(make deploy *)
    calls 3, developers 3, repos 1, pop-ups removed 0
    samples: make deploy | make deploy staging
  4ad6eaad6a00  repo github.com/acme/web allow Bash(git status *)
    calls 3, developers 3, repos 1, pop-ups removed 3
    samples: git status | git status --short
  1149916c7d65  repo github.com/acme/web allow Edit(/src/**)
    calls 4, developers 3, repos 1, pop-ups removed 4
    samples: src/app.ts | src/lib/util.ts | src/new.ts

Conflicts with the deny list (1)
  repo github.com/acme/api allow Read(/.env)
    denied by Read(.env): Environment files hold secrets.
```

It is the learn golden with a `Suggestion set 1` header and `Stale rules: none`, because the command test has no existing rules.

- [ ] **Step 6: Run the command tests without `-update`**

Run: `CGO_ENABLED=0 go test ./cmd/dwarpal && CGO_ENABLED=1 go test -race ./cmd/dwarpal`
Expected: `ok  	github.com/PramodTKodag/dwarpal/cmd/dwarpal` twice, once per run.

- [ ] **Step 7: Lint**

Run: `golangci-lint run ./...`
Expected: `0 issues.`

- [ ] **Step 8: Try it by hand**

Run: `go run ./cmd/dwarpal --config dwarpal.yaml suggest` against a local config whose `data_dir` holds ingested calls (see Plan 1's local run instructions).
Expected: `Suggestion set <n>` followed by the drift summary, and one `msg="suggestion set saved"` log line on stderr. With an empty store it prints `Suggestions (0)`.

- [ ] **Step 9: Commit**

```bash
git add cmd/dwarpal
git commit -m "feat(cmd): add dwarpal suggest"
```

---

### Task 11: Full check and pull request

**Files:** none new.

- [ ] **Step 1: Run the full check once**

Run: `make check && make docker-e2e`
Expected: exit 0 (format, lint, `archtest`, tests in both modes, build, then Plan 1's container end-to-end test).

- [ ] **Step 2: Fuzz once more on the final code**

Run: `CGO_ENABLED=0 go test ./internal/bashcmd -run '^$' -fuzz FuzzSplit -fuzztime 60s`
Expected: `PASS`.

- [ ] **Step 3: Check the commit messages**

Run: `git log --format='%B' origin/HEAD..HEAD | grep -inE 'co-authored-by|assisted-by|generated with|claude|anthropic' || echo clean`
Expected: `clean`.

- [ ] **Step 4: Push the branch and open the PR**

```bash
git push -u origin feat/plan-2-learn-and-suggest
gh pr create --title "feat: learn rule suggestions and add dwarpal suggest" --body "$(cat <<'EOF'
## Summary
- bashcmd: parse-only command splitting, wrapper stripping, learnable prefixes, fuzzed.
- rules: rule syntax, scoped layers, a matcher that follows Claude Code semantics, conformance table, settings-file reader.
- denylist: curated built-in deny list with one test per entry; deny_list.disable / extra_file support.
- learn: generalization, evidence gates, company vs repo scope, ask on rejected calls, deny conflicts, drift, text rendering.
- store: suggestion sets in state.db (migration 00002).
- jobs: job lock, git-free repo discovery (worktrees and commondir included), existing-rule loading, Suggest.
- cmd: dwarpal suggest.

## Goldens
New goldens, created with -update: internal/learn/testdata/basic.{json,txt}.golden and cmd/dwarpal/testdata/suggest.golden, from the new shared fixture testdata/traces/basic.jsonl.

## Test plan
- make check && make docker-e2e
- go test ./internal/bashcmd -run '^$' -fuzz FuzzSplit -fuzztime 60s
EOF
)"
```

Expected: `gh` prints the PR URL.

- [ ] **Step 5: Stop**

Report the PR URL and check status. Do not merge, do not enable auto-merge.
