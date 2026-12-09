// Package replay tests a proposed ruleset against recorded tool calls and reports what would change.
package replay

import (
	"fmt"
	"iter"

	"github.com/PramodTKodag/dwarpal/internal/rules"
	"github.com/PramodTKodag/dwarpal/internal/toolcall"
)

// Item is one call that changed outcome, with the proposed rules that decided it. For an
// over-broad call no rule decided, Rules holds the new allow rules that could not be evaluated.
type Item struct {
	Call  toolcall.Call
	Rules []rules.ScopedRule
}

// Report summarises how the proposed ruleset would have treated the replayed calls.
type Report struct {
	PopupsRemoved int
	OverBroad     []Item
	NewlyBlocked  []Item
	Stale         []rules.ScopedRule
	Unverifiable  []rules.ScopedRule
	TotalCalls    int
}

// Passed reports whether no proposed rule newly allows a call a human rejected.
func (r Report) Passed() bool { return len(r.OverBroad) == 0 }

// Run evaluates every call under the current and the proposed layers.
//
//   - Pop-up removed: a human approved the call, current asks or has no match, proposed allows.
//   - Over-broad: a human rejected the call and a proposed rule that is not in current newly
//     allows it, or a new proposed allow rule could not be evaluated for it. A call allowed
//     only by rules already in current is not counted. The gate fails closed: Claude Code may
//     resolve an unevaluated rule on a laptop and allow the call.
//   - Newly blocked: the call was accepted, current does not deny it, proposed denies it.
//   - Stale: an existing allow or ask rule that decided no call.
//   - Unverifiable: a rule the matcher could not evaluate (cwd-relative path rules).
func Run(calls iter.Seq2[toolcall.Call, error], current, proposed rules.Layers) (Report, error) {
	var rep Report
	existing := map[rules.ScopedRule]bool{}
	markAll(existing, current.Rules())
	matched := map[rules.ScopedRule]bool{}
	unverifiable := map[rules.ScopedRule]bool{}
	for call, err := range calls {
		if err != nil {
			return Report{}, fmt.Errorf("replay: read calls: %w", err)
		}
		rep.TotalCalls++
		before := rules.Evaluate(current, call)
		after := rules.Evaluate(proposed, call)
		markAll(matched, before.Matched)
		markAll(unverifiable, before.Unverifiable)
		markAll(unverifiable, after.Unverifiable)

		switch {
		case call.HumanRejected() && after.Outcome == rules.OutcomeAllow:
			if added := newRules(after.Matched, existing); len(added) > 0 {
				rep.OverBroad = append(rep.OverBroad, Item{Call: call, Rules: added})
			}
		case call.HumanApproved() && prompted(before.Outcome) && after.Outcome == rules.OutcomeAllow:
			rep.PopupsRemoved++
		}
		if call.HumanRejected() && after.Outcome != rules.OutcomeAllow {
			if unchecked := newUnverifiableAllows(after.Unverifiable, existing); len(unchecked) > 0 {
				rep.OverBroad = append(rep.OverBroad, Item{Call: call, Rules: unchecked})
			}
		}
		if call.Decision == toolcall.DecisionAccept &&
			before.Outcome != rules.OutcomeDeny && after.Outcome == rules.OutcomeDeny {
			rep.NewlyBlocked = append(rep.NewlyBlocked, Item{Call: call, Rules: after.Matched})
		}
	}
	rep.Stale = staleRules(current, matched, unverifiable)
	rep.Unverifiable = pick(proposed, unverifiable)
	return rep, nil
}

// prompted reports whether Claude Code would show a permission prompt for this outcome.
func prompted(o rules.Outcome) bool {
	return o == rules.OutcomeAsk || o == rules.OutcomeNoMatch
}

// newRules returns the rules that are not already in the current layers, in the order
// Evaluate returned them.
func newRules(matched []rules.ScopedRule, existing map[rules.ScopedRule]bool) []rules.ScopedRule {
	var out []rules.ScopedRule
	for _, r := range matched {
		if !existing[r] {
			out = append(out, r)
		}
	}
	return out
}

// newUnverifiableAllows returns the unverifiable allow rules that are not already in the
// current layers, in the order Evaluate returned them.
func newUnverifiableAllows(unverifiable []rules.ScopedRule, existing map[rules.ScopedRule]bool) []rules.ScopedRule {
	var out []rules.ScopedRule
	for _, r := range unverifiable {
		if r.Behavior == rules.Allow && !existing[r] {
			out = append(out, r)
		}
	}
	return out
}

func markAll(set map[rules.ScopedRule]bool, rs []rules.ScopedRule) {
	for _, r := range rs {
		set[r] = true
	}
}

// staleRules returns existing allow and ask rules that decided no call. Deny rules are
// excluded: a deny that never fires is working as intended.
func staleRules(current rules.Layers, matched, unverifiable map[rules.ScopedRule]bool) []rules.ScopedRule {
	var stale []rules.ScopedRule
	for _, r := range current.Rules() {
		if r.Behavior != rules.Deny && !matched[r] && !unverifiable[r] {
			stale = append(stale, r)
		}
	}
	return stale
}

// pick returns the rules of l that are in set, in l.Rules() order. proposed is a superset of
// current, so picking from proposed keeps every unverifiable rule in a deterministic order.
func pick(l rules.Layers, set map[rules.ScopedRule]bool) []rules.ScopedRule {
	var out []rules.ScopedRule
	for _, r := range l.Rules() {
		if set[r] {
			out = append(out, r)
		}
	}
	return out
}
