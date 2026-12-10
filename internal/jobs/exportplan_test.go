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

	p, err := planExport(set, existing, checkouts, []rules.ScopedRule{removedCompany, removedRepo}, deny, "", true)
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
	if diff := cmp.Diff(existing.Rules(), p.existing.Rules()); diff != "" {
		t.Errorf("existing (-want +got):\n%s", diff)
	}
	// Only the removal this export drops is warned about; git push is not in the set.
	wantWarnings := []string{
		"Rule repo `github.com/acme/frontend` allow `Bash(npm run lint *)` was not exported: a human removed the same rule after an earlier export, and Dwarpal does not add it again.",
		"Repo `github.com/acme/backend` has suggestions but no checkout under --repos; its rules were not exported.",
		"No existing company file was merged: the company file was generated from scratch; deploying it replaces any existing managed settings. Without an existing file, Dwarpal cannot detect rules a human removed from the company file.",
	}
	if diff := cmp.Diff(wantWarnings, p.warnings); diff != "" {
		t.Errorf("warnings (-want +got):\n%s", diff)
	}
}

func TestPlanExportWithCompanyFileOmitsScratchWarning(t *testing.T) {
	set := learnSet(suggestion("c1", companyAllow("git status *")))
	p, err := planExport(set, rules.Layers{}, nil, nil, nil, "/etc/claude-code/managed-settings.json", true)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.warnings) != 0 {
		t.Errorf("warnings = %q, want none", p.warnings)
	}
}

// Without the company file there is nothing to generate "from scratch", so the planner does not
// warn about a missing --company-file; the per-repo warnings stay.
func TestPlanExportWithoutCompanyOmitsScratchWarning(t *testing.T) {
	set := learnSet(suggestion("f1", repoAllow(frontendRepo, "npm test *")), suggestion("b1", repoAllow(backendRepo, "go test *")))
	p, err := planExport(set, rules.Layers{}, map[string]string{frontendRepo: "/repos/frontend"}, nil, nil, "", false)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"Repo `github.com/acme/backend` has suggestions but no checkout under --repos; its rules were not exported."}
	if diff := cmp.Diff(want, p.warnings); diff != "" {
		t.Errorf("warnings (-want +got):\n%s", diff)
	}
}

// A company-scope suggestion has no file to go into in a solo export: it is skipped with a
// warning and is not written, reported, recorded as exported or replayed. The same suggestion in
// a team export is written as before.
func TestPlanExportSkipsCompanyRulesWithoutCompanyFile(t *testing.T) {
	company := companyAllow("git status *")
	repo := repoAllow(frontendRepo, "npm test *")
	set := learnSet(suggestion("c1", company), suggestion("f1", repo))
	checkouts := map[string]string{frontendRepo: "/repos/frontend"}

	solo, err := planExport(set, rules.Layers{}, checkouts, nil, nil, "", false)
	if err != nil {
		t.Fatal(err)
	}
	for name, got := range map[string][]rules.ScopedRule{
		"write": solo.write.Rules(), "exported": solo.exported.Rules(), "proposed": solo.proposed.Rules(),
	} {
		if slices.Contains(got, company) || !slices.Contains(got, repo) {
			t.Errorf("solo %s = %v; want the repo rule and not the company rule", name, got)
		}
	}
	if len(solo.reported.Suggestions) != 1 || solo.reported.Suggestions[0].Rule != repo {
		t.Errorf("solo reported = %v, want only the repo suggestion", solo.reported.Suggestions)
	}
	wantWarnings := []string{
		"Rule company allow `Bash(git status *)` was not exported: it applies company-wide, and a solo report " +
			"writes no company file. Run dwarpal report --company to include company-wide rules.",
	}
	if diff := cmp.Diff(wantWarnings, solo.warnings); diff != "" {
		t.Errorf("solo warnings (-want +got):\n%s", diff)
	}

	team, err := planExport(set, rules.Layers{}, checkouts, nil, nil, "company.json", true)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(team.write.Rules(), company) || !slices.Contains(team.exported.Rules(), company) || len(team.warnings) != 0 {
		t.Errorf("team write = %v, exported = %v, warnings = %q; want the company rule written and no warning",
			team.write.Rules(), team.exported.Rules(), team.warnings)
	}
}

