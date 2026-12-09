package jobs

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/PramodTKodag/dwarpal/internal/denylist"
	"github.com/PramodTKodag/dwarpal/internal/learn"
	"github.com/PramodTKodag/dwarpal/internal/rules"
	"github.com/PramodTKodag/dwarpal/internal/store"
)

func hasWarning(warnings []string, substr string) bool {
	return slices.ContainsFunc(warnings, func(w string) bool { return strings.Contains(w, substr) })
}

// learnSet is a suggestion set created at jobNow.
func learnSet(suggestions ...learn.Suggestion) learn.SuggestionSet {
	return learn.SuggestionSet{CreatedAt: jobNow, Suggestions: suggestions}
}

func passReplay(t *testing.T, st *store.Store, setID int64) {
	t.Helper()
	if err := st.SaveReplay(t.Context(), setID, true, []byte(`{"passed":true}`)); err != nil {
		t.Fatal(err)
	}
}

func failReplay(t *testing.T, st *store.Store, setID int64) {
	t.Helper()
	if err := st.SaveReplay(t.Context(), setID, false, []byte(`{"passed":false}`)); err != nil {
		t.Fatal(err)
	}
}

func TestReplayedSetGate(t *testing.T) {
	seed := func(t *testing.T, st *store.Store) int64 {
		return saveSet(t, st, suggestion("f1", repoAllow(frontendRepo, "npm test *")))
	}
	tests := []struct {
		name     string
		seed     func(t *testing.T, st *store.Store)
		wantErrs []error // nil: the gate opens
	}{
		// An empty store has nothing replayed: the same exit as "never replayed".
		{"no suggestion set", func(*testing.T, *store.Store) {}, []error{ErrReplayNotPassed, ErrNoSuggestionSet}},
		{"never replayed", func(t *testing.T, st *store.Store) { seed(t, st) }, []error{ErrReplayNotPassed}},
		{"replay failed", func(t *testing.T, st *store.Store) { failReplay(t, st, seed(t, st)) }, []error{ErrReplayNotPassed}},
		{"latest replay failed after a pass", func(t *testing.T, st *store.Store) {
			id := seed(t, st)
			passReplay(t, st, id)
			failReplay(t, st, id)
		}, []error{ErrReplayNotPassed}},
		{"only an older set passed", func(t *testing.T, st *store.Store) {
			passReplay(t, st, seed(t, st))
			seed(t, st)
		}, []error{ErrReplayNotPassed}},
		{"latest replay passed after a failure", func(t *testing.T, st *store.Store) {
			id := seed(t, st)
			failReplay(t, st, id)
			passReplay(t, st, id)
		}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			st, _ := jobFixture(t)
			tt.seed(t, st)
			set, setID, err := replayedSet(t.Context(), st)
			if tt.wantErrs == nil {
				if err != nil || setID == 0 || len(set.Suggestions) != 1 {
					t.Fatalf("replayedSet = %d suggestions, set %d, %v; want the passed set", len(set.Suggestions), setID, err)
				}
				return
			}
			for _, want := range tt.wantErrs {
				if !errors.Is(err, want) {
					t.Errorf("err = %v, want it to wrap %v", err, want)
				}
			}
			if err != nil && strings.Contains(err.Error(), "npm") {
				t.Errorf("gate error leaks rule text: %v", err)
			}
		})
	}
}

