package store_test

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/PramodTKodag/dwarpal/internal/learn"
	"github.com/PramodTKodag/dwarpal/internal/rules"
	"github.com/PramodTKodag/dwarpal/internal/store"
)

func openReplayExportStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(t.Context(), filepath.Join(t.TempDir(), "data"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() {
		if err := st.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	})
	return st
}

func companyAllow(specifier string) rules.ScopedRule {
	return rules.ScopedRule{
		Scope:    rules.Scope{Kind: rules.ScopeCompany},
		Behavior: rules.Allow,
		Rule:     rules.Rule{Tool: "Bash", Specifier: specifier},
	}
}

func repoAllow(repo, specifier string) rules.ScopedRule {
	return rules.ScopedRule{
		Scope:    rules.Scope{Kind: rules.ScopeRepo, Repo: repo},
		Behavior: rules.Allow,
		Rule:     rules.Rule{Tool: "Bash", Specifier: specifier},
	}
}

func TestReplayRecords(t *testing.T) {
	ctx := t.Context()
	st := openReplayExportStore(t)

	setID, err := st.SaveSuggestionSet(ctx, learn.SuggestionSet{CreatedAt: time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)})
	if err != nil {
		t.Fatalf("SaveSuggestionSet: %v", err)
	}
	if _, err := st.LatestReplay(ctx, setID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("LatestReplay before any replay: err = %v, want ErrNotFound", err)
	}
	if err := st.SaveReplay(ctx, setID, false, []byte(`{"passed":false}`)); err != nil {
		t.Fatalf("SaveReplay: %v", err)
	}
	if passed, err := st.LatestReplay(ctx, setID); err != nil || passed {
		t.Fatalf("LatestReplay = %v, %v; want false, nil", passed, err)
	}
	if err := st.SaveReplay(ctx, setID, true, []byte(`{"passed":true}`)); err != nil {
		t.Fatalf("SaveReplay: %v", err)
	}
	if passed, err := st.LatestReplay(ctx, setID); err != nil || !passed {
		t.Fatalf("LatestReplay = %v, %v; want true, nil", passed, err)
	}

	otherID, err := st.SaveSuggestionSet(ctx, learn.SuggestionSet{CreatedAt: time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.LatestReplay(ctx, otherID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("a replay of one set leaked into another: err = %v", err)
	}
}

func TestSaveReplayRejectsUnknownSet(t *testing.T) {
	st := openReplayExportStore(t)
	if err := st.SaveReplay(t.Context(), 9999, true, []byte(`{}`)); err == nil {
		t.Fatal("SaveReplay accepted a suggestion set that does not exist")
	}
}

func TestExportRecords(t *testing.T) {
	ctx := t.Context()
	st := openReplayExportStore(t)
	if _, err := st.LatestExport(ctx); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("LatestExport before any export: err = %v, want ErrNotFound", err)
	}
	setID, err := st.SaveSuggestionSet(ctx, learn.SuggestionSet{CreatedAt: time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)})
	if err != nil {
		t.Fatal(err)
	}

	var exported rules.Layers
	exported = exported.Add(companyAllow("git status *"))
	exported = exported.Add(repoAllow("github.com/acme/frontend", "npm test *"))
	first := store.ExportRecord{
		SetID:      setID,
		CreatedAt:  time.Date(2026, 12, 8, 13, 0, 0, 123456789, time.FixedZone("IST", 5*3600+1800)),
		Exported:   exported,
		ContentSHA: strings.Repeat("ab", 32),
	}
	second := first
	second.CreatedAt = first.CreatedAt.Add(time.Hour)
	second.ContentSHA = strings.Repeat("cd", 32)
	for _, rec := range []store.ExportRecord{first, second} {
		if err := st.SaveExport(ctx, rec); err != nil {
			t.Fatalf("SaveExport: %v", err)
		}
	}

	got, err := st.LatestExport(ctx)
	if err != nil {
		t.Fatalf("LatestExport: %v", err)
	}
	want := second
	want.CreatedAt = second.CreatedAt.UTC()
	if diff := cmp.Diff(want, got, cmpopts.EquateEmpty()); diff != "" {
		t.Errorf("LatestExport (-want +got):\n%s", diff)
	}
}

