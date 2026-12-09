package jobs

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/PramodTKodag/dwarpal/internal/config"
	"github.com/PramodTKodag/dwarpal/internal/denylist"
	"github.com/PramodTKodag/dwarpal/internal/export"
	"github.com/PramodTKodag/dwarpal/internal/learn"
	"github.com/PramodTKodag/dwarpal/internal/replay"
	"github.com/PramodTKodag/dwarpal/internal/rules"
	"github.com/PramodTKodag/dwarpal/internal/store"
)

// ErrReplayNotPassed means export refused: the latest suggestion set has no passing replay,
// or a fresh replay of the rules being written no longer passes.
var ErrReplayNotPassed = errors.New("latest replay of the current suggestion set has not passed")

// warnNoCompanyFile is shown when export builds the company file without --company-file.
const warnNoCompanyFile = "No --company-file given: the company file was generated from scratch; " +
	"deploying it replaces any existing managed settings."

// replayedSet returns the latest suggestion set and its ID once the latest replay of that set
// passed. It fails closed: no set, a set never replayed, or a failed latest replay all return
// ErrReplayNotPassed. A pass recorded for an older set does not count.
func replayedSet(ctx context.Context, st *store.Store) (learn.SuggestionSet, int64, error) {
	set, setID, err := latestSuggestionSet(ctx, st)
	if errors.Is(err, ErrNoSuggestionSet) {
		return learn.SuggestionSet{}, 0, fmt.Errorf("%w: %w", ErrReplayNotPassed, err)
	}
	if err != nil {
		return learn.SuggestionSet{}, 0, err
	}
	if err := requirePassedReplay(ctx, st, setID); err != nil {
		return learn.SuggestionSet{}, 0, err
	}
	return set, setID, nil
}

// requirePassedReplay returns ErrReplayNotPassed unless the latest replay of setID passed.
func requirePassedReplay(ctx context.Context, st *store.Store, setID int64) error {
	passed, err := st.LatestReplay(ctx, setID)
	if errors.Is(err, store.ErrNotFound) {
		return fmt.Errorf("suggestion set %d was never replayed; run dwarpal replay first: %w", setID, ErrReplayNotPassed)
	}
	if err != nil {
		return err
	}
	if !passed {
		return fmt.Errorf("suggestion set %d: %w", setID, ErrReplayNotPassed)
	}
	return nil
}

// exportPlan is what one export writes, decided before any file is read or rendered.
type exportPlan struct {
	write     rules.Layers        // suggestion rules going into files: company + discovered repos
	proposed  rules.Layers        // existing + write + effective deny list; what the fresh replay checks
	exported  rules.Layers        // write minus rules already in the files; recorded in state.db
	reported  learn.SuggestionSet // the set with only the suggestions in write; what report.md lists
	checkouts map[string]string   // normalized repo → checkout path
	warnings  []string            // for report.md and stdout; call-derived values are code spans
}

// planExport decides which suggestions an export writes. It drops human-removed rules and rules
// for repos with no local checkout, with one warning per removed rule and per repo, and warns
// when no company file was given. Deny entries go only into proposed: the config governs them,
// so they are never recorded as exported. Every written rule must read back as itself from the
// settings file (rules.Parse of its text), or the plan is refused with a count only.
func planExport(set learn.SuggestionSet, existing rules.Layers, checkouts map[string]string,
	humanRemoved []rules.ScopedRule, deny []denylist.Entry, companyFile string,
) (exportPlan, error) {
	p := exportPlan{checkouts: checkouts, reported: set}
	p.reported.Suggestions = nil
	removed := map[rules.ScopedRule]bool{}
	for _, r := range humanRemoved {
		removed[r] = true
		p.warnings = append(p.warnings, fmt.Sprintf(
			"%s was removed by a human after an earlier export; Dwarpal does not add it again.", ruleLabel(r)))
	}
	present := map[rules.ScopedRule]bool{}
	for _, r := range existing.Rules() {
		present[r] = true
	}
	undiscovered := map[string]bool{}
	for _, s := range set.Suggestions {
		r := s.Rule
		if removed[r] {
			continue
		}
		if _, ok := checkouts[r.Scope.Repo]; r.Scope.Kind == rules.ScopeRepo && !ok {
			undiscovered[r.Scope.Repo] = true
			continue
		}
		p.write = p.write.Add(r)
		p.reported.Suggestions = append(p.reported.Suggestions, s)
		if !present[r] {
			p.exported = p.exported.Add(r)
		}
	}
	for _, repo := range slices.Sorted(maps.Keys(undiscovered)) {
		p.warnings = append(p.warnings, fmt.Sprintf(
			"Repo %s has suggestions but no checkout under --repos; its rules were not exported.", export.CodeSpan(repo)))
	}
	if companyFile == "" {
		p.warnings = append(p.warnings, warnNoCompanyFile)
	}
	if err := requireCanonical(p.write); err != nil {
		return exportPlan{}, err
	}
	p.proposed = withDenyList(applyLayers(existing, p.write), deny)
	return p, nil
}

// requireCanonical refuses rules whose text does not parse back to the same rule, so the file
// Claude Code reads means exactly what replay checked. The error names only the count.
func requireCanonical(l rules.Layers) error {
	bad := 0
	for _, r := range l.Rules() {
		if parsed, err := rules.Parse(r.Rule.String()); err != nil || parsed != r.Rule {
			bad++
		}
	}
	if bad > 0 {
		return fmt.Errorf("plan export: %d rules do not read back as themselves: %w", bad, rules.ErrInvalidRule)
	}
	return nil
}

// applyLayers returns base with every rule in add added.
func applyLayers(base, add rules.Layers) rules.Layers {
	for _, r := range add.Rules() {
		base = base.Add(r)
	}
	return base
}

// freshReplay replays the current window against exactly the rules the plan writes. A rejected
// call that those rules would now allow (history that turned over-broad since dwarpal replay)
// returns ErrReplayNotPassed; the error carries counts only.
func freshReplay(ctx context.Context, st *store.Store, cfg config.Config, now time.Time, existing rules.Layers, p exportPlan) (replay.Report, error) {
	since := now.AddDate(0, 0, -cfg.Learn.WindowDays)
	rep, err := replay.Run(st.CallsSince(ctx, since), existing, p.proposed)
	if err != nil {
		return replay.Report{}, err
	}
	if !rep.Passed() {
		return replay.Report{}, fmt.Errorf("fresh replay: %d over-broad calls against current history: %w",
			len(rep.OverBroad), ErrReplayNotPassed)
	}
	return rep, nil
}

// ruleLabel names a rule for a warning. The repo and rule text come from calls, so each is a
// Markdown code span; the whole warning is escaped where it is displayed.
func ruleLabel(r rules.ScopedRule) string {
	scope := "company"
	if r.Scope.Kind == rules.ScopeRepo {
		scope = "repo " + export.CodeSpan(r.Scope.Repo)
	}
	return fmt.Sprintf("Rule %s %s %s", scope, r.Behavior, export.CodeSpan(r.Rule.String()))
}
