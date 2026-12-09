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
