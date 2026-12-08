# Plan 3: Replay and Export Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Test the latest suggestion set against recorded history (`dwarpal replay`), then write the reviewed Claude Code settings files (`dwarpal export`) into a new `<out>/export-<YYYYMMDDTHHMMSSZ>/` folder: a company `managed-settings.json`, one merged `.claude/settings.json` per repo, `diff.patch` and `report.md`. Both commands work from the binary and from `docker compose run`.

**Architecture:**
- Functional core, imperative shell (ADR 0017).
- `internal/replay` and `internal/export` are pure core: values in, values or bytes out. No `os`, `time.Now`, `exec` or `net`.
- `internal/store` gains migration `00003_replays_and_exports.sql`.
- `internal/jobs` drives everything else: job lock, replay gate, file reads, temp-dir-and-rename writes, export records. Repo discovery is Plan 2's `DiscoverRepos`, which parses `.git/config` and never execs `git`.
- `cmd/dwarpal` adds two thin cobra commands and maps "replay did not pass" to exit code 2.
- Plan 1's container end-to-end script (`.github/scripts/docker-e2e.sh`, run by `make docker-e2e` in CI) is extended to run suggest → replay → export through `docker compose run --rm --no-deps`.

**Tech Stack:**
- Go 1.26 and the standard library: `encoding/json` Decoder tokens for the order-preserving merge (no new JSON dependency).
- `github.com/aymanbagabas/go-udiff` `v0.4.2` (latest stable; checked with `go list -m -versions` on 2026-12-08). It is the one new module, already listed in the contracts.
- `github.com/google/go-cmp` `v0.7.0` for tests.

**Spec:** [`../design.md`](../design.md) sections 5, 6 and 10. **Contracts (binding):** [`2026-12-08-shared-contracts.md`](2026-12-08-shared-contracts.md), including "Docker (all plans)", whose export layout supersedes design.md section 6. **Terms:** [`../glossary.md`](../glossary.md).

---

## Global constraints

These are copied from the contracts file. They apply to every task.

