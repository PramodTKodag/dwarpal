package jobs

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/PramodTKodag/dwarpal/internal/config"
	"github.com/PramodTKodag/dwarpal/internal/store"
	"github.com/PramodTKodag/dwarpal/internal/toolcall"
)

// flowFixture returns a store with two developers approving two frontend commands, a config
// that learns from them, and a repos dir with the frontend checkout.
func flowFixture(t *testing.T) (st *store.Store, cfg config.Config, reposDir, out string) {
	t.Helper()
	st, cfg, reposDir, out = exportFixture(t)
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
	return st, cfg, reposDir, out
}

// TestExportFlowRemembersHumanRemovals runs the real jobs through the real store: Suggest,
// Replay, Export; a human deletes one exported rule in review; Export again warns and does not
// re-add it; Suggest no longer suggests it.
func TestExportFlowRemembersHumanRemovals(t *testing.T) {
	ctx := t.Context()
	st, cfg, reposDir, out := flowFixture(t)
	opts := Options{ReposDir: reposDir, Now: jobNow}

	set, _, err := Suggest(ctx, st, cfg, opts)
	if err != nil {
		t.Fatalf("Suggest: %v", err)
	}
	learned := frontendAllows(set)
	if len(learned) < 2 {
		t.Fatalf("Suggest learned %v; this test needs two frontend allow rules", learned)
	}
	kept, removed := learned[0], learned[1]
	rep, err := Replay(ctx, st, cfg, opts)
	if err != nil || !rep.Passed() {
		t.Fatalf("Replay: passed %v, err %v", rep.Passed(), err)
	}
	first, err := Export(ctx, st, cfg, ExportOptions{Options: opts, OutDir: out})
	if err != nil {
		t.Fatalf("Export #1: %v", err)
	}
	if exported := readTree(t, first.Dir)[frontendSettingsPath]; !strings.Contains(exported, removed.Rule.String()) {
		t.Fatalf("export #1 lacks %s:\n%s", removed.Rule, exported)
	}

	// The team merges the exported file without one of the rules.
	var remaining []string
	for _, r := range learned {
		if r != removed {
			remaining = append(remaining, r.Rule.String())
		}
	}
	human, err := json.Marshal(map[string]any{"model": "sonnet", "permissions": map[string]any{
		"allow": append([]string{"Bash(make build *)"}, remaining...),
	}})
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(reposDir, "frontend", ".claude", "settings.json"), string(human)+"\n")

	// Export #2 still has the old, replayed set: it drops the removed rule and says so.
	second, err := Export(ctx, st, cfg, ExportOptions{Options: Options{ReposDir: reposDir, Now: jobNow.Add(time.Hour)}, OutDir: out})
	if err != nil {
		t.Fatalf("Export #2: %v", err)
	}
	tree := readTree(t, second.Dir)
	if strings.Contains(tree[frontendSettingsPath], removed.Rule.String()) {
		t.Errorf("export #2 re-added the human-removed rule:\n%s", tree[frontendSettingsPath])
	}
	if !strings.Contains(tree[frontendSettingsPath], kept.Rule.String()) {
		t.Errorf("export #2 lost the kept rule:\n%s", tree[frontendSettingsPath])
	}
	if !hasWarning(second.Warnings, removedWarning) {
		t.Errorf("export #2: no human-removed warning in %q", second.Warnings)
	}
	if !strings.Contains(tree[reportOutPath], removedWarning) {
		t.Errorf("report.md lacks the human-removed warning:\n%s", tree[reportOutPath])
	}

	// Suggest reads the export history and does not bring the rule back.
	again, _, err := Suggest(ctx, st, cfg, Options{ReposDir: reposDir, Now: jobNow.Add(2 * time.Hour)})
	if err != nil {
		t.Fatalf("second Suggest: %v", err)
	}
	requireNotSuggested(t, again, removed)
}

// Without a replay of the latest set, Export refuses and writes nothing.
func TestExportFlowRequiresReplay(t *testing.T) {
	ctx := t.Context()
	st, cfg, reposDir, out := flowFixture(t)
	opts := Options{ReposDir: reposDir, Now: jobNow}
	if _, _, err := Suggest(ctx, st, cfg, opts); err != nil {
		t.Fatalf("Suggest: %v", err)
	}
	_, err := Export(ctx, st, cfg, ExportOptions{Options: opts, OutDir: out})
	if !errors.Is(err, ErrReplayNotPassed) {
		t.Fatalf("err = %v, want ErrReplayNotPassed", err)
	}
	requireNoOutput(t, st, out)
}
