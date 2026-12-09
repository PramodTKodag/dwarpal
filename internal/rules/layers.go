package rules

import (
	"cmp"
	"maps"
	"slices"
)

// Set is the permissions block of one settings file.
type Set struct{ Allow, Ask, Deny []Rule }

// ScopeKind says which settings file a rule belongs to.
type ScopeKind string

const (
	ScopeCompany ScopeKind = "company"
	ScopeRepo    ScopeKind = "repo"
)

// Scope is the company file or one repo's .claude/settings.json.
type Scope struct {
	Kind ScopeKind
	Repo string // normalized repo when Kind==ScopeRepo
}

// ScopedRule is a rule placed in a settings file and list.
type ScopedRule struct {
	Scope    Scope
	Behavior Behavior
	Rule     Rule
}

// Layers is the company floor plus every repo layer.
type Layers struct {
	Company Set
	Repos   map[string]Set // key: normalized repo
}

// list returns the slice for behavior b.
func (s Set) list(b Behavior) []Rule {
	switch b {
	case Allow:
		return s.Allow
	case Ask:
		return s.Ask
	default:
		return s.Deny
	}
}

func (s Set) with(b Behavior, r Rule) Set {
	if slices.Contains(s.list(b), r) {
		return s
	}
	switch b {
	case Allow:
		s.Allow = append(slices.Clip(s.Allow), r)
	case Ask:
		s.Ask = append(slices.Clip(s.Ask), r)
	default:
		s.Deny = append(slices.Clip(s.Deny), r)
	}
	return s
}

// Add returns a copy of l with sr added. Adding a rule that is already present is a no-op.
func (l Layers) Add(sr ScopedRule) Layers {
	out := Layers{Company: l.Company, Repos: maps.Clone(l.Repos)}
	if sr.Scope.Kind == ScopeCompany {
		out.Company = out.Company.with(sr.Behavior, sr.Rule)
		return out
	}
	if out.Repos == nil {
		out.Repos = map[string]Set{}
	}
	out.Repos[sr.Scope.Repo] = out.Repos[sr.Scope.Repo].with(sr.Behavior, sr.Rule)
	return out
}

var behaviors = []Behavior{Allow, Ask, Deny}

// Rules returns every rule in a deterministic order: scope, behavior, rule string.
func (l Layers) Rules() []ScopedRule {
	var out []ScopedRule
	appendSet := func(scope Scope, s Set) {
		for _, b := range behaviors {
			for _, r := range s.list(b) {
				out = append(out, ScopedRule{Scope: scope, Behavior: b, Rule: r})
			}
		}
	}
	appendSet(Scope{Kind: ScopeCompany}, l.Company)
	for repo, s := range l.Repos {
		appendSet(Scope{Kind: ScopeRepo, Repo: repo}, s)
	}
	slices.SortFunc(out, CompareScoped)
	return slices.CompactFunc(out, func(a, b ScopedRule) bool { return a == b })
}

// CompareScoped orders scoped rules by scope kind, repo, behavior, then rule string.
func CompareScoped(a, b ScopedRule) int {
	return cmp.Or(
		cmp.Compare(a.Scope.Kind, b.Scope.Kind),
		cmp.Compare(a.Scope.Repo, b.Scope.Repo),
		cmp.Compare(a.Behavior, b.Behavior),
		cmp.Compare(a.Rule.String(), b.Rule.String()),
	)
}
