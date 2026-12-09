package learn

import (
	"cmp"
	"fmt"
	"iter"
	"maps"
	"slices"

	"github.com/PramodTKodag/dwarpal/internal/denylist"
	"github.com/PramodTKodag/dwarpal/internal/rules"
	"github.com/PramodTKodag/dwarpal/internal/toolcall"
)

// Reasons for conflicts with deny rules already in the company or repo files.
const (
	reasonExistingCompanyDeny = "Denied by the current company settings."
	reasonExistingRepoDeny    = "Denied by the current repo settings."
)

// tally collects the evidence for one rule in one repo.
type tally struct {
	calls   []int // indexes into the buffered calls; one entry per call
	units   []toolcall.Call
	samples map[string]bool
}

func (t *tally) add(callIndex int, o observation) {
	if len(t.calls) == 0 || t.calls[len(t.calls)-1] != callIndex {
		t.calls = append(t.calls, callIndex)
	}
	t.units = append(t.units, o.unit)
	t.samples[boundSample(o.sample)] = true
}

// candidate is a scoped rule with its merged evidence, before the gates run.
type candidate struct {
	rule    rules.ScopedRule
	calls   []int
	units   []toolcall.Call
	samples map[string]bool
}

func newCandidate(scope rules.Scope, r rules.Rule) candidate {
	return candidate{rule: rules.ScopedRule{Scope: scope, Behavior: rules.Allow, Rule: r}, samples: map[string]bool{}}
}

func (c *candidate) merge(t *tally) {
	c.calls = append(c.calls, t.calls...)
	c.units = append(c.units, t.units...)
	for s := range t.samples {
		c.samples[s] = true
	}
}

// denyCheck is one deny rule a candidate's evidence is checked against.
type denyCheck struct {
	rule   rules.Rule
	reason string
	layers rules.Layers
}

// Learn runs generalization, gates and scoping over calls, which the caller has
// already limited to the learning window.
func Learn(calls iter.Seq2[toolcall.Call, error], p Params) (SuggestionSet, error) {
	if err := p.validate(); err != nil {
		return SuggestionSet{}, fmt.Errorf("learn: %w", err)
	}
	var all []toolcall.Call
	for c, err := range calls {
		if err != nil {
			return SuggestionSet{}, fmt.Errorf("learn: read calls: %w", err)
		}
		all = append(all, c)
	}

	set := SuggestionSet{CreatedAt: p.Now, Drift: drift(all, p)}
	rejected := rejectedUnits(all)
	denies := denyChecks(p)
	var passed []candidate
	for _, cand := range candidates(all, p) {
		if !enoughEvidence(all, cand, p) || inExisting(p.Existing, cand.rule) || RemovedByHuman(p.HumanRemoved, cand.rule) {
			continue
		}
		if anyAllowed(cand.rule, rejected) {
			cand.rule.Behavior = rules.Ask
		}
		if conflicts := denyConflicts(cand, denies); len(conflicts) > 0 {
			set.Conflicts = append(set.Conflicts, conflicts...)
			continue
		}
		passed = append(passed, cand)
	}
	set.Suggestions = suggestions(all, passed, p.Existing)
	slices.SortFunc(set.Conflicts, func(a, b Conflict) int {
		return cmp.Or(rules.CompareScoped(a.Candidate, b.Candidate), cmp.Compare(a.DenyRule.String(), b.DenyRule.String()))
	})
	return set, nil
}

// trustedCalls returns the indexes of the calls learning may use as evidence: human-approved,
// with a repo and a developer, and only the first approval of each tool_use_id, so a
// repeated row can't add calls. A tool_use_id that also appears rejected is never evidence.
func trustedCalls(all []toolcall.Call) []int {
	seen := rejectedIDs(all)
	var out []int
	for i, c := range all {
		if !c.HumanApproved() || c.Repo == "" || c.UserKey == "" {
			continue
		}
		if c.ToolUseID != "" {
			if seen[c.ToolUseID] {
				continue
			}
			seen[c.ToolUseID] = true
		}
		out = append(out, i)
	}
	return out
}

// rejectedIDs returns the tool_use_ids of the human-rejected calls.
func rejectedIDs(all []toolcall.Call) map[string]bool {
	ids := map[string]bool{}
	for _, c := range all {
		if c.HumanRejected() && c.ToolUseID != "" {
			ids[c.ToolUseID] = true
		}
	}
	return ids
}

// rejectedUnits returns the units of every human-rejected call.
func rejectedUnits(all []toolcall.Call) []toolcall.Call {
	var out []toolcall.Call
	for _, c := range all {
		if c.HumanRejected() {
			out = append(out, units(c)...)
		}
	}
	return out
}

