package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/PramodTKodag/dwarpal/internal/jobs"
	"github.com/PramodTKodag/dwarpal/internal/learn"
	"github.com/PramodTKodag/dwarpal/internal/rules"
	"github.com/PramodTKodag/dwarpal/internal/store"
	"github.com/PramodTKodag/dwarpal/internal/toolcall"
)

// writeReplayConfig writes a config with learning thresholds low enough for the fixtures.
func writeReplayConfig(t *testing.T) (path, dataDir string) {
	t.Helper()
	path, dataDir = writeConfig(t)
	learnCfg := "learn:\n  window_days: 30\n  min_developers: 2\n  min_calls: 4\n  company_floor_min_repos: 3\n"
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(learnCfg); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	return path, dataDir
}

// seedReplayState stores one suggestion (frontend may run "npm test *") and the given calls.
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
	cfg, dataDir := writeReplayConfig(t)
	seedReplayState(t, dataDir,
		frontendBash("toolu_1", "npm test --ci", toolcall.DecisionAccept, toolcall.SourceUserTemporary),
		frontendBash("toolu_2", "npm test --ci", toolcall.DecisionAccept, toolcall.SourceUserTemporary),
	)
	r := runCLI(t, nil, "--config", cfg, "replay")
	if r.err != nil {
		t.Fatalf("replay: %v\n%s", r.err, r.stderr)
	}
	if got := code(r.err); got != 0 {
		t.Errorf("code(err) = %d, want 0", got)
	}
	for _, want := range []string{"Pop-ups removed: 2\n", "Result: PASSED\n"} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("output lacks %q:\n%s", want, r.stdout)
		}
	}
	if !strings.Contains(r.stderr, "replay finished") {
		t.Errorf("no summary log line on stderr:\n%s", r.stderr)
	}
	for _, leaked := range []string{"npm test", "github.com/acme"} {
		if strings.Contains(r.stderr, leaked) {
			t.Errorf("stderr leaks call content %q:\n%s", leaked, r.stderr)
		}
	}
}

func TestReplayCommandReadsConfigFromEnv(t *testing.T) {
	cfg, dataDir := writeReplayConfig(t)
	seedReplayState(t, dataDir)
	if r := runCLI(t, map[string]string{configEnv: cfg}, "replay"); r.err != nil {
		t.Fatalf("replay with %s: %v\n%s", configEnv, r.err, r.stderr)
	}
}

func TestReplayCommandOverBroadExitsTwo(t *testing.T) {
	cfg, dataDir := writeReplayConfig(t)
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
	if !strings.Contains(r.stderr, "dwarpal: ") {
		t.Errorf("run did not report the failure on stderr:\n%s", r.stderr)
	}
}

func TestReplayCommandJSON(t *testing.T) {
	cfg, dataDir := writeReplayConfig(t)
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

func TestReplayCommandJSONFailureExitsTwo(t *testing.T) {
	cfg, dataDir := writeReplayConfig(t)
	seedReplayState(t, dataDir,
		frontendBash("toolu_1", "npm test --watch", toolcall.DecisionReject, toolcall.SourceUserReject),
	)
	r := runCLI(t, nil, "--config", cfg, "replay", "--format", "json")
	if got := code(r.err); got != 2 {
		t.Fatalf("code(err) = %d (%v), want 2", got, r.err)
	}
	var decoded struct {
		Passed bool `json:"passed"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &decoded); err != nil || decoded.Passed {
		t.Errorf("json output = %q (err %v), want passed:false", r.stdout, err)
	}
}

func TestReplayCommandRejectsUnknownFormat(t *testing.T) {
	cfg, dataDir := writeReplayConfig(t)
	seedReplayState(t, dataDir)
	r := runCLI(t, nil, "--config", cfg, "replay", "--format", "xml")
	if r.err == nil || code(r.err) != 1 {
		t.Fatalf("err = %v (code %d), want an error with exit code 1", r.err, code(r.err))
	}
	if r.stdout != "" {
		t.Errorf("stdout = %q, want empty", r.stdout)
	}
}

func TestReplayCommandWithoutSuggestionSetExitsOne(t *testing.T) {
	cfg, _ := writeReplayConfig(t)
	r := runCLI(t, nil, "--config", cfg, "replay")
	if !errors.Is(r.err, jobs.ErrNoSuggestionSet) {
		t.Fatalf("err = %v, want jobs.ErrNoSuggestionSet", r.err)
	}
	if got := code(r.err); got != 1 {
		t.Errorf("code(err) = %d, want 1", got)
	}
	if r.stdout != "" {
		t.Errorf("stdout = %q, want empty", r.stdout)
	}
}

func TestCodeMapsErrors(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want int
	}{
		{"nil", nil, 0},
		{"replay failed", errReplayFailed, 2},
		{"wrapped replay failed", errors.Join(errors.New("x"), errReplayFailed), 2},
		{"export before replay passed", fmt.Errorf("export: %w", jobs.ErrReplayNotPassed), 2},
		{"other", errors.New("boom"), 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := code(tt.err); got != tt.want {
				t.Errorf("code(%v) = %d, want %d", tt.err, got, tt.want)
			}
		})
	}
}

func TestReplayCommandHelpStatesExitTwoCases(t *testing.T) {
	r := runCLI(t, map[string]string{"DWARPAL_CONFIG": "/nonexistent/dwarpal.yaml"}, "replay", "--help")
	if r.err != nil {
		t.Fatalf("replay --help: %v", r.err)
	}
	if !strings.Contains(r.stdout, "the matcher cannot verify") {
		t.Errorf("help does not say an unverifiable new allow rule fails the gate:\n%s", r.stdout)
	}
}