func TestPlanExport(t *testing.T) {
	present := repoAllow(frontendRepo, "npm test *")
	removedRepo := repoAllow(frontendRepo, "npm run lint *")
	removedCompany := companyAllow("git push *")
	existing := layers(repoAllow(frontendRepo, "make build *"), present)
	deny := []denylist.Entry{{Rule: rules.Rule{Tool: "Bash", Specifier: "rm -rf *"}, Reason: "destructive"}}
	set := learnSet(
		suggestion("c1", companyAllow("git status *")),
		suggestion("f1", repoAllow(frontendRepo, "npm ci *")),
		suggestion("f2", present),
		suggestion("f3", removedRepo),
		suggestion("b1", repoAllow(backendRepo, "go test *")),
	)
	set.Drift = learn.Drift{NewTools: []string{"WebFetch"}, UnresolvedCalls: 2}
	checkouts := map[string]string{frontendRepo: "/repos/frontend"}

	p, err := planExport(set, existing, checkouts, []rules.ScopedRule{removedCompany, removedRepo}, deny, "")
	if err != nil {
		t.Fatalf("planExport: %v", err)
	}

	wantWrite := layers(companyAllow("git status *"), repoAllow(frontendRepo, "npm ci *"), present)
	if diff := cmp.Diff(wantWrite.Rules(), p.write.Rules()); diff != "" {
		t.Errorf("write (-want +got):\n%s", diff)
	}
	// Already present rules are written (a no-op merge) but not recorded; deny entries never are.
	wantExported := layers(companyAllow("git status *"), repoAllow(frontendRepo, "npm ci *"))
	if diff := cmp.Diff(wantExported.Rules(), p.exported.Rules()); diff != "" {
		t.Errorf("exported (-want +got):\n%s", diff)
	}
	denyRule := rules.ScopedRule{Scope: rules.Scope{Kind: rules.ScopeCompany}, Behavior: rules.Deny, Rule: deny[0].Rule}
	wantProposed := layers(append(wantWrite.Rules(), append(existing.Rules(), denyRule)...)...)
	if diff := cmp.Diff(wantProposed.Rules(), p.proposed.Rules()); diff != "" {
		t.Errorf("proposed (-want +got):\n%s", diff)
	}
	// The report lists only what is written; every other field of the set is kept.
	wantReported := set
	wantReported.Suggestions = []learn.Suggestion{set.Suggestions[0], set.Suggestions[1], set.Suggestions[2]}
	if diff := cmp.Diff(wantReported, p.reported, cmpopts.EquateEmpty()); diff != "" {
		t.Errorf("reported (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff(checkouts, p.checkouts); diff != "" {
		t.Errorf("checkouts (-want +got):\n%s", diff)
	}
	wantWarnings := []string{
		"Rule company allow `Bash(git push *)` was removed by a human after an earlier export; Dwarpal does not add it again.",
		"Rule repo `github.com/acme/frontend` allow `Bash(npm run lint *)` was removed by a human after an earlier export; Dwarpal does not add it again.",
		"Repo `github.com/acme/backend` has suggestions but no checkout under --repos; its rules were not exported.",
		"No --company-file given: the company file was generated from scratch; deploying it replaces any existing managed settings.",
	}
	if diff := cmp.Diff(wantWarnings, p.warnings); diff != "" {
		t.Errorf("warnings (-want +got):\n%s", diff)
	}
}

func TestPlanExportWithCompanyFileOmitsScratchWarning(t *testing.T) {
	set := learnSet(suggestion("c1", companyAllow("git status *")))
	p, err := planExport(set, rules.Layers{}, nil, nil, nil, "/etc/claude-code/managed-settings.json")
	if err != nil {
		t.Fatal(err)
	}
	if len(p.warnings) != 0 {
		t.Errorf("warnings = %q, want none", p.warnings)
	}
}

// Undiscovered repos get one warning each, sorted, however many suggestions they have.
func TestPlanExportWarnsOncePerUndiscoveredRepo(t *testing.T) {
	set := learnSet(
		suggestion("z1", repoAllow("github.com/acme/zeta", "make *")),
		suggestion("b1", repoAllow(backendRepo, "go test *")),
		suggestion("b2", repoAllow(backendRepo, "go vet *")),
	)
	p, err := planExport(set, rules.Layers{}, nil, nil, nil, "company.json")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"Repo `github.com/acme/backend` has suggestions but no checkout under --repos; its rules were not exported.",
		"Repo `github.com/acme/zeta` has suggestions but no checkout under --repos; its rules were not exported.",
	}
	if diff := cmp.Diff(want, p.warnings); diff != "" {
		t.Errorf("warnings (-want +got):\n%s", diff)
	}
	if got := p.write.Rules(); len(got) != 0 {
		t.Errorf("write = %v, want nothing", got)
	}
}