- Module `github.com/PramodTKodag/dwarpal`, `go 1.26`. No cgo: every build and test runs with `CGO_ENABLED=0`.
- Dependencies: only the pinned modules. This plan adds `github.com/aymanbagabas/go-udiff@v0.4.2`, and nothing else.
- Lint: golangci-lint v2. Logging: `log/slog` only. Never log commands, paths, tokens, emails or attribute values.
- Errors: wrap with `fmt.Errorf("<op>: %w", err)`. Sentinels are `var ErrX = errors.New("...")` in the owning package.
- Tests:
  - Standard `testing` plus `go-cmp`, table-driven.
  - Goldens live in `<pkg>/testdata/*.golden` and update only through `go test ./internal/<pkg> -update`. Each package with goldens declares its own `update` flag (Plan 2's convention); `cmd/dwarpal` already has one from Plan 2 (`cmd/dwarpal/golden_test.go`), and this plan adds no `cmd/dwarpal` goldens.
  - Fuzz targets are named `FuzzXxx`.
- Purity: `replay` and `export` never call `time.Now`, `os.*`, `math/rand*`, `crypto/rand`, `os/exec` or `net*`.
- No `os/exec` anywhere in this plan, tests included: the runtime image is distroless and has no `git`. Test checkouts are made by writing `.git/config`.
- Job lock: `jobs.Replay` and `jobs.Export` take `jobs.WithLock(cfg.DataDir, …)` themselves, as Plan 2's `jobs.Suggest` does. `cmd` never takes the lock; a second lock in the same process would fail with `ErrLocked`.
- Commits:
  - Use Conventional Commits.
  - **No AI attribution**: no `Co-Authored-By`, `Assisted-by` or "Generated with" lines, and no mention of an AI tool anywhere. The `commit-msg` hook enforces this; never bypass hooks (`--no-verify` is forbidden).
- Git workflow:
  - Work on branch `feat/plan-3-replay-and-export` and commit once per task.
  - Push the branch and open a PR with `gh pr create`.
  - **Never push to `main`. Never merge** — not with `gh pr merge`, `--auto` or `--admin`. Report the PR URL and check status to Pramod; he merges.
- Guard files (`.golangci.yml`, `internal/archtest/`, `.github/` including the container e2e script, `docs/adr/`, `Makefile`, `.githooks/`, `.claude/settings.json`) are protected by Claude Code deny rules and CODEOWNERS. If a task needs one changed, stop and ask Pramod. Only Task 13 (`.github/scripts/docker-e2e.sh`) has such a change; no Makefile, CI workflow or archtest change is needed.
- If any contract below turns out wrong, stop and ask. Never silently diverge.

## Assumptions about Plans 1 and 2

Plans 1 and 2 are merged before this plan starts. The contracts pin their exported names, which this plan uses as-is. This plan also relies on these internals, taken from the Plan 1 and Plan 2 plan files:

| Plan 1 internal | Used in |
|---|---|
| `Store.state *sql.DB`, `mapErr` (busy → `ErrBusy`), migrations embedded from `internal/store/migrations/state/*.sql` | Task 3 |
| `globals` with `loadConfig() (config.Config, error)`, `logger(json bool) (*slog.Logger, error)` and `stdout`; `newXxxCmd(g *globals)` registered in one `root.AddCommand(...)` call in `root.go` | Tasks 5, 12 |
| `code(err error) int` in `main.go` | Tasks 5, 12 |
| Test helper `runCLI(t, env map[string]string, args ...string) result` with `err`, `stdout`, `stderr` | Tasks 5, 12 |
| `.github/scripts/docker-e2e.sh` (POSIX sh, TLS with a throwaway cert, `compose`/`cleanup`/`fail` helpers), run by `make docker-e2e` after `docker-build`, and by CI's `check` job | Task 13 |

| Plan 2 internal | Used in |
|---|---|
| `suggestion_sets (id INTEGER PRIMARY KEY AUTOINCREMENT, …) STRICT` in migration 00002 | Task 3 |
| `jobs.Suggest` wraps its work in `WithLock(cfg.DataDir, …)`, requires a non-zero `opts.Now`, and leaves `HumanRemoved`/`LastExportAt` unset in `learn.Params` | Tasks 4, 10, 11 |
| `effectiveDenyList(cfg config.DenyList) ([]denylist.Entry, error)` in `internal/jobs/suggest.go` | Task 10 |
| Test helpers in `internal/jobs/repos_test.go`: `writeFile(t, path, content)` and `checkout(t, reposDir, name, url) string` (writes `.git/config`) | Tasks 4, 10, 11 |
| `internal/jobs` tests declare no `update` flag or `checkGolden` | Task 10 |
| `cmd/dwarpal/suggest_test.go`: `suggestFixture(t) (configPath, dataDir string)`, which seeds `testdata/traces/basic.jsonl` shifted to now; `newSuggestCmd` is on the root | Task 12 |

Task 3 step 1, Task 5 step 1, Task 10 step 1 and Task 13 step 1 check these before relying on them.

If any of these differ in the merged code, use the real names. That is a mechanical rename. If the behavior differs (for example, `Suggest` does not take the lock), stop and ask.

## File map

| File | Responsibility |
|---|---|
| `internal/replay/replay.go` | `Item`, `Report`, `Passed`, `Run` |
| `internal/replay/render.go` | `RenderText`, `RenderJSON`, repo-root note |
| `internal/store/migrations/state/00003_replays_and_exports.sql` | `replays` and `exports` tables |
| `internal/store/exports.go` | `ExportRecord`, `SaveReplay`, `LatestReplay`, `SaveExport`, `LatestExport` |
| `internal/jobs/replay.go` | `Replay`, `ErrNoSuggestionSet`, `latestSuggestionSet` |
| `cmd/dwarpal/replay.go` | `replay` command, `errReplayFailed` |
| `internal/export/jsonobject.go` | Order-preserving JSON object, parse/encode, permission-list merge |
| `internal/export/merge.go` | Package doc, `MergeSettings` |
| `internal/export/company.go` | `Telemetry`, `CompanySettings`, warnings |
| `internal/export/diff.go` | `UnifiedDiff` |
| `internal/export/removed.go` | `HumanRemoved` |
| `internal/export/report.go` | `RenderReport`, `BinaryExportCommand`, `ComposeExportCommand` |
| `internal/jobs/output.go` | `writeExport` (`<out>/.tmp-*` → `<out>/export-<ts>`), `contentSHA` |
| `internal/jobs/history.go` | `exportHistory`: human-removed rules plus last export time |
| `internal/jobs/export.go` | `Export`, `ExportOptions`, `ExportResult`, sentinels, export planning |
| `internal/jobs/suggest.go` | Modified: passes `HumanRemoved` and `LastExportAt` to `learn` |
| `cmd/dwarpal/export.go` | `export` command, help with binary and Compose invocations |
| `cmd/dwarpal/e2e_test.go` | suggest → replay → export through `run()` on the shared `basic.jsonl` trace |
| `.github/scripts/docker-e2e.sh` | Modified (guard file): ingest → suggest → replay → export in the container, tree checked on the host |

---

## Task 0: Branch

- [ ] **Step 1: Start the branch from an up-to-date `main`**

```bash
git switch main
git pull --ff-only
git switch -c feat/plan-3-replay-and-export
make check
```

Expected: `make check` passes on the fresh branch (Plans 1 and 2 are green). If it fails, stop and report; don't start Plan 3 on a red base.

---

## Task 1: `replay.Run` and `Report.Passed`

**Files:**
- Create: `internal/replay/replay.go`
- Test: `internal/replay/replay_test.go`

**Interfaces:**
- Consumes:
  - `rules.Layers`, `rules.ScopedRule`, `rules.Scope`, `rules.Rule`, `rules.Evaluate`, `rules.Outcome*`, `rules.Allow/Ask/Deny` (Plan 2)
  - `toolcall.Call`, `Call.HumanApproved`, `Call.HumanRejected`, `toolcall.Decision*`, `toolcall.Source*` (Plan 1)
- Produces:
  - `type Item struct{ Call toolcall.Call; Rules []rules.ScopedRule }`
  - `type Report struct{ PopupsRemoved int; OverBroad, NewlyBlocked []Item; Stale, Unverifiable []rules.ScopedRule; TotalCalls int }`
  - `func Run(calls iter.Seq2[toolcall.Call, error], current, proposed rules.Layers) (Report, error)`
  - `func (r Report) Passed() bool`

Semantics, from design.md section 5 and the glossary:

| Section | Condition |
|---|---|
| Pop-ups removed | `HumanApproved()`, current outcome is `ask` or `no_match`, proposed outcome is `allow` |
| Over-broad | `HumanRejected()` and proposed outcome is `allow` |
| Newly blocked | `Decision == accept`, current outcome is not `deny`, proposed outcome is `deny` |
| Stale | Existing (current) allow or ask rule that decided no call. Deny rules never count as stale: a deny that never fires is working |
| Unverifiable | Every rule `Evaluate` returned in `Unverifiable`, under current or proposed |

`Passed()` is `len(OverBroad) == 0`.

- [ ] **Step 1: Write the failing test**

`internal/replay/replay_test.go`:

```go
package replay

import (
	"errors"
	"iter"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/PramodTKodag/dwarpal/internal/rules"
	"github.com/PramodTKodag/dwarpal/internal/toolcall"
)

const frontend = "github.com/acme/frontend"

func repoRule(b rules.Behavior, tool, spec string) rules.ScopedRule {
	return rules.ScopedRule{
		Scope:    rules.Scope{Kind: rules.ScopeRepo, Repo: frontend},
		Behavior: b,
		Rule:     rules.Rule{Tool: tool, Specifier: spec},
	}
}

func companyRule(b rules.Behavior, tool, spec string) rules.ScopedRule {
	return rules.ScopedRule{
		Scope:    rules.Scope{Kind: rules.ScopeCompany},
		Behavior: b,
		Rule:     rules.Rule{Tool: tool, Specifier: spec},
	}
}

func layersOf(rs ...rules.ScopedRule) rules.Layers {
	var l rules.Layers
	for _, r := range rs {
		l = l.Add(r)
	}
	return l
}

func callsOf(calls ...toolcall.Call) iter.Seq2[toolcall.Call, error] {
	return func(yield func(toolcall.Call, error) bool) {
		for _, c := range calls {
			if !yield(c, nil) {
				return
			}
		}
	}
}

func bashCall(id, command string, d toolcall.Decision, src toolcall.DecisionSource) toolcall.Call {
	return toolcall.Call{
		ToolUseID:      id,
		OccurredAt:     time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC),
		UserKey:        "u1",
		Repo:           frontend,
		ToolName:       "Bash",
		Command:        command,
		Decision:       d,
		DecisionSource: src,
	}
}

func TestRun(t *testing.T) {
	current := layersOf(
		companyRule(rules.Deny, "Bash", "curl *"),
		repoRule(rules.Allow, "Bash", "make build *"),
		repoRule(rules.Allow, "Bash", "make lint *"),
		repoRule(rules.Allow, "Read", "./docs/**"),
	)
	proposed := current.
		Add(repoRule(rules.Allow, "Bash", "npm test *")).
		Add(repoRule(rules.Deny, "Bash", "git push *"))

	popup := bashCall("toolu_01", "npm test --ci", toolcall.DecisionAccept, toolcall.SourceUserTemporary)
	rejected := bashCall("toolu_02", "npm test --watch", toolcall.DecisionReject, toolcall.SourceUserReject)
	pushed := bashCall("toolu_03", "git push origin main", toolcall.DecisionAccept, toolcall.SourceUserPermanent)
	built := bashCall("toolu_04", "make build -j4", toolcall.DecisionAccept, toolcall.SourceConfig)
	listed := bashCall("toolu_05", "ls -la", toolcall.DecisionAccept, toolcall.SourceUserTemporary)
	read := toolcall.Call{
		ToolUseID:      "toolu_06",
		OccurredAt:     time.Date(2026, 12, 1, 9, 5, 0, 0, time.UTC),
		UserKey:        "u1",
		Repo:           frontend,
		ToolName:       "Read",
		FilePath:       "/Users/dev/src/frontend/docs/guide.md",
		RepoPath:       "docs/guide.md",
		Decision:       toolcall.DecisionAccept,
		DecisionSource: toolcall.SourceUserTemporary,
	}

	got, err := Run(callsOf(popup, rejected, pushed, built, listed, read), current, proposed)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	want := Report{
		TotalCalls:    6,
		PopupsRemoved: 1,
		OverBroad: []Item{{
			Call:  rejected,
			Rules: []rules.ScopedRule{repoRule(rules.Allow, "Bash", "npm test *")},
		}},
		NewlyBlocked: []Item{{
			Call:  pushed,
			Rules: []rules.ScopedRule{repoRule(rules.Deny, "Bash", "git push *")},
		}},
		Stale:        []rules.ScopedRule{repoRule(rules.Allow, "Bash", "make lint *")},
		Unverifiable: []rules.ScopedRule{repoRule(rules.Allow, "Read", "./docs/**")},
	}
	if diff := cmp.Diff(want, got, cmpopts.EquateEmpty()); diff != "" {
		t.Errorf("Run report (-want +got):\n%s", diff)
	}
	if got.Passed() {
		t.Error("Passed() = true with an over-broad rule")
	}
}

func TestRunNoCalls(t *testing.T) {
	current := layersOf(repoRule(rules.Allow, "Bash", "make build *"))
	got, err := Run(callsOf(), current, current)
	if err != nil {
		t.Fatal(err)
	}
	want := Report{Stale: []rules.ScopedRule{repoRule(rules.Allow, "Bash", "make build *")}}
	if diff := cmp.Diff(want, got, cmpopts.EquateEmpty()); diff != "" {
		t.Errorf("(-want +got):\n%s", diff)
	}
	if !got.Passed() {
		t.Error("Passed() = false with no over-broad rules")
	}
}

func TestRunStopsOnIteratorError(t *testing.T) {
	boom := errors.New("disk on fire")
	calls := func(yield func(toolcall.Call, error) bool) {
		if !yield(bashCall("toolu_01", "ls", toolcall.DecisionAccept, toolcall.SourceConfig), nil) {
			return
		}
		yield(toolcall.Call{}, boom)
	}
	if _, err := Run(calls, rules.Layers{}, rules.Layers{}); !errors.Is(err, boom) {
		t.Fatalf("err = %v, want wrapped %v", err, boom)
	}
}

func TestPassed(t *testing.T) {
	tests := []struct {
		name string
		r    Report
		want bool
	}{
		{"empty", Report{}, true},
		{"newly blocked only", Report{NewlyBlocked: []Item{{}}}, true},
		{"over-broad", Report{OverBroad: []Item{{}}}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.r.Passed(); got != tt.want {
				t.Errorf("Passed() = %v, want %v", got, tt.want)
			}
		})
	}
}
```

- [ ] **Step 2: Run the test and watch it fail**

Run: `CGO_ENABLED=0 go test ./internal/replay/`
Expected: FAIL to build: `undefined: Run`, `undefined: Report`, `undefined: Item`.

- [ ] **Step 3: Write the implementation**

`internal/replay/replay.go`:

```go
// Package replay tests a proposed ruleset against recorded tool calls and reports what would change.
package replay

import (
	"fmt"
	"iter"

	"github.com/PramodTKodag/dwarpal/internal/rules"
	"github.com/PramodTKodag/dwarpal/internal/toolcall"
)

// Item is one call that changed outcome, with the proposed rules that decided it.
type Item struct {
	Call  toolcall.Call
	Rules []rules.ScopedRule
}

// Report summarises how the proposed ruleset would have treated the replayed calls.
type Report struct {
	PopupsRemoved int
	OverBroad     []Item
	NewlyBlocked  []Item
	Stale         []rules.ScopedRule
	Unverifiable  []rules.ScopedRule
	TotalCalls    int
}

// Passed reports whether no proposed rule allows a call a human rejected.
func (r Report) Passed() bool { return len(r.OverBroad) == 0 }

// Run evaluates every call under the current and the proposed layers.
//
//   - Pop-up removed: a human approved the call, current asks or has no match, proposed allows.
//   - Over-broad: a human rejected the call and proposed allows it.
//   - Newly blocked: the call was accepted, current does not deny it, proposed denies it.
//   - Stale: an existing allow or ask rule that decided no call.
//   - Unverifiable: a rule the matcher could not evaluate (cwd-relative path rules).
func Run(calls iter.Seq2[toolcall.Call, error], current, proposed rules.Layers) (Report, error) {
	var rep Report
	matched := map[rules.ScopedRule]bool{}
	unverifiable := map[rules.ScopedRule]bool{}
	for call, err := range calls {
		if err != nil {
			return Report{}, fmt.Errorf("replay: read calls: %w", err)
		}
		rep.TotalCalls++
		before := rules.Evaluate(current, call)
		after := rules.Evaluate(proposed, call)
		markAll(matched, before.Matched)
		markAll(unverifiable, before.Unverifiable)
		markAll(unverifiable, after.Unverifiable)

		switch {
		case call.HumanRejected() && after.Outcome == rules.OutcomeAllow:
			rep.OverBroad = append(rep.OverBroad, Item{Call: call, Rules: after.Matched})
		case call.HumanApproved() && prompted(before.Outcome) && after.Outcome == rules.OutcomeAllow:
			rep.PopupsRemoved++
		}
		if call.Decision == toolcall.DecisionAccept &&
			before.Outcome != rules.OutcomeDeny && after.Outcome == rules.OutcomeDeny {
			rep.NewlyBlocked = append(rep.NewlyBlocked, Item{Call: call, Rules: after.Matched})
		}
	}
	rep.Stale = staleRules(current, matched, unverifiable)
	rep.Unverifiable = pick(proposed, unverifiable)
	return rep, nil
}

// prompted reports whether Claude Code would show a permission prompt for this outcome.
func prompted(o rules.Outcome) bool {
	return o == rules.OutcomeAsk || o == rules.OutcomeNoMatch
}

func markAll(set map[rules.ScopedRule]bool, rs []rules.ScopedRule) {
	for _, r := range rs {
		set[r] = true
	}
}

// staleRules returns existing allow and ask rules that decided no call. Deny rules are
// excluded: a deny that never fires is working as intended.
func staleRules(current rules.Layers, matched, unverifiable map[rules.ScopedRule]bool) []rules.ScopedRule {
	var stale []rules.ScopedRule
	for _, r := range current.Rules() {
		if r.Behavior != rules.Deny && !matched[r] && !unverifiable[r] {
			stale = append(stale, r)
		}
	}
	return stale
}

// pick returns the rules of l that are in set, in l.Rules() order. proposed is a superset of
// current, so picking from proposed keeps every unverifiable rule in a deterministic order.
func pick(l rules.Layers, set map[rules.ScopedRule]bool) []rules.ScopedRule {
	var out []rules.ScopedRule
	for _, r := range l.Rules() {
		if set[r] {
			out = append(out, r)
		}
	}
	return out
}
```

- [ ] **Step 4: Run the tests and watch them pass**

Run: `CGO_ENABLED=0 go test ./internal/replay/ && go test ./internal/archtest/`
Expected: `ok` for both. archtest already lists `replay` (Plan 1 holds the full table).

If `TestRun` fails on `Matched` or `Unverifiable` content, the Plan 2 matcher disagrees with the contract ("rules that decided the outcome", "relative/./-anchored path rules that could not be evaluated"). Stop and ask; don't bend the test.

- [ ] **Step 5: Commit**

```bash
git add internal/replay/replay.go internal/replay/replay_test.go
git commit -m "feat(replay): replay proposed rules against call history"
```

---

## Task 2: `RenderText` and `RenderJSON` goldens

**Files:**
- Create: `internal/replay/render.go`
- Test: `internal/replay/render_test.go`
- Create (generated): `internal/replay/testdata/report_failed.txt.golden`, `report_passed.txt.golden`, `report_failed.json.golden`

**Interfaces:**
- Consumes: `Report`, `Item` (Task 1); test helpers `frontend`, `repoRule` (Task 1 test file).
- Produces:
  - `func RenderText(r Report) []byte`
  - `func RenderJSON(r Report) ([]byte, error)`. Indented, trailing newline, snake_case keys, lists never `null`, top-level `passed` and `notes`.

The contract `Report` has no field for the repo-root note. Both renderers print it as a constant (`repoRootNote`).

- [ ] **Step 1: Write the failing test**

`internal/replay/render_test.go`:

```go
package replay

import (
	"bytes"
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/PramodTKodag/dwarpal/internal/rules"
	"github.com/PramodTKodag/dwarpal/internal/toolcall"
)

var update = flag.Bool("update", false, "update golden files")

func sampleReport() Report {
	at := time.Date(2026, 12, 1, 9, 30, 0, 0, time.UTC)
	return Report{
		TotalCalls:    6,
		PopupsRemoved: 1,
		OverBroad: []Item{{
			Call: toolcall.Call{
				ToolUseID: "toolu_02", OccurredAt: at, Repo: frontend, ToolName: "Bash",
				Command: "npm test --watch", Decision: toolcall.DecisionReject,
				DecisionSource: toolcall.SourceUserReject,
			},
			Rules: []rules.ScopedRule{repoRule(rules.Allow, "Bash", "npm test *")},
		}},
		NewlyBlocked: []Item{{
			Call: toolcall.Call{
				ToolUseID: "toolu_03", OccurredAt: at.Add(time.Minute), Repo: frontend, ToolName: "Bash",
				Command: "git push origin main", Decision: toolcall.DecisionAccept,
				DecisionSource: toolcall.SourceUserPermanent,
			},
			Rules: []rules.ScopedRule{repoRule(rules.Deny, "Bash", "git push *")},
		}},
		Stale:        []rules.ScopedRule{repoRule(rules.Allow, "Bash", "make lint *")},
		Unverifiable: []rules.ScopedRule{repoRule(rules.Allow, "Read", "./docs/**")},
	}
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
	if !bytes.Equal(got, want) {
		t.Errorf("%s mismatch (run with -update after review)\n--- got ---\n%s\n--- want ---\n%s", name, got, want)
	}
}

func TestRenderText(t *testing.T) {
	checkGolden(t, "report_failed.txt.golden", RenderText(sampleReport()))
	checkGolden(t, "report_passed.txt.golden", RenderText(Report{TotalCalls: 3, PopupsRemoved: 2}))
}

func TestRenderJSON(t *testing.T) {
	got, err := RenderJSON(sampleReport())
	if err != nil {
		t.Fatal(err)
	}
	checkGolden(t, "report_failed.json.golden", got)

	empty, err := RenderJSON(Report{})
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(empty, &decoded); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"over_broad", "newly_blocked", "stale", "unverifiable"} {
		if list, ok := decoded[key].([]any); !ok || len(list) != 0 {
			t.Errorf("%s = %#v, want empty list", key, decoded[key])
		}
	}
	if decoded["passed"] != true {
		t.Errorf("passed = %v, want true", decoded["passed"])
	}
}

func TestRenderTextCapsLongLists(t *testing.T) {
	var rep Report
	for range maxListed + 5 {
		rep.NewlyBlocked = append(rep.NewlyBlocked, Item{Call: toolcall.Call{ToolName: "Bash", Command: "x"}})
	}
	if !bytes.Contains(RenderText(rep), []byte("  ... and 5 more\n")) {
		t.Errorf("text report does not cap the newly blocked list:\n%s", RenderText(rep))
	}
}
```

- [ ] **Step 2: Run the test and watch it fail**

Run: `CGO_ENABLED=0 go test ./internal/replay/`
Expected: FAIL to build: `undefined: RenderText`, `undefined: RenderJSON`, `undefined: maxListed`.

- [ ] **Step 3: Write the implementation**

`internal/replay/render.go`:

```go
package replay

import (
	"bytes"
	"encoding/json"
	"fmt"
	"time"

	"github.com/PramodTKodag/dwarpal/internal/rules"
	"github.com/PramodTKodag/dwarpal/internal/toolcall"
)

// repoRootNote is printed with every report: Claude Code loads a repo's .claude/settings.json
// only when the session starts at the repository root.
const repoRootNote = "Repo rules apply only when a Claude Code session starts at the repository root."

// maxListed caps the calls listed per section in the text report. JSON lists all of them.
const maxListed = 20

// RenderText renders the report for a terminal.
func RenderText(r Report) []byte {
	var b bytes.Buffer
	fmt.Fprintf(&b, "Replayed %d calls.\n\n", r.TotalCalls)
	fmt.Fprintf(&b, "Pop-ups removed: %d\n", r.PopupsRemoved)
	writeItems(&b, "Over-broad", r.OverBroad)
	writeItems(&b, "Newly blocked", r.NewlyBlocked)
	writeRules(&b, "Stale rules", r.Stale)
	writeRules(&b, "Unverifiable rules", r.Unverifiable)
	if r.Passed() {
		b.WriteString("\nResult: PASSED\n")
	} else {
		b.WriteString("\nResult: FAILED (over-broad rules allow calls a human rejected)\n")
	}
	fmt.Fprintf(&b, "\nNote: %s\n", repoRootNote)
	return b.Bytes()
}

func writeItems(b *bytes.Buffer, title string, items []Item) {
	fmt.Fprintf(b, "%s: %d\n", title, len(items))
	for i, it := range items {
		if i == maxListed {
			fmt.Fprintf(b, "  ... and %d more\n", len(items)-maxListed)
			return
		}
		fmt.Fprintf(b, "  - %s: %s", it.Call.ToolName, target(it.Call))
		if it.Call.Repo != "" {
			fmt.Fprintf(b, " (%s)", it.Call.Repo)
		}
		b.WriteString("\n")
		for _, r := range it.Rules {
			fmt.Fprintf(b, "      by %s\n", ruleLabel(r))
		}
	}
}

func writeRules(b *bytes.Buffer, title string, rs []rules.ScopedRule) {
	fmt.Fprintf(b, "%s: %d\n", title, len(rs))
	for _, r := range rs {
		fmt.Fprintf(b, "  - %s\n", ruleLabel(r))
	}
}

// target is the most specific thing the call acted on.
func target(c toolcall.Call) string {
	switch {
	case c.Command != "":
		return c.Command
	case c.RepoPath != "":
		return c.RepoPath
	case c.FilePath != "":
		return c.FilePath
	case c.URLDomain != "":
		return c.URLDomain
	default:
		return "(no target)"
	}
}

func ruleLabel(r rules.ScopedRule) string {
	return fmt.Sprintf("%s %s %s", scopeLabel(r.Scope), r.Behavior, r.Rule.String())
}

func scopeLabel(s rules.Scope) string {
	if s.Kind == rules.ScopeRepo {
		return "repo " + s.Repo
	}
	return "company"
}

type jsonReport struct {
	Passed        bool       `json:"passed"`
	TotalCalls    int        `json:"total_calls"`
	PopupsRemoved int        `json:"popups_removed"`
	OverBroad     []jsonItem `json:"over_broad"`
	NewlyBlocked  []jsonItem `json:"newly_blocked"`
	Stale         []jsonRule `json:"stale"`
	Unverifiable  []jsonRule `json:"unverifiable"`
	Notes         []string   `json:"notes"`
}

type jsonItem struct {
	ToolUseID      string     `json:"tool_use_id"`
	OccurredAt     string     `json:"occurred_at"`
	Repo           string     `json:"repo,omitempty"`
	ToolName       string     `json:"tool_name"`
	Target         string     `json:"target"`
	Decision       string     `json:"decision"`
	DecisionSource string     `json:"decision_source"`
	Rules          []jsonRule `json:"rules"`
}

type jsonRule struct {
	Scope    string `json:"scope"`
	Repo     string `json:"repo,omitempty"`
	Behavior string `json:"behavior"`
	Rule     string `json:"rule"`
}

// RenderJSON renders the report as indented JSON with a trailing newline. Lists are never null.
// The user pseudonym is left out: the report is for reviewing rules, not people.
func RenderJSON(r Report) ([]byte, error) {
	out := jsonReport{
		Passed:        r.Passed(),
		TotalCalls:    r.TotalCalls,
		PopupsRemoved: r.PopupsRemoved,
		OverBroad:     toJSONItems(r.OverBroad),
		NewlyBlocked:  toJSONItems(r.NewlyBlocked),
		Stale:         toJSONRules(r.Stale),
		Unverifiable:  toJSONRules(r.Unverifiable),
		Notes:         []string{repoRootNote},
	}
	data, err := json.MarshalIndent(out, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("render replay json: %w", err)
	}
	return append(data, '\n'), nil
}

func toJSONItems(items []Item) []jsonItem {
	out := make([]jsonItem, 0, len(items))
	for _, it := range items {
		out = append(out, jsonItem{
			ToolUseID:      it.Call.ToolUseID,
			OccurredAt:     it.Call.OccurredAt.UTC().Format(time.RFC3339Nano),
			Repo:           it.Call.Repo,
			ToolName:       it.Call.ToolName,
			Target:         target(it.Call),
			Decision:       string(it.Call.Decision),
			DecisionSource: string(it.Call.DecisionSource),
			Rules:          toJSONRules(it.Rules),
		})
	}
	return out
}

func toJSONRules(rs []rules.ScopedRule) []jsonRule {
	out := make([]jsonRule, 0, len(rs))
	for _, r := range rs {
		out = append(out, jsonRule{
			Scope:    string(r.Scope.Kind),
			Repo:     r.Scope.Repo,
			Behavior: string(r.Behavior),
			Rule:     r.Rule.String(),
		})
	}
	return out
}
```

- [ ] **Step 4: Generate the goldens and review them**

Run: `CGO_ENABLED=0 go test ./internal/replay/ -update && CGO_ENABLED=0 go test ./internal/replay/`
Expected: `ok` twice.

Review the generated files byte for byte. They must match exactly what follows.

`internal/replay/testdata/report_failed.txt.golden`:

```text
Replayed 6 calls.

Pop-ups removed: 1
Over-broad: 1
  - Bash: npm test --watch (github.com/acme/frontend)
      by repo github.com/acme/frontend allow Bash(npm test *)
Newly blocked: 1
  - Bash: git push origin main (github.com/acme/frontend)
      by repo github.com/acme/frontend deny Bash(git push *)
Stale rules: 1
  - repo github.com/acme/frontend allow Bash(make lint *)
Unverifiable rules: 1
  - repo github.com/acme/frontend allow Read(./docs/**)

Result: FAILED (over-broad rules allow calls a human rejected)

Note: Repo rules apply only when a Claude Code session starts at the repository root.
```

`internal/replay/testdata/report_passed.txt.golden`:

```text
Replayed 3 calls.

Pop-ups removed: 2
Over-broad: 0
Newly blocked: 0
Stale rules: 0
Unverifiable rules: 0

Result: PASSED

Note: Repo rules apply only when a Claude Code session starts at the repository root.
```

`internal/replay/testdata/report_failed.json.golden`:

```json
{
  "passed": false,
  "total_calls": 6,
  "popups_removed": 1,
  "over_broad": [
    {
      "tool_use_id": "toolu_02",
      "occurred_at": "2026-12-01T09:30:00Z",
      "repo": "github.com/acme/frontend",
      "tool_name": "Bash",
      "target": "npm test --watch",
      "decision": "reject",
      "decision_source": "user_reject",
      "rules": [
        {
          "scope": "repo",
          "repo": "github.com/acme/frontend",
          "behavior": "allow",
          "rule": "Bash(npm test *)"
        }
      ]
    }
  ],
  "newly_blocked": [
    {
      "tool_use_id": "toolu_03",
      "occurred_at": "2026-12-01T09:31:00Z",
      "repo": "github.com/acme/frontend",
      "tool_name": "Bash",
      "target": "git push origin main",
      "decision": "accept",
      "decision_source": "user_permanent",
      "rules": [
        {
          "scope": "repo",
          "repo": "github.com/acme/frontend",
          "behavior": "deny",
          "rule": "Bash(git push *)"
        }
      ]
    }
  ],
  "stale": [
    {
      "scope": "repo",
      "repo": "github.com/acme/frontend",
      "behavior": "allow",
      "rule": "Bash(make lint *)"
    }
  ],
  "unverifiable": [
    {
      "scope": "repo",
      "repo": "github.com/acme/frontend",
      "behavior": "allow",
      "rule": "Read(./docs/**)"
    }
  ],
  "notes": [
    "Repo rules apply only when a Claude Code session starts at the repository root."
  ]
}
```

- [ ] **Step 5: Commit**

```bash
git add internal/replay/render.go internal/replay/render_test.go internal/replay/testdata/
git commit -m "feat(replay): render replay report as text and json"
```

---

## Task 3: Store migration 00003 and replay/export records

**Files:**
- Create: `internal/store/migrations/state/00003_replays_and_exports.sql`
- Create: `internal/store/exports.go`
- Test: `internal/store/exports_test.go`

**Interfaces:**
- Consumes:
  - `store.Open`, `(*Store).Close`, `store.ErrNotFound`, `store.ErrBusy`, the `state *sql.DB` field and `mapErr` (Plan 1)
  - `(*Store).SaveSuggestionSet` (Plan 2)
  - `rules.Layers` (Plan 2)
- Produces:
  - `type ExportRecord struct{ SetID int64; CreatedAt time.Time; Exported rules.Layers; ContentSHA string }`
  - `func (s *Store) SaveReplay(ctx context.Context, setID int64, passed bool, report []byte) error`
  - `func (s *Store) LatestReplay(ctx context.Context, setID int64) (passed bool, err error)`, returning `ErrNotFound` when the set was never replayed
  - `func (s *Store) SaveExport(ctx context.Context, rec ExportRecord) error`
  - `func (s *Store) LatestExport(ctx context.Context) (ExportRecord, error)`, returning `ErrNotFound` before the first export

`Exported` is stored as the JSON encoding of `rules.Layers`. `CreatedAt` is stored as RFC 3339 UTC with nanoseconds. `Open` enables `foreign_keys` (contract), so a replay or export of an unknown set is rejected.

- [ ] **Step 1: Check the Plan 1/2 store internals this task relies on**

Run: `grep -n "CREATE TABLE" internal/store/migrations/state/*.sql && grep -n "state  *\*sql.DB\|func mapErr" internal/store/*.go`
Expected:
- `00002_suggestion_sets.sql` has `CREATE TABLE suggestion_sets` with an `id INTEGER PRIMARY KEY AUTOINCREMENT` column, declared `STRICT`. The new tables follow the same style: `STRICT`, JSON as `TEXT`, booleans as `INTEGER` 0/1.
- `Store` has a field named `state` of type `*sql.DB`, and `store.go` has `func mapErr(err error) error`, which turns SQLite lock contention into `ErrBusy`. Every query below wraps its database error through `mapErr`, as Plan 1's secrets methods do.

If either name differs, use the real name in the SQL and Go below. That is a mechanical rename, not a design change. If there is no `suggestion_sets.id` at all, stop and ask.

- [ ] **Step 2: Write the failing test**

`internal/store/exports_test.go`:

```go
package store_test

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/PramodTKodag/dwarpal/internal/learn"
	"github.com/PramodTKodag/dwarpal/internal/rules"
	"github.com/PramodTKodag/dwarpal/internal/store"
)

func openReplayExportStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(t.Context(), filepath.Join(t.TempDir(), "data"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() {
		if err := st.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	})
	return st
}

func TestReplayRecords(t *testing.T) {
	ctx := t.Context()
	st := openReplayExportStore(t)

	setID, err := st.SaveSuggestionSet(ctx, learn.SuggestionSet{CreatedAt: time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)})
	if err != nil {
		t.Fatalf("SaveSuggestionSet: %v", err)
	}
	if _, err := st.LatestReplay(ctx, setID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("LatestReplay before any replay: err = %v, want ErrNotFound", err)
	}
	if err := st.SaveReplay(ctx, setID, false, []byte(`{"passed":false}`)); err != nil {
		t.Fatalf("SaveReplay: %v", err)
	}
	if passed, err := st.LatestReplay(ctx, setID); err != nil || passed {
		t.Fatalf("LatestReplay = %v, %v; want false, nil", passed, err)
	}
	if err := st.SaveReplay(ctx, setID, true, []byte(`{"passed":true}`)); err != nil {
		t.Fatalf("SaveReplay: %v", err)
	}
	if passed, err := st.LatestReplay(ctx, setID); err != nil || !passed {
		t.Fatalf("LatestReplay = %v, %v; want true, nil", passed, err)
	}

	otherID, err := st.SaveSuggestionSet(ctx, learn.SuggestionSet{CreatedAt: time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.LatestReplay(ctx, otherID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("a replay of one set leaked into another: err = %v", err)
	}
}

func TestSaveReplayRejectsUnknownSet(t *testing.T) {
	st := openReplayExportStore(t)
	if err := st.SaveReplay(t.Context(), 9999, true, []byte(`{}`)); err == nil {
		t.Fatal("SaveReplay accepted a suggestion set that does not exist")
	}
}

func TestExportRecords(t *testing.T) {
	ctx := t.Context()
	st := openReplayExportStore(t)
	if _, err := st.LatestExport(ctx); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("LatestExport before any export: err = %v, want ErrNotFound", err)
	}
	setID, err := st.SaveSuggestionSet(ctx, learn.SuggestionSet{CreatedAt: time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)})
	if err != nil {
		t.Fatal(err)
	}

	var exported rules.Layers
	exported = exported.Add(rules.ScopedRule{
		Scope:    rules.Scope{Kind: rules.ScopeCompany},
		Behavior: rules.Allow,
		Rule:     rules.Rule{Tool: "Bash", Specifier: "git status *"},
	})
	exported = exported.Add(rules.ScopedRule{
		Scope:    rules.Scope{Kind: rules.ScopeRepo, Repo: "github.com/acme/frontend"},
		Behavior: rules.Allow,
		Rule:     rules.Rule{Tool: "Bash", Specifier: "npm test *"},
	})
	first := store.ExportRecord{
		SetID:      setID,
		CreatedAt:  time.Date(2026, 12, 8, 13, 0, 0, 123456789, time.FixedZone("IST", 5*3600+1800)),
		Exported:   exported,
		ContentSHA: strings.Repeat("ab", 32),
	}
	second := first
	second.CreatedAt = first.CreatedAt.Add(time.Hour)
	second.ContentSHA = strings.Repeat("cd", 32)
	for _, rec := range []store.ExportRecord{first, second} {
		if err := st.SaveExport(ctx, rec); err != nil {
			t.Fatalf("SaveExport: %v", err)
		}
	}

	got, err := st.LatestExport(ctx)
	if err != nil {
		t.Fatalf("LatestExport: %v", err)
	}
	want := second
	want.CreatedAt = second.CreatedAt.UTC()
	if diff := cmp.Diff(want, got, cmpopts.EquateEmpty()); diff != "" {
		t.Errorf("LatestExport (-want +got):\n%s", diff)
	}
}
```

- [ ] **Step 3: Run the test and watch it fail**

Run: `CGO_ENABLED=0 go test ./internal/store/ -run 'TestReplayRecords|TestSaveReplayRejectsUnknownSet|TestExportRecords'`
Expected: FAIL to build: `st.LatestReplay undefined`, `undefined: store.ExportRecord`.

- [ ] **Step 4: Write the migration**

`internal/store/migrations/state/00003_replays_and_exports.sql`:

```sql
-- +goose Up
CREATE TABLE replays (
    id     INTEGER PRIMARY KEY AUTOINCREMENT,
    set_id INTEGER NOT NULL REFERENCES suggestion_sets (id),
    passed INTEGER NOT NULL CHECK (passed IN (0, 1)),
    report TEXT    NOT NULL
) STRICT;
CREATE INDEX replays_by_set ON replays (set_id, id);

CREATE TABLE exports (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    set_id      INTEGER NOT NULL REFERENCES suggestion_sets (id),
    created_at  TEXT    NOT NULL,
    exported    TEXT    NOT NULL,
    content_sha TEXT    NOT NULL CHECK (length(content_sha) = 64)
) STRICT;

-- +goose Down
DROP TABLE exports;
DROP INDEX replays_by_set;
DROP TABLE replays;
```

- [ ] **Step 5: Write the store methods**

`internal/store/exports.go`:

```go
package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/PramodTKodag/dwarpal/internal/rules"
)

// ExportRecord is one export as recorded in state.db.
type ExportRecord struct {
	SetID      int64
	CreatedAt  time.Time
	Exported   rules.Layers // exactly the Dwarpal-added rules written by this export
	ContentSHA string       // sha256 hex over all written files, path-sorted
}

// SaveReplay records one replay of a suggestion set. report is the replay JSON.
func (s *Store) SaveReplay(ctx context.Context, setID int64, passed bool, report []byte) error {
	_, err := s.state.ExecContext(ctx,
		`INSERT INTO replays (set_id, passed, report) VALUES (?, ?, ?)`,
		setID, boolToInt(passed), string(report))
	if err != nil {
		return fmt.Errorf("save replay: %w", mapErr(err))
	}
	return nil
}

// LatestReplay reports whether the most recent replay of setID passed. ErrNotFound if never replayed.
func (s *Store) LatestReplay(ctx context.Context, setID int64) (passed bool, err error) {
	var flag int64
	err = s.state.QueryRowContext(ctx,
		`SELECT passed FROM replays WHERE set_id = ? ORDER BY id DESC LIMIT 1`, setID).Scan(&flag)
	if errors.Is(err, sql.ErrNoRows) {
		return false, fmt.Errorf("latest replay: %w", ErrNotFound)
	}
	if err != nil {
		return false, fmt.Errorf("latest replay: %w", mapErr(err))
	}
	return flag == 1, nil
}

// boolToInt stores a bool in a STRICT INTEGER column.
func boolToInt(b bool) int64 {
	if b {
		return 1
	}
	return 0
}

// SaveExport records one export: the rules Dwarpal added and the hash of the written files.
func (s *Store) SaveExport(ctx context.Context, rec ExportRecord) error {
	exported, err := json.Marshal(rec.Exported)
	if err != nil {
		return fmt.Errorf("save export: encode rules: %w", err)
	}
	_, err = s.state.ExecContext(ctx,
		`INSERT INTO exports (set_id, created_at, exported, content_sha) VALUES (?, ?, ?, ?)`,
		rec.SetID, rec.CreatedAt.UTC().Format(time.RFC3339Nano), string(exported), rec.ContentSHA)
	if err != nil {
		return fmt.Errorf("save export: %w", mapErr(err))
	}
	return nil
}

// LatestExport returns the most recent export. ErrNotFound if nothing was exported yet.
func (s *Store) LatestExport(ctx context.Context) (ExportRecord, error) {
	var (
		rec       ExportRecord
		createdAt string
		exported  string
	)
	err := s.state.QueryRowContext(ctx,
		`SELECT set_id, created_at, exported, content_sha FROM exports ORDER BY id DESC LIMIT 1`).
		Scan(&rec.SetID, &createdAt, &exported, &rec.ContentSHA)
	if errors.Is(err, sql.ErrNoRows) {
		return ExportRecord{}, fmt.Errorf("latest export: %w", ErrNotFound)
	}
	if err != nil {
		return ExportRecord{}, fmt.Errorf("latest export: %w", mapErr(err))
	}
	if rec.CreatedAt, err = time.Parse(time.RFC3339Nano, createdAt); err != nil {
		return ExportRecord{}, fmt.Errorf("latest export: created_at: %w", err)
	}
	if err := json.Unmarshal([]byte(exported), &rec.Exported); err != nil {
		return ExportRecord{}, fmt.Errorf("latest export: decode rules: %w", err)
	}
	return rec, nil
}
```

- [ ] **Step 6: Run the tests and watch them pass**

Run: `CGO_ENABLED=0 go test ./internal/store/`
Expected: `ok`. That covers the new tests plus Plan 1's migration up/down test, if it exists.

- [ ] **Step 7: Commit**

```bash
git add internal/store/migrations/state/00003_replays_and_exports.sql internal/store/exports.go internal/store/exports_test.go
git commit -m "feat(store): record replays and exports in state.db"
```

---

## Task 4: `jobs.Replay`

**Files:**
- Create: `internal/jobs/replay.go`
- Create: `internal/jobs/replay_export_helpers_test.go`
- Test: `internal/jobs/replay_test.go`

**Interfaces:**
- Consumes:
  - `jobs.Options`, `jobs.LoadExisting`, `jobs.WithLock`, `jobs.ErrLocked` (Plan 2)
  - Plan 2 test helpers `writeFile` and `checkout` (`internal/jobs/repos_test.go`)
  - `store.Store`: `LatestSuggestionSet`, `CallsSince`, `UpsertCalls`, `SaveSuggestionSet` (Plans 1–2), plus `SaveReplay` and `LatestReplay` (Task 3)
  - `learn.SuggestionSet.Apply` (Plan 2)
  - `replay.Run`, `replay.RenderJSON` (Tasks 1–2)
  - `config.Config.DataDir`, `config.Config.Learn.WindowDays` (Plan 1)
- Produces:
  - `func Replay(ctx context.Context, st *store.Store, cfg config.Config, opts Options) (replay.Report, error)`
  - `var ErrNoSuggestionSet = errors.New("no suggestion set yet; run dwarpal suggest first")`
  - `func latestSuggestionSet(ctx, st) (learn.SuggestionSet, int64, error)`, unexported and reused by Export

Replay holds the job lock for the whole run, like `Suggest`. It requires a non-zero `opts.Now` and evaluates the window `[opts.Now - window_days, …)`:
- current = `LoadExisting(opts)`.
- proposed = `set.Apply(current)`.

It saves the JSON report against the set ID whether or not it passed, and returns the report. The caller (cmd) decides the exit code.

- [ ] **Step 1: Write the shared test helpers**

These reuse Plan 2's `writeFile` and `checkout` from `internal/jobs/repos_test.go`; don't redeclare them.

`internal/jobs/replay_export_helpers_test.go`:

```go
package jobs

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/PramodTKodag/dwarpal/internal/config"
	"github.com/PramodTKodag/dwarpal/internal/learn"
	"github.com/PramodTKodag/dwarpal/internal/rules"
	"github.com/PramodTKodag/dwarpal/internal/store"
	"github.com/PramodTKodag/dwarpal/internal/toolcall"
)

const (
	frontendRepo = "github.com/acme/frontend"
	backendRepo  = "github.com/acme/backend"
)

// jobNow is the fixed "now" for replay and export tests.
var jobNow = time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)

// jobFixture opens a store in a fresh data dir and returns a config pointing at it.
func jobFixture(t *testing.T) (*store.Store, config.Config) {
	t.Helper()
	dataDir := filepath.Join(t.TempDir(), "data")
	st, err := store.Open(t.Context(), dataDir)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() {
		if err := st.Close(); err != nil {
			t.Errorf("store.Close: %v", err)
		}
	})
	cfg := config.Config{
		PublicURL: "https://dwarpal.example.test",
		DataDir:   dataDir,
		Learn:     config.Learn{WindowDays: 30, MinDevelopers: 2, MinCalls: 4, MinFilesForDirGlob: 5, CompanyFloorMinRepos: 3},
	}
	return st, cfg
}

func repoAllow(repo, spec string) rules.ScopedRule {
	return rules.ScopedRule{
		Scope:    rules.Scope{Kind: rules.ScopeRepo, Repo: repo},
		Behavior: rules.Allow,
		Rule:     rules.Rule{Tool: "Bash", Specifier: spec},
	}
}

func companyAllow(spec string) rules.ScopedRule {
	return rules.ScopedRule{
		Scope:    rules.Scope{Kind: rules.ScopeCompany},
		Behavior: rules.Allow,
		Rule:     rules.Rule{Tool: "Bash", Specifier: spec},
	}
}

func suggestion(id string, r rules.ScopedRule) learn.Suggestion {
	return learn.Suggestion{ID: id, Rule: r, Evidence: learn.Evidence{Calls: 12, Developers: 3, Repos: 1, PopupsRemoved: 12}}
}

// saveSet stores a suggestion set created at jobNow and returns its ID.
func saveSet(t *testing.T, st *store.Store, suggestions ...learn.Suggestion) int64 {
	t.Helper()
	id, err := st.SaveSuggestionSet(t.Context(), learn.SuggestionSet{CreatedAt: jobNow, Suggestions: suggestions})
	if err != nil {
		t.Fatalf("SaveSuggestionSet: %v", err)
	}
	return id
}

func bashCallAt(id, user, repo, command string, d toolcall.Decision, src toolcall.DecisionSource) toolcall.Call {
	return toolcall.Call{
		ToolUseID:      id,
		OccurredAt:     jobNow.Add(-time.Hour),
		UserKey:        user,
		SessionID:      "s-" + user,
		Repo:           repo,
		ToolName:       "Bash",
		Command:        command,
		Decision:       d,
		DecisionSource: src,
	}
}

func approvedBash(id, user, repo, command string) toolcall.Call {
	return bashCallAt(id, user, repo, command, toolcall.DecisionAccept, toolcall.SourceUserTemporary)
}

func rejectedBash(id, user, repo, command string) toolcall.Call {
	return bashCallAt(id, user, repo, command, toolcall.DecisionReject, toolcall.SourceUserReject)
}

func upsert(t *testing.T, st *store.Store, calls ...toolcall.Call) {
	t.Helper()
	if err := st.UpsertCalls(t.Context(), calls); err != nil {
		t.Fatalf("UpsertCalls: %v", err)
	}
}
```

- [ ] **Step 2: Write the failing test**

`internal/jobs/replay_test.go`:

```go
package jobs

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/gofrs/flock"
)

func TestReplayRecordsPassAgainstLatestSet(t *testing.T) {
	ctx := t.Context()
	st, cfg := jobFixture(t)
	setID := saveSet(t, st, suggestion("f1", repoAllow(frontendRepo, "npm test *")))
	upsert(t, st,
		approvedBash("toolu_1", "u1", frontendRepo, "npm test --ci"),
		approvedBash("toolu_2", "u2", frontendRepo, "npm test --ci"),
	)

	rep, err := Replay(ctx, st, cfg, Options{Now: jobNow})
	if err != nil {
		t.Fatalf("Replay: %v", err)
	}
	if rep.TotalCalls != 2 || rep.PopupsRemoved != 2 || !rep.Passed() {
		t.Errorf("report = %+v, want 2 calls, 2 pop-ups removed, passed", rep)
	}
	passed, err := st.LatestReplay(ctx, setID)
	if err != nil || !passed {
		t.Errorf("LatestReplay = %v, %v; want true, nil", passed, err)
	}
}

func TestReplayRecordsFailure(t *testing.T) {
	ctx := t.Context()
	st, cfg := jobFixture(t)
	setID := saveSet(t, st, suggestion("f1", repoAllow(frontendRepo, "npm test *")))
	upsert(t, st, rejectedBash("toolu_1", "u1", frontendRepo, "npm test --watch"))

	rep, err := Replay(ctx, st, cfg, Options{Now: jobNow})
	if err != nil {
		t.Fatalf("Replay: %v", err)
	}
	if rep.Passed() || len(rep.OverBroad) != 1 {
		t.Errorf("report = %+v, want one over-broad item", rep)
	}
	passed, err := st.LatestReplay(ctx, setID)
	if err != nil || passed {
		t.Errorf("LatestReplay = %v, %v; want false, nil", passed, err)
	}
}

func TestReplayIgnoresCallsOutsideWindow(t *testing.T) {
	st, cfg := jobFixture(t)
	saveSet(t, st, suggestion("f1", repoAllow(frontendRepo, "npm test *")))
	old := rejectedBash("toolu_old", "u1", frontendRepo, "npm test --watch")
	old.OccurredAt = jobNow.AddDate(0, 0, -31)
	upsert(t, st, old)

	rep, err := Replay(t.Context(), st, cfg, Options{Now: jobNow})
	if err != nil {
		t.Fatal(err)
	}
	if rep.TotalCalls != 0 || !rep.Passed() {
		t.Errorf("report = %+v, want the 31-day-old call outside a 30-day window", rep)
	}
}

func TestReplayWithoutSuggestionSet(t *testing.T) {
	st, cfg := jobFixture(t)
	if _, err := Replay(t.Context(), st, cfg, Options{Now: jobNow}); !errors.Is(err, ErrNoSuggestionSet) {
		t.Fatalf("err = %v, want ErrNoSuggestionSet", err)
	}
}

func TestReplayRequiresNow(t *testing.T) {
	st, cfg := jobFixture(t)
	saveSet(t, st)
	if _, err := Replay(t.Context(), st, cfg, Options{}); err == nil {
		t.Fatal("Replay accepted a zero Now")
	}
}

func TestReplayHoldsJobLock(t *testing.T) {
	st, cfg := jobFixture(t)
	saveSet(t, st)
	held := flock.New(filepath.Join(cfg.DataDir, "jobs.lock"))
	if ok, err := held.TryLock(); !ok || err != nil {
		t.Fatalf("TryLock = %v, %v", ok, err)
	}
	defer func() { _ = held.Unlock() }()
	if _, err := Replay(t.Context(), st, cfg, Options{Now: jobNow}); !errors.Is(err, ErrLocked) {
		t.Fatalf("Replay while locked: err = %v, want ErrLocked", err)
	}
}
```

- [ ] **Step 3: Run the test and watch it fail**

Run: `CGO_ENABLED=0 go test ./internal/jobs/ -run TestReplay`
Expected: FAIL to build: `undefined: Replay`, `undefined: ErrNoSuggestionSet`.

- [ ] **Step 4: Write the implementation**

`internal/jobs/replay.go`:

```go
package jobs

import (
	"context"
	"errors"
	"fmt"

	"github.com/PramodTKodag/dwarpal/internal/config"
	"github.com/PramodTKodag/dwarpal/internal/learn"
	"github.com/PramodTKodag/dwarpal/internal/replay"
	"github.com/PramodTKodag/dwarpal/internal/store"
)

// ErrNoSuggestionSet means suggest has never run against this data directory.
var ErrNoSuggestionSet = errors.New("no suggestion set yet; run dwarpal suggest first")

// Replay tests the latest suggestion set against the call window and records the result
// against that set, so export can check it. It holds the job lock for the whole run.
func Replay(ctx context.Context, st *store.Store, cfg config.Config, opts Options) (replay.Report, error) {
	if opts.Now.IsZero() {
		return replay.Report{}, errors.New("replay: options.Now is required")
	}
	var rep replay.Report
	err := WithLock(cfg.DataDir, func() error {
		var err error
		rep, err = replayLatest(ctx, st, cfg, opts)
		return err
	})
	if err != nil {
		return replay.Report{}, fmt.Errorf("replay: %w", err)
	}
	return rep, nil
}

func replayLatest(ctx context.Context, st *store.Store, cfg config.Config, opts Options) (replay.Report, error) {
	set, setID, err := latestSuggestionSet(ctx, st)
	if err != nil {
		return replay.Report{}, err
	}
	existing, _, err := LoadExisting(ctx, opts)
	if err != nil {
		return replay.Report{}, err
	}
	since := opts.Now.AddDate(0, 0, -cfg.Learn.WindowDays)
	rep, err := replay.Run(st.CallsSince(ctx, since), existing, set.Apply(existing))
	if err != nil {
		return replay.Report{}, err
	}
	report, err := replay.RenderJSON(rep)
	if err != nil {
		return replay.Report{}, err
	}
	if err := st.SaveReplay(ctx, setID, rep.Passed(), report); err != nil {
		return replay.Report{}, err
	}
	return rep, nil
}

func latestSuggestionSet(ctx context.Context, st *store.Store) (learn.SuggestionSet, int64, error) {
	set, setID, err := st.LatestSuggestionSet(ctx)
	if errors.Is(err, store.ErrNotFound) {
		return learn.SuggestionSet{}, 0, ErrNoSuggestionSet
	}
	if err != nil {
		return learn.SuggestionSet{}, 0, err
	}
	return set, setID, nil
}
```

- [ ] **Step 5: Run the tests and watch them pass**

Run: `CGO_ENABLED=0 go test ./internal/jobs/`
Expected: `ok`, including Plan 2's jobs tests.

- [ ] **Step 6: Commit**

```bash
git add internal/jobs/replay.go internal/jobs/replay_test.go internal/jobs/replay_export_helpers_test.go
git commit -m "feat(jobs): replay the latest suggestion set and record the result"
```

---

## Task 5: `replay` command with exit code 2

**Files:**
- Create: `cmd/dwarpal/replay.go`
- Modify: `cmd/dwarpal/root.go` (register the command), `cmd/dwarpal/main.go` (exit code 2 in `code`)
- Test: `cmd/dwarpal/replay_test.go`

**Interfaces:**
- Consumes:
  - `run`, `code`, `globals`, `(*globals).loadConfig`, `(*globals).logger` and the `runCLI` test helper (Plan 1)
  - `store.Open`; `jobs.Replay` (Task 4); `replay.RenderText`, `replay.RenderJSON` (Task 2)
- Produces:
  - `func newReplayCmd(g *globals) *cobra.Command`
  - `dwarpal replay [--repos DIR] [--company-file FILE] [--format text|json]`. It prints the report to stdout and returns `errReplayFailed` when not passed; `code` maps that to 2.
  - `var errReplayFailed`

The command follows Plan 1's `token` pattern: `g.loadConfig()`, open the store, call the job (which takes the lock), close the store. It logs one summary line through `g.logger(false)`.

- [ ] **Step 1: Find the root wiring**

Run: `grep -n "func code\|root.AddCommand\|func runCLI" cmd/dwarpal/*.go`
Expected: `func code(err error) int` in `main.go`, one `root.AddCommand(...)` call in `root.go` (with `newSuggestCmd` from Plan 2 in it), and `func runCLI(t *testing.T, env map[string]string, args ...string) result` in a test file.

- [ ] **Step 2: Write the failing test**

`cmd/dwarpal/replay_test.go`:

```go
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/PramodTKodag/dwarpal/internal/learn"
	"github.com/PramodTKodag/dwarpal/internal/rules"
	"github.com/PramodTKodag/dwarpal/internal/store"
	"github.com/PramodTKodag/dwarpal/internal/toolcall"
)

// writeJobConfig writes a loopback-only config whose data_dir does not exist yet.
func writeJobConfig(t *testing.T) (configPath, dataDir string) {
	t.Helper()
	dir := t.TempDir()
	dataDir = filepath.Join(dir, "data")
	configPath = filepath.Join(dir, "dwarpal.yaml")
	cfg := fmt.Sprintf(`listen: 127.0.0.1:4318
public_url: https://dwarpal.example.test
data_dir: %q
learn:
  window_days: 30
  min_developers: 2
  min_calls: 4
  company_floor_min_repos: 3
`, dataDir)
	if err := os.WriteFile(configPath, []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	return configPath, dataDir
}

// seedReplayState stores one suggestion (frontend may run npm test) and the given calls.
func seedReplayState(t *testing.T, dataDir string, calls ...toolcall.Call) {
	t.Helper()
	ctx := context.Background()
	st, err := store.Open(ctx, dataDir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := st.Close(); err != nil {
			t.Error(err)
		}
	}()
	_, err = st.SaveSuggestionSet(ctx, learn.SuggestionSet{
		CreatedAt: time.Now().UTC(),
		Suggestions: []learn.Suggestion{{
			ID: "f1",
			Rule: rules.ScopedRule{
				Scope:    rules.Scope{Kind: rules.ScopeRepo, Repo: "github.com/acme/frontend"},
				Behavior: rules.Allow,
				Rule:     rules.Rule{Tool: "Bash", Specifier: "npm test *"},
			},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.UpsertCalls(ctx, calls); err != nil {
		t.Fatal(err)
	}
}

func frontendBash(id, command string, d toolcall.Decision, src toolcall.DecisionSource) toolcall.Call {
	return toolcall.Call{
		ToolUseID:      id,
		OccurredAt:     time.Now().UTC().Add(-time.Hour),
		UserKey:        "u-" + id,
		Repo:           "github.com/acme/frontend",
		ToolName:       "Bash",
		Command:        command,
		Decision:       d,
		DecisionSource: src,
	}
}

func TestReplayCommandPasses(t *testing.T) {
	cfg, dataDir := writeJobConfig(t)
	seedReplayState(t, dataDir,
		frontendBash("toolu_1", "npm test --ci", toolcall.DecisionAccept, toolcall.SourceUserTemporary),
		frontendBash("toolu_2", "npm test --ci", toolcall.DecisionAccept, toolcall.SourceUserTemporary),
	)
	r := runCLI(t, nil, "--config", cfg, "replay")
	if r.err != nil {
		t.Fatalf("replay: %v\n%s", r.err, r.stderr)
	}
	for _, want := range []string{"Pop-ups removed: 2\n", "Result: PASSED\n"} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("output lacks %q:\n%s", want, r.stdout)
		}
	}
	if !strings.Contains(r.stderr, "replay finished") {
		t.Errorf("no summary log line on stderr:\n%s", r.stderr)
	}
}

func TestReplayCommandReadsConfigFromEnv(t *testing.T) {
	cfg, dataDir := writeJobConfig(t)
	seedReplayState(t, dataDir)
	if r := runCLI(t, map[string]string{"DWARPAL_CONFIG": cfg}, "replay"); r.err != nil {
		t.Fatalf("replay with DWARPAL_CONFIG: %v\n%s", r.err, r.stderr)
	}
}

func TestReplayCommandOverBroadExitsTwo(t *testing.T) {
	cfg, dataDir := writeJobConfig(t)
	seedReplayState(t, dataDir,
		frontendBash("toolu_1", "npm test --watch", toolcall.DecisionReject, toolcall.SourceUserReject),
	)
	r := runCLI(t, nil, "--config", cfg, "replay")
	if !errors.Is(r.err, errReplayFailed) {
		t.Fatalf("err = %v, want errReplayFailed", r.err)
	}
	if got := code(r.err); got != 2 {
		t.Errorf("code(err) = %d, want 2", got)
	}
	if !strings.Contains(r.stdout, "Result: FAILED") {
		t.Errorf("report not printed before failing:\n%s", r.stdout)
	}
}

func TestReplayCommandJSON(t *testing.T) {
	cfg, dataDir := writeJobConfig(t)
	seedReplayState(t, dataDir)
	r := runCLI(t, nil, "--config", cfg, "replay", "--format", "json")
	if r.err != nil {
		t.Fatalf("replay --format json: %v", r.err)
	}
	var decoded struct {
		Passed bool `json:"passed"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &decoded); err != nil || !decoded.Passed {
		t.Errorf("json output = %q (err %v), want passed:true", r.stdout, err)
	}
}

