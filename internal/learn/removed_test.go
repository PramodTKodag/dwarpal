package learn

import (
	"testing"

	"github.com/PramodTKodag/dwarpal/internal/rules"
)

func TestRemovedByHuman(t *testing.T) {
	removed := []rules.ScopedRule{
		repoRule(t, web, rules.Allow, "Bash(npm run lint *)"),
		companyRule(t, rules.Ask, "Bash(git push *)"),
	}
	tests := []struct {
		name string
		sr   rules.ScopedRule
		want bool
	}{
		{"same scope, behavior and rule", repoRule(t, web, rules.Allow, "Bash(npm run lint *)"), true},
		{"same scope and rule, other behavior", repoRule(t, web, rules.Ask, "Bash(npm run lint *)"), true},
		{"company rule removed from a repo", companyRule(t, rules.Allow, "Bash(npm run lint *)"), true},
		{"company rule removed from the company file, other behavior", companyRule(t, rules.Allow, "Bash(git push *)"), true},
		{"same rule in another repo", repoRule(t, api, rules.Allow, "Bash(npm run lint *)"), false},
		{"repo rule removed only from the company file", repoRule(t, web, rules.Allow, "Bash(git push *)"), false},
		{"other rule", companyRule(t, rules.Allow, "Bash(npm test *)"), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := RemovedByHuman(removed, tt.sr); got != tt.want {
				t.Errorf("RemovedByHuman(%v) = %v, want %v", tt.sr, got, tt.want)
			}
		})
	}
	if RemovedByHuman(nil, companyRule(t, rules.Allow, "Bash(npm run lint *)")) {
		t.Error("RemovedByHuman with no removals = true")
	}
}
