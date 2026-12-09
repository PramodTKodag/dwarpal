// Package learn turns human-approved tool calls into least-privilege rule
// suggestions. It is deterministic: the same calls and params give the same set.
package learn

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"github.com/PramodTKodag/dwarpal/internal/denylist"
	"github.com/PramodTKodag/dwarpal/internal/rules"
)

// Params are the thresholds and context for one learn run. The caller has
// already limited the calls to the learning window.
type Params struct {
	Now                  time.Time
	MinDevelopers        int
	MinCalls             int
	MinFilesForDirGlob   int
	CompanyFloorMinRepos int
	Deny                 []denylist.Entry
	Existing             rules.Layers // current company file + repo files
	HumanRemoved         []rules.ScopedRule
	LastExportAt         time.Time // zero if never exported
}

// Evidence explains why a rule is suggested.
type Evidence struct {
	Calls         int
	Developers    int
	Repos         int
	Samples       []string // up to 3 masked commands/paths/domains, sorted
	PopupsRemoved int
}

// Suggestion is one proposed rule with its evidence.
type Suggestion struct {
	ID       string // first 12 hex of sha256(scope|behavior|rule)
	Rule     rules.ScopedRule
	Evidence Evidence
}

// Conflict is a candidate that a deny-list entry or an existing deny rule would block.
// It is never suggested.
type Conflict struct {
	Candidate rules.ScopedRule
	DenyRule  rules.Rule
	Reason    string
}

// Drift summarizes what changed since the last export.
type Drift struct {
	NewTools        []string       // tools first seen after LastExportAt
	PromptsByTool   map[string]int // human-approved prompts after LastExportAt
	StaleRules      []rules.ScopedRule
	UnresolvedCalls int
}

// SuggestionSet is the output of one learn run.
type SuggestionSet struct {
	CreatedAt   time.Time
	Suggestions []Suggestion
	Conflicts   []Conflict
	Drift       Drift
}

// ErrInvalidParams is returned when a threshold is below its minimum.
var ErrInvalidParams = errors.New("invalid learn parameters")

func (p Params) validate() error {
	switch {
	case p.MinDevelopers < 1:
		return fmt.Errorf("min developers %d < 1: %w", p.MinDevelopers, ErrInvalidParams)
	case p.MinCalls < 1:
		return fmt.Errorf("min calls %d < 1: %w", p.MinCalls, ErrInvalidParams)
	case p.MinFilesForDirGlob < 2:
		return fmt.Errorf("min files for dir glob %d < 2: %w", p.MinFilesForDirGlob, ErrInvalidParams)
	case p.CompanyFloorMinRepos < 2:
		return fmt.Errorf("company floor min repos %d < 2: %w", p.CompanyFloorMinRepos, ErrInvalidParams)
	}
	return nil
}

// SuggestionID is the stable ID of a scoped rule: the first 12 hex characters of
// sha256("<scope>|<behavior>|<rule>"), where scope is "company" or "repo:<repo>".
func SuggestionID(sr rules.ScopedRule) string {
	scope := string(rules.ScopeCompany)
	if sr.Scope.Kind == rules.ScopeRepo {
		scope = "repo:" + sr.Scope.Repo
	}
	sum := sha256.Sum256([]byte(scope + "|" + string(sr.Behavior) + "|" + sr.Rule.String()))
	return hex.EncodeToString(sum[:])[:12]
}

// Apply returns existing layers plus every suggestion (used by replay and export).
func (s SuggestionSet) Apply(existing rules.Layers) rules.Layers {
	out := existing
	for _, sg := range s.Suggestions {
		out = out.Add(sg.Rule)
	}
	return out
}
