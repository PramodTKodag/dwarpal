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
