package store

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/PramodTKodag/dwarpal/internal/learn"
	"github.com/PramodTKodag/dwarpal/internal/rules"
)

func TestSuggestionSets(t *testing.T) {
	ctx := context.Background()
	dataDir := filepath.Join(t.TempDir(), "data")
	st, err := Open(ctx, dataDir)
	if err != nil {
		t.Fatal(err)
	}

	if _, _, err := st.LatestSuggestionSet(ctx); !errors.Is(err, ErrNotFound) {
		t.Fatalf("LatestSuggestionSet on empty store: error = %v, want ErrNotFound", err)
	}

	sr := rules.ScopedRule{
		Scope:    rules.Scope{Kind: rules.ScopeRepo, Repo: "github.com/acme/web"},
		Behavior: rules.Allow,
		Rule:     rules.Rule{Tool: "Bash", Specifier: "git status *"},
	}
	set := learn.SuggestionSet{
		CreatedAt: time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC),
		Suggestions: []learn.Suggestion{{
			ID:       learn.SuggestionID(sr),
			Rule:     sr,
			Evidence: learn.Evidence{Calls: 3, Developers: 3, Repos: 1, Samples: []string{"git status"}, PopupsRemoved: 3},
		}},
		Conflicts: []learn.Conflict{{Candidate: sr, DenyRule: rules.Rule{Tool: "Read", Specifier: ".env"}, Reason: "Environment files hold secrets."}},
		Drift: learn.Drift{
			NewTools:        []string{"Bash"},
			PromptsByTool:   map[string]int{"Bash": 3},
			StaleRules:      []rules.ScopedRule{sr},
			UnresolvedCalls: 2,
		},
	}
	first, err := st.SaveSuggestionSet(ctx, learn.SuggestionSet{CreatedAt: set.CreatedAt.Add(-time.Hour)})
	if err != nil {
		t.Fatalf("SaveSuggestionSet error = %v", err)
	}
	second, err := st.SaveSuggestionSet(ctx, set)
	if err != nil {
		t.Fatalf("SaveSuggestionSet error = %v", err)
	}
	if second <= first {
		t.Fatalf("IDs not increasing: %d then %d", first, second)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}

	// The set survives a reopen.
	st, err = Open(ctx, dataDir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	got, id, err := st.LatestSuggestionSet(ctx)
	if err != nil {
		t.Fatalf("LatestSuggestionSet error = %v", err)
	}
	if id != second {
		t.Errorf("LatestSuggestionSet id = %d, want %d", id, second)
	}
	if diff := cmp.Diff(set, got); diff != "" {
		t.Errorf("round trip mismatch (-want +got):\n%s", diff)
	}
}

// Consumers tell "none" (nil) from "checked, empty" ([]), so the round trip must keep both.
func TestSuggestionSetRoundTripKeepsNilAndEmpty(t *testing.T) {
	ctx := context.Background()
	tests := []struct {
		name string
		set  learn.SuggestionSet
	}{
		{"nil slices and map", learn.SuggestionSet{CreatedAt: t0}},
		{"empty slices and map", learn.SuggestionSet{
			CreatedAt:   t0,
			Suggestions: []learn.Suggestion{},
			Conflicts:   []learn.Conflict{},
			Drift: learn.Drift{
				NewTools:      []string{},
				PromptsByTool: map[string]int{},
				StaleRules:    []rules.ScopedRule{},
			},
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			st, _ := openTestStore(t)
			if _, err := st.SaveSuggestionSet(ctx, tt.set); err != nil {
				t.Fatal(err)
			}
			got, _, err := st.LatestSuggestionSet(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if diff := cmp.Diff(tt.set, got); diff != "" {
				t.Fatalf("round trip mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// Sets hold sample commands and paths, so only the newest keepSuggestionSets are kept.
func TestSaveSuggestionSetKeepsOnlyNewest(t *testing.T) {
	st, _ := openTestStore(t)
	ctx := context.Background()
	const saves = keepSuggestionSets + 5
	ids := make([]int64, saves)
	for i := range saves {
		// Equal and out-of-order times: pruning must follow the ID, not created_at.
		createdAt := t0.Add(time.Duration(saves-i) * time.Minute)
		if i%2 == 0 {
			createdAt = t0
		}
		id, err := st.SaveSuggestionSet(ctx, learn.SuggestionSet{CreatedAt: createdAt, Drift: learn.Drift{UnresolvedCalls: i}})
		if err != nil {
			t.Fatalf("save %d: %v", i, err)
		}
		ids[i] = id
	}

	rows, err := st.state.QueryContext(ctx, `SELECT id FROM suggestion_sets ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var kept []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		kept = append(kept, id)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff(ids[saves-keepSuggestionSets:], kept); diff != "" {
		t.Fatalf("kept IDs mismatch (-want +got):\n%s", diff)
	}

	got, id, err := st.LatestSuggestionSet(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if id != ids[saves-1] || got.Drift.UnresolvedCalls != saves-1 {
		t.Fatalf("latest = id %d (set %d), want id %d (set %d)", id, got.Drift.UnresolvedCalls, ids[saves-1], saves-1)
	}
}

func TestSaveSuggestionSetRollsBackOnPruneError(t *testing.T) {
	st, _ := openTestStore(t)
	ctx := context.Background()
	for range keepSuggestionSets {
		if _, err := st.SaveSuggestionSet(ctx, learn.SuggestionSet{CreatedAt: t0}); err != nil {
			t.Fatal(err)
		}
	}
	// The database itself fails the prune, after the new row was inserted.
	if _, err := st.state.ExecContext(ctx, `CREATE TRIGGER fail_prune BEFORE DELETE ON suggestion_sets
		BEGIN SELECT RAISE(ABORT, 'prune'); END`); err != nil {
		t.Fatal(err)
	}
	_, before, err := st.LatestSuggestionSet(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.SaveSuggestionSet(ctx, learn.SuggestionSet{CreatedAt: t0}); err == nil {
		t.Fatal("SaveSuggestionSet succeeded, want error")
	}
	if _, after, err := st.LatestSuggestionSet(ctx); err != nil || after != before {
		t.Fatalf("latest after failed save = %d (err %v), want %d (insert rolled back)", after, err, before)
	}
}