// A set made before a removal was visible must not bring the rule back in a broader form. The
// planner blocks what learn blocks: the same scope and rule in any behavior, and a company rule
// whose text a human removed from any repo file.
func TestPlanExportDropsRulesLearnWouldBlock(t *testing.T) {
	lint := "npm run lint *"
	askLint := repoAllow(frontendRepo, lint)
	askLint.Behavior = rules.Ask
	checkouts := map[string]string{frontendRepo: "/repos/frontend", backendRepo: "/repos/backend"}
	tests := []struct {
		name      string
		removed   rules.ScopedRule
		suggested rules.ScopedRule
		dropped   bool
	}{
		{"repo removal blocks the promoted company rule", repoAllow(frontendRepo, lint), companyAllow(lint), true},
		{"removed ask blocks a broader allow", askLint, repoAllow(frontendRepo, lint), true},
		{"removal in one repo leaves another repo alone", repoAllow(frontendRepo, lint), repoAllow(backendRepo, lint), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			set := learnSet(suggestion("s1", tt.suggested))
			existing := layers(repoAllow(frontendRepo, "npm test *"))
			p, err := planExport(set, existing, checkouts, []rules.ScopedRule{tt.removed}, nil, "company.json", true)
			if err != nil {
				t.Fatal(err)
			}
			written := slices.Contains(p.write.Rules(), tt.suggested)
			if written == tt.dropped {
				t.Fatalf("write = %v; want %v dropped = %v", p.write.Rules(), tt.suggested, tt.dropped)
			}
			if recorded := slices.Contains(p.exported.Rules(), tt.suggested); recorded == tt.dropped {
				t.Errorf("exported = %v; want %v dropped = %v", p.exported.Rules(), tt.suggested, tt.dropped)
			}
			if warned := hasWarning(p.warnings, "a human removed the same rule"); warned != tt.dropped {
				t.Errorf("warnings = %q; want a removal warning = %v", p.warnings, tt.dropped)
			}
		})
	}
}

// Undiscovered repos get one warning each, sorted, however many suggestions they have.
func TestPlanExportWarnsOncePerUndiscoveredRepo(t *testing.T) {
	set := learnSet(
		suggestion("z1", repoAllow("github.com/acme/zeta", "make *")),
		suggestion("b1", repoAllow(backendRepo, "go test *")),
		suggestion("b2", repoAllow(backendRepo, "go vet *")),
	)
	p, err := planExport(set, rules.Layers{}, nil, nil, nil, "company.json", true)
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
	set := learnSet(suggestion("c1", removed), suggestion("r1", repoAllow(repo, "make *")))
	p, err := planExport(set, rules.Layers{}, nil, []rules.ScopedRule{removed}, nil, "company.json", true)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"Rule company allow `` Bash(echo `[x](https://evil.example)`) `` was not exported: a human removed the same rule after an earlier export, and Dwarpal does not add it again.",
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
	_, err := planExport(set, rules.Layers{}, map[string]string{frontendRepo: "/repos/frontend"}, nil, nil, "", true)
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
	plan := func(t *testing.T) exportPlan {
		t.Helper()
		existing := layers(repoAllow(frontendRepo, "make build *"))
		set := learnSet(suggestion("f1", repoAllow(frontendRepo, "npm test *")))
		p, err := planExport(set, existing, map[string]string{frontendRepo: "/repos/frontend"}, nil, nil, "company.json", true)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}

	t.Run("passes", func(t *testing.T) {
		st, cfg := jobFixture(t)
		upsert(t, st, approvedBash("toolu_a", "u1", frontendRepo, "npm test --ci"))
		p := plan(t)
		rep, err := freshReplay(t.Context(), st, cfg, jobNow, p)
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
		p := plan(t)
		_, err := freshReplay(t.Context(), st, cfg, jobNow, p)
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
		p := plan(t)
		if _, err := freshReplay(t.Context(), st, cfg, jobNow, p); err != nil {
			t.Fatalf("freshReplay: %v", err)
		}
	})
}