func TestExportHistoryReturnsEveryExportByID(t *testing.T) {
	ctx := t.Context()
	st := openReplayExportStore(t)
	if _, err := st.ExportHistory(ctx); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("ExportHistory before any export: err = %v, want ErrNotFound", err)
	}
	setID, err := st.SaveSuggestionSet(ctx, learn.SuggestionSet{CreatedAt: time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)})
	if err != nil {
		t.Fatal(err)
	}

	var firstRules, secondRules rules.Layers
	firstRules = firstRules.Add(companyAllow("git status *"))
	firstRules = firstRules.Add(repoAllow("github.com/acme/frontend", "npm test *"))
	secondRules = secondRules.Add(companyAllow("git diff *"))
	secondRules = secondRules.Add(repoAllow("github.com/acme/backend", "make test *"))

	ist := time.FixedZone("IST", 5*3600+1800)
	older := time.Date(2026, 12, 8, 13, 0, 0, 0, ist)
	newer := older.Add(48 * time.Hour)
	// Saved newest first: the history is in id (save) order, not created_at order.
	saved := []store.ExportRecord{
		{SetID: setID, CreatedAt: newer, Exported: secondRules, ContentSHA: strings.Repeat("cd", 32)},
		{SetID: setID + 7, CreatedAt: older, Exported: firstRules, ContentSHA: strings.Repeat("ab", 32)},
	}
	for _, rec := range saved {
		if err := st.SaveExport(ctx, rec); err != nil {
			t.Fatalf("SaveExport: %v", err)
		}
	}

	want := make([]store.ExportRecord, len(saved))
	for i, rec := range saved {
		rec.CreatedAt = rec.CreatedAt.UTC()
		want[i] = rec
	}
	got, err := st.ExportHistory(ctx)
	if err != nil {
		t.Fatalf("ExportHistory: %v", err)
	}
	if diff := cmp.Diff(want, got, cmpopts.EquateEmpty()); diff != "" {
		t.Errorf("ExportHistory (-want +got):\n%s", diff)
	}
}

func TestSuggestionPruneKeepsExportHistoryAndDropsReplays(t *testing.T) {
	ctx := t.Context()
	st := openReplayExportStore(t)
	base := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	setID, err := st.SaveSuggestionSet(ctx, learn.SuggestionSet{CreatedAt: base})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SaveReplay(ctx, setID, true, []byte(`{"passed":true}`)); err != nil {
		t.Fatalf("SaveReplay: %v", err)
	}
	var exported rules.Layers
	exported = exported.Add(companyAllow("git status *"))
	rec := store.ExportRecord{SetID: setID, CreatedAt: base, Exported: exported, ContentSHA: strings.Repeat("ab", 32)}
	if err := st.SaveExport(ctx, rec); err != nil {
		t.Fatalf("SaveExport: %v", err)
	}

	for i := range 21 {
		if _, err := st.SaveSuggestionSet(ctx, learn.SuggestionSet{CreatedAt: base.Add(time.Duration(i+1) * time.Hour)}); err != nil {
			t.Fatalf("SaveSuggestionSet #%d after replay and export: %v", i+2, err)
		}
	}

	if _, err := st.LatestReplay(ctx, setID); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("LatestReplay of a pruned set: err = %v, want ErrNotFound", err)
	}
	got, err := st.LatestExport(ctx)
	if err != nil {
		t.Fatalf("LatestExport after prune: %v", err)
	}
	if diff := cmp.Diff(rec, got, cmpopts.EquateEmpty()); diff != "" {
		t.Errorf("LatestExport after prune (-want +got):\n%s", diff)
	}
	history, err := st.ExportHistory(ctx)
	if err != nil {
		t.Fatalf("ExportHistory after prune: %v", err)
	}
	if diff := cmp.Diff([]store.ExportRecord{rec}, history, cmpopts.EquateEmpty()); diff != "" {
		t.Errorf("ExportHistory after prune (-want +got):\n%s", diff)
	}
}