func TestReplayCommandRejectsUnknownFormat(t *testing.T) {
	cfg, dataDir := writeJobConfig(t)
	seedReplayState(t, dataDir)
	r := runCLI(t, nil, "--config", cfg, "replay", "--format", "xml")
	if r.err == nil || code(r.err) != 1 {
		t.Fatalf("err = %v (code %d), want an error with exit code 1", r.err, code(r.err))
	}
}
```

- [ ] **Step 3: Run the test and watch it fail**

Run: `CGO_ENABLED=0 go test ./cmd/dwarpal/ -run TestReplayCommand`
Expected: FAIL to build: `undefined: errReplayFailed`. Once that's defined, failures come from `unknown command "replay"`.

- [ ] **Step 4: Write the command**

`cmd/dwarpal/replay.go`:

```go
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/spf13/cobra"

	"github.com/PramodTKodag/dwarpal/internal/config"
	"github.com/PramodTKodag/dwarpal/internal/jobs"
	"github.com/PramodTKodag/dwarpal/internal/replay"
	"github.com/PramodTKodag/dwarpal/internal/store"
)

// errReplayFailed means replay ran and found over-broad rules. code maps it to exit 2.
var errReplayFailed = errors.New("replay found over-broad rules")

func newReplayCmd(g *globals) *cobra.Command {
	var (
		opts   jobs.Options
		format string
	)
	cmd := &cobra.Command{
		Use:   "replay",
		Short: "Test the latest suggestions against recorded history",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if format != "text" && format != "json" {
				return fmt.Errorf("replay: --format must be text or json, got %q", format)
			}
			logger, err := g.logger(false)
			if err != nil {
				return err
			}
			cfg, err := g.loadConfig()
			if err != nil {
				return err
			}
			opts.Now = time.Now().UTC()
			return g.runReplay(cmd.Context(), cfg, opts, format, logger)
		},
	}
	cmd.Flags().StringVar(&opts.ReposDir, "repos", "", "directory of repo checkouts; their .claude/settings.json rules count as existing")
	cmd.Flags().StringVar(&opts.CompanyFile, "company-file", "", "current managed-settings.json; its rules count as existing")
	cmd.Flags().StringVar(&format, "format", "text", "output format: text or json")
	return cmd
}

// runReplay opens the store, runs the replay job and prints the report to stdout.
func (g *globals) runReplay(ctx context.Context, cfg config.Config, opts jobs.Options, format string, logger *slog.Logger) (err error) {
	st, err := store.Open(ctx, cfg.DataDir)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, st.Close()) }()

	rep, err := jobs.Replay(ctx, st, cfg, opts)
	if err != nil {
		return err
	}
	logger.Info("replay finished",
		slog.Int("calls", rep.TotalCalls),
		slog.Int("popups_removed", rep.PopupsRemoved),
		slog.Int("over_broad", len(rep.OverBroad)),
		slog.Bool("passed", rep.Passed()))
	out := replay.RenderText(rep)
	if format == "json" {
		if out, err = replay.RenderJSON(rep); err != nil {
			return err
		}
	}
	if _, err := g.stdout.Write(out); err != nil {
		return fmt.Errorf("replay: write report: %w", err)
	}
	if !rep.Passed() {
		return fmt.Errorf("%w: %d calls a human rejected would be allowed", errReplayFailed, len(rep.OverBroad))
	}
	return nil
}
```

- [ ] **Step 5: Register the command and map the exit code**

1. In `cmd/dwarpal/root.go`, add `newReplayCmd(g)` to the existing `root.AddCommand(...)` call, right after `newSuggestCmd(...)`.

2. In `cmd/dwarpal/main.go`, change `code` to:

   ```go
   // code maps a run error to the process exit code.
   func code(err error) int {
   	switch {
   	case err == nil:
   		return 0
   	case errors.Is(err, errReplayFailed):
   		return 2
   	default:
   		return 1
   	}
   }
   ```

   Add `"errors"` to `main.go`'s imports if it isn't there. Task 12 adds `jobs.ErrReplayNotPassed` to the exit-2 case; it doesn't exist until Task 10.

- [ ] **Step 6: Run the tests and watch them pass**

Run: `CGO_ENABLED=0 go test ./cmd/dwarpal/ ./internal/jobs/`
Expected: `ok` for both, including Plan 1/2 cmd tests.

- [ ] **Step 7: Commit**

```bash
git add cmd/dwarpal/
git commit -m "feat(cli): add replay command with exit code 2 on over-broad rules"
```

---

## Task 6: Order-preserving JSON and `export.MergeSettings`

**Files:**
- Create: `internal/export/jsonobject.go`
- Create: `internal/export/merge.go`
- Test: `internal/export/merge_test.go`

**Interfaces:**
- Consumes: `rules.Set`, `rules.Rule.String()` (Plan 2).
- Produces:
  - `func MergeSettings(existing []byte, add rules.Set) ([]byte, error)`
  - `var ErrInvalidSettings`
  - Unexported helpers used by Tasks 7–8: `object`, `parseObject`, `encode`, `childObject`, `mergePermissions`

Merge rules (design.md section 6):
- Only `permissions.allow`, `permissions.ask` and `permissions.deny` change. Every other key keeps its position and value, numbers keep their text (`30.0` stays `30.0`), and `<` stays unescaped.
- Existing rules are never removed. Each list is sorted bytewise and de-duplicated.
- A missing `permissions` key is appended last, and only if there is something to add.
- Output uses a 2-space indent and a trailing newline, and is byte-identical when re-run on its own output.
- `nil`, empty or whitespace-only input counts as a new file.
- Comments, trailing commas, duplicate keys, trailing data, a non-object top level, wrongly typed `permissions` or lists, or nesting deeper than 64 levels return `ErrInvalidSettings`. The file is never overwritten.

The decoder replaces invalid UTF-8 with U+FFFD on re-read, so the merge does the same to new rule text. Fuzzing found that without it a re-run is not byte-identical.

- [ ] **Step 1: Write the failing test**

`internal/export/merge_test.go`:

```go
package export

import (
	"bytes"
	"encoding/json"
	"errors"
	"slices"
	"testing"

	"github.com/PramodTKodag/dwarpal/internal/rules"
)

func bash(spec string) rules.Rule { return rules.Rule{Tool: "Bash", Specifier: spec} }

func TestMergeSettings(t *testing.T) {
	tests := []struct {
		name     string
		existing string
		add      rules.Set
		want     string
	}{
		{
			name: "new file",
			add:  rules.Set{Allow: []rules.Rule{bash("npm test *"), bash("go test *")}},
			want: "{\n  \"permissions\": {\n    \"allow\": [\n      \"Bash(go test *)\",\n      \"Bash(npm test *)\"\n    ]\n  }\n}\n",
		},
		{
			name: "nothing to add keeps file without permissions",
			want: "{}\n",
		},
		{
			name:     "preserves other keys, their order and number text",
			existing: `{"model":"sonnet","cleanupPeriodDays":30.0,"env":{"A":"x<y"},"permissions":{"deny":["Read(./.env)"]},"hooks":{}}`,
			add:      rules.Set{Allow: []rules.Rule{bash("npm test *")}},
			want: "{\n  \"model\": \"sonnet\",\n  \"cleanupPeriodDays\": 30.0,\n  \"env\": {\n    \"A\": \"x<y\"\n  },\n" +
				"  \"permissions\": {\n    \"deny\": [\n      \"Read(./.env)\"\n    ],\n    \"allow\": [\n      \"Bash(npm test *)\"\n    ]\n  },\n" +
				"  \"hooks\": {}\n}\n",
		},
		{
			name:     "missing permissions key is appended last",
			existing: `{"model":"sonnet"}`,
			add:      rules.Set{Ask: []rules.Rule{bash("git push *")}},
			want:     "{\n  \"model\": \"sonnet\",\n  \"permissions\": {\n    \"ask\": [\n      \"Bash(git push *)\"\n    ]\n  }\n}\n",
		},
		{
			name:     "never removes existing rules, sorts and dedups",
			existing: `{"permissions":{"allow":["Bash(make build *)","Bash(npm test *)","Bash(make build *)"]}}`,
			add:      rules.Set{Allow: []rules.Rule{bash("npm test *"), bash("go vet *")}},
			want: "{\n  \"permissions\": {\n    \"allow\": [\n      \"Bash(go vet *)\",\n      \"Bash(make build *)\",\n" +
				"      \"Bash(npm test *)\"\n    ]\n  }\n}\n",
		},
		{
			name:     "keeps non-rule permission keys",
			existing: `{"permissions":{"defaultMode":"acceptEdits","additionalDirectories":["../lib"]}}`,
			add:      rules.Set{Deny: []rules.Rule{bash("rm -rf *")}},
			want: "{\n  \"permissions\": {\n    \"defaultMode\": \"acceptEdits\",\n    \"additionalDirectories\": [\n      \"../lib\"\n    ],\n" +
				"    \"deny\": [\n      \"Bash(rm -rf *)\"\n    ]\n  }\n}\n",
		},
		{
			name:     "empty existing list stays",
			existing: `{"permissions":{"ask":[]}}`,
			want:     "{\n  \"permissions\": {\n    \"ask\": []\n  }\n}\n",
		},
		{
			name:     "whitespace-only file is a new file",
			existing: " \n",
			add:      rules.Set{Allow: []rules.Rule{bash("ls *")}},
			want:     "{\n  \"permissions\": {\n    \"allow\": [\n      \"Bash(ls *)\"\n    ]\n  }\n}\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var existing []byte
			if tt.existing != "" {
				existing = []byte(tt.existing)
			}
			got, err := MergeSettings(existing, tt.add)
			if err != nil {
				t.Fatalf("MergeSettings: %v", err)
			}
			if string(got) != tt.want {
				t.Fatalf("got:\n%s\nwant:\n%s", got, tt.want)
			}
			again, err := MergeSettings(got, tt.add)
			if err != nil {
				t.Fatalf("re-merge: %v", err)
			}
			if !bytes.Equal(again, got) {
				t.Fatalf("re-run not byte-identical:\n%s", again)
			}
		})
	}
}

