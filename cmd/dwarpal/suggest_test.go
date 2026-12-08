package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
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
	path, dataDir = writeConfig(t)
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
	learn := "learn:\n  window_days: 30\n  min_developers: 2\n  min_calls: 3\n  min_files_for_dir_glob: 3\n  company_floor_min_repos: 2\n"
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(learn); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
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
	for _, leaked := range []string{"npm run", "make deploy", "src/app.ts", "docs.github.com"} {
		if strings.Contains(r.stderr, leaked) {
			t.Errorf("stderr leaks call content %q: %q", leaked, r.stderr)
		}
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
	if !strings.Contains(r.stderr, "another dwarpal job is running") {
		t.Errorf("stderr = %q, want the locked message", r.stderr)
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
	if r.stdout != "" {
		t.Errorf("stdout = %q, want nothing", r.stdout)
	}
}

func TestSuggestCommandCompanyFileSuppressesExistingRule(t *testing.T) {
	cfgPath, _ := writeSuggestConfig(t)
	company := filepath.Join(t.TempDir(), "managed-settings.json")
	body := `{"permissions":{"allow":["Bash(npm run test:*)"]}}`
	if err := os.WriteFile(company, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	r := runCLI(t, nil, "--config", cfgPath, "suggest", "--company-file", company)
	if r.err != nil {
		t.Fatalf("suggest: %v (stderr %q)", r.err, r.stderr)
	}
	if strings.Contains(r.stdout, "company allow Bash(npm run test *)") {
		t.Errorf("a rule the company file already holds was suggested:\n%s", r.stdout)
	}
	if !strings.Contains(r.stdout, "Suggestions (4)") {
		t.Errorf("want 4 suggestions once the company rule is suppressed:\n%s", r.stdout)
	}
}

func TestSuggestCommandReposFlagReadsRepoRules(t *testing.T) {
	cfgPath, _ := writeSuggestConfig(t)
	// One checkout of the fixture's web repo whose settings already allow git status, so
	// the golden's "repo github.com/acme/web allow Bash(git status *)" (4ad6eaad6a00) goes.
	reposDir := t.TempDir()
	web := filepath.Join(reposDir, "web")
	writeTestFile(t, filepath.Join(web, ".git", "config"), "[remote \"origin\"]\n\turl = git@github.com:acme/web.git\n")
	writeTestFile(t, filepath.Join(web, ".claude", "settings.json"), `{"permissions":{"allow":["Bash(git status *)"]}}`)

	r := runCLI(t, nil, "--config", cfgPath, "suggest", "--repos", reposDir)
	if r.err != nil {
		t.Fatalf("suggest --repos: %v (stderr %q)", r.err, r.stderr)
	}
	if !strings.Contains(r.stdout, "Suggestions (4)") {
		t.Errorf("want 4 suggestions once the repo rule is suppressed:\n%s", r.stdout)
	}
	want := []string{"c1bb7b167f6e", "7162409974cc", "0f3929ad5d93", "1149916c7d65"}
	if diff := cmp.Diff(want, suggestionIDs(r.stdout)); diff != "" {
		t.Errorf("suggestion ids mismatch (-want +got):\n%s", diff)
	}
}

// suggestionIDs returns the ids of the suggestion lines of the text output, in order.
func suggestionIDs(out string) []string {
	var ids []string
	for line := range strings.Lines(out) {
		if m := suggestionLine.FindStringSubmatch(line); m != nil {
			ids = append(ids, m[1])
		}
	}
	return ids
}

var suggestionLine = regexp.MustCompile(`^  ([0-9a-f]{12})  `)

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestSuggestCommandFailuresPrintNothingToStdout(t *testing.T) {
	cfgPath, _ := writeSuggestConfig(t)
	absent := filepath.Join(t.TempDir(), "absent.json")
	tests := []struct {
		name string
		args []string
	}{
		{"company file missing", []string{"--config", cfgPath, "suggest", "--company-file", absent}},
		{"repos dir missing", []string{"--config", cfgPath, "suggest", "--repos", filepath.Join(t.TempDir(), "absent")}},
		{"config missing", []string{"--config", absent, "suggest"}},
		{"positional argument", []string{"--config", cfgPath, "suggest", "extra"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := runCLI(t, nil, tt.args...)
			if r.err == nil || code(r.err) != 1 {
				t.Fatalf("err = %v, want exit 1", r.err)
			}
			if r.stdout != "" {
				t.Errorf("stdout = %q, want nothing", r.stdout)
			}
		})
	}
}

func TestSuggestCommandOutputErrorIsWrapped(t *testing.T) {
	cfgPath, _ := writeSuggestConfig(t)
	var stderr syncBuffer
	err := run(context.Background(), []string{"--config", cfgPath, "suggest"},
		func(string) string { return "" }, strings.NewReader(""), failingWriter{}, &stderr)
	if err == nil || code(err) != 1 {
		t.Fatalf("err = %v, want exit 1", err)
	}
	if !strings.HasPrefix(err.Error(), "write suggestion output: ") {
		t.Errorf("err = %v, want it wrapped as write suggestion output", err)
	}
}

func TestSuggestCommandBadConfigDoesNotEchoItsContent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "dwarpal.yaml")
	if err := os.WriteFile(path, []byte("listen: [unterminated-secret-marker\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	r := runCLI(t, nil, "--config", path, "suggest")
	if r.err == nil {
		t.Fatal("want a config error")
	}
	if strings.Contains(r.err.Error(), "unterminated-secret-marker") || strings.Contains(r.stderr, "unterminated-secret-marker") {
		t.Errorf("config content echoed: %v / %q", r.err, r.stderr)
	}
}
