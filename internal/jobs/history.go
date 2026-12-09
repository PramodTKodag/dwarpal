package jobs

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/PramodTKodag/dwarpal/internal/export"
	"github.com/PramodTKodag/dwarpal/internal/rules"
	"github.com/PramodTKodag/dwarpal/internal/store"
)

// exportHistory returns the rules a human removed after any earlier export, in
// rules.CompareScoped order, and when the newest export ran. Both are zero when nothing was
// exported yet.
//
// Each export is judged on its own: a scope counts as adopted for an export only when one of
// the rules that export wrote there is present in existing. Judging the union instead would
// treat an export that is not merged yet as removed, because an older merged export adopted
// the same scope. An export whose every rule was merged and then deleted looks the same as one
// not merged yet, so those rules are not reported.
func exportHistory(ctx context.Context, st *store.Store, existing rules.Layers) ([]rules.ScopedRule, time.Time, error) {
	history, err := st.ExportHistory(ctx)
	if errors.Is(err, store.ErrNotFound) {
		return nil, time.Time{}, nil
	}
	if err != nil {
		return nil, time.Time{}, err
	}
	var (
		removed []rules.ScopedRule
		lastAt  time.Time
	)
	for _, rec := range history {
		removed = append(removed, export.HumanRemoved(rec.Exported, existing)...)
		if rec.CreatedAt.After(lastAt) {
			lastAt = rec.CreatedAt
		}
	}
	slices.SortFunc(removed, rules.CompareScoped)
	return slices.Compact(removed), lastAt, nil
}
