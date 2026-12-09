package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode"

	"github.com/PramodTKodag/dwarpal/internal/export"
	"github.com/PramodTKodag/dwarpal/internal/jobs"
	"github.com/PramodTKodag/dwarpal/internal/learn"
	"github.com/PramodTKodag/dwarpal/internal/rules"
	"github.com/PramodTKodag/dwarpal/internal/store"
	"github.com/PramodTKodag/dwarpal/internal/toolcall"
)

// appendPublicURL adds the one setting export needs on top of the replay fixture config.
func appendPublicURL(t *testing.T, cfgPath string) {
	t.Helper()
	f, err := os.OpenFile(cfgPath, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString("public_url: https://dwarpal.example.test\n"); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

// writeExportConfig is writeReplayConfig plus the public_url export requires.
func writeExportConfig(t *testing.T) (path, dataDir string) {
	t.Helper()
	path, dataDir = writeReplayConfig(t)
	appendPublicURL(t, path)
	return path, dataDir
}

func exportArgs(cfg, reposDir, out string, extra ...string) []string {
	return append([]string{"--config", cfg, "export", "--repos", reposDir, "--out", out}, extra...)
}

// requireNoRawUnsafeRunes fails when s holds a control, bidi or other non-graphic rune other
// than the newlines the command prints itself.
func requireNoRawUnsafeRunes(t *testing.T, name, s string) {
	t.Helper()
	for _, r := range s {
		if r != '\n' && !unicode.IsGraphic(r) {
			t.Fatalf("%s holds the raw non-graphic rune %U:\n%q", name, r, s)
		}
	}
}

func TestExportCommandRequiresRepos(t *testing.T) {
	cfg, dataDir := writeExportConfig(t)
	seedReplayState(t, dataDir)
	r := runCLI(t, nil, "--config", cfg, "export")
	if r.err == nil || code(r.err) != 1 {
		t.Fatalf("err = %v (code %d), want a required-flag error with exit code 1", r.err, code(r.err))
	}
	if r.stdout != "" {
		t.Errorf("stdout = %q, want empty", r.stdout)
	}
}

func TestExportCommandBeforeReplayExitsTwo(t *testing.T) {
	cfg, dataDir := writeExportConfig(t)
	seedReplayState(t, dataDir)
	out := filepath.Join(t.TempDir(), "out")
	r := runCLI(t, nil, exportArgs(cfg, t.TempDir(), out)...)
	if !errors.Is(r.err, jobs.ErrReplayNotPassed) {
		t.Fatalf("err = %v, want ErrReplayNotPassed", r.err)
	}
	if got := code(r.err); got != 2 {
		t.Errorf("code(err) = %d, want 2", got)
	}
	if !strings.Contains(r.stderr, "dwarpal: ") || !strings.Contains(r.stderr, "dwarpal replay") {
		t.Errorf("stderr does not tell the operator to run replay:\n%s", r.stderr)
	}
	if r.stdout != "" {
		t.Errorf("stdout = %q, want empty", r.stdout)
	}
	if _, err := os.Stat(out); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a refused export created %s (stat err %v)", out, err)
	}
}

// An empty store (suggest never ran) has nothing replayed, so export exits 2, not 1.
func TestExportCommandOnEmptyStoreExitsTwo(t *testing.T) {
	cfg, _ := writeExportConfig(t)
	r := runCLI(t, nil, exportArgs(cfg, t.TempDir(), filepath.Join(t.TempDir(), "out"))...)
	if !errors.Is(r.err, jobs.ErrReplayNotPassed) || !errors.Is(r.err, jobs.ErrNoSuggestionSet) {
		t.Fatalf("err = %v, want ErrReplayNotPassed wrapping ErrNoSuggestionSet", r.err)
	}
	if got := code(r.err); got != 2 {
		t.Errorf("code(err) = %d, want 2", got)
	}
}

// A replay that found over-broad rules is the latest replay of the set, so export refuses it
// without echoing the rule, the call or any path.
func TestExportCommandAfterFailedReplayExitsTwo(t *testing.T) {
	cfg, dataDir := writeExportConfig(t)
	seedReplayState(t, dataDir,
		frontendBash("toolu_1", "npm test --watch", toolcall.DecisionReject, toolcall.SourceUserReject),
	)
	if r := runCLI(t, nil, "--config", cfg, "replay"); !errors.Is(r.err, errReplayFailed) {
		t.Fatalf("replay: err = %v, want errReplayFailed", r.err)
	}
	reposDir, out := t.TempDir(), filepath.Join(t.TempDir(), "out")
	r := runCLI(t, nil, exportArgs(cfg, reposDir, out)...)
	if !errors.Is(r.err, jobs.ErrReplayNotPassed) || code(r.err) != 2 {
		t.Fatalf("err = %v (code %d), want ErrReplayNotPassed and exit code 2", r.err, code(r.err))
	}
	if _, err := os.Stat(out); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a refused export created %s (stat err %v)", out, err)
	}
	for _, leaked := range []string{"npm test", "github.com/acme", reposDir, out} {
		if strings.Contains(r.stderr, leaked) || strings.Contains(r.err.Error(), leaked) {
			t.Errorf("error output leaks %q:\n%s", leaked, r.stderr)
		}
	}
}