func TestMergeSettingsRejectsUnmergeableFiles(t *testing.T) {
	tests := map[string]string{
		"comment":                 "// team settings\n{}",
		"trailing comma":          `{"a":1,}`,
		"top-level array":         `[]`,
		"top-level string":        `"x"`,
		"trailing data":           `{}{}`,
		"duplicate key":           `{"a":1,"a":2}`,
		"permissions not object":  `{"permissions":[]}`,
		"allow not array":         `{"permissions":{"allow":"Bash"}}`,
		"allow holds a number":    `{"permissions":{"allow":[1]}}`,
		"truncated":               `{"permissions":{"allow":["Bash(ls *)"`,
		"nested beyond max depth": string(bytes.Repeat([]byte("["), maxDepth+2)),
	}
	for name, existing := range tests {
		t.Run(name, func(t *testing.T) {
			_, err := MergeSettings([]byte(existing), rules.Set{Allow: []rules.Rule{bash("ls *")}})
			if !errors.Is(err, ErrInvalidSettings) {
				t.Fatalf("err = %v, want ErrInvalidSettings", err)
			}
		})
	}
}

func FuzzMergeSettings(f *testing.F) {
	f.Add([]byte(`{"permissions":{"allow":["Bash(ls *)"]}}`), "npm test *")
	f.Add([]byte(`{"model":"sonnet","env":{"A":"1"}}`), "go test *")
	f.Add([]byte(``), "\x89")
	f.Add([]byte(`{"a":[1,2.50,true,null,{"b":"\u00e9"}]}`), "")
	f.Fuzz(func(t *testing.T, existing []byte, spec string) {
		add := rules.Set{Allow: []rules.Rule{bash(spec)}}
		out, err := MergeSettings(existing, add)
		if err != nil {
			return // invalid input is rejected, never overwritten
		}
		if !json.Valid(out) {
			t.Fatalf("output is not valid JSON:\n%s", out)
		}
		again, err := MergeSettings(out, add)
		if err != nil {
			t.Fatalf("output does not re-merge: %v\n%s", err, out)
		}
		if !bytes.Equal(again, out) {
			t.Fatalf("re-run not byte-identical:\n%s\n---\n%s", out, again)
		}
		var before, after struct {
			Permissions struct{ Allow []string } `json:"permissions"`
		}
		if json.Unmarshal(existing, &before) != nil {
			return
		}
		if err := json.Unmarshal(out, &after); err != nil {
			t.Fatalf("output does not decode: %v", err)
		}
		for _, r := range before.Permissions.Allow {
			if !slices.Contains(after.Permissions.Allow, r) {
				t.Fatalf("existing rule %q was removed", r)
			}
		}
	})
}
```

- [ ] **Step 2: Run the test and watch it fail**

Run: `CGO_ENABLED=0 go test ./internal/export/`
Expected: FAIL to build: `undefined: MergeSettings`, `undefined: ErrInvalidSettings`, `undefined: maxDepth`. Plan 1's archtest already lists `export`.

- [ ] **Step 3: Write the JSON object helpers**

`internal/export/jsonobject.go`:

```go
package export

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/PramodTKodag/dwarpal/internal/rules"
)

// ErrInvalidSettings means an existing settings file is not a plain JSON object Dwarpal can merge
// into: comments, trailing commas, duplicate keys, a non-object top level, or wrongly typed
// permissions. Export stops instead of overwriting the file.
var ErrInvalidSettings = errors.New("invalid settings file")

// maxDepth bounds nesting so a hostile file cannot exhaust the stack.
const maxDepth = 64

// object is a JSON object that remembers key order. Values are *object, []any, string,
// json.Number, bool or nil.
type object struct {
	keys   []string
	values map[string]any
}

func newObject() *object { return &object{values: map[string]any{}} }

func (o *object) get(key string) (any, bool) {
	v, ok := o.values[key]
	return v, ok
}

// set replaces the value of an existing key in place, or appends a new key.
func (o *object) set(key string, v any) {
	if _, ok := o.values[key]; !ok {
		o.keys = append(o.keys, key)
	}
	o.values[key] = v
}

// childObject returns the object stored under key, or a new detached object when key is absent.
// The caller attaches a new object with parent.set once it has content.
func childObject(parent *object, key string) (*object, error) {
	v, ok := parent.get(key)
	if !ok {
		return newObject(), nil
	}
	child, ok := v.(*object)
	if !ok {
		return nil, fmt.Errorf("%w: %s is not an object", ErrInvalidSettings, key)
	}
	return child, nil
}

// parseObject decodes a settings file. Empty or whitespace-only input is an empty object.
func parseObject(data []byte) (*object, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return newObject(), nil
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	v, err := parseValue(dec, 0)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidSettings, err)
	}
	root, ok := v.(*object)
	if !ok {
		return nil, fmt.Errorf("%w: top level is not an object", ErrInvalidSettings)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("%w: data after the top-level object", ErrInvalidSettings)
	}
	return root, nil
}

func parseValue(dec *json.Decoder, depth int) (any, error) {
	if depth > maxDepth {
		return nil, fmt.Errorf("nested deeper than %d levels", maxDepth)
	}
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	switch t := tok.(type) {
	case json.Delim:
		switch t {
		case '{':
			return parseObjectBody(dec, depth)
		case '[':
			return parseArrayBody(dec, depth)
		default:
			return nil, fmt.Errorf("unexpected %q", t)
		}
	case string, json.Number, bool, nil:
		return t, nil
	default:
		return nil, fmt.Errorf("unexpected token %T", tok)
	}
}

func parseObjectBody(dec *json.Decoder, depth int) (*object, error) {
	obj := newObject()
	for dec.More() {
		keyTok, err := dec.Token()
		if err != nil {
			return nil, err
		}
		key, ok := keyTok.(string)
		if !ok {
			return nil, fmt.Errorf("object key is not a string")
		}
		if _, dup := obj.values[key]; dup {
			return nil, fmt.Errorf("duplicate key %q", key)
		}
		val, err := parseValue(dec, depth+1)
		if err != nil {
			return nil, err
		}
		obj.set(key, val)
	}
	if _, err := dec.Token(); err != nil { // closing '}'
		return nil, err
	}
	return obj, nil
}

func parseArrayBody(dec *json.Decoder, depth int) ([]any, error) {
	arr := []any{}
	for dec.More() {
		val, err := parseValue(dec, depth+1)
		if err != nil {
			return nil, err
		}
		arr = append(arr, val)
	}
	if _, err := dec.Token(); err != nil { // closing ']'
		return nil, err
	}
	return arr, nil
}

// encode writes root with 2-space indentation and a trailing newline.
func encode(root *object) ([]byte, error) {
	var buf bytes.Buffer
	if err := writeValue(&buf, root, 0); err != nil {
		return nil, err
	}
	buf.WriteByte('\n')
	return buf.Bytes(), nil
}

func writeValue(buf *bytes.Buffer, v any, depth int) error {
	switch t := v.(type) {
	case *object:
		return writeObject(buf, t, depth)
	case []any:
		return writeArray(buf, t, depth)
	case string:
		return writeString(buf, t)
	case json.Number:
		buf.WriteString(t.String())
	case bool:
		if t {
			buf.WriteString("true")
		} else {
			buf.WriteString("false")
		}
	case nil:
		buf.WriteString("null")
	default:
		return fmt.Errorf("encode settings: unsupported value %T", v)
	}
	return nil
}

func writeObject(buf *bytes.Buffer, o *object, depth int) error {
	if len(o.keys) == 0 {
		buf.WriteString("{}")
		return nil
	}
	buf.WriteString("{\n")
	for i, key := range o.keys {
		writeIndent(buf, depth+1)
		if err := writeString(buf, key); err != nil {
			return err
		}
		buf.WriteString(": ")
		if err := writeValue(buf, o.values[key], depth+1); err != nil {
			return err
		}
		if i < len(o.keys)-1 {
			buf.WriteByte(',')
		}
		buf.WriteByte('\n')
	}
	writeIndent(buf, depth)
	buf.WriteByte('}')
	return nil
}

func writeArray(buf *bytes.Buffer, arr []any, depth int) error {
	if len(arr) == 0 {
		buf.WriteString("[]")
		return nil
	}
	buf.WriteString("[\n")
	for i, elem := range arr {
		writeIndent(buf, depth+1)
		if err := writeValue(buf, elem, depth+1); err != nil {
			return err
		}
		if i < len(arr)-1 {
			buf.WriteByte(',')
		}
		buf.WriteByte('\n')
	}
	writeIndent(buf, depth)
	buf.WriteByte(']')
	return nil
}

func writeIndent(buf *bytes.Buffer, depth int) {
	for range depth {
		buf.WriteString("  ")
	}
}

// writeString writes s as a JSON string without HTML escaping, so "<" stays readable.
func writeString(buf *bytes.Buffer, s string) error {
	var tmp bytes.Buffer
	enc := json.NewEncoder(&tmp)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(s); err != nil {
		return fmt.Errorf("encode settings string: %w", err)
	}
	buf.Write(bytes.TrimSuffix(tmp.Bytes(), []byte("\n")))
	return nil
}

// mergePermissions adds add to permissions.allow/ask/deny of root. It creates the permissions
// object only when there is something to put in it.
func mergePermissions(root *object, add rules.Set) error {
	perms, err := childObject(root, "permissions")
	if err != nil {
		return err
	}
	lists := []struct {
		key   string
		rules []rules.Rule
	}{
		{"allow", add.Allow},
		{"ask", add.Ask},
		{"deny", add.Deny},
	}
	for _, l := range lists {
		if err := mergeRuleList(perms, l.key, l.rules); err != nil {
			return err
		}
	}
	if len(perms.keys) > 0 {
		root.set("permissions", perms)
	}
	return nil
}

// mergeRuleList unions the existing string list under key with add, then sorts and dedups.
// Existing entries are never removed. Rule text is forced to valid UTF-8 because the JSON
// decoder does the same on re-read; without this a re-run would not be byte-identical.
func mergeRuleList(perms *object, key string, add []rules.Rule) error {
	var merged []string
	existing, present := perms.get(key)
	if present {
		arr, ok := existing.([]any)
		if !ok {
			return fmt.Errorf("%w: permissions.%s is not an array", ErrInvalidSettings, key)
		}
		for _, elem := range arr {
			s, ok := elem.(string)
			if !ok {
				return fmt.Errorf("%w: permissions.%s holds a non-string value", ErrInvalidSettings, key)
			}
			merged = append(merged, s)
		}
	}
	for _, r := range add {
		merged = append(merged, strings.ToValidUTF8(r.String(), "\uFFFD"))
	}
	if !present && len(merged) == 0 {
		return nil
	}
	slices.Sort(merged)
	merged = slices.Compact(merged)
	out := make([]any, 0, len(merged))
	for _, s := range merged {
		out = append(out, s)
	}
	perms.set(key, out)
	return nil
}
```

- [ ] **Step 4: Write `MergeSettings`**

`internal/export/merge.go`:

```go
// Package export turns a suggestion set into Claude Code settings files and a review report.
// It works on bytes only; reading and writing files is the jobs package's job.
package export

import (
	"fmt"

	"github.com/PramodTKodag/dwarpal/internal/rules"
)

// MergeSettings adds rules to permissions.allow/ask/deny of an existing settings file, preserving
// all other keys and their order, never removing existing rules; sorted + deduped; 2-space indent,
// trailing newline. existing==nil → new file.
func MergeSettings(existing []byte, add rules.Set) ([]byte, error) {
	root, err := parseObject(existing)
	if err != nil {
		return nil, fmt.Errorf("merge settings: %w", err)
	}
	if err := mergePermissions(root, add); err != nil {
		return nil, fmt.Errorf("merge settings: %w", err)
	}
	out, err := encode(root)
	if err != nil {
		return nil, fmt.Errorf("merge settings: %w", err)
	}
	return out, nil
}
```

- [ ] **Step 5: Run the tests, then fuzz**

Run: `CGO_ENABLED=0 go test ./internal/export/`
Expected: `ok`.

Run: `CGO_ENABLED=0 go test ./internal/export/ -run '^$' -fuzz FuzzMergeSettings -fuzztime 60s`
Expected: `PASS` with no new failing inputs. If the fuzzer finds one, it saves it under `internal/export/testdata/fuzz/FuzzMergeSettings/`. Fix the root cause, keep the corpus file as a regression seed, and commit it.

- [ ] **Step 6: Commit**

```bash
git add internal/export/jsonobject.go internal/export/merge.go internal/export/merge_test.go
git add internal/export/testdata/fuzz 2>/dev/null || true
git commit -m "feat(export): merge rules into settings files, preserving key order"
```

---

## Task 7: `export.CompanySettings`

**Files:**
- Create: `internal/export/company.go`
- Test: `internal/export/company_test.go`

**Interfaces:**
- Consumes:
  - `denylist.Entry` (Plan 2)
  - `rules.Set` (Plan 2)
  - `parseObject`, `encode`, `childObject`, `mergePermissions` (Task 6)
- Produces:
  - `type Telemetry struct{ Endpoint string; IngestToken string }`
  - `func CompanySettings(existing []byte, floor rules.Set, deny []denylist.Entry, t Telemetry) (out []byte, warnings []string, err error)`
  - `var ErrNoEndpoint`, `var ErrInvalidIngestToken`

Behavior:

**Permissions.**
- Merge in this order: floor allow/ask/deny, then every deny-list entry's rule into `permissions.deny`.
- Never set `allowManagedPermissionRulesOnly`. If the existing file sets it to `true`, keep it and warn.

**Environment.** Set these `env` keys, in this order, keeping every other `env` key:

| Key | Value |
|---|---|
| `CLAUDE_CODE_ENABLE_TELEMETRY` | `1` |
| `OTEL_LOGS_EXPORTER` | `otlp` |
| `OTEL_EXPORTER_OTLP_PROTOCOL` | `http/protobuf` |
| `OTEL_EXPORTER_OTLP_ENDPOINT` | `<Endpoint>` |
| `OTEL_LOG_TOOL_DETAILS` | `1` |
| `OTEL_METRICS_INCLUDE_REPOSITORY` | `true` |
| `OTEL_EXPORTER_OTLP_HEADERS` | `Authorization=Bearer <token>` (only when a token is given) |

- When one of these keys already exists with a different value, replace it and warn. The warning names the key, never the value.
- With no token, an existing `OTEL_EXPORTER_OTLP_HEADERS` is kept. If there is none, warn that it must be added.

**Validation.**
- An empty endpoint returns `ErrNoEndpoint`.
- A token containing whitespace, a comma or a control character returns `ErrInvalidIngestToken`. Those characters would corrupt the OTLP headers list.

**Static warnings.** These are always appended last, in this order:
1. Server-managed settings precedence.
2. Not a security boundary; pair with sandboxing.
3. Repo layer needs sessions started at the repo root.

- [ ] **Step 1: Check that `export` may import `denylist`**

The binding `CompanySettings` signature takes `[]denylist.Entry`. Plan 1's archtest table and design.md section 10 already allow `internal/export` → `internal/denylist`.

Run: `grep -n '"internal/export"' internal/archtest/*.go && grep -n 'export` imports' docs/design.md`
Expected: the archtest entry lists `"denylist"` among export's internal imports, and design.md says `` `export` imports `rules`, `learn`, `replay` and `denylist` ``. If either is missing, stop and ask Pramod: archtest is a guard file.

- [ ] **Step 2: Write the failing test**

`internal/export/company_test.go`:

```go
package export

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/PramodTKodag/dwarpal/internal/denylist"
	"github.com/PramodTKodag/dwarpal/internal/rules"
)

var testDeny = []denylist.Entry{
	{Rule: bash("rm -rf *"), Reason: "destructive", Builtin: true},
	{Rule: rules.Rule{Tool: "Read", Specifier: "//**/.env"}, Reason: "secrets", Builtin: true},
}

var staticWarnings = []string{warnServerManaged, warnNotSecurityBoundary, warnRepoRoot}

func TestCompanySettingsNewFileWithToken(t *testing.T) {
	floor := rules.Set{Allow: []rules.Rule{bash("git status *")}}
	got, warnings, err := CompanySettings(nil, floor, testDeny, Telemetry{
		Endpoint:    "https://dwarpal.example.test",
		IngestToken: "dwp_abc123",
	})
	if err != nil {
		t.Fatal(err)
	}
	want := `{
  "permissions": {
    "allow": [
      "Bash(git status *)"
    ],
    "deny": [
      "Bash(rm -rf *)",
      "Read(//**/.env)"
    ]
  },
  "env": {
    "CLAUDE_CODE_ENABLE_TELEMETRY": "1",
    "OTEL_LOGS_EXPORTER": "otlp",
    "OTEL_EXPORTER_OTLP_PROTOCOL": "http/protobuf",
    "OTEL_EXPORTER_OTLP_ENDPOINT": "https://dwarpal.example.test",
    "OTEL_LOG_TOOL_DETAILS": "1",
    "OTEL_METRICS_INCLUDE_REPOSITORY": "true",
    "OTEL_EXPORTER_OTLP_HEADERS": "Authorization=Bearer dwp_abc123"
  }
}
`
	if diff := cmp.Diff(want, string(got)); diff != "" {
		t.Errorf("company file (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff(staticWarnings, warnings); diff != "" {
		t.Errorf("warnings (-want +got):\n%s", diff)
	}
}

func TestCompanySettingsWithoutTokenWarns(t *testing.T) {
	got, warnings, err := CompanySettings(nil, rules.Set{}, nil, Telemetry{Endpoint: "https://d.example.test"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(got), envOTLPHeaders) {
		t.Errorf("headers written without a token:\n%s", got)
	}
	if !slices.Contains(warnings, warnNoIngestToken) {
		t.Errorf("warnings %q lack the missing-token warning", warnings)
	}
}

func TestCompanySettingsKeepsExistingHeaderWithoutToken(t *testing.T) {
	existing := []byte(`{"env":{"OTEL_EXPORTER_OTLP_HEADERS":"Authorization=Bearer dwp_old"}}`)
	got, warnings, err := CompanySettings(existing, rules.Set{}, nil, Telemetry{Endpoint: "https://d.example.test"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(got), `"OTEL_EXPORTER_OTLP_HEADERS": "Authorization=Bearer dwp_old"`) {
		t.Errorf("existing header dropped:\n%s", got)
	}
	if slices.Contains(warnings, warnNoIngestToken) {
		t.Errorf("missing-token warning despite an existing header")
	}
}

func TestCompanySettingsMergesIntoExisting(t *testing.T) {
	existing := []byte(`{
  "allowManagedPermissionRulesOnly": true,
  "permissions": {"deny": ["WebFetch"], "allow": ["Bash(make *)"]},
  "env": {"HTTPS_PROXY": "http://proxy:3128", "OTEL_EXPORTER_OTLP_ENDPOINT": "https://old.example.test"},
  "companyAnnouncements": ["Be kind"]
}`)
	tel := Telemetry{Endpoint: "https://dwarpal.example.test", IngestToken: "dwp_abc123"}
	got, warnings, err := CompanySettings(existing, rules.Set{}, testDeny, tel)
	if err != nil {
		t.Fatal(err)
	}
	want := `{
  "allowManagedPermissionRulesOnly": true,
  "permissions": {
    "deny": [
      "Bash(rm -rf *)",
      "Read(//**/.env)",
      "WebFetch"
    ],
    "allow": [
      "Bash(make *)"
    ]
  },
  "env": {
    "HTTPS_PROXY": "http://proxy:3128",
    "OTEL_EXPORTER_OTLP_ENDPOINT": "https://dwarpal.example.test",
    "CLAUDE_CODE_ENABLE_TELEMETRY": "1",
    "OTEL_LOGS_EXPORTER": "otlp",
    "OTEL_EXPORTER_OTLP_PROTOCOL": "http/protobuf",
    "OTEL_LOG_TOOL_DETAILS": "1",
    "OTEL_METRICS_INCLUDE_REPOSITORY": "true",
    "OTEL_EXPORTER_OTLP_HEADERS": "Authorization=Bearer dwp_abc123"
  },
  "companyAnnouncements": [
    "Be kind"
  ]
}
`
	if diff := cmp.Diff(want, string(got)); diff != "" {
		t.Errorf("company file (-want +got):\n%s", diff)
	}
	wantWarnings := append([]string{
		warnManagedOnly,
		"The existing company file set OTEL_EXPORTER_OTLP_ENDPOINT to a different value; Dwarpal replaced it.",
	}, staticWarnings...)
	if diff := cmp.Diff(wantWarnings, warnings); diff != "" {
		t.Errorf("warnings (-want +got):\n%s", diff)
	}
	again, _, err := CompanySettings(got, rules.Set{}, testDeny, tel)
	if err != nil || string(again) != string(got) {
		t.Errorf("re-run not byte-identical (err %v):\n%s", err, again)
	}
}

func TestCompanySettingsErrors(t *testing.T) {
	tests := []struct {
		name     string
		existing string
		tel      Telemetry
		want     error
	}{
		{"no endpoint", "", Telemetry{}, ErrNoEndpoint},
		{"token with space", "", Telemetry{Endpoint: "https://d", IngestToken: "dwp_a b"}, ErrInvalidIngestToken},
		{"token with comma", "", Telemetry{Endpoint: "https://d", IngestToken: "dwp_a,x=y"}, ErrInvalidIngestToken},
		{"token with newline", "", Telemetry{Endpoint: "https://d", IngestToken: "dwp_a\n"}, ErrInvalidIngestToken},
		{"invalid json", "{", Telemetry{Endpoint: "https://d"}, ErrInvalidSettings},
		{"env not object", `{"env":"x"}`, Telemetry{Endpoint: "https://d"}, ErrInvalidSettings},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, _, err := CompanySettings([]byte(tt.existing), rules.Set{}, nil, tt.tel)
			if !errors.Is(err, tt.want) {
				t.Fatalf("err = %v, want %v", err, tt.want)
			}
		})
	}
}
```

- [ ] **Step 3: Run the test and watch it fail**

Run: `CGO_ENABLED=0 go test ./internal/export/`
Expected: FAIL to build: `undefined: CompanySettings`, `undefined: Telemetry`, `undefined: warnServerManaged`.

- [ ] **Step 4: Write the implementation**

`internal/export/company.go`:

```go
package export

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/PramodTKodag/dwarpal/internal/denylist"
	"github.com/PramodTKodag/dwarpal/internal/rules"
)

// Telemetry is what laptops need to send tool-call telemetry to the Dwarpal server.
type Telemetry struct {
	Endpoint    string // config.PublicURL
	IngestToken string // "" → no OTEL_EXPORTER_OTLP_HEADERS; report says to add it
}

var (
	ErrNoEndpoint         = errors.New("telemetry endpoint is empty; set public_url in the config")
	ErrInvalidIngestToken = errors.New("ingest token contains whitespace, a comma or a control character")
)

const envOTLPHeaders = "OTEL_EXPORTER_OTLP_HEADERS"

// Warnings returned by CompanySettings. The last three apply to every export.
const (
	warnManagedOnly = "The existing company file sets allowManagedPermissionRulesOnly, so Claude Code " +
		"ignores every rule in repo .claude/settings.json files. Dwarpal kept the setting; remove it " +
		"if repo rules should apply."
	warnNoIngestToken = "No ingest token was given, so the company file has no " + envOTLPHeaders +
		". Add " + envOTLPHeaders + "=Authorization=Bearer <token> before deploying, or re-run " +
		"export with --ingest-token-file."
	warnServerManaged = "Server-managed settings outrank MDM and file-based managed settings. Where " +
		"server-managed settings are in use, Claude Code ignores this file; ship the same content " +
		"through the channel already in use."
	warnNotSecurityBoundary = "Claude Code permission rules for Bash, Read and Edit are not a security " +
		"boundary. Pair them with Claude Code sandboxing."
	warnRepoRoot = "Repo rules in .claude/settings.json apply only when a Claude Code session starts " +
		"at the repository root."
)

type envVar struct{ name, value string }

