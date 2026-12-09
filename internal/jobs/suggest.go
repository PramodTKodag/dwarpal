package jobs

import (
	"context"
	"errors"
	"fmt"

	"github.com/PramodTKodag/dwarpal/internal/config"
	"github.com/PramodTKodag/dwarpal/internal/denylist"
	"github.com/PramodTKodag/dwarpal/internal/learn"
	"github.com/PramodTKodag/dwarpal/internal/store"
)

// Suggest learns a suggestion set from the calls in the learning window, saves it and
// returns it with its ID. It holds the job lock for the whole run.
//
// The window is [Now - learn.window_days, ...) with no upper bound, so a call dated after
// Now stays in every window. Existing company and repo rules only suppress suggestions;
// they are never re-emitted as learned rules.
//
// Rules a human removed after any earlier export are never suggested again, and drift counts
// from the newest export. Removals are seen only in the files Suggest reads: company rules
// need --company-file and repo rules need --repos. Without them a removal in that file is not
// detected, and the rule can be suggested again until a run that reads the file.
func Suggest(ctx context.Context, st *store.Store, cfg config.Config, opts Options) (learn.SuggestionSet, int64, error) {
	if opts.Now.IsZero() {
		return learn.SuggestionSet{}, 0, errors.New("suggest: options.Now is required")
	}
	var (
		set learn.SuggestionSet
		id  int64
	)
	err := WithLock(cfg.DataDir, func() error {
		existing, _, err := LoadExisting(ctx, opts)
		if err != nil {
			return err
		}
		// Read inside the lock, so no export lands between reading history and saving the set.
		humanRemoved, lastExportAt, err := exportHistory(ctx, st, existing)
		if err != nil {
			return err
		}
		deny, err := effectiveDenyList(cfg.DenyList)
		if err != nil {
			return err
		}
		since := opts.Now.AddDate(0, 0, -cfg.Learn.WindowDays)
		set, err = learn.Learn(st.CallsSince(ctx, since), learn.Params{
			Now:                  opts.Now,
			MinDevelopers:        cfg.Learn.MinDevelopers,
			MinCalls:             cfg.Learn.MinCalls,
			MinFilesForDirGlob:   cfg.Learn.MinFilesForDirGlob,
			CompanyFloorMinRepos: cfg.Learn.CompanyFloorMinRepos,
			Deny:                 deny,
			Existing:             existing,
			HumanRemoved:         humanRemoved,
			LastExportAt:         lastExportAt,
		})
		if err != nil {
			return err
		}
		id, err = st.SaveSuggestionSet(ctx, set)
		return err
	})
	if err != nil {
		return learn.SuggestionSet{}, 0, fmt.Errorf("suggest: %w", err)
	}
	return set, id, nil
}

// effectiveDenyList builds the deny list from the builtin list, deny_list.disable and
// deny_list.extra_file. The file is read here because denylist is pure.
func effectiveDenyList(cfg config.DenyList) ([]denylist.Entry, error) {
	var extra []denylist.Entry
	if cfg.ExtraFile != "" {
		// The operator owns deny_list.extra_file, so a symlink to it is followed.
		data, err := readFollowingSymlinks(cfg.ExtraFile)
		if err != nil {
			return nil, fmt.Errorf("deny list extra file: %w", err)
		}
		if extra, err = denylist.Parse(data); err != nil {
			return nil, fmt.Errorf("deny list extra file: %w", err)
		}
	}
	disabled := make(map[string]string, len(cfg.Disable))
	for _, d := range cfg.Disable {
		disabled[d.Rule] = d.Reason
	}
	return denylist.Effective(extra, disabled)
}