// A repo name or rule that Markdown would render as a link stays inside a code span.
func TestPlanExportFencesCallDerivedText(t *testing.T) {
	repo := "github.com/acme/[x](https:"
	removed := companyAllow("echo `[x](https://evil.example)`")
	set := learnSet(suggestion("r1", repoAllow(repo, "make *")))
	p, err := planExport(set, rules.Layers{}, nil, []rules.ScopedRule{removed}, nil, "company.json")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"Rule company allow `` Bash(echo `[x](https://evil.example)`) `` was removed by a human after an earlier export; Dwarpal does not add it again.",
		"Repo `github.com/acme/[x](https:` has suggestions but no checkout under --repos; its rules were not exported.",
	}
	if diff := cmp.Diff(want, p.warnings); diff != "" {
		t.Errorf("warnings (-want +got):\n%s", diff)
	}
}

// S10: a rule that would not read back as itself from the written file is refused before any
// file is rendered. The error names only the count.
func TestPlanExportRefusesNonCanonicalRules(t *testing.T) {
	colonForm := repoAllow(frontendRepo, "npm secret:*")
	controlRune := companyAllow("echo secret\nrm -rf /")
	set := learnSet(
		suggestion("f1", colonForm),
		suggestion("c1", controlRune),
		suggestion("ok", companyAllow("git status *")),
		// Not written (no checkout), so not checked.
		suggestion("b1", repoAllow(backendRepo, "go secret:*")),
	)
	_, err := planExport(set, rules.Layers{}, map[string]string{frontendRepo: "/repos/frontend"}, nil, nil, "")
	if !errors.Is(err, rules.ErrInvalidRule) {
		t.Fatalf("err = %v, want rules.ErrInvalidRule", err)
	}
	if !strings.Contains(err.Error(), "2 rules") {
		t.Errorf("err = %v, want the count of bad rules (2)", err)
	}
	if strings.Contains(err.Error(), "secret") || strings.Contains(err.Error(), "npm") {
		t.Errorf("error leaks rule text: %v", err)
	}
}

func TestFreshReplay(t *testing.T) {
	plan := func(t *testing.T) (rules.Layers, exportPlan) {
		t.Helper()
		existing := layers(repoAllow(frontendRepo, "make build *"))
		set := learnSet(suggestion("f1", repoAllow(frontendRepo, "npm test *")))
		p, err := planExport(set, existing, map[string]string{frontendRepo: "/repos/frontend"}, nil, nil, "company.json")
		if err != nil {
			t.Fatal(err)
		}
		return existing, p
	}

	t.Run("passes", func(t *testing.T) {
		st, cfg := jobFixture(t)
		upsert(t, st, approvedBash("toolu_a", "u1", frontendRepo, "npm test --ci"))
		existing, p := plan(t)
		rep, err := freshReplay(t.Context(), st, cfg, jobNow, existing, p)
		if err != nil {
			t.Fatalf("freshReplay: %v", err)
		}
		if !rep.Passed() || rep.TotalCalls != 1 || rep.PopupsRemoved != 1 {
			t.Errorf("report = %+v; want one call, one pop-up removed, passed", rep)
		}
	})

	t.Run("history turned over-broad after replay", func(t *testing.T) {
		st, cfg := jobFixture(t)
		upsert(t, st, rejectedBash("toolu_r", "u1", frontendRepo, "npm test --watch"))
		existing, p := plan(t)
		_, err := freshReplay(t.Context(), st, cfg, jobNow, existing, p)
		if !errors.Is(err, ErrReplayNotPassed) {
			t.Fatalf("err = %v, want ErrReplayNotPassed", err)
		}
		if strings.Contains(err.Error(), "npm") {
			t.Errorf("error leaks commands or rules: %v", err)
		}
	})

	t.Run("calls before the window do not count", func(t *testing.T) {
		st, cfg := jobFixture(t)
		old := rejectedBash("toolu_old", "u1", frontendRepo, "npm test --watch")
		old.OccurredAt = jobNow.AddDate(0, 0, -cfg.Learn.WindowDays).Add(-time.Hour)
		upsert(t, st, old)
		existing, p := plan(t)
		if _, err := freshReplay(t.Context(), st, cfg, jobNow, existing, p); err != nil {
			t.Fatalf("freshReplay: %v", err)
		}
	})
}