// CompanySettings merges floor + deny into existing managed settings and sets the telemetry env.
// Returns ErrManagedOnly-style warning text if existing sets allowManagedPermissionRulesOnly.
func CompanySettings(existing []byte, floor rules.Set, deny []denylist.Entry, t Telemetry) (out []byte, warnings []string, err error) {
	if t.Endpoint == "" {
		return nil, nil, fmt.Errorf("company settings: %w", ErrNoEndpoint)
	}
	if strings.ContainsFunc(t.IngestToken, invalidTokenRune) {
		return nil, nil, fmt.Errorf("company settings: %w", ErrInvalidIngestToken)
	}
	root, err := parseObject(existing)
	if err != nil {
		return nil, nil, fmt.Errorf("company settings: %w", err)
	}
	if v, ok := root.get("allowManagedPermissionRulesOnly"); ok {
		if on, isBool := v.(bool); isBool && on {
			warnings = append(warnings, warnManagedOnly)
		}
	}

	add := rules.Set{
		Allow: floor.Allow,
		Ask:   floor.Ask,
		Deny:  slices.Clone(floor.Deny),
	}
	for _, e := range deny {
		add.Deny = append(add.Deny, e.Rule)
	}
	if err := mergePermissions(root, add); err != nil {
		return nil, nil, fmt.Errorf("company settings: %w", err)
	}

	env, err := childObject(root, "env")
	if err != nil {
		return nil, nil, fmt.Errorf("company settings: %w", err)
	}
	for _, v := range telemetryEnv(t) {
		if old, ok := env.get(v.name); ok {
			if s, isString := old.(string); !isString || s != v.value {
				warnings = append(warnings, fmt.Sprintf(
					"The existing company file set %s to a different value; Dwarpal replaced it.", v.name))
			}
		}
		env.set(v.name, v.value)
	}
	root.set("env", env)
	if _, ok := env.get(envOTLPHeaders); !ok {
		warnings = append(warnings, warnNoIngestToken)
	}

	warnings = append(warnings, warnServerManaged, warnNotSecurityBoundary, warnRepoRoot)
	out, err = encode(root)
	if err != nil {
		return nil, nil, fmt.Errorf("company settings: %w", err)
	}
	return out, warnings, nil
}

// telemetryEnv lists the variables Claude Code needs to send tool-call events, in output order.
func telemetryEnv(t Telemetry) []envVar {
	vars := []envVar{
		{"CLAUDE_CODE_ENABLE_TELEMETRY", "1"},
		{"OTEL_LOGS_EXPORTER", "otlp"},
		{"OTEL_EXPORTER_OTLP_PROTOCOL", "http/protobuf"},
		{"OTEL_EXPORTER_OTLP_ENDPOINT", t.Endpoint},
		{"OTEL_LOG_TOOL_DETAILS", "1"},
		{"OTEL_METRICS_INCLUDE_REPOSITORY", "true"},
	}
	if t.IngestToken != "" {
		vars = append(vars, envVar{envOTLPHeaders, "Authorization=Bearer " + t.IngestToken})
	}
	return vars
}

// invalidTokenRune rejects characters that would break the OTLP headers list.
func invalidTokenRune(r rune) bool {
	return r <= ' ' || r == ',' || r == 0x7f
}
```

- [ ] **Step 5: Run the tests and watch them pass**

Run: `CGO_ENABLED=0 go test ./internal/export/ ./internal/archtest/`
Expected: `ok` for both.

- [ ] **Step 6: Commit**

```bash
git add internal/export/company.go internal/export/company_test.go
git commit -m "feat(export): build the company managed settings with deny list and telemetry env"
```

---

## Task 8: `UnifiedDiff`, `HumanRemoved` and `RenderReport`

**Files:**
- Modify: `go.mod`, `go.sum` (add `github.com/aymanbagabas/go-udiff v0.4.2`)
- Create: `internal/export/diff.go`, `internal/export/removed.go`, `internal/export/report.go`
- Test: `internal/export/diff_test.go`, `internal/export/removed_test.go`, `internal/export/report_test.go`
- Create (generated): `internal/export/testdata/report.md.golden`, `internal/export/testdata/report_empty.md.golden`

**Interfaces:**
- Consumes:
  - `learn.SuggestionSet`, `learn.Suggestion`, `learn.Evidence`, `learn.Conflict`, `learn.Drift` (Plan 2)
  - `replay.Report` (Task 1)
  - `rules.Layers.Rules()` (Plan 2)
  - `warnRepoRoot` and the `bash` test helper (Tasks 6–7)
- Produces:
  - `func UnifiedDiff(path string, old, new []byte) string`. Labels are `a/<path>` and `b/<path>`, with `/dev/null` when `old == nil`. Equal input returns `""`.
  - `func HumanRemoved(previous, current rules.Layers) []rules.ScopedRule`
  - `func RenderReport(set learn.SuggestionSet, rep replay.Report, warnings []string) []byte`
  - `const BinaryExportCommand`, `const ComposeExportCommand`: the two example export invocations, shown in `report.md` and reused by the export command help (Task 12)

**`HumanRemoved` adoption rule.** The contract says "rules in previous that are absent from current". Taken literally, every exported rule counts as human-removed whenever export runs again before anyone has copied the files into place. That would wrongly block those rules forever, and it breaks the byte-identical re-run.

So a scope (the company file or one repo file) counts only once it is **adopted**: at least one rule Dwarpal exported to that scope is present in `current`. The known limit is a human deleting every exported rule of a scope; that looks like "not adopted", and those rules may be suggested again. This refinement is flagged for the contracts owner (see "Contract notes" at the end).

- [ ] **Step 1: Add the diff module**

Run: `go get github.com/aymanbagabas/go-udiff@v0.4.2`
Expected: `go.mod` gains `github.com/aymanbagabas/go-udiff v0.4.2`.

- [ ] **Step 2: Write the failing tests**

`internal/export/diff_test.go`:

```go
package export

import "testing"

func TestUnifiedDiff(t *testing.T) {
	tests := []struct {
		name     string
		old, new []byte
		want     string
	}{
		{
			name: "changed file",
			old:  []byte("{\n  \"a\": 1\n}\n"),
			new:  []byte("{\n  \"a\": 2\n}\n"),
			want: "--- a/x.json\n+++ b/x.json\n@@ -1,3 +1,3 @@\n {\n-  \"a\": 1\n+  \"a\": 2\n }\n",
		},
		{
			name: "new file",
			new:  []byte("{}\n"),
			want: "--- /dev/null\n+++ b/x.json\n@@ -0,0 +1 @@\n+{}\n",
		},
		{
			name: "unchanged",
			old:  []byte("{}\n"),
			new:  []byte("{}\n"),
			want: "",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := UnifiedDiff("x.json", tt.old, tt.new); got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}
```

`internal/export/removed_test.go`:

```go
package export

import (
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/PramodTKodag/dwarpal/internal/rules"
)

func layersOf(rs ...rules.ScopedRule) rules.Layers {
	var l rules.Layers
	for _, r := range rs {
		l = l.Add(r)
	}
	return l
}

func repoAllow(repo, spec string) rules.ScopedRule {
	return rules.ScopedRule{Scope: rules.Scope{Kind: rules.ScopeRepo, Repo: repo}, Behavior: rules.Allow, Rule: bash(spec)}
}

func companyAllow(spec string) rules.ScopedRule {
	return rules.ScopedRule{Scope: rules.Scope{Kind: rules.ScopeCompany}, Behavior: rules.Allow, Rule: bash(spec)}
}

func TestHumanRemoved(t *testing.T) {
	const fe, be = "github.com/acme/frontend", "github.com/acme/backend"
	previous := layersOf(
		repoAllow(fe, "npm test *"), repoAllow(fe, "npm run lint *"),
		repoAllow(be, "go test *"),
		companyAllow("git status *"),
	)
	tests := []struct {
		name    string
		current rules.Layers
		want    []rules.ScopedRule
	}{
		{
			name:    "nothing adopted yet",
			current: layersOf(repoAllow(fe, "make build *")),
			want:    nil,
		},
		{
			name:    "all kept",
			current: previous,
			want:    nil,
		},
		{
			name: "one removed from an adopted repo file",
			current: layersOf(
				repoAllow(fe, "npm test *"), repoAllow(fe, "make build *"),
				companyAllow("git status *"),
			),
			want: []rules.ScopedRule{repoAllow(fe, "npm run lint *")},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if diff := cmp.Diff(tt.want, HumanRemoved(previous, tt.current)); diff != "" {
				t.Errorf("HumanRemoved (-want +got):\n%s", diff)
			}
		})
	}
}
```

`internal/export/report_test.go`:

```go
package export

import (
	"bytes"
	"flag"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/PramodTKodag/dwarpal/internal/learn"
	"github.com/PramodTKodag/dwarpal/internal/replay"
	"github.com/PramodTKodag/dwarpal/internal/rules"
)

var update = flag.Bool("update", false, "update golden files")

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
	if !bytes.Equal(got, want) {
		t.Errorf("%s mismatch (run with -update after review)\n--- got ---\n%s\n--- want ---\n%s", name, got, want)
	}
}

func TestRenderReport(t *testing.T) {
	const fe = "github.com/acme/frontend"
	set := learn.SuggestionSet{
		CreatedAt: time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC),
		Suggestions: []learn.Suggestion{
			{
				ID:       "a1b2c3d4e5f6",
				Rule:     companyAllow("git status *"),
				Evidence: learn.Evidence{Calls: 40, Developers: 6, Repos: 4, PopupsRemoved: 38},
			},
			{
				ID:       "0f9e8d7c6b5a",
				Rule:     repoAllow(fe, "npm test *"),
				Evidence: learn.Evidence{Calls: 12, Developers: 3, Repos: 1, PopupsRemoved: 12},
			},
			{
				ID:       "123456abcdef",
				Rule:     repoAllow(fe, "grep a|b *"),
				Evidence: learn.Evidence{Calls: 5, Developers: 2, Repos: 1, PopupsRemoved: 5},
			},
		},
		Conflicts: []learn.Conflict{{
			Candidate: repoAllow(fe, "rm -rf dist *"),
			DenyRule:  bash("rm -rf *"),
			Reason:    "destructive",
		}},
		Drift: learn.Drift{
			NewTools:        []string{"mcp__github__create_pr"},
			PromptsByTool:   map[string]int{"Bash": 9, "Edit": 2},
			UnresolvedCalls: 3,
		},
	}
	rep := replay.Report{
		TotalCalls:    120,
		PopupsRemoved: 55,
		Stale:         []rules.ScopedRule{repoAllow(fe, "make lint *")},
	}
	warnings := []string{
		"Repo github.com/acme/backend has suggestions but no checkout under --repos; its rules were not exported.",
		warnRepoRoot,
	}
	checkGolden(t, "report.md.golden", RenderReport(set, rep, warnings))
	checkGolden(t, "report_empty.md.golden", RenderReport(learn.SuggestionSet{}, replay.Report{}, nil))
}

func TestCodeSpan(t *testing.T) {
	tests := map[string]string{
		"Bash(ls *)":     "`Bash(ls *)`",
		"Bash(echo `x`)": "`` Bash(echo `x`) ``",
		"a\nb":           "`a b`",
	}
	for in, want := range tests {
		if got := codeSpan(in); got != want {
			t.Errorf("codeSpan(%q) = %q, want %q", in, got, want)
		}
	}
}
```

- [ ] **Step 3: Run the tests and watch them fail**

Run: `CGO_ENABLED=0 go test ./internal/export/`
Expected: FAIL to build: `undefined: UnifiedDiff`, `undefined: HumanRemoved`, `undefined: RenderReport`, `undefined: codeSpan`.

- [ ] **Step 4: Write the implementations**

`internal/export/diff.go`:

```go
package export

import (
	udiff "github.com/aymanbagabas/go-udiff"
)

// UnifiedDiff returns a git-style unified diff of one output file. old==nil means the file is new.
// Equal contents return "".
func UnifiedDiff(path string, old, new []byte) string {
	oldLabel := "a/" + path
	if old == nil {
		oldLabel = "/dev/null"
	}
	return udiff.Unified(oldLabel, "b/"+path, string(old), string(new))
}
```

`internal/export/removed.go`:

```go
package export

import "github.com/PramodTKodag/dwarpal/internal/rules"

// HumanRemoved returns rules in previous that are absent from current.
//
// A scope (the company file or one repo file) counts only once it was adopted: at least one
// rule Dwarpal exported to that scope is present in current. Until then the exported file has
// not been copied into place yet, and missing rules are not human removals.
func HumanRemoved(previous, current rules.Layers) []rules.ScopedRule {
	present := map[rules.ScopedRule]bool{}
	for _, r := range current.Rules() {
		present[r] = true
	}
	adopted := map[rules.Scope]bool{}
	for _, r := range previous.Rules() {
		if present[r] {
			adopted[r.Scope] = true
		}
	}
	var removed []rules.ScopedRule
	for _, r := range previous.Rules() {
		if adopted[r.Scope] && !present[r] {
			removed = append(removed, r)
		}
	}
	return removed
}
```

`internal/export/report.go`:

```go
package export

import (
	"bytes"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/PramodTKodag/dwarpal/internal/learn"
	"github.com/PramodTKodag/dwarpal/internal/replay"
	"github.com/PramodTKodag/dwarpal/internal/rules"
)

// RenderReport renders report.md: replay results, evidence per rule, deny-list conflicts,
// drift, warnings and where to ship each file.
func RenderReport(set learn.SuggestionSet, rep replay.Report, warnings []string) []byte {
	var b bytes.Buffer
	b.WriteString("# Dwarpal export report\n\n")
	fmt.Fprintf(&b, "Suggestion set created %s.\n", set.CreatedAt.UTC().Format(time.RFC3339))
	writeReplay(&b, rep)
	writeSuggestions(&b, set.Suggestions)
	writeConflicts(&b, set.Conflicts)
	writeDrift(&b, set.Drift)
	writeWarnings(&b, warnings)
	writeShipping(&b)
	return b.Bytes()
}

func writeReplay(b *bytes.Buffer, rep replay.Report) {
	result := "Passed"
	if !rep.Passed() {
		result = "Failed"
	}
	b.WriteString("\n## Replay\n\n| Check | Result |\n|---|---|\n")
	fmt.Fprintf(b, "| Calls replayed | %d |\n", rep.TotalCalls)
	fmt.Fprintf(b, "| Pop-ups removed | %d |\n", rep.PopupsRemoved)
	fmt.Fprintf(b, "| Over-broad rules | %d |\n", len(rep.OverBroad))
	fmt.Fprintf(b, "| Newly blocked calls | %d |\n", len(rep.NewlyBlocked))
	fmt.Fprintf(b, "| Stale rules | %d |\n", len(rep.Stale))
	fmt.Fprintf(b, "| Unverifiable rules | %d |\n", len(rep.Unverifiable))
	fmt.Fprintf(b, "| Result | %s |\n", result)
	if len(rep.NewlyBlocked) > 0 {
		b.WriteString("\nRun `dwarpal replay` to list the newly blocked calls.\n")
	}
	writeRuleList(b, "Stale rules (matched no call; never removed automatically)", rep.Stale)
	writeRuleList(b, "Unverifiable rules (relative paths; telemetry has no working directory)", rep.Unverifiable)
}

func writeRuleList(b *bytes.Buffer, title string, rs []rules.ScopedRule) {
	if len(rs) == 0 {
		return
	}
	fmt.Fprintf(b, "\n%s:\n\n", title)
	for _, r := range rs {
		fmt.Fprintf(b, "- %s %s %s\n", scopeLabel(r.Scope), r.Behavior, codeSpan(r.Rule.String()))
	}
}

func writeSuggestions(b *bytes.Buffer, suggestions []learn.Suggestion) {
	b.WriteString("\n## Rules added\n\n")
	if len(suggestions) == 0 {
		b.WriteString("None.\n")
		return
	}
	b.WriteString("| ID | Scope | Behavior | Rule | Calls | Developers | Repos | Pop-ups removed |\n")
	b.WriteString("|---|---|---|---|---|---|---|---|\n")
	for _, s := range suggestions {
		fmt.Fprintf(b, "| %s | %s | %s | %s | %d | %d | %d | %d |\n",
			s.ID, scopeLabel(s.Rule.Scope), s.Rule.Behavior, tableCell(codeSpan(s.Rule.Rule.String())),
			s.Evidence.Calls, s.Evidence.Developers, s.Evidence.Repos, s.Evidence.PopupsRemoved)
	}
}

func writeConflicts(b *bytes.Buffer, conflicts []learn.Conflict) {
	b.WriteString("\n## Deny-list conflicts (never suggested)\n\n")
	if len(conflicts) == 0 {
		b.WriteString("None.\n")
		return
	}
	b.WriteString("| Candidate | Deny rule | Reason |\n|---|---|---|\n")
	for _, c := range conflicts {
		fmt.Fprintf(b, "| %s | %s | %s |\n",
			tableCell(codeSpan(c.Candidate.Rule.String())), tableCell(codeSpan(c.DenyRule.String())), tableCell(c.Reason))
	}
}

func writeDrift(b *bytes.Buffer, d learn.Drift) {
	b.WriteString("\n## Drift since the last export\n\n")
	newTools := "none"
	if len(d.NewTools) > 0 {
		spans := make([]string, 0, len(d.NewTools))
		for _, tool := range d.NewTools {
			spans = append(spans, codeSpan(tool))
		}
		newTools = strings.Join(spans, ", ")
	}
	fmt.Fprintf(b, "- New tools: %s\n", newTools)
	prompts := "none"
	if len(d.PromptsByTool) > 0 {
		parts := make([]string, 0, len(d.PromptsByTool))
		for _, tool := range slices.Sorted(maps.Keys(d.PromptsByTool)) {
			parts = append(parts, fmt.Sprintf("%s %d", codeSpan(tool), d.PromptsByTool[tool]))
		}
		prompts = strings.Join(parts, ", ")
	}
	fmt.Fprintf(b, "- Human-approved prompts by tool: %s\n", prompts)
	fmt.Fprintf(b, "- Stale rules: %d\n", len(d.StaleRules))
	fmt.Fprintf(b, "- Calls with no resolved repo path: %d\n", d.UnresolvedCalls)
}

func writeWarnings(b *bytes.Buffer, warnings []string) {
	b.WriteString("\n## Warnings\n\n")
	if len(warnings) == 0 {
		b.WriteString("None.\n")
		return
	}
	for _, w := range warnings {
		fmt.Fprintf(b, "- %s\n", w)
	}
}

func writeShipping(b *bytes.Buffer) {
	b.WriteString(`
## Shipping

Review ` + "`diff.patch`" + ` first. Dwarpal never writes outside this export folder.

- Repo files: copy each ` + "`repos/<host>/<owner>/<repo>/.claude/settings.json`" + ` into that repository and open a pull request.
- Company file: deploy ` + "`company/managed-settings.json`" + ` through MDM to:
  - macOS: ` + "`/Library/Application Support/ClaudeCode/managed-settings.json`" + `
  - Linux: ` + "`/etc/claude-code/managed-settings.json`" + `
  - Windows: ` + "`C:\\Program Files\\ClaudeCode\\managed-settings.json`" + `

## Running the next export

Run ` + "`dwarpal suggest`" + ` and ` + "`dwarpal replay`" + ` first, then export:

- Binary: ` + "`" + BinaryExportCommand + "`" + `
- Docker Compose: ` + "`" + ComposeExportCommand + "`" + `
`)
}

// Example export invocations, shown in report.md and in the export command help.
const (
	BinaryExportCommand  = "dwarpal export --repos ~/code --out ./dwarpal-out"
	ComposeExportCommand = "docker compose run --rm -v ~/code:/repos:ro -v ./dwarpal-out:/out dwarpal export --repos /repos --out /out"
)

func scopeLabel(s rules.Scope) string {
	if s.Kind == rules.ScopeRepo {
		return "repo " + codeSpan(s.Repo)
	}
	return "company"
}

// codeSpan wraps s in a Markdown code span that survives backticks and newlines in s.
func codeSpan(s string) string {
	s = strings.NewReplacer("\r", " ", "\n", " ").Replace(s)
	fence := "`"
	for strings.Contains(s, fence) {
		fence += "`"
	}
	if fence == "`" {
		return fence + s + fence
	}
	return fence + " " + s + " " + fence
}

// tableCell escapes pipes so a value cannot break a Markdown table row.
func tableCell(s string) string {
	return strings.NewReplacer("\r", " ", "\n", " ", "|", `\|`).Replace(s)
}
```

- [ ] **Step 5: Generate the goldens and review them**

Run: `CGO_ENABLED=0 go test ./internal/export/ -update && CGO_ENABLED=0 go test ./internal/export/`
Expected: `ok` twice. The generated files must match exactly what follows.

`internal/export/testdata/report.md.golden`:

````markdown
# Dwarpal export report

Suggestion set created 2026-12-08T12:00:00Z.

## Replay

| Check | Result |
|---|---|
| Calls replayed | 120 |
| Pop-ups removed | 55 |
| Over-broad rules | 0 |
| Newly blocked calls | 0 |
| Stale rules | 1 |
| Unverifiable rules | 0 |
| Result | Passed |

Stale rules (matched no call; never removed automatically):

- repo `github.com/acme/frontend` allow `Bash(make lint *)`

## Rules added

| ID | Scope | Behavior | Rule | Calls | Developers | Repos | Pop-ups removed |
|---|---|---|---|---|---|---|---|
| a1b2c3d4e5f6 | company | allow | `Bash(git status *)` | 40 | 6 | 4 | 38 |
| 0f9e8d7c6b5a | repo `github.com/acme/frontend` | allow | `Bash(npm test *)` | 12 | 3 | 1 | 12 |
| 123456abcdef | repo `github.com/acme/frontend` | allow | `Bash(grep a\|b *)` | 5 | 2 | 1 | 5 |

## Deny-list conflicts (never suggested)

| Candidate | Deny rule | Reason |
|---|---|---|
| `Bash(rm -rf dist *)` | `Bash(rm -rf *)` | destructive |

## Drift since the last export

- New tools: `mcp__github__create_pr`
- Human-approved prompts by tool: `Bash` 9, `Edit` 2
- Stale rules: 0
- Calls with no resolved repo path: 3

## Warnings

- Repo github.com/acme/backend has suggestions but no checkout under --repos; its rules were not exported.
- Repo rules in .claude/settings.json apply only when a Claude Code session starts at the repository root.

## Shipping

Review `diff.patch` first. Dwarpal never writes outside this export folder.

- Repo files: copy each `repos/<host>/<owner>/<repo>/.claude/settings.json` into that repository and open a pull request.
- Company file: deploy `company/managed-settings.json` through MDM to:
  - macOS: `/Library/Application Support/ClaudeCode/managed-settings.json`
  - Linux: `/etc/claude-code/managed-settings.json`
  - Windows: `C:\Program Files\ClaudeCode\managed-settings.json`

## Running the next export

Run `dwarpal suggest` and `dwarpal replay` first, then export:

- Binary: `dwarpal export --repos ~/code --out ./dwarpal-out`
- Docker Compose: `docker compose run --rm -v ~/code:/repos:ro -v ./dwarpal-out:/out dwarpal export --repos /repos --out /out`
````

`internal/export/testdata/report_empty.md.golden` has the same structure with:
- `Suggestion set created 0001-01-01T00:00:00Z.`
- All replay counts `0`, and `Result | Passed`.
- `None.` under "Rules added", "Deny-list conflicts" and "Warnings".
- Drift lines `none`, `none`, `0`, `0`.
- The same "Shipping" and "Running the next export" sections.

- [ ] **Step 6: Commit**

```bash
git add go.mod go.sum internal/export/diff.go internal/export/removed.go internal/export/report.go \
  internal/export/diff_test.go internal/export/removed_test.go internal/export/report_test.go internal/export/testdata/
git commit -m "feat(export): add unified diff, human-removed detection and report.md"
```

---

## Task 9: Output writer (timestamped folder via temp dir and rename)

**Files:**
- Create: `internal/jobs/output.go`
- Test: `internal/jobs/output_test.go`

**Interfaces:**
- Consumes: the standard library only.
- Produces:
  - `var ErrExportExists`
  - unexported, used by Task 10: `writeExport(outDir string, at time.Time, files map[string][]byte) (dir string, err error)` and `contentSHA(files map[string][]byte) string`

Rules (ADR 0010, and the contracts' "Docker (all plans)" section):
- Every run writes a new folder `<out>/export-<YYYYMMDDTHHMMSSZ>/`. The timestamp is `opts.Now` in UTC, so tests are deterministic.
- The tree is written into `os.MkdirTemp(<out>, ".tmp-*")` and then renamed into place. The temp dir sits inside `<out>`, so the rename never crosses filesystems, even when `<out>` is a Docker bind mount.
- `<out>` is created `0700` if missing. An existing `<out>` keeps its mode, so an operator can pre-create a bind-mount target the container user can write.
- Earlier exports are never touched or deleted. A folder with the same timestamp already present is `ErrExportExists`.
- Directories are `0700` and files `0600`, because the company file may hold the ingest token.
- Relative paths must pass `filepath.IsLocal`.
- `contentSHA` covers every written file in path order. Each file contributes `path NUL len NUL content`.

- [ ] **Step 1: Write the failing test**

`internal/jobs/output_test.go`:

```go
package jobs

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
)

var outputTime = time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)

// readTree returns every file under root as slash-separated relative path → content.
func readTree(t *testing.T, root string) map[string]string {
	t.Helper()
	tree := map[string]string{}
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		tree[filepath.ToSlash(rel)] = string(data)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return tree
}