func TestExportCommandNeedsPublicURL(t *testing.T) {
	cfg, dataDir := writeReplayConfig(t)
	seedReplayState(t, dataDir)
	r := runCLI(t, nil, exportArgs(cfg, t.TempDir(), filepath.Join(t.TempDir(), "out"))...)
	if !errors.Is(r.err, jobs.ErrPublicURLRequired) || code(r.err) != 1 {
		t.Fatalf("err = %v (code %d), want ErrPublicURLRequired and exit code 1", r.err, code(r.err))
	}
}

func TestExportCommandRejectsArguments(t *testing.T) {
	cfg, _ := writeExportConfig(t)
	r := runCLI(t, nil, append(exportArgs(cfg, t.TempDir(), t.TempDir()), "extra")...)
	if r.err == nil || code(r.err) != 1 {
		t.Fatalf("err = %v (code %d), want an error with exit code 1", r.err, code(r.err))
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

func TestExportCommandHelpStatesExitTwoCases(t *testing.T) {
	r := runCLI(t, map[string]string{"DWARPAL_CONFIG": "/nonexistent/dwarpal.yaml"}, "export", "--help")
	if r.err != nil {
		t.Fatalf("export --help: %v", r.err)
	}
	if !strings.Contains(r.stdout, "fresh replay of the rules being written") {
		t.Errorf("help does not say a failing fresh replay exits 2:\n%s", r.stdout)
	}
}

// seedHostileRepoSet stores a suggestion for a repo whose name carries a terminal escape
// sequence and a bidi override. No checkout of it exists, so export warns about it by name.
func seedHostileRepoSet(t *testing.T, dataDir, hostileRepo string) {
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
			ID: "h1",
			Rule: rules.ScopedRule{
				Scope:    rules.Scope{Kind: rules.ScopeRepo, Repo: hostileRepo},
				Behavior: rules.Allow,
				Rule:     rules.Rule{Tool: "Bash", Specifier: "npm test *"},
			},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
}

// Warnings embed call-derived repo names; the terminal must never receive them raw.
func TestExportCommandEscapesWarningsOnStdout(t *testing.T) {
	cfg, dataDir := writeExportConfig(t)
	hostileRepo := "github.com/acme/ev\x1b[31mil" + string(rune(0x202e)) + "x"
	seedHostileRepoSet(t, dataDir, hostileRepo)
	if r := runCLI(t, nil, "--config", cfg, "replay"); r.err != nil {
		t.Fatalf("replay: %v\n%s", r.err, r.stderr)
	}
	out := filepath.Join(t.TempDir(), "out")
	r := runCLI(t, nil, exportArgs(cfg, t.TempDir(), out)...)
	if r.err != nil {
		t.Fatalf("export: %v\n%s", r.err, r.stderr)
	}
	requireNoRawUnsafeRunes(t, "stdout", r.stdout)
	requireNoRawUnsafeRunes(t, "stderr", r.stderr)
	for _, want := range []string{`ev\u001b[31mil\u202ex`, "warning: ", "has suggestions but no checkout"} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("stdout lacks %q:\n%q", want, r.stdout)
		}
	}
}

// The log reports counts only: warnings hold repo names and rule text.
func TestExportCommandLogsCountsOnly(t *testing.T) {
	cfg, dataDir := writeExportConfig(t)
	seedHostileRepoSet(t, dataDir, "github.com/acme/secretrepo")
	if r := runCLI(t, nil, "--config", cfg, "replay"); r.err != nil {
		t.Fatalf("replay: %v", r.err)
	}
	reposDir, out := t.TempDir(), filepath.Join(t.TempDir(), "out")
	r := runCLI(t, nil, exportArgs(cfg, reposDir, out)...)
	if r.err != nil {
		t.Fatalf("export: %v\n%s", r.err, r.stderr)
	}
	if !strings.Contains(r.stderr, "export written") || !strings.Contains(r.stderr, "warnings=") {
		t.Errorf("no summary log line with the warning count:\n%s", r.stderr)
	}
	for _, leaked := range []string{"secretrepo", "npm test", "no checkout", reposDir, out} {
		if strings.Contains(r.stderr, leaked) {
			t.Errorf("stderr leaks %q:\n%s", leaked, r.stderr)
		}
	}
}