// tallies groups the observations of the trusted calls by rule, then repo.
func tallies(all []toolcall.Call, p Params) map[rules.Rule]map[string]*tally {
	trusted := trustedCalls(all)
	files := dirFiles(all, trusted)
	byRule := map[rules.Rule]map[string]*tally{}
	for _, i := range trusted {
		c := all[i]
		for _, o := range generalize(c, files, p.MinFilesForDirGlob) {
			if byRule[o.rule] == nil {
				byRule[o.rule] = map[string]*tally{}
			}
			t := byRule[o.rule][c.Repo]
			if t == nil {
				t = &tally{samples: map[string]bool{}}
				byRule[o.rule][c.Repo] = t
			}
			t.add(i, o)
		}
	}
	return byRule
}

// candidates scopes every observed rule, in rule order.
func candidates(all []toolcall.Call, p Params) []candidate {
	byRule := tallies(all, p)
	var out []candidate
	for _, rule := range slices.SortedFunc(maps.Keys(byRule), func(a, b rules.Rule) int { return cmp.Compare(a.String(), b.String()) }) {
		out = append(out, scopeCandidates(all, rule, byRule[rule], p)...)
	}
	return out
}

// scopeCandidates applies the company floor. A repo counts toward CompanyFloorMinRepos only
// if its own tally has MinDevelopers distinct developers, so stray calls can't promote a rule
// company-wide. With enough such repos, they merge into one company candidate; every other
// repo keeps its own candidate. Path rules are always repo-scoped. A rule a human removed from
// any repo is never promoted, so the removal sticks; the removed repo's candidate is then
// blocked by the human-removed gate.
func scopeCandidates(all []toolcall.Call, rule rules.Rule, repos map[string]*tally, p Params) []candidate {
	var floor []string
	if !isPathRule(rule) {
		for _, repo := range slices.Sorted(maps.Keys(repos)) {
			if developers(all, repos[repo].calls) >= p.MinDevelopers {
				floor = append(floor, repo)
			}
		}
	}
	company := len(floor) >= p.CompanyFloorMinRepos && !removedInAnyRepo(p.HumanRemoved, rule)
	var out []candidate
	if company {
		merged := newCandidate(rules.Scope{Kind: rules.ScopeCompany}, rule)
		for _, repo := range floor {
			merged.merge(repos[repo])
		}
		slices.Sort(merged.calls)
		out = append(out, merged)
	}
	for _, repo := range slices.Sorted(maps.Keys(repos)) {
		if company && slices.Contains(floor, repo) {
			continue
		}
		c := newCandidate(rules.Scope{Kind: rules.ScopeRepo, Repo: repo}, rule)
		c.merge(repos[repo])
		out = append(out, c)
	}
	return out
}

// enoughEvidence is gate 1: at least MinDevelopers distinct developers and MinCalls calls.
func enoughEvidence(all []toolcall.Call, c candidate, p Params) bool {
	return len(c.calls) >= p.MinCalls && developers(all, c.calls) >= p.MinDevelopers
}

func developers(all []toolcall.Call, idx []int) int {
	return countDistinct(all, idx, func(x toolcall.Call) string { return x.UserKey })
}

func countDistinct(all []toolcall.Call, idx []int, key func(toolcall.Call) string) int {
	seen := map[string]bool{}
	for _, i := range idx {
		if k := key(all[i]); k != "" {
			seen[k] = true
		}
	}
	return len(seen)
}

// inExisting skips rules already present in the same scope (any behavior), or in the
// company file when the candidate is repo-scoped.
func inExisting(l rules.Layers, sr rules.ScopedRule) bool {
	has := func(s rules.Set) bool {
		return slices.Contains(s.Allow, sr.Rule) || slices.Contains(s.Ask, sr.Rule) || slices.Contains(s.Deny, sr.Rule)
	}
	if has(l.Company) {
		return true
	}
	return sr.Scope.Kind == rules.ScopeRepo && has(l.Repos[sr.Scope.Repo])
}

// RemovedByHuman is gate 4: a rule a human removed after export is never suggested or exported
// again. sr is blocked when a removed rule has the same scope and rule in any behavior, or when
// sr is company-wide and a human removed its rule from any repo file.
func RemovedByHuman(removed []rules.ScopedRule, sr rules.ScopedRule) bool {
	return humanRemoved(removed, sr) || (sr.Scope.Kind == rules.ScopeCompany && removedInAnyRepo(removed, sr.Rule))
}

// humanRemoved reports whether a human removed sr's rule from sr's scope, in any behavior.
func humanRemoved(removed []rules.ScopedRule, sr rules.ScopedRule) bool {
	return slices.ContainsFunc(removed, func(r rules.ScopedRule) bool { return r.Scope == sr.Scope && r.Rule == sr.Rule })
}