func TestWriteExportCreatesTimestampedDir(t *testing.T) {
	out := filepath.Join(t.TempDir(), "dwarpal-out")
	at := time.Date(2026, 12, 8, 17, 30, 5, 999, time.FixedZone("IST", 5*3600+1800))
	dir, err := writeExport(out, at, map[string][]byte{"a/b.txt": []byte("b\n")})
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(out, "export-20261208T120005Z"); dir != want {
		t.Errorf("dir = %s, want %s", dir, want)
	}
	if diff := cmp.Diff(map[string]string{"a/b.txt": "b\n"}, readTree(t, dir)); diff != "" {
		t.Errorf("tree (-want +got):\n%s", diff)
	}
	for path, want := range map[string]os.FileMode{out: 0o700, dir: 0o700, filepath.Join(dir, "a"): 0o700, filepath.Join(dir, "a", "b.txt"): 0o600} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm(); got != want {
			t.Errorf("%s mode = %o, want %o", path, got, want)
		}
	}
}

func TestWriteExportKeepsEarlierExports(t *testing.T) {
	out := filepath.Join(t.TempDir(), "dwarpal-out")
	first, err := writeExport(out, outputTime, map[string][]byte{"x.txt": []byte("1")})
	if err != nil {
		t.Fatal(err)
	}
	second, err := writeExport(out, outputTime.Add(time.Second), map[string][]byte{"x.txt": []byte("2")})
	if err != nil {
		t.Fatal(err)
	}
	if got := readTree(t, first)["x.txt"]; got != "1" {
		t.Errorf("first export changed: x.txt = %q", got)
	}
	if got := readTree(t, second)["x.txt"]; got != "2" {
		t.Errorf("second export: x.txt = %q", got)
	}
	entries, err := os.ReadDir(out)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		t.Errorf("out holds %v, want only the two export folders (no .tmp-*)", entries)
	}
}

