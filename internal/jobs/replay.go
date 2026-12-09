package jobs

import (
	"context"
	"errors"
	"fmt"

	"github.com/PramodTKodag/dwarpal/internal/config"
	"github.com/PramodTKodag/dwarpal/internal/denylist"
	"github.com/PramodTKodag/dwarpal/internal/learn"
	"github.com/PramodTKodag/dwarpal/internal/replay"
	"github.com/PramodTKodag/dwarpal/internal/rules"
	"github.com/PramodTKodag/dwarpal/internal/store"
)

// ErrNoSuggestionSet means suggest has never run against this data directory.
var ErrNoSuggestionSet = errors.New("no suggestion set yet; run dwarpal suggest first")

// Replay tests the latest suggestion set against the call window and records the result
// against that set, so export can check it. It holds the job lock for the whole run.
//
// The window is [Now - learn.window_days, ...), as in Suggest. Current is the company file
// and repo settings; proposed is current plus the set plus the effective deny list, which
// export ships in the company file, so newly blocked calls match what export will write.
// The report is saved whether or not it passed; the caller decides the exit code.
func Replay(ctx context.Context, st *store.Store, cfg config.Config, opts Options) (replay.Report, error) {
	if opts.Now.IsZero() {
		return replay.Report{}, errors.New("replay: options.Now is required")
	}
	var rep replay.Report
	err := WithLock(cfg.DataDir, func() error {
		var err error
		rep, err = replayLatest(ctx, st, cfg, opts)
		return err
	})
	if err != nil {
		return replay.Report{}, fmt.Errorf("run replay: %w", err)
	}
	return rep, nil
}

func replayLatest(ctx context.Context, st *store.Store, cfg config.Config, opts Options) (replay.Report, error) {
	set, setID, err := latestSuggestionSet(ctx, st)
	if err != nil {
		return replay.Report{}, err
	}
	existing, _, err := LoadExisting(ctx, opts)
	if err != nil {
		return replay.Report{}, err
	}
	deny, err := effectiveDenyList(cfg.DenyList)
	if err != nil {
		return replay.Report{}, err
	}
	proposed := withDenyList(set.Apply(existing), deny)
	since := opts.Now.AddDate(0, 0, -cfg.Learn.WindowDays)
	rep, err := replay.Run(st.CallsSince(ctx, since), existing, proposed)
	if err != nil {
		return replay.Report{}, err
	}
	report, err := replay.RenderJSON(rep)
	if err != nil {
		return replay.Report{}, err
	}
	if err := st.SaveReplay(ctx, setID, rep.Passed(), report); err != nil {
		return replay.Report{}, err
	}
	return rep, nil
}

func latestSuggestionSet(ctx context.Context, st *store.Store) (learn.SuggestionSet, int64, error) {
	set, setID, err := st.LatestSuggestionSet(ctx)
	if errors.Is(err, store.ErrNotFound) {
		return learn.SuggestionSet{}, 0, ErrNoSuggestionSet
	}
	if err != nil {
		return learn.SuggestionSet{}, 0, err
	}
	return set, setID, nil
}

// withDenyList returns l with every deny entry added to the company deny layer, as export
// writes it into the company file.
func withDenyList(l rules.Layers, deny []denylist.Entry) rules.Layers {
	for _, e := range deny {
		l = l.Add(rules.ScopedRule{Scope: rules.Scope{Kind: rules.ScopeCompany}, Behavior: rules.Deny, Rule: e.Rule})
	}
	return l
}
