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

// warnNoCompanyFile is shown when the company file is built without merging an existing one. The
// text names no flag: export takes --company-file, report --company does not.
const warnNoCompanyFile = "No existing company file was merged: the company file was generated from scratch; " +
	"deploying it replaces any existing managed settings. Without an existing file, Dwarpal cannot " +
	"detect rules a human removed from the company file."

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

// exportPlan is what one export writes, decided before any output is rendered.
//
// warnings are Markdown for report.md: call-derived values are code spans but NOT escaped.
// RenderReport escapes them; anything printing them to a terminal (Task 12) must escape too.
type exportPlan struct {
	existing  rules.Layers        // the company file and repo files as read; replay's current layers
	write     rules.Layers        // suggestion rules going into files: company + discovered repos
	proposed  rules.Layers        // existing + write + effective deny list; what the fresh replay checks
	exported  rules.Layers        // write minus rules already in the files; recorded in state.db
	reported  learn.SuggestionSet // the set with only the suggestions in write; what report.md lists
	checkouts map[string]string   // normalized repo → checkout path
	warnings  []string            // unescaped Markdown; see above
}

// planExport decides which suggestions an export writes. It drops a suggestion that learn's
// human-removed gate blocks (learn.RemovedByHuman), so a set made before a removal was visible
// cannot bring the rule back, and drops rules for repos with no local checkout. Each dropped
// suggestion and each such repo gets one warning, and a missing company file gets one too when
// the export includes the company file. Without the company file, a company-scope suggestion has
// no file to go into: it is skipped with a warning, so it is neither written, reported, recorded
// as exported nor replayed.
// Deny entries go only into proposed: the config governs them, so they are never recorded as
// exported. Every written rule must read back as itself from the settings file (rules.Parse of
// its text), or the plan is refused with a count only.
func planExport(set learn.SuggestionSet, existing rules.Layers, checkouts map[string]string,
	humanRemoved []rules.ScopedRule, deny []denylist.Entry, companyFile string, includeCompany bool,
) (exportPlan, error) {
	p := exportPlan{existing: existing, checkouts: checkouts, reported: set}
	p.reported.Suggestions = nil
	present := map[rules.ScopedRule]bool{}
	for _, r := range existing.Rules() {
		present[r] = true
	}
	var dropped, companyWide []rules.ScopedRule
	undiscovered := map[string]bool{}
	for _, s := range set.Suggestions {
		r := s.Rule
		if learn.RemovedByHuman(humanRemoved, r) {
			dropped = append(dropped, r)
			continue
		}
		if r.Scope.Kind == rules.ScopeCompany && !includeCompany {
			companyWide = append(companyWide, r)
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
	p.warnings = planWarnings(dropped, companyWide, slices.Sorted(maps.Keys(undiscovered)), companyFile, includeCompany)
	if err := requireCanonical(p.write); err != nil {
		return exportPlan{}, err
	}
	p.proposed = withDenyList(applyLayers(existing, p.write), deny)
	return p, nil
}

// planWarnings lists, in order: suggestions dropped as human-removed (rules.CompareScoped
// order), company-scope suggestions skipped for want of a company file, repos with suggestions but
// no checkout (sorted), and, when the export includes the company file, a missing --company-file.
func planWarnings(dropped, companyWide []rules.ScopedRule, undiscovered []string, companyFile string, includeCompany bool) []string {
	var warnings []string
	slices.SortFunc(dropped, rules.CompareScoped)
	for _, r := range slices.Compact(dropped) {
		warnings = append(warnings, fmt.Sprintf("%s was not exported: a human removed the same rule after an "+
			"earlier export, and Dwarpal does not add it again.", ruleLabel(r)))
	}
	slices.SortFunc(companyWide, rules.CompareScoped)
	for _, r := range slices.Compact(companyWide) {
		warnings = append(warnings, fmt.Sprintf("%s was not exported: it applies company-wide, and a solo report "+
			"writes no company file. Run dwarpal report --company to include company-wide rules.", ruleLabel(r)))
	}
	for _, repo := range undiscovered {
		warnings = append(warnings, fmt.Sprintf(
			"Repo %s has suggestions but no checkout under --repos; its rules were not exported.", export.CodeSpan(repo)))
	}
	if includeCompany && companyFile == "" {
		warnings = append(warnings, warnNoCompanyFile)
	}
	return warnings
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

// freshReplay replays the current window against exactly the rules the plan writes, with the
// plan's own existing layers as current. A rejected call that those rules would now allow
// (history that turned over-broad since dwarpal replay) returns ErrReplayNotPassed; the error
// carries counts only.
func freshReplay(ctx context.Context, st *store.Store, cfg config.Config, now time.Time, p exportPlan) (replay.Report, error) {
	since := now.AddDate(0, 0, -cfg.Learn.WindowDays)
	rep, err := replay.Run(st.CallsSince(ctx, since), p.existing, p.proposed)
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