func TestWriteExportRefusesExistingTimestamp(t *testing.T) {
	out := filepath.Join(t.TempDir(), "dwarpal-out")
	dir, err := writeExport(out, outputTime, map[string][]byte{"x.txt": []byte("1")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := writeExport(out, outputTime, map[string][]byte{"x.txt": []byte("2")}); !errors.Is(err, ErrExportExists) {
		t.Fatalf("err = %v, want ErrExportExists", err)
	}
	if got := readTree(t, dir)["x.txt"]; got != "1" {
		t.Errorf("existing export overwritten: x.txt = %q", got)
	}
}

func TestWriteExportKeepsExistingOutDirMode(t *testing.T) {
	out := t.TempDir()
	if err := os.Chmod(out, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := writeExport(out, outputTime, nil); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(out)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0o755 {
		t.Errorf("existing --out mode changed to %o", got)
	}
}

func TestWriteExportRejectsUnsafePaths(t *testing.T) {
	for _, rel := range []string{"../escape", "/abs", ""} {
		out := filepath.Join(t.TempDir(), "o")
		if _, err := writeExport(out, outputTime, map[string][]byte{rel: nil}); err == nil {
			t.Errorf("writeExport accepted %q", rel)
		}
		entries, err := os.ReadDir(out)
		if err != nil {
			t.Fatal(err)
		}
		if len(entries) != 0 {
			t.Errorf("writeExport(%q) left %v behind", rel, entries)
		}
	}
}

func TestContentSHAIsOrderIndependentAndPathSensitive(t *testing.T) {
	a := contentSHA(map[string][]byte{"x": []byte("1"), "y": []byte("2")})
	b := contentSHA(map[string][]byte{"y": []byte("2"), "x": []byte("1")})
	c := contentSHA(map[string][]byte{"x": []byte("12")})
	if a != b || a == c || len(a) != 64 {
		t.Errorf("contentSHA: a=%s b=%s c=%s", a, b, c)
	}
}
```

- [ ] **Step 2: Run the test and watch it fail**

Run: `CGO_ENABLED=0 go test ./internal/jobs/ -run 'TestWriteExport|TestContentSHA'`
Expected: FAIL to build: `undefined: writeExport`, `undefined: ErrExportExists`, `undefined: contentSHA`.

- [ ] **Step 3: Write the implementation**

`internal/jobs/output.go`:

```go
package jobs

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"time"
)

// exportDirLayout names each export folder: export-20261208T120000Z.
const exportDirLayout = "20060102T150405Z"

// ErrExportExists means --out already holds an export with the same timestamp.
var ErrExportExists = errors.New("an export with this timestamp already exists in --out")

// writeExport writes files (slash-separated relative path → content) into a temp directory
// <outDir>/.tmp-*, then renames it to <outDir>/export-<at as UTC>. Temp dir and target share a
// filesystem, so the rename also works when outDir is a bind mount. Earlier exports are never
// touched. Directories are 0700 and files 0600: the company file can hold the ingest token.
func writeExport(outDir string, at time.Time, files map[string][]byte) (dir string, err error) {
	if err := os.MkdirAll(outDir, 0o700); err != nil {
		return "", fmt.Errorf("write export: %w", err)
	}
	dir = filepath.Join(outDir, "export-"+at.UTC().Format(exportDirLayout))
	if _, err := os.Lstat(dir); err == nil {
		return "", fmt.Errorf("write export: %s: %w", dir, ErrExportExists)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return "", fmt.Errorf("write export: %w", err)
	}

	tmp, err := os.MkdirTemp(outDir, ".tmp-*")
	if err != nil {
		return "", fmt.Errorf("write export: %w", err)
	}
	defer func() {
		if rmErr := os.RemoveAll(tmp); rmErr != nil && err == nil {
			err = fmt.Errorf("write export: clean temp dir: %w", rmErr)
		}
	}()
	for _, rel := range slices.Sorted(maps.Keys(files)) {
		if !filepath.IsLocal(filepath.FromSlash(rel)) {
			return "", fmt.Errorf("write export: unsafe path %q", rel)
		}
		path := filepath.Join(tmp, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return "", fmt.Errorf("write export: %w", err)
		}
		if err := os.WriteFile(path, files[rel], 0o600); err != nil {
			return "", fmt.Errorf("write export: %w", err)
		}
	}
	if err := os.Rename(tmp, dir); err != nil {
		return "", fmt.Errorf("write export: %w", err)
	}
	return dir, nil
}

// contentSHA is sha256 over every written file in path order: path, NUL, length, NUL, content.
func contentSHA(files map[string][]byte) string {
	h := sha256.New()
	for _, rel := range slices.Sorted(maps.Keys(files)) {
		fmt.Fprintf(h, "%s\x00%d\x00", rel, len(files[rel]))
		h.Write(files[rel])
	}
	return hex.EncodeToString(h.Sum(nil))
}
```

- [ ] **Step 4: Run the tests and watch them pass**

Run: `CGO_ENABLED=0 go test ./internal/jobs/`
Expected: `ok`.

- [ ] **Step 5: Commit**

```bash
git add internal/jobs/output.go internal/jobs/output_test.go
git commit -m "feat(jobs): write each export to a timestamped folder via temp dir and rename"
```

---

## Task 10: `jobs.Export`

**Files:**
- Create: `internal/jobs/export.go`, `internal/jobs/history.go`
- Create: `internal/jobs/golden_test.go`
- Test: `internal/jobs/export_test.go`
- Create (generated): `internal/jobs/testdata/export_tree.golden`

**Interfaces:**
- Consumes:
  - `LoadExisting`, `Options`, `WithLock`, `ErrLocked`, `effectiveDenyList(config.DenyList)` and the test helpers `writeFile`, `checkout` (Plan 2)
  - `latestSuggestionSet`, `ErrNoSuggestionSet` and the test helpers in `replay_export_helpers_test.go` (Task 4)
  - `writeExport`, `ErrExportExists`, `contentSHA` and the `readTree` test helper (Task 9)
  - `store`: `LatestSuggestionSet` (Plan 2); `LatestReplay`, `SaveExport`, `LatestExport`, `ExportRecord` (Task 3); `CallsSince` (Plan 1)
  - `export.CompanySettings`, `MergeSettings`, `UnifiedDiff`, `HumanRemoved`, `RenderReport`, `Telemetry` (Tasks 6–8)
  - `replay.Run` (Task 1)
  - `config.Config`: `PublicURL`, `DataDir`, `Learn.WindowDays`, `DenyList`
- Produces:
  - `func Export(ctx context.Context, st *store.Store, cfg config.Config, opts ExportOptions) (ExportResult, error)`
  - `type ExportOptions struct{ Options; OutDir string; IngestTokenFile string }`
  - `type ExportResult struct{ Dir string; Files []string; Warnings []string }`. `Dir` is a contract addition (see "Contract notes").
  - `var ErrReplayNotPassed`, plus new sentinels `ErrReposDirRequired`, `ErrPublicURLRequired` and `ErrEmptyIngestToken`
  - `const DefaultOutDir = "dwarpal-out"`
  - `exportHistory(ctx, st, existing) ([]rules.ScopedRule, time.Time, error)`, unexported and reused by Task 11

Algorithm:

1. **Check inputs** before taking the lock. Require `--repos`, then `public_url`, then a non-zero `opts.Now`. Default `OutDir` to `dwarpal-out`.
2. **Take the job lock** (`WithLock(cfg.DataDir, …)`) for everything below.
3. **Replay gate.**
   - No suggestion set at all returns `ErrReplayNotPassed` wrapping `ErrNoSuggestionSet`. An empty store has nothing replayed, so it exits 2 like "never replayed".
   - `LatestReplay(setID)` must exist and be `true`; otherwise return `ErrReplayNotPassed`.
4. **Read inputs.** Read the token file (trimmed; empty → `ErrEmptyIngestToken`), the effective deny list (Plan 2's `effectiveDenyList`), and `LoadExisting` (company file plus discovered repos).
5. **Human-removed rules.** `exportHistory` = `export.HumanRemoved(LatestExport.Exported, existing)`. Each one is dropped from this export and gets one warning.
6. **Undiscovered repos.** Suggestions for repos with no local checkout are skipped, with one warning per repo, sorted.
7. **Fresh replay.** Re-run `replay.Run(window, existing, existing + rules being written)`. If it no longer passes (new rejections since `dwarpal replay`), return `ErrReplayNotPassed`. Its report feeds `report.md`.
8. **Render the files.**
   - The company file from `--company-file` (if given), floor rules, the deny list and telemetry.
   - One merged file per discovered repo that has suggestions, read from `<checkout>/.claude/settings.json`; a missing file is new.
9. **Build `diff.patch`.** It is all diffs in path order, with the ingest token masked as `***`; reviewers paste it into PRs.
10. **Build `report.md`.** `RenderReport(set, freshReport, jobWarnings + companyWarnings)`.
11. **Write and record.** `writeExport(OutDir, Now, files)` creates `<OutDir>/export-<YYYYMMDDTHHMMSSZ>/`. Then `SaveExport{SetID, CreatedAt: Now (UTC), Exported, ContentSHA}`.
    - `Exported` = rules written minus rules already present in the existing files.
    - Deny-list entries are not recorded: the config governs them, not human review.

- [ ] **Step 1: Check what Plan 2 already provides in `internal/jobs`**

Run: `grep -n 'flag.Bool("update"\|func checkGolden\|func effectiveDenyList\|func checkout\|func writeFile' internal/jobs/*.go`
Expected:
- `func effectiveDenyList(cfg config.DenyList) ([]denylist.Entry, error)` in `suggest.go`.
- `func writeFile` and `func checkout` in `repos_test.go`.
- No `update` flag and no `checkGolden`. The `internal/jobs` package has no goldens before this task, so it declares its own flag, as Plan 2's convention says for each package with goldens. If a declaration already exists, reuse it and skip `golden_test.go`.

`internal/jobs/golden_test.go`:

```go
package jobs

import (
	"bytes"
	"flag"
	"os"
	"path/filepath"
	"testing"
)

var update = flag.Bool("update", false, "update golden files")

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
	if !bytes.Equal(got, want) {
		t.Errorf("%s mismatch (run with -update after review)\n--- got ---\n%s\n--- want ---\n%s", name, got, want)
	}
}
```

- [ ] **Step 2: Write the failing test**

`internal/jobs/export_test.go`:

```go
package jobs

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/PramodTKodag/dwarpal/internal/config"
	"github.com/PramodTKodag/dwarpal/internal/rules"
	"github.com/PramodTKodag/dwarpal/internal/store"
)

const frontendSettingsPath = "repos/github.com/acme/frontend/.claude/settings.json"

// exportFixture returns a store and config, a repos dir with a frontend checkout that already
// has a human-written settings file, and an output path that does not exist yet.
func exportFixture(t *testing.T) (st *store.Store, cfg config.Config, reposDir, out string) {
	t.Helper()
	st, cfg = jobFixture(t)
	reposDir = t.TempDir()
	fe := checkout(t, reposDir, "frontend", "https://github.com/acme/frontend.git")
	writeFile(t, filepath.Join(fe, ".claude", "settings.json"),
		`{"model": "sonnet", "permissions": {"allow": ["Bash(make build *)"]}}`+"\n")
	out = filepath.Join(t.TempDir(), "dwarpal-out")
	return st, cfg, reposDir, out
}

func passReplay(t *testing.T, st *store.Store, setID int64) {
	t.Helper()
	if err := st.SaveReplay(t.Context(), setID, true, []byte(`{"passed":true}`)); err != nil {
		t.Fatal(err)
	}
}

func renderTree(tree map[string]string) []byte {
	var b bytes.Buffer
	for _, path := range slices.Sorted(maps.Keys(tree)) {
		fmt.Fprintf(&b, "=== %s ===\n%s", path, tree[path])
	}
	return b.Bytes()
}

func hasWarning(warnings []string, substr string) bool {
	return slices.ContainsFunc(warnings, func(w string) bool { return strings.Contains(w, substr) })
}

func TestExportWritesTreeByteIdenticalOnRerun(t *testing.T) {
	ctx := t.Context()
	st, cfg, reposDir, out := exportFixture(t)
	setID := saveSet(t, st,
		suggestion("c1", companyAllow("git status *")),
		suggestion("f1", repoAllow(frontendRepo, "npm test *")),
		suggestion("b1", repoAllow(backendRepo, "go test *")),
	)
	passReplay(t, st, setID)
	opts := ExportOptions{Options: Options{ReposDir: reposDir, Now: jobNow}, OutDir: out}

	res, err := Export(ctx, st, cfg, opts)
	if err != nil {
		t.Fatalf("Export: %v", err)
	}
	if want := filepath.Join(out, "export-20261208T120000Z"); res.Dir != want {
		t.Errorf("Dir = %s, want %s", res.Dir, want)
	}
	wantFiles := []string{"company/managed-settings.json", "diff.patch", "report.md", frontendSettingsPath}
	if diff := cmp.Diff(wantFiles, res.Files); diff != "" {
		t.Errorf("Files (-want +got):\n%s", diff)
	}
	if !hasWarning(res.Warnings, "Repo github.com/acme/backend has suggestions but no checkout") {
		t.Errorf("no undiscovered-repo warning in %q", res.Warnings)
	}

	first := readTree(t, res.Dir)
	wantRepo := `{
  "model": "sonnet",
  "permissions": {
    "allow": [
      "Bash(make build *)",
      "Bash(npm test *)"
    ]
  }
}
`
	if diff := cmp.Diff(wantRepo, first[frontendSettingsPath]); diff != "" {
		t.Errorf("frontend settings (-want +got):\n%s", diff)
	}
	checkGolden(t, "export_tree.golden", renderTree(first))

	// A second run a second later writes a second folder with the same bytes and keeps the first.
	opts.Now = jobNow.Add(time.Second)
	again, err := Export(ctx, st, cfg, opts)
	if err != nil {
		t.Fatalf("second Export: %v", err)
	}
	if again.Dir == res.Dir {
		t.Fatalf("second export reused %s", res.Dir)
	}
	if diff := cmp.Diff(first, readTree(t, again.Dir)); diff != "" {
		t.Errorf("second export is not byte-identical (-first +second):\n%s", diff)
	}
	if diff := cmp.Diff(first, readTree(t, res.Dir)); diff != "" {
		t.Errorf("second export changed the first folder (-before +after):\n%s", diff)
	}

	rec, err := st.LatestExport(ctx)
	if err != nil {
		t.Fatal(err)
	}
	written := map[string][]byte{}
	for path, content := range first {
		written[path] = []byte(content)
	}
	if rec.SetID != setID || !rec.CreatedAt.Equal(opts.Now) || rec.ContentSHA != contentSHA(written) {
		t.Errorf("export record = %+v; want set %d, created %v, sha %s", rec, setID, opts.Now, contentSHA(written))
	}
	wantExported := rules.Layers{}.Add(companyAllow("git status *")).Add(repoAllow(frontendRepo, "npm test *"))
	if diff := cmp.Diff(wantExported, rec.Exported, cmpopts.EquateEmpty()); diff != "" {
		t.Errorf("recorded rules (-want +got):\n%s", diff)
	}
}

func TestExportSameTimestampRefuses(t *testing.T) {
	ctx := t.Context()
	st, cfg, reposDir, out := exportFixture(t)
	passReplay(t, st, saveSet(t, st, suggestion("f1", repoAllow(frontendRepo, "npm test *"))))
	opts := ExportOptions{Options: Options{ReposDir: reposDir, Now: jobNow}, OutDir: out}
	first, err := Export(ctx, st, cfg, opts)
	if err != nil {
		t.Fatal(err)
	}
	before, err := st.LatestExport(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Export(ctx, st, cfg, opts); !errors.Is(err, ErrExportExists) {
		t.Fatalf("err = %v, want ErrExportExists", err)
	}
	after, err := st.LatestExport(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff(before, after, cmpopts.EquateEmpty()); diff != "" {
		t.Errorf("a refused export was recorded (-before +after):\n%s", diff)
	}
	entries, err := os.ReadDir(out)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != filepath.Base(first.Dir) {
		t.Errorf("out holds %v, want only %s", entries, filepath.Base(first.Dir))
	}
}

func TestExportRefuses(t *testing.T) {
	seedSet := func(t *testing.T, st *store.Store) int64 {
		return saveSet(t, st, suggestion("f1", repoAllow(frontendRepo, "npm test *")))
	}
	seedPassed := func(t *testing.T, st *store.Store) { passReplay(t, st, seedSet(t, st)) }
	keepConfig := func(*config.Config) {}
	tests := []struct {
		name     string
		seed     func(t *testing.T, st *store.Store)
		mutate   func(cfg *config.Config)
		noRepos  bool
		wantErrs []error
	}{
		{"no --repos", seedPassed, keepConfig, true, []error{ErrReposDirRequired}},
		{"no public_url", seedPassed, func(c *config.Config) { c.PublicURL = "" }, false, []error{ErrPublicURLRequired}},
		// An empty store has nothing replayed: exit 2, the same as "never replayed".
		{"no suggestion set", func(*testing.T, *store.Store) {}, keepConfig, false, []error{ErrReplayNotPassed, ErrNoSuggestionSet}},
		{"never replayed", func(t *testing.T, st *store.Store) { seedSet(t, st) }, keepConfig, false, []error{ErrReplayNotPassed}},
		{"replay failed", func(t *testing.T, st *store.Store) {
			if err := st.SaveReplay(t.Context(), seedSet(t, st), false, []byte(`{}`)); err != nil {
				t.Fatal(err)
			}
		}, keepConfig, false, []error{ErrReplayNotPassed}},
		{"history turned over-broad after replay", func(t *testing.T, st *store.Store) {
			seedPassed(t, st)
			upsert(t, st, rejectedBash("toolu_r", "u1", frontendRepo, "npm test --watch"))
		}, keepConfig, false, []error{ErrReplayNotPassed}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			st, cfg, reposDir, out := exportFixture(t)
			tt.seed(t, st)
			tt.mutate(&cfg)
			opts := ExportOptions{Options: Options{ReposDir: reposDir, Now: jobNow}, OutDir: out}
			if tt.noRepos {
				opts.ReposDir = ""
			}
			_, err := Export(t.Context(), st, cfg, opts)
			for _, want := range tt.wantErrs {
				if !errors.Is(err, want) {
					t.Errorf("err = %v, want it to wrap %v", err, want)
				}
			}
			if _, err := os.Stat(out); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("output written despite refusal (stat err %v)", err)
			}
			if _, err := st.LatestExport(t.Context()); !errors.Is(err, store.ErrNotFound) {
				t.Errorf("export recorded despite refusal (err %v)", err)
			}
		})
	}
}

func TestExportRequiresNow(t *testing.T) {
	st, cfg, reposDir, out := exportFixture(t)
	passReplay(t, st, saveSet(t, st))
	if _, err := Export(t.Context(), st, cfg, ExportOptions{Options: Options{ReposDir: reposDir}, OutDir: out}); err == nil {
		t.Fatal("Export accepted a zero Now")
	}
}

func TestExportPutsTokenOnlyInCompanyFile(t *testing.T) {
	st, cfg, reposDir, out := exportFixture(t)
	passReplay(t, st, saveSet(t, st, suggestion("f1", repoAllow(frontendRepo, "npm test *"))))
	tokenFile := filepath.Join(t.TempDir(), "ingest-token")
	writeFile(t, tokenFile, "dwp_secret_token\n")

	res, err := Export(t.Context(), st, cfg, ExportOptions{
		Options: Options{ReposDir: reposDir, Now: jobNow}, OutDir: out, IngestTokenFile: tokenFile,
	})
	if err != nil {
		t.Fatal(err)
	}
	tree := readTree(t, res.Dir)
	if !strings.Contains(tree["company/managed-settings.json"], `"OTEL_EXPORTER_OTLP_HEADERS": "Authorization=Bearer dwp_secret_token"`) {
		t.Errorf("company file lacks the ingest header:\n%s", tree["company/managed-settings.json"])
	}
	for path, content := range tree {
		if path != "company/managed-settings.json" && strings.Contains(content, "dwp_secret_token") {
			t.Errorf("token leaked into %s", path)
		}
	}
	if !strings.Contains(tree["diff.patch"], "Authorization=Bearer ***") {
		t.Errorf("diff.patch does not show the masked header:\n%s", tree["diff.patch"])
	}
	if hasWarning(res.Warnings, "No ingest token was given") {
		t.Errorf("missing-token warning despite --ingest-token-file")
	}
}

func TestExportRejectsEmptyTokenFile(t *testing.T) {
	st, cfg, reposDir, out := exportFixture(t)
	passReplay(t, st, saveSet(t, st, suggestion("f1", repoAllow(frontendRepo, "npm test *"))))
	tokenFile := filepath.Join(t.TempDir(), "ingest-token")
	writeFile(t, tokenFile, " \n")
	_, err := Export(t.Context(), st, cfg, ExportOptions{
		Options: Options{ReposDir: reposDir, Now: jobNow}, OutDir: out, IngestTokenFile: tokenFile,
	})
	if !errors.Is(err, ErrEmptyIngestToken) {
		t.Fatalf("err = %v, want ErrEmptyIngestToken", err)
	}
}

func TestExportDoesNotReaddHumanRemovedRules(t *testing.T) {
	ctx := t.Context()
	st, cfg, reposDir, out := exportFixture(t)
	passReplay(t, st, saveSet(t, st,
		suggestion("f1", repoAllow(frontendRepo, "npm test *")),
		suggestion("f2", repoAllow(frontendRepo, "npm run lint *")),
	))
	opts := ExportOptions{Options: Options{ReposDir: reposDir, Now: jobNow}, OutDir: out}
	if _, err := Export(ctx, st, cfg, opts); err != nil {
		t.Fatal(err)
	}

	// The team copies the exported file into the repo, then deletes one rule in review.
	writeFile(t, filepath.Join(reposDir, "frontend", ".claude", "settings.json"),
		`{"model": "sonnet", "permissions": {"allow": ["Bash(make build *)", "Bash(npm test *)"]}}`+"\n")

	opts.Now = jobNow.Add(time.Hour)
	res, err := Export(ctx, st, cfg, opts)
	if err != nil {
		t.Fatal(err)
	}
	if repo := readTree(t, res.Dir)[frontendSettingsPath]; strings.Contains(repo, "npm run lint") {
		t.Errorf("human-removed rule re-added:\n%s", repo)
	}
	if !hasWarning(res.Warnings, "Bash(npm run lint *) was removed by a human") {
		t.Errorf("no human-removed warning in %q", res.Warnings)
	}
	rec, err := st.LatestExport(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got := rec.Exported.Rules(); len(got) != 0 {
		t.Errorf("recorded rules = %v, want none (npm test already present, lint removed)", got)
	}
}

func TestExportStopsOnUnmergeableRepoFile(t *testing.T) {
	st, cfg, reposDir, out := exportFixture(t)
	writeFile(t, filepath.Join(reposDir, "frontend", ".claude", "settings.json"), "// comment\n{}\n")
	passReplay(t, st, saveSet(t, st, suggestion("f1", repoAllow(frontendRepo, "npm test *"))))
	_, err := Export(t.Context(), st, cfg, ExportOptions{
		Options: Options{ReposDir: reposDir, Now: jobNow}, OutDir: out,
	})
	if err == nil {
		t.Fatal("Export accepted a settings file with comments")
	}
	if _, statErr := os.Stat(out); !errors.Is(statErr, fs.ErrNotExist) {
		t.Errorf("output written despite the error")
	}
}

func TestExportHoldsJobLock(t *testing.T) {
	st, cfg, reposDir, out := exportFixture(t)
	passReplay(t, st, saveSet(t, st))
	err := WithLock(cfg.DataDir, func() error {
		_, err := Export(t.Context(), st, cfg, ExportOptions{Options: Options{ReposDir: reposDir, Now: jobNow}, OutDir: out})
		return err
	})
	if !errors.Is(err, ErrLocked) {
		t.Fatalf("Export inside another job: err = %v, want ErrLocked", err)
	}
}

func TestRepoOutPath(t *testing.T) {
	got, err := repoOutPath("github.com/acme/frontend")
	if err != nil || got != frontendSettingsPath {
		t.Errorf("repoOutPath = %q, %v", got, err)
	}
	for _, bad := range []string{"", "frontend", "github.com/../etc", "github.com//x", `github.com/a\b/c`, "c:/x/y"} {
		if _, err := repoOutPath(bad); err == nil {
			t.Errorf("repoOutPath(%q) accepted an unsafe path", bad)
		}
	}
}
```

- [ ] **Step 3: Run the test and watch it fail**

Run: `CGO_ENABLED=0 go test ./internal/jobs/ -run 'TestExport|TestRepoOutPath'`
Expected: FAIL to build: `undefined: Export`, `undefined: ExportOptions`, `undefined: ErrReposDirRequired`, `undefined: repoOutPath`.

- [ ] **Step 4: Write `history.go`**

`internal/jobs/history.go`:

```go
package jobs

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/PramodTKodag/dwarpal/internal/export"
	"github.com/PramodTKodag/dwarpal/internal/rules"
	"github.com/PramodTKodag/dwarpal/internal/store"
)

// exportHistory returns the rules a human removed since the last export and when that export ran.
// Both are zero when nothing was exported yet.
func exportHistory(ctx context.Context, st *store.Store, existing rules.Layers) ([]rules.ScopedRule, time.Time, error) {
	rec, err := st.LatestExport(ctx)
	if errors.Is(err, store.ErrNotFound) {
		return nil, time.Time{}, nil
	}
	if err != nil {
		return nil, time.Time{}, fmt.Errorf("export history: %w", err)
	}
	return export.HumanRemoved(rec.Exported, existing), rec.CreatedAt, nil
}
```

- [ ] **Step 5: Write `export.go`**

`internal/jobs/export.go`:

```go
package jobs

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/PramodTKodag/dwarpal/internal/config"
	"github.com/PramodTKodag/dwarpal/internal/denylist"
	"github.com/PramodTKodag/dwarpal/internal/export"
	"github.com/PramodTKodag/dwarpal/internal/learn"
	"github.com/PramodTKodag/dwarpal/internal/replay"
	"github.com/PramodTKodag/dwarpal/internal/rules"
	"github.com/PramodTKodag/dwarpal/internal/store"
)

// DefaultOutDir is where export writes when --out is not given.
const DefaultOutDir = "dwarpal-out"

// Output file paths, relative to the output directory.
const (
	companyOutPath = "company/managed-settings.json"
	diffOutPath    = "diff.patch"
	reportOutPath  = "report.md"
)

type ExportOptions struct {
	Options
	OutDir          string // default "dwarpal-out"
	IngestTokenFile string
}

type ExportResult struct {
	Dir      string   // the new export folder: <OutDir>/export-<YYYYMMDDTHHMMSSZ>
	Files    []string // slash-separated, relative to Dir, sorted
	Warnings []string
}

var (
	ErrReplayNotPassed   = errors.New("latest replay of the current suggestion set has not passed")
	ErrReposDirRequired  = errors.New("export needs --repos")
	ErrPublicURLRequired = errors.New("export needs public_url in the config")
	ErrEmptyIngestToken  = errors.New("ingest token file is empty")
)

// Export writes the company file, one merged settings file per discovered repo, diff.patch and
// report.md for the latest suggestion set into a new <OutDir>/export-<timestamp> folder. It
// refuses unless the latest replay of that set passed and a fresh replay with the exact rules
// being written still passes. It holds the job lock for the whole run.
func Export(ctx context.Context, st *store.Store, cfg config.Config, opts ExportOptions) (ExportResult, error) {
	if opts.ReposDir == "" {
		return ExportResult{}, ErrReposDirRequired
	}
	if cfg.PublicURL == "" {
		return ExportResult{}, ErrPublicURLRequired
	}
	if opts.Now.IsZero() {
		return ExportResult{}, errors.New("export: options.Now is required")
	}
	if opts.OutDir == "" {
		opts.OutDir = DefaultOutDir
	}
	var res ExportResult
	err := WithLock(cfg.DataDir, func() error {
		var err error
		res, err = exportLatest(ctx, st, cfg, opts)
		return err
	})
	if err != nil {
		return ExportResult{}, fmt.Errorf("export: %w", err)
	}
	return res, nil
}

func exportLatest(ctx context.Context, st *store.Store, cfg config.Config, opts ExportOptions) (ExportResult, error) {
	set, setID, err := latestSuggestionSet(ctx, st)
	if errors.Is(err, ErrNoSuggestionSet) {
		return ExportResult{}, fmt.Errorf("%w: %w", ErrReplayNotPassed, err)
	}
	if err != nil {
		return ExportResult{}, err
	}
	if err := requirePassedReplay(ctx, st, setID); err != nil {
		return ExportResult{}, err
	}
	token, err := readIngestToken(opts.IngestTokenFile)
	if err != nil {
		return ExportResult{}, err
	}
	deny, err := effectiveDenyList(cfg.DenyList)
	if err != nil {
		return ExportResult{}, err
	}
	existing, checkouts, err := LoadExisting(ctx, opts.Options)
	if err != nil {
		return ExportResult{}, err
	}
	humanRemoved, _, err := exportHistory(ctx, st, existing)
	if err != nil {
		return ExportResult{}, err
	}

	plan := planExport(set, existing, checkouts, humanRemoved)
	since := opts.Now.AddDate(0, 0, -cfg.Learn.WindowDays)
	rep, err := replay.Run(st.CallsSince(ctx, since), existing, plan.proposed)
	if err != nil {
		return ExportResult{}, err
	}
	if !rep.Passed() {
		return ExportResult{}, fmt.Errorf("%d over-broad rules against current history: %w",
			len(rep.OverBroad), ErrReplayNotPassed)
	}

	tel := export.Telemetry{Endpoint: cfg.PublicURL, IngestToken: token}
	files, diffs, companyWarnings, err := renderSettings(plan, opts.CompanyFile, deny, tel)
	if err != nil {
		return ExportResult{}, err
	}
	warnings := slices.Concat(plan.warnings, companyWarnings)
	files[diffOutPath] = []byte(maskToken(strings.Join(diffs, ""), token))
	files[reportOutPath] = export.RenderReport(set, rep, warnings)

	dir, err := writeExport(opts.OutDir, opts.Now, files)
	if err != nil {
		return ExportResult{}, err
	}
	rec := store.ExportRecord{
		SetID:      setID,
		CreatedAt:  opts.Now.UTC(),
		Exported:   plan.exported,
		ContentSHA: contentSHA(files),
	}
	if err := st.SaveExport(ctx, rec); err != nil {
		return ExportResult{}, err
	}
	return ExportResult{Dir: dir, Files: slices.Sorted(maps.Keys(files)), Warnings: warnings}, nil
}

func requirePassedReplay(ctx context.Context, st *store.Store, setID int64) error {
	passed, err := st.LatestReplay(ctx, setID)
	if errors.Is(err, store.ErrNotFound) {
		return fmt.Errorf("run dwarpal replay first: %w", ErrReplayNotPassed)
	}
	if err != nil {
		return err
	}
	if !passed {
		return ErrReplayNotPassed
	}
	return nil
}

// exportPlan is what one export writes, decided before any file is rendered.
type exportPlan struct {
	write     rules.Layers      // suggestion rules going into files: company + discovered repos
	proposed  rules.Layers      // existing + write; what replay checks
	exported  rules.Layers      // write minus rules already in the files; recorded in state.db
	checkouts map[string]string // normalized repo → checkout path
	warnings  []string
}

// planExport drops human-removed rules and rules for repos with no local checkout.
func planExport(set learn.SuggestionSet, existing rules.Layers, checkouts map[string]string, humanRemoved []rules.ScopedRule) exportPlan {
	p := exportPlan{proposed: existing, checkouts: checkouts}
	removed := map[rules.ScopedRule]bool{}
	for _, r := range humanRemoved {
		removed[r] = true
		p.warnings = append(p.warnings, fmt.Sprintf(
			"%s was removed by a human after the last export; Dwarpal does not add it again.", ruleLabel(r)))
	}
	present := map[rules.ScopedRule]bool{}
	for _, r := range existing.Rules() {
		present[r] = true
	}
	undiscovered := map[string]bool{}
	for _, s := range set.Suggestions {
		r := s.Rule
		if removed[r] {
			continue
		}
		if r.Scope.Kind == rules.ScopeRepo {
			if _, ok := checkouts[r.Scope.Repo]; !ok {
				undiscovered[r.Scope.Repo] = true
				continue
			}
		}
		p.write = p.write.Add(r)
		p.proposed = p.proposed.Add(r)
		if !present[r] {
			p.exported = p.exported.Add(r)
		}
	}
	for _, repo := range slices.Sorted(maps.Keys(undiscovered)) {
		p.warnings = append(p.warnings, fmt.Sprintf(
			"Repo %s has suggestions but no checkout under --repos; its rules were not exported.", repo))
	}
	return p
}

// renderSettings renders the company file and one settings file per repo that gets new rules.
func renderSettings(p exportPlan, companyFile string, deny []denylist.Entry, tel export.Telemetry) (files map[string][]byte, diffs, warnings []string, err error) {
	files = map[string][]byte{}
	companyOld, err := readCompanyFile(companyFile)
	if err != nil {
		return nil, nil, nil, err
	}
	companyNew, warnings, err := export.CompanySettings(companyOld, p.write.Company, deny, tel)
	if err != nil {
		return nil, nil, nil, err
	}
	files[companyOutPath] = companyNew
	diffs = append(diffs, export.UnifiedDiff(companyOutPath, companyOld, companyNew))

	for _, repo := range slices.Sorted(maps.Keys(p.write.Repos)) {
		rel, err := repoOutPath(repo)
		if err != nil {
			return nil, nil, nil, err
		}
		old, err := readOptional(filepath.Join(p.checkouts[repo], ".claude", "settings.json"))
		if err != nil {
			return nil, nil, nil, err
		}
		merged, err := export.MergeSettings(old, p.write.Repos[repo])
		if err != nil {
			return nil, nil, nil, fmt.Errorf("repo %s: %w", repo, err)
		}
		files[rel] = merged
		diffs = append(diffs, export.UnifiedDiff(rel, old, merged))
	}
	return files, diffs, warnings, nil
}

// repoOutPath maps "host/owner/name" to "repos/host/owner/name/.claude/settings.json" and refuses
// anything that could escape the output directory.
func repoOutPath(repo string) (string, error) {
	segments := strings.Split(repo, "/")
	if len(segments) < 2 {
		return "", fmt.Errorf("repo %q: not a host/owner/name path", repo)
	}
	for _, s := range segments {
		if s == "" || s == "." || s == ".." || strings.ContainsAny(s, `\:`) {
			return "", fmt.Errorf("repo %q: unsafe path segment", repo)
		}
	}
	return "repos/" + repo + "/.claude/settings.json", nil
}

func readCompanyFile(path string) ([]byte, error) {
	if path == "" {
		return nil, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("company file: %w", err)
	}
	return data, nil
}

// readOptional returns nil for a missing file.
func readOptional(path string) ([]byte, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	return data, nil
}

func readIngestToken(path string) (string, error) {
	if path == "" {
		return "", nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("ingest token file: %w", err)
	}
	token := string(bytes.TrimSpace(data))
	if token == "" {
		return "", ErrEmptyIngestToken
	}
	return token, nil
}

// maskToken keeps the ingest token out of diff.patch, which reviewers paste into PRs and chats.
func maskToken(diff, token string) string {
	if token == "" {
		return diff
	}
	return strings.ReplaceAll(diff, token, "***")
}

func ruleLabel(r rules.ScopedRule) string {
	scope := "company"
	if r.Scope.Kind == rules.ScopeRepo {
		scope = "repo " + r.Scope.Repo
	}
	return fmt.Sprintf("Rule %s %s %s", scope, r.Behavior, r.Rule.String())
}
```

- [ ] **Step 6: Generate the golden and review it**

Run: `CGO_ENABLED=0 go test ./internal/jobs/ -run TestExportWritesTreeByteIdenticalOnRerun -update && CGO_ENABLED=0 go test ./internal/jobs/`
Expected: `ok` twice.

Review `internal/jobs/testdata/export_tree.golden`. It must have exactly these sections, in this order:

1. `=== company/managed-settings.json ===`:
   - `permissions.allow` = `["Bash(git status *)"]`.
   - `permissions.deny` = the Plan 2 built-in deny list, sorted.
   - `env` = the six telemetry keys with endpoint `https://dwarpal.example.test`, and no `OTEL_EXPORTER_OTLP_HEADERS`.
2. `=== diff.patch ===`:
   - The company diff starts `--- /dev/null`.
   - Then the frontend diff, `--- a/repos/github.com/acme/frontend/.claude/settings.json`, adding `"Bash(npm test *)"` and reformatting the human file.
3. `=== report.md ===`:
   - Replay: `| Result | Passed |`.
   - Three rows under "Rules added".
   - Warnings, in order: the backend undiscovered warning, the missing-token warning, then the three static warnings.
   - It ends with the "Shipping" and "Running the next export" sections from Task 8.
4. `=== repos/github.com/acme/frontend/.claude/settings.json ===`: as asserted in the test.

There is no `.tmp-*` entry and no marker file.

- [ ] **Step 7: Commit**

```bash
git add internal/jobs/
git commit -m "feat(jobs): export reviewed settings files behind the replay gate"
```

---

## Task 11: Feed human removals and last export time into `jobs.Suggest`

**Files:**
- Modify: `internal/jobs/suggest.go`
- Test: `internal/jobs/suggest_history_test.go`

**Interfaces:**
- Consumes:
  - `exportHistory` (Task 10); `Export` (Task 10); `Suggest` (Plan 2)
  - `learn.Params.HumanRemoved`, `learn.Params.LastExportAt` (Plan 2)
- Produces: `Suggest` now passes the human-removed rules and the last export time to `learn.Learn`. It never re-suggests a rule a human deleted after export (design.md section 4, gate 4), and drift counts from the last export.

- [ ] **Step 1: Find where `Suggest` builds `learn.Params`**

Run: `grep -n "learn.Params{\|HumanRemoved\|LastExportAt\|LoadExisting" internal/jobs/suggest.go`
Expected: inside the `WithLock(cfg.DataDir, func() error {` closure, `existing, _, err := LoadExisting(ctx, opts)`, then one `learn.Params{` literal ending with the comment `// HumanRemoved and LastExportAt come from export history; …`.

- [ ] **Step 2: Write the failing test**

`internal/jobs/suggest_history_test.go`:

```go
package jobs

import (
	"fmt"
	"path/filepath"
	"testing"

	"github.com/PramodTKodag/dwarpal/internal/config"
	"github.com/PramodTKodag/dwarpal/internal/rules"
	"github.com/PramodTKodag/dwarpal/internal/toolcall"
)

func TestSuggestSkipsRulesHumansRemovedAfterExport(t *testing.T) {
	ctx := t.Context()
	st, cfg, reposDir, out := exportFixture(t)
	var calls []toolcall.Call
	for i, user := range []string{"u1", "u2"} {
		for j, command := range []string{"npm test --ci", "npm run lint"} {
			for k := range 2 {
				calls = append(calls, approvedBash(fmt.Sprintf("toolu_%d_%d_%d", i, j, k), user, frontendRepo, command))
			}
		}
	}
	upsert(t, st, calls...)
	cfg.Learn = config.Learn{WindowDays: 30, MinDevelopers: 1, MinCalls: 1, MinFilesForDirGlob: 5, CompanyFloorMinRepos: 3}
	opts := Options{ReposDir: reposDir, Now: jobNow}

	set, setID, err := Suggest(ctx, st, cfg, opts)
	if err != nil {
		t.Fatalf("Suggest: %v", err)
	}
	var learned []rules.ScopedRule
	for _, s := range set.Suggestions {
		if s.Rule.Scope.Repo == frontendRepo && s.Rule.Behavior == rules.Allow {
			learned = append(learned, s.Rule)
		}
	}
	if len(learned) < 2 {
		t.Fatalf("Suggest learned %v; this test needs two frontend allow rules", learned)
	}
	passReplay(t, st, setID)
	if _, err := Export(ctx, st, cfg, ExportOptions{Options: opts, OutDir: out}); err != nil {
		t.Fatalf("Export: %v", err)
	}

	kept, removed := learned[0], learned[1]
	writeFile(t, filepath.Join(reposDir, "frontend", ".claude", "settings.json"),
		fmt.Sprintf(`{"permissions": {"allow": [%q, %q]}}`+"\n", "Bash(make build *)", kept.Rule.String()))

	again, _, err := Suggest(ctx, st, cfg, opts)
	if err != nil {
		t.Fatalf("second Suggest: %v", err)
	}
	for _, s := range again.Suggestions {
		if s.Rule == removed {
			t.Errorf("Suggest re-suggested %v, which a human removed after export", removed)
		}
	}
}
```

- [ ] **Step 3: Run the test and watch it fail**

Run: `CGO_ENABLED=0 go test ./internal/jobs/ -run TestSuggestSkipsRulesHumansRemovedAfterExport`
Expected: FAIL: `Suggest re-suggested {...npm run lint...}`. `Suggest` doesn't pass `HumanRemoved` yet.

- [ ] **Step 4: Wire it in**

In `internal/jobs/suggest.go`, inside the `WithLock` closure, directly after the `LoadExisting` error check, add:

```go
		humanRemoved, lastExportAt, err := exportHistory(ctx, st, existing)
		if err != nil {
			return err
		}
```

The closure's errors are already wrapped as `suggest: …` by `Suggest`. Reading history inside the lock means an export can't land between reading it and saving the set.

In the `learn.Params{...}` literal, replace the two-line `// HumanRemoved and LastExportAt come from export history; …` comment with:

```go
			HumanRemoved:         humanRemoved,
			LastExportAt:         lastExportAt,
```

- [ ] **Step 5: Run the tests and watch them pass**

Run: `CGO_ENABLED=0 go test ./internal/jobs/`
Expected: `ok`, including Plan 2's `Suggest` tests: with no export, `exportHistory` returns zero values, so nothing changes for them.

- [ ] **Step 6: Commit**

```bash
git add internal/jobs/suggest.go internal/jobs/suggest_history_test.go
git commit -m "feat(jobs): never re-suggest rules a human removed after export"
```

---

## Task 12: `export` command and end-to-end test

**Files:**
- Create: `cmd/dwarpal/export.go`
- Modify: `cmd/dwarpal/root.go` (register `export`), `cmd/dwarpal/main.go` (complete the exit-code-2 case)
- Test: `cmd/dwarpal/export_test.go`, `cmd/dwarpal/e2e_test.go`

**Interfaces:**
- Consumes:
  - `globals`, `(*globals).loadConfig`, `(*globals).logger`, `code` and the `runCLI` test helper (Plan 1)
  - the `suggestFixture` test helper, which seeds `testdata/traces/basic.jsonl` shifted to now (Plan 2, `cmd/dwarpal/suggest_test.go`)
  - `writeJobConfig`, `seedReplayState` (Task 5)
  - `jobs.Export`, `jobs.ExportOptions`, `jobs.DefaultOutDir`, `jobs.ErrReplayNotPassed` (Task 10)
  - `export.BinaryExportCommand`, `export.ComposeExportCommand` (Task 8)
  - `rules.FromSettingsJSON` (Plan 2)
- Produces: `dwarpal export --repos DIR [--company-file FILE] [--ingest-token-file FILE] [--out DIR]`.
  - It prints one `wrote <export dir>/<file>` line per file to stdout and logs one warning line per warning to stderr.
  - It exits 2 on `jobs.ErrReplayNotPassed`, including on an empty store.
  - Its help shows the output layout and both invocations: the binary one and the Docker Compose one.

The end-to-end test reuses Plan 2's shared trace `testdata/traces/basic.jsonl` through `suggestFixture`, so suggest learns exactly the rules Plan 2's `suggest.golden` pins. The container end-to-end test (Task 13) covers the real ingest path over TLS.

- [ ] **Step 1: Write the failing command tests**

`cmd/dwarpal/export_test.go`:

```go
package main

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/PramodTKodag/dwarpal/internal/export"
	"github.com/PramodTKodag/dwarpal/internal/jobs"
)

func TestExportCommandRequiresRepos(t *testing.T) {
	cfg, dataDir := writeJobConfig(t)
	seedReplayState(t, dataDir)
	r := runCLI(t, nil, "--config", cfg, "export")
	if r.err == nil || code(r.err) != 1 {
		t.Fatalf("err = %v (code %d), want a required-flag error with exit code 1", r.err, code(r.err))
	}
}

func TestExportCommandBeforeReplayExitsTwo(t *testing.T) {
	cfg, dataDir := writeJobConfig(t)
	seedReplayState(t, dataDir)
	r := runCLI(t, nil, "--config", cfg, "export", "--repos", t.TempDir(), "--out", filepath.Join(t.TempDir(), "out"))
	if !errors.Is(r.err, jobs.ErrReplayNotPassed) {
		t.Fatalf("err = %v, want ErrReplayNotPassed", r.err)
	}
	if got := code(r.err); got != 2 {
		t.Errorf("code(err) = %d, want 2", got)
	}
}

// An empty store (suggest never ran) has nothing replayed, so export exits 2, not 1.
func TestExportCommandOnEmptyStoreExitsTwo(t *testing.T) {
	cfg, _ := writeJobConfig(t)
	r := runCLI(t, nil, "--config", cfg, "export", "--repos", t.TempDir(), "--out", filepath.Join(t.TempDir(), "out"))
	if !errors.Is(r.err, jobs.ErrReplayNotPassed) || !errors.Is(r.err, jobs.ErrNoSuggestionSet) {
		t.Fatalf("err = %v, want ErrReplayNotPassed wrapping ErrNoSuggestionSet", r.err)
	}
	if got := code(r.err); got != 2 {
		t.Errorf("code(err) = %d, want 2", got)
	}
}

func TestExportCommandHelpShowsBothInvocations(t *testing.T) {
	r := runCLI(t, map[string]string{"DWARPAL_CONFIG": "/nonexistent/dwarpal.yaml"}, "export", "--help")
	if r.err != nil {
		t.Fatalf("export --help: %v", r.err)
	}
	for _, want := range []string{
		"export-<YYYYMMDDTHHMMSSZ>",
		"repos/<host>/<owner>/<repo>/.claude/settings.json",
		export.BinaryExportCommand,
		export.ComposeExportCommand,
	} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("help lacks %q:\n%s", want, r.stdout)
		}
	}
}
```

- [ ] **Step 2: Run them and watch them fail**

Run: `CGO_ENABLED=0 go test ./cmd/dwarpal/ -run TestExportCommand`
Expected: FAIL: `unknown command "export"`.

- [ ] **Step 3: Write the command**

`cmd/dwarpal/export.go`:

```go
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"time"

	"github.com/spf13/cobra"

	"github.com/PramodTKodag/dwarpal/internal/config"
	"github.com/PramodTKodag/dwarpal/internal/export"
	"github.com/PramodTKodag/dwarpal/internal/jobs"
	"github.com/PramodTKodag/dwarpal/internal/store"
)

const exportLong = `Export writes the reviewed settings files into a new folder on every run:

  <out>/export-<YYYYMMDDTHHMMSSZ>/
    company/managed-settings.json
    repos/<host>/<owner>/<repo>/.claude/settings.json
    diff.patch
    report.md

Earlier exports are kept. Export runs only after ` + "`dwarpal replay`" + ` passed for the latest
suggestion set; otherwise it exits 2.

Binary:
  ` + export.BinaryExportCommand + `

Docker Compose:
  ` + export.ComposeExportCommand + `
  On Linux, create ./dwarpal-out first and make it writable by the container user (UID 65532).`

func newExportCmd(g *globals) *cobra.Command {
	var opts jobs.ExportOptions
	cmd := &cobra.Command{
		Use:   "export",
		Short: "Write the company file and merged repo settings files for review",
		Long:  exportLong,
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
			return g.runExport(cmd.Context(), cfg, opts, logger)
		},
	}
	f := cmd.Flags()
	f.StringVar(&opts.ReposDir, "repos", "", "directory whose immediate children are git checkouts (required)")
	f.StringVar(&opts.CompanyFile, "company-file", "", "current managed-settings.json to merge into")
	f.StringVar(&opts.IngestTokenFile, "ingest-token-file", "", "file holding the ingest token for OTEL_EXPORTER_OTLP_HEADERS")
	f.StringVar(&opts.OutDir, "out", jobs.DefaultOutDir, "directory that receives one export-<timestamp> folder per run")
	if err := cmd.MarkFlagRequired("repos"); err != nil {
		panic(fmt.Sprintf("export: mark --repos required: %v", err)) // programming error: flag defined above
	}
	return cmd
}

// runExport opens the store, runs the export job and lists what it wrote.
func (g *globals) runExport(ctx context.Context, cfg config.Config, opts jobs.ExportOptions, logger *slog.Logger) (err error) {
	st, err := store.Open(ctx, cfg.DataDir)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, st.Close()) }()

	res, err := jobs.Export(ctx, st, cfg, opts)
	if err != nil {
		return err
	}
	for _, w := range res.Warnings {
		logger.Warn("export warning", slog.String("detail", w))
	}
	for _, f := range res.Files {
		if _, err := fmt.Fprintf(g.stdout, "wrote %s\n", filepath.Join(res.Dir, filepath.FromSlash(f))); err != nil {
			return fmt.Errorf("export: %w", err)
		}
	}
	logger.Info("export written", slog.String("dir", res.Dir), slog.Int("files", len(res.Files)), slog.Int("warnings", len(res.Warnings)))
	return nil
}
```

Then:

1. In `cmd/dwarpal/root.go`, add `newExportCmd(g)` to the `root.AddCommand(...)` call, right after `newReplayCmd(g)`.
2. In `cmd/dwarpal/main.go`, extend the exit-2 case from Task 5 and import `internal/jobs`:

   ```go
   	case errors.Is(err, errReplayFailed), errors.Is(err, jobs.ErrReplayNotPassed):
   		return 2
   ```

- [ ] **Step 4: Run the command tests and watch them pass**

Run: `CGO_ENABLED=0 go test ./cmd/dwarpal/ -run 'TestExportCommand|TestReplayCommand'`
Expected: `ok`.

- [ ] **Step 5: Write the end-to-end test**

`cmd/dwarpal/e2e_test.go`:

```go
package main

import (
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/PramodTKodag/dwarpal/internal/jobs"
	"github.com/PramodTKodag/dwarpal/internal/rules"
)

// writeCheckout creates <reposDir>/<name>/.git/config with an origin remote, the only part of a
// checkout that repo discovery reads.
func writeCheckout(t *testing.T, reposDir, name, url string) string {
	t.Helper()
	dir := filepath.Join(reposDir, name)
	if err := os.MkdirAll(filepath.Join(dir, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	gitConfig := "[remote \"origin\"]\n\turl = " + url + "\n"
	if err := os.WriteFile(filepath.Join(dir, ".git", "config"), []byte(gitConfig), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

// readExportDir finds the single export-* folder under out and returns its files.
func readExportDir(t *testing.T, out string) map[string]string {
	t.Helper()
	dirs, err := filepath.Glob(filepath.Join(out, "export-*"))
	if err != nil || len(dirs) != 1 {
		t.Fatalf("export folders under %s = %v (err %v), want exactly one", out, dirs, err)
	}
	tree := map[string]string{}
	err = filepath.WalkDir(dirs[0], func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dirs[0], path)
		if err != nil {
			return err
		}
		tree[filepath.ToSlash(rel)] = string(data)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return tree
}

func TestEndToEndSuggestReplayExport(t *testing.T) {
	cfg, _ := suggestFixture(t)
	f, err := os.OpenFile(cfg, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString("public_url: https://dwarpal.example.test\n"); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}

	// web has a checkout with a human-written settings file; api has none.
	reposDir := t.TempDir()
	web := writeCheckout(t, reposDir, "web", "git@github.com:acme/web.git")
	if err := os.MkdirAll(filepath.Join(web, ".claude"), 0o755); err != nil {
		t.Fatal(err)
	}
	human := `{"model": "sonnet", "permissions": {"allow": ["Bash(make build *)"]}}` + "\n"
	if err := os.WriteFile(filepath.Join(web, ".claude", "settings.json"), []byte(human), 0o600); err != nil {
		t.Fatal(err)
	}
	tokenFile := filepath.Join(t.TempDir(), "ingest-token")
	if err := os.WriteFile(tokenFile, []byte("dwp_e2e_export_token\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	outs := []string{filepath.Join(t.TempDir(), "dwarpal-out"), filepath.Join(t.TempDir(), "dwarpal-out")}
	exportArgs := func(out string) []string {
		return []string{"--config", cfg, "export", "--repos", reposDir, "--ingest-token-file", tokenFile, "--out", out}
	}

	if r := runCLI(t, nil, "--config", cfg, "suggest", "--repos", reposDir); r.err != nil {
		t.Fatalf("suggest: %v\n%s", r.err, r.stderr)
	}

	r := runCLI(t, nil, exportArgs(outs[0])...)
	if !errors.Is(r.err, jobs.ErrReplayNotPassed) || code(r.err) != 2 {
		t.Fatalf("export before replay: err = %v, code %d; want ErrReplayNotPassed, 2", r.err, code(r.err))
	}
	if _, err := os.Stat(outs[0]); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("export before replay wrote output (stat err %v)", err)
	}

	r = runCLI(t, nil, "--config", cfg, "replay", "--repos", reposDir)
	if r.err != nil || !strings.Contains(r.stdout, "Result: PASSED") {
		t.Fatalf("replay: err %v\n%s", r.err, r.stdout)
	}

	// Two exports into two --out folders: same bytes, one export-* folder each.
	for _, out := range outs {
		if r := runCLI(t, nil, exportArgs(out)...); r.err != nil {
			t.Fatalf("export: %v\n%s", r.err, r.stderr)
		}
	}
	first := readExportDir(t, outs[0])
	if diff := cmp.Diff(first, readExportDir(t, outs[1])); diff != "" {
		t.Errorf("second export is not byte-identical (-first +second):\n%s", diff)
	}

	const repoFile = "repos/github.com/acme/web/.claude/settings.json"
	wantFiles := []string{"company/managed-settings.json", "diff.patch", "report.md", repoFile}
	if diff := cmp.Diff(wantFiles, slices.Sorted(maps.Keys(first))); diff != "" {
		t.Fatalf("output files (-want +got):\n%s", diff)
	}

	if !strings.HasPrefix(first[repoFile], "{\n  \"model\": \"sonnet\",\n") {
		t.Errorf("repo file lost key order:\n%s", first[repoFile])
	}
	set, err := rules.FromSettingsJSON([]byte(first[repoFile]))
	if err != nil {
		t.Fatalf("repo file does not parse: %v", err)
	}
	for _, want := range []rules.Rule{
		{Tool: "Bash", Specifier: "make build *"}, // the human rule stays
		{Tool: "Bash", Specifier: "git status *"}, // learned for web (Plan 2's suggest.golden)
		{Tool: "Edit", Specifier: "/src/**"},
	} {
		if !slices.Contains(set.Allow, want) {
			t.Errorf("repo allow list lacks %v: %v", want, set.Allow)
		}
	}

	company := first["company/managed-settings.json"]
	for _, want := range []string{
		`"Bash(npm run test *)"`,
		`"OTEL_EXPORTER_OTLP_ENDPOINT": "https://dwarpal.example.test"`,
		`"OTEL_EXPORTER_OTLP_HEADERS": "Authorization=Bearer dwp_e2e_export_token"`,
	} {
		if !strings.Contains(company, want) {
			t.Errorf("company file lacks %s:\n%s", want, company)
		}
	}
	if strings.Contains(first["diff.patch"], "dwp_e2e_export_token") {
		t.Error("ingest token leaked into diff.patch")
	}
	if !strings.Contains(first["diff.patch"], "+++ b/"+repoFile) {
		t.Errorf("diff.patch lacks the repo diff:\n%s", first["diff.patch"])
	}
	if !strings.Contains(first["report.md"], "Repo github.com/acme/api has suggestions but no checkout") {
		t.Errorf("report.md does not list the undiscovered api repo:\n%s", first["report.md"])
	}
}
```

- [ ] **Step 6: Run the end-to-end test**

Run: `CGO_ENABLED=0 go test ./cmd/dwarpal/ -run TestEndToEndSuggestReplayExport -v`
Expected: `--- PASS: TestEndToEndSuggestReplayExport`.

If an allow-list assertion fails, compare with `cmd/dwarpal/testdata/suggest.golden` (Plan 2). The rules asserted here are the ones that golden pins for `github.com/acme/web` and the company floor. Don't weaken the assertion.

- [ ] **Step 7: Run the Go checks**

Run: `make check`
Expected: format, lint, archtest, all tests (with `CGO_ENABLED=0`) and build pass with zero findings. Fix every finding at its root, never add `//nolint`, and never skip hooks.

- [ ] **Step 8: Commit**

```bash
git add cmd/dwarpal/
git commit -m "feat(cli): add export command and end-to-end suggest, replay, export test"
```

---

## Task 13: Container end-to-end export, full check, PR

**Files:**
- Modify: `.github/scripts/docker-e2e.sh` (guard file; **needs Pramod's approval first**)

**Interfaces:**
- Consumes:
  - Plan 1's `.github/scripts/docker-e2e.sh` and its helpers: `compose`, `cleanup`, `fail`, `$WORK`, `$TOKEN`, `$URL`, `$DWARPAL_PORT`. `make docker-e2e` builds the image first (`docker-build`), then runs the script with `--pull never`, and CI's `check` job already runs `make docker-e2e`. So no Makefile or CI workflow change is needed.
  - `dwarpal suggest` (Plan 2); `dwarpal replay` (Task 5) and `dwarpal export` (Task 12)
- Produces: the container e2e also runs suggest → export (refused, exit 2) → replay → export inside the image via `docker compose run --rm --no-deps`, with the repos mounted read-only at `/repos` and a host folder mounted at `/out`. It then checks the export tree on the host.

**Why the e2e generates its own telemetry:** the shared OTLP fixture `testdata/traces/claude_code_tool_events.json` has fixed December 2026 timestamps and a single developer. Learning reads `Now - window_days`, so that fixture stops producing suggestions a month after it was written. The script builds an OTLP JSON body with the current time: 3 developers × 4 approvals of `npm test --ci` in `acme/frontend`.

**Linux file ownership:** the container runs as UID 65532 and export writes `0700` folders and `0600` files (the company file can hold the ingest token). On a Linux host the runner user can't read or delete them, so the script reads the tree and cleans up through `sudo -n` on Linux. GitHub-hosted runners have passwordless sudo. Docker Desktop on macOS maps ownership to the host user, so no sudo is used there. This is flagged in "Contract notes" (item 8).

- [ ] **Step 1: Get approval and check Plan 1's script**

`.github/` is a guard file (ADR 0013, ADR 0017). Ask Pramod for approval to extend `.github/scripts/docker-e2e.sh` before editing. Stop here if he says no.

Run: `grep -n 'cleanup()\|rm -rf "\$WORK"\|docker-e2e: stored rows\|docker-e2e: PASS\|^compose()\|^fail()' .github/scripts/docker-e2e.sh && grep -n 'docker-e2e' Makefile .github/workflows/ci.yml`
Expected:
- `compose()`, `cleanup()` with `rm -rf "$WORK"`, `fail()`, the `stored rows` step, then `echo "docker-e2e: PASS"` as the last line.
- `docker-e2e: docker-build` in the Makefile and `run: make docker-e2e` in `ci.yml`.

- [ ] **Step 2: Watch the current e2e pass, then add the export flow**

Run: `make docker-e2e`
Expected: ends with `docker-e2e: PASS` (Plan 1 behavior, nothing new yet).

Make these three edits to `.github/scripts/docker-e2e.sh`:

1. In the header comment, after the line ending `…whose volume it removes on exit.`, add:

   ```sh
   # It also runs suggest -> replay -> export in the image with the repos mounted read-only and a
   # host --out folder mounted at /out, then checks the export tree on the host.
   ```

2. Replace the `cleanup` function with this one. `SUDO` is needed because, on Linux, the export folders belong to the container user (65532) with mode 0700.

   ```sh
   # On Linux, files the container writes into bind mounts belong to UID 65532; read and remove them
   # through sudo. Docker Desktop maps them to the host user.
   SUDO=""
   if [ "$(uname -s)" = Linux ] && [ "$(id -u)" != 0 ]; then
   	SUDO="sudo -n"
   fi
   cleanup() {
   	compose down --volumes --remove-orphans >/dev/null 2>&1 || true
   	$SUDO rm -rf "$WORK"
   }
   ```

3. Insert this block directly before the final `echo "docker-e2e: PASS"`:

   ```sh
   echo "docker-e2e: export flow config and telemetry"
   cat >> "$WORK/dwarpal.yaml" <<YAML
   public_url: "https://localhost:$DWARPAL_PORT"
   learn:
     min_developers: 2
     min_calls: 4
   YAML
   # Fresh timestamps: learning only reads the last window_days.
   NOW_NS="$(date +%s)000000000"
   {
   	printf '{"resourceLogs":['
   	sep=""
   	for dev in 1 2 3; do
   		printf '%s{"resource":{"attributes":[{"key":"user.email","value":{"stringValue":"dev%s@acme.example"}},{"key":"vcs.repository.url.full","value":{"stringValue":"git@github.com:acme/frontend.git"}}]},"scopeLogs":[{"scope":{"name":"com.anthropic.claude_code.events"},"logRecords":[' "$sep" "$dev"
   		rsep=""
   		for n in 1 2 3 4; do
   			printf '%s{"timeUnixNano":"%s","attributes":[{"key":"event.name","value":{"stringValue":"tool_decision"}},{"key":"session.id","value":{"stringValue":"sess-export-%s"}},{"key":"tool_use_id","value":{"stringValue":"toolu_export_%s_%s"}},{"key":"tool_name","value":{"stringValue":"Bash"}},{"key":"decision","value":{"stringValue":"accept"}},{"key":"source","value":{"stringValue":"user_temporary"}},{"key":"tool_parameters","value":{"stringValue":"{\\"full_command\\":\\"npm test --ci\\"}"}}]}' "$rsep" "$NOW_NS" "$dev" "$dev" "$n"
   			rsep=","
   		done
   		printf ']}]}'
   		sep=","
   	done
   	printf ']}'
   } > "$WORK/export-trace.json"
   compose up -d --no-build --pull never --wait --wait-timeout 90 || fail "container did not become healthy again"
   [ "$(curl -sS -o /dev/null -w '%{http_code}' --cacert "$WORK/tls/cert.pem" \
   	-H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
   	--data-binary "@$WORK/export-trace.json" "$URL/v1/logs")" = 200 ] || fail "POST export telemetry"
   compose stop dwarpal >/dev/null

   echo "docker-e2e: repos (read-only) and --out"
   mkdir -p "$WORK/repos/frontend/.git" "$WORK/repos/frontend/.claude" "$WORK/out"
   printf '[remote "origin"]\n\turl = git@github.com:acme/frontend.git\n' > "$WORK/repos/frontend/.git/config"
   printf '{"permissions": {"allow": ["Bash(make build *)"]}}\n' > "$WORK/repos/frontend/.claude/settings.json"
   chmod -R a+rX "$WORK/repos"
   # Throwaway: the container user (65532) must write here; export keeps the folder's mode.
   chmod 0777 "$WORK/out"
   printf '%s\n' "$TOKEN" > "$WORK/ingest-token"
   chmod 0644 "$WORK/ingest-token"
   job() {
   	compose run --rm --no-deps --pull never -T \
   		-v "$WORK/repos:/repos:ro" -v "$WORK/out:/out" -v "$WORK/ingest-token:/ingest-token:ro" \
   		dwarpal "$@"
   }

   echo "docker-e2e: suggest"
   job suggest --repos /repos >/dev/null || fail "suggest"

   echo "docker-e2e: export before replay exits 2"
   status=0
   job export --repos /repos --out /out >/dev/null 2>&1 || status=$?
   [ "$status" = 2 ] || fail "export before replay exited $status, want 2"

   echo "docker-e2e: replay"
   job replay --repos /repos | grep -qx 'Result: PASSED' || fail "replay did not pass"

   echo "docker-e2e: export"
   job export --repos /repos --out /out --ingest-token-file /ingest-token >/dev/null || fail "export"

   echo "docker-e2e: export tree on the host"
   ENTRIES="$($SUDO find "$WORK/out" -mindepth 1 -maxdepth 1)"
   [ "$(printf '%s\n' "$ENTRIES" | wc -l | tr -d ' ')" = 1 ] || fail "want one folder in --out, got: $ENTRIES"
   case "$(basename "$ENTRIES")" in
   export-[0-9][0-9][0-9][0-9][0-9][0-9][0-9][0-9]T[0-9][0-9][0-9][0-9][0-9][0-9]Z) ;;
   *) fail "unexpected entry in --out: $ENTRIES" ;;
   esac
   REPO_FILE="$ENTRIES/repos/github.com/acme/frontend/.claude/settings.json"
   for f in company/managed-settings.json diff.patch report.md; do
   	$SUDO test -f "$ENTRIES/$f" || fail "missing $f"
   done
   $SUDO test -f "$REPO_FILE" || fail "missing repo settings file"
   $SUDO grep -qF "Authorization=Bearer $TOKEN" "$ENTRIES/company/managed-settings.json" || fail "company file lacks the ingest header"
   if $SUDO grep -qF "$TOKEN" "$ENTRIES/diff.patch"; then fail "token in diff.patch"; fi
   $SUDO grep -qF '"Bash(make build *)"' "$REPO_FILE" || fail "human rule dropped from repo file"
   $SUDO grep -qF '"Bash(npm test' "$REPO_FILE" || fail "learned npm test rule missing from repo file"
   $SUDO grep -qF 'Docker Compose: `docker compose run' "$ENTRIES/report.md" || fail "report.md lacks the compose invocation"
   ```

`compose run` returns the command's exit code, so exit 2 reaches the script. The image's read-only root filesystem is fine: export writes only to `/out` (its temp folder lives inside it) and the lock file to the data volume.

- [ ] **Step 3: Run the container e2e**

Run: `make docker-e2e`
Expected: Plan 1's steps, then `export flow config and telemetry`, `repos (read-only) and --out`, `suggest`, `export before replay exits 2`, `replay`, `export`, `export tree on the host`, and finally `docker-e2e: PASS`. Afterwards `docker volume ls -q | grep dwarpal-e2e` prints nothing.

If `learned npm test rule missing` fails, run the same steps by hand and read the suggest output. The thresholds in the appended config (2 developers, 4 calls) are below what the body sends (3 developers, 12 calls). Don't weaken the assertion.

- [ ] **Step 4: Commit**

```bash
git add .github/scripts/docker-e2e.sh
git commit -m "test(e2e): run suggest, replay and export in the container"
```

- [ ] **Step 5: Full verification**

Run: `make check && make docker-e2e`
Expected: every `check` target passes, ending with `No vulnerabilities found.`, then `docker-e2e: PASS`.

- [ ] **Step 6: Push and open the PR (never merge)**

```bash
git push -u origin feat/plan-3-replay-and-export
gh pr create --base main --head feat/plan-3-replay-and-export \
  --title "feat: replay and export" \
  --body-file - <<'EOF'
## Summary

- `dwarpal replay` tests the latest suggestion set against the call window: pop-ups removed, over-broad, newly blocked, stale and unverifiable rules. It records the result in state.db and exits 2 on over-broad rules.
- `dwarpal export --repos` writes a new `<out>/export-<YYYYMMDDTHHMMSSZ>/` folder per run: `company/managed-settings.json`, one merged `repos/<host>/<owner>/<repo>/.claude/settings.json` per discovered repo, `diff.patch` and `report.md`. It writes via a temp dir inside `<out>` and a rename, and only after a passed replay of the current set. An empty store exits 2.
- The settings merge preserves key order, never removes human rules, and is byte-identical on re-run. It is fuzzed.
- `suggest` no longer re-suggests rules a human removed after an export.
- `export --help` and `report.md` show both the binary and the Docker Compose invocation.
- The container e2e runs suggest → replay → export in the image with repos mounted read-only and `/out` mounted, then checks the tree on the host.

## Contract notes

- `export.HumanRemoved` counts a scope only once an exported rule from it is present (adopted). Without that, re-running export before copying the files would mark every rule as human-removed.
- `jobs.ExportResult` gains `Dir`, the new export folder.

## Test plan

- [x] `make check`
- [x] `make docker-e2e`
- [x] `go test ./internal/export -fuzz FuzzMergeSettings -fuzztime 60s`
- [x] End-to-end: suggest → export refused (exit 2) → replay → export twice, byte-identical
EOF
gh pr checks --watch
```

Expected: the PR URL is printed and the checks go green. Report the PR URL and check status to Pramod. **Do not merge**, enable auto-merge, or tag.

---

## Contract notes for the contracts owner

These came up while writing this plan. The contracts file itself is unchanged.

1. **`export` imports `denylist`.** Resolved: Plan 1's archtest table and design.md section 10 already allow it. Task 7 step 1 only checks this.
2. **`HumanRemoved` needs an adoption rule.** The literal contract ("rules in previous that are absent from current") marks every exported rule as human-removed whenever export re-runs before the files are copied into place. That breaks the byte-identical re-run and wrongly blocks rules. Minimal fix (Task 8): a scope counts only once at least one rule exported to it is present. The doc comment on the contract signature should say so.
3. **No `Report` field for the repo-root note.** `RenderText` and `RenderJSON` print it as a constant: the text footer and JSON `notes`. No contract change needed.
4. **New exported names** (additive; the contracts may list them):
   - `jobs`: `ErrNoSuggestionSet`, `ErrReposDirRequired`, `ErrPublicURLRequired`, `ErrEmptyIngestToken`, `ErrExportExists`, `DefaultOutDir`.
   - `export`: `ErrInvalidSettings`, `ErrNoEndpoint`, `ErrInvalidIngestToken`, `BinaryExportCommand`, `ComposeExportCommand`.
5. **`ExportResult.Dir` is a contract addition.** `ExportResult{Dir string; Files []string; Warnings []string}`. `Dir` is the new `<OutDir>/export-<YYYYMMDDTHHMMSSZ>` folder, and `Files` are relative to it.
6. **Empty-store export exits 2.** `jobs.Export` returns `ErrReplayNotPassed` wrapping `ErrNoSuggestionSet` (Task 10 and Task 12 tests). Two checks run before that gate and exit 1: the required `--repos` flag, and `public_url` (`ErrPublicURLRequired`). A docs check expecting exit 2 must pass `--repos` and a config with `public_url`.
7. **Output layout.** design.md section 6 and ADR 0010 show `dwarpal-out/repos/<owner>/<repo>/`. This plan writes `<out>/export-<ts>/repos/<host>/<owner>/<repo>/`, per the contracts' Docker section and because normalized repos include the host. design.md section 6 should match; ADR 0010 is a guard file.
8. **Linux ownership of export output.** In the container (UID 65532), export writes `0700` folders and `0600` files into the bind-mounted `--out`. On a Linux host the operator's user can't read or delete them without sudo, and `--out` must be writable by 65532 first. The e2e uses `sudo -n` on Linux. This is a product decision for the owner: document `chown`/`--user` guidance, or relax modes for everything except the company file.
9. **Jobs take the lock internally.** `Replay` and `Export` call `WithLock` themselves, like Plan 2's `Suggest`; commands never lock.
10. **The container e2e generates fresh telemetry.** The shared OTLP fixture has fixed timestamps and ages out of `window_days`. The Go end-to-end test reuses `testdata/traces/basic.jsonl` through Plan 2's time-shifting `suggestFixture`.
11. **Export re-runs replay** with the exact rules being written, to fill `report.md` and to catch rejections recorded since `dwarpal replay`.
12. **Guard file touched mid-plan:** only `.github/scripts/docker-e2e.sh` (Task 13), because Plan 1's Task 1 can't know the export flow. No Makefile, CI workflow or archtest change is needed.
13. **`update` flags.** `internal/jobs` declares its own `update` flag (Task 10), per Plan 2's per-package convention. `cmd/dwarpal` reuses Plan 2's flag and adds no goldens.