// removedInAnyRepo reports whether a human removed rule from some repo file.
func removedInAnyRepo(removed []rules.ScopedRule, rule rules.Rule) bool {
	return slices.ContainsFunc(removed, func(r rules.ScopedRule) bool { return r.Scope.Kind == rules.ScopeRepo && r.Rule == rule })
}

// anyAllowed is gate 2: true if the candidate, as an allow rule, would allow any
// human-rejected unit. Such a candidate becomes an ask suggestion.
func anyAllowed(sr rules.ScopedRule, rejected []toolcall.Call) bool {
	sr.Behavior = rules.Allow
	only := rules.Layers{}.Add(sr)
	return slices.ContainsFunc(rejected, func(c toolcall.Call) bool {
		return rules.Evaluate(only, c).Outcome == rules.OutcomeAllow
	})
}

// denyChecks lists the deny-list entries, then the deny rules already in the company and
// repo files. An existing deny equal to a deny-list rule adds nothing and is skipped.
func denyChecks(p Params) []denyCheck {
	var out []denyCheck
	for _, e := range p.Deny {
		out = append(out, denyCheck{rule: e.Rule, reason: e.Reason, layers: rules.Layers{Company: rules.Set{Deny: []rules.Rule{e.Rule}}}})
	}
	for _, sr := range p.Existing.Rules() {
		if sr.Behavior != rules.Deny || slices.ContainsFunc(p.Deny, func(e denylist.Entry) bool { return e.Rule == sr.Rule }) {
			continue
		}
		reason := reasonExistingCompanyDeny
		if sr.Scope.Kind == rules.ScopeRepo {
			reason = reasonExistingRepoDeny
		}
		out = append(out, denyCheck{rule: sr.Rule, reason: reason, layers: rules.Layers{}.Add(sr)})
	}
	return out
}

// denyConflicts is gate 3: the candidate conflicts with every deny rule that blocks any of
// its evidence units, or that cannot be checked against one ("/p" in the company file, "./p",
// "//p" against a relative path), because such a deny may block it. A broader rule with a
// narrower deny is safe, because deny wins. Each deny rule is reported once per candidate.
func denyConflicts(c candidate, checks []denyCheck) []Conflict {
	var out []Conflict
	for _, d := range checks {
		if slices.ContainsFunc(out, func(x Conflict) bool { return x.DenyRule == d.rule }) {
			continue
		}
		if slices.ContainsFunc(c.units, func(u toolcall.Call) bool { return mayDeny(d.layers, u) }) {
			out = append(out, Conflict{Candidate: c.rule, DenyRule: d.rule, Reason: d.reason})
		}
	}
	return out
}

// mayDeny reports whether a deny rule in l denies the unit or cannot be checked against it.
func mayDeny(l rules.Layers, unit toolcall.Call) bool {
	res := rules.Evaluate(l, unit)
	return res.Outcome == rules.OutcomeDeny ||
		slices.ContainsFunc(res.Unverifiable, func(sr rules.ScopedRule) bool { return sr.Behavior == rules.Deny })
}

// suggestions turns the passed candidates into sorted suggestions with evidence.
func suggestions(all []toolcall.Call, passed []candidate, existing rules.Layers) []Suggestion {
	proposed := existing
	for _, cand := range passed {
		proposed = proposed.Add(cand.rule)
	}
	var out []Suggestion
	for _, cand := range passed {
		out = append(out, Suggestion{
			ID:       SuggestionID(cand.rule),
			Rule:     cand.rule,
			Evidence: evidence(all, cand, existing, proposed),
		})
	}
	slices.SortFunc(out, func(a, b Suggestion) int { return rules.CompareScoped(a.Rule, b.Rule) })
	return out
}

// evidence builds the Evidence for a suggestion. PopupsRemoved counts evidence calls that
// existing rules don't allow but the full proposed set allows with this rule's help.
func evidence(all []toolcall.Call, c candidate, existing, proposed rules.Layers) Evidence {
	ev := Evidence{
		Calls:      len(c.calls),
		Developers: developers(all, c.calls),
		Repos:      countDistinct(all, c.calls, func(x toolcall.Call) string { return x.Repo }),
	}
	samples := slices.Sorted(maps.Keys(c.samples))
	ev.Samples = samples[:min(3, len(samples))]
	if c.rule.Behavior != rules.Allow {
		return ev
	}
	for _, i := range c.calls {
		if rules.Evaluate(existing, all[i]).Outcome == rules.OutcomeAllow {
			continue
		}
		res := rules.Evaluate(proposed, all[i])
		if res.Outcome == rules.OutcomeAllow && slices.Contains(res.Matched, c.rule) {
			ev.PopupsRemoved++
		}
	}
	return ev
}
