package jobs

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/PramodTKodag/dwarpal/internal/config"
	"github.com/PramodTKodag/dwarpal/internal/learn"
	"github.com/PramodTKodag/dwarpal/internal/rules"
	"github.com/PramodTKodag/dwarpal/internal/store"
	"github.com/PramodTKodag/dwarpal/internal/toolcall"
)

// recordExport saves what export records for set: the suggested rules not already present in
// existing. Export itself is not needed to test how Suggest reads the history.
func recordExport(t *testing.T, st *store.Store, setID int64, at time.Time, set learn.SuggestionSet, existing rules.Layers) {
	t.Helper()
	present := map[rules.ScopedRule]bool{}
	for _, r := range existing.Rules() {
		present[r] = true
	}
	var exported []rules.ScopedRule
	for _, s := range set.Suggestions {
		if !present[s.Rule] {
			exported = append(exported, s.Rule)
		}
	}
	saveExport(t, st, setID, at, exported...)
}

func frontendAllows(set learn.SuggestionSet) []rules.ScopedRule {
	var out []rules.ScopedRule
	for _, s := range set.Suggestions {
		if s.Rule.Scope.Repo == frontendRepo && s.Rule.Behavior == rules.Allow {
			out = append(out, s.Rule)
		}
	}
	return out
}

func requireNotSuggested(t *testing.T, set learn.SuggestionSet, removed rules.ScopedRule) {
	t.Helper()
	for _, s := range set.Suggestions {
		if s.Rule == removed {
			t.Errorf("Suggest re-suggested %v, which a human removed after export", removed)
		}
	}
}

func TestSuggestSkipsRulesHumansRemovedAfterExport(t *testing.T) {
	ctx := t.Context()
	st, cfg := jobFixture(t)
	reposDir := t.TempDir()
	frontend := checkout(t, reposDir, "frontend", "https://github.com/acme/frontend.git")
	settings := filepath.Join(frontend, ".claude", "settings.json")
	writeFile(t, settings, `{"permissions": {"allow": ["Bash(make build *)"]}}`+"\n")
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
	learned := frontendAllows(set)
	if len(learned) < 2 {
		t.Fatalf("Suggest learned %v; this test needs two frontend allow rules", learned)
	}
	if got := set.Drift.PromptsByTool["Bash"]; got != len(calls) {
		t.Errorf("before any export, drift counts %d Bash prompts, want %d", got, len(calls))
	}

	// Export #1 writes both rules; the team merges the file but deletes one rule in review.
	existing, _, err := LoadExisting(ctx, opts)
	if err != nil {
		t.Fatal(err)
	}
	recordExport(t, st, setID, jobNow, set, existing)
	kept, removed := learned[0], learned[1]
	writeFile(t, settings, fmt.Sprintf(`{"permissions": {"allow": [%q, %q]}}`+"\n", "Bash(make build *)", kept.Rule.String()))

	again, againID, err := Suggest(ctx, st, cfg, opts)
	if err != nil {
		t.Fatalf("second Suggest: %v", err)
	}
	requireNotSuggested(t, again, removed)
	if got := again.Drift.PromptsByTool["Bash"]; got != 0 {
		t.Errorf("drift counts %d Bash prompts from before the last export, want 0", got)
	}

	// Export #2 omits the removed rule, so its record lacks it. Export #1 still remembers it.
	if existing, _, err = LoadExisting(ctx, opts); err != nil {
		t.Fatal(err)
	}
	recordExport(t, st, againID, jobNow.Add(time.Hour), again, existing)
	third, _, err := Suggest(ctx, st, cfg, opts)
	if err != nil {
		t.Fatalf("third Suggest: %v", err)
	}
	requireNotSuggested(t, third, removed)
}
