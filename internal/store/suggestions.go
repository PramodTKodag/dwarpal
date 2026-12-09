package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/PramodTKodag/dwarpal/internal/learn"
)

// keepSuggestionSets is how many suggestion sets are kept. Sets hold sample commands and
// paths, so older ones are pruned instead of outliving the calls they came from.
const keepSuggestionSets = 20

const pruneSuggestionSets = `
DELETE FROM suggestion_sets
WHERE id NOT IN (SELECT id FROM suggestion_sets ORDER BY id DESC LIMIT ?)`

// SaveSuggestionSet stores set as a JSON blob and returns its ID. In the same transaction it
// prunes all but the newest keepSuggestionSets sets, ordered by ID.
func (s *Store) SaveSuggestionSet(ctx context.Context, set learn.SuggestionSet) (int64, error) {
	body, err := json.Marshal(set)
	if err != nil {
		return 0, fmt.Errorf("save suggestion set: encode: %w", err)
	}
	tx, err := s.state.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("save suggestion set: %w", mapErr(err))
	}
	defer func() { _ = tx.Rollback() }()
	res, err := tx.ExecContext(ctx,
		`INSERT INTO suggestion_sets (created_at, body) VALUES (?, ?)`,
		set.CreatedAt.UTC().Format(time.RFC3339Nano), string(body))
	if err != nil {
		return 0, fmt.Errorf("save suggestion set: %w", mapErr(err))
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, fmt.Errorf("save suggestion set: id: %w", err)
	}
	if _, err := tx.ExecContext(ctx, pruneSuggestionSets, keepSuggestionSets); err != nil {
		return 0, fmt.Errorf("save suggestion set: prune: %w", mapErr(err))
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("save suggestion set: %w", mapErr(err))
	}
	return id, nil
}

// LatestSuggestionSet returns the most recently saved set (highest ID) and its ID.
// It returns an error wrapping ErrNotFound when no set was saved.
func (s *Store) LatestSuggestionSet(ctx context.Context) (learn.SuggestionSet, int64, error) {
	var (
		id   int64
		body string
	)
	err := s.state.QueryRowContext(ctx,
		`SELECT id, body FROM suggestion_sets ORDER BY id DESC LIMIT 1`).Scan(&id, &body)
	if errors.Is(err, sql.ErrNoRows) {
		return learn.SuggestionSet{}, 0, fmt.Errorf("latest suggestion set: %w", ErrNotFound)
	}
	if err != nil {
		return learn.SuggestionSet{}, 0, fmt.Errorf("latest suggestion set: %w", mapErr(err))
	}
	var set learn.SuggestionSet
	if err := json.Unmarshal([]byte(body), &set); err != nil {
		return learn.SuggestionSet{}, 0, fmt.Errorf("latest suggestion set: decode: %w", err)
	}
	return set, id, nil
}
