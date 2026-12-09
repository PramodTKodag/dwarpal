package export

import "github.com/PramodTKodag/dwarpal/internal/rules"

// HumanRemoved returns rules in previous that are absent from current.
//
// A scope (the company file or one repo file) counts only once it was adopted: at least one
// rule Dwarpal exported to that scope is present in current. Until then the exported file has
// not been copied into place yet, and missing rules are not human removals.
func HumanRemoved(previous, current rules.Layers) []rules.ScopedRule {
	present := map[rules.ScopedRule]bool{}
	for _, r := range current.Rules() {
		present[r] = true
	}
	adopted := map[rules.Scope]bool{}
	for _, r := range previous.Rules() {
		if present[r] {
			adopted[r.Scope] = true
		}
	}
	var removed []rules.ScopedRule
	for _, r := range previous.Rules() {
		if adopted[r.Scope] && !present[r] {
			removed = append(removed, r)
		}
	}
	return removed
}
