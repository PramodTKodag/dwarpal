package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/PramodTKodag/dwarpal/internal/rules"
)

// ExportRecord is one export as recorded in state.db.
type ExportRecord struct {
	SetID      int64
	CreatedAt  time.Time
	Exported   rules.Layers // exactly the Dwarpal-added rules written by this export
	ContentSHA string       // sha256 hex over all written files, path-sorted
}

// SaveReplay records one replay of a suggestion set. report is the replay JSON.
// The record is deleted together with its suggestion set.
func (s *Store) SaveReplay(ctx context.Context, setID int64, passed bool, report []byte) error {
	_, err := s.state.ExecContext(ctx,
		`INSERT INTO replays (set_id, passed, report) VALUES (?, ?, ?)`,
		setID, boolToInt(passed), string(report))
	if err != nil {
		return fmt.Errorf("save replay: %w", mapErr(err))
	}
	return nil
}

// LatestReplay reports whether the most recent replay of setID passed. ErrNotFound if never replayed.
func (s *Store) LatestReplay(ctx context.Context, setID int64) (passed bool, err error) {
	var flag int64
	err = s.state.QueryRowContext(ctx,
		`SELECT passed FROM replays WHERE set_id = ? ORDER BY id DESC LIMIT 1`, setID).Scan(&flag)
	if errors.Is(err, sql.ErrNoRows) {
		return false, fmt.Errorf("latest replay: %w", ErrNotFound)
	}
	if err != nil {
		return false, fmt.Errorf("latest replay: %w", mapErr(err))
	}
	return flag == 1, nil
}

// boolToInt stores a bool in a STRICT INTEGER column.
func boolToInt(b bool) int64 {
	if b {
		return 1
	}
	return 0
}

// SaveExport records one export: the rules Dwarpal added and the hash of the written files.
// Export records are kept after their suggestion set is pruned.
func (s *Store) SaveExport(ctx context.Context, rec ExportRecord) error {
	exported, err := json.Marshal(rec.Exported)
	if err != nil {
		return fmt.Errorf("save export: encode rules: %w", err)
	}
	_, err = s.state.ExecContext(ctx,
		`INSERT INTO exports (set_id, created_at, exported, content_sha) VALUES (?, ?, ?, ?)`,
		rec.SetID, rec.CreatedAt.UTC().Format(time.RFC3339Nano), string(exported), rec.ContentSHA)
	if err != nil {
		return fmt.Errorf("save export: %w", mapErr(err))
	}
	return nil
}

// LatestExport returns the most recent export. ErrNotFound if nothing was exported yet.
func (s *Store) LatestExport(ctx context.Context) (ExportRecord, error) {
	var (
		rec       ExportRecord
		createdAt string
		exported  string
	)
	err := s.state.QueryRowContext(ctx,
		`SELECT set_id, created_at, exported, content_sha FROM exports ORDER BY id DESC LIMIT 1`).
		Scan(&rec.SetID, &createdAt, &exported, &rec.ContentSHA)
	if errors.Is(err, sql.ErrNoRows) {
		return ExportRecord{}, fmt.Errorf("latest export: %w", ErrNotFound)
	}
	if err != nil {
		return ExportRecord{}, fmt.Errorf("latest export: %w", mapErr(err))
	}
	if rec.CreatedAt, err = time.Parse(time.RFC3339Nano, createdAt); err != nil {
		return ExportRecord{}, fmt.Errorf("latest export: created_at: %w", err)
	}
	if err := json.Unmarshal([]byte(exported), &rec.Exported); err != nil {
		return ExportRecord{}, fmt.Errorf("latest export: decode rules: %w", err)
	}
	return rec, nil
}

// ExportHistory returns the union of the rules written by every export and the time of the newest
// one. A rule that a human removed after an earlier export is still in the union, which is how
// later runs recognise the removal. ErrNotFound if nothing was exported yet.
func (s *Store) ExportHistory(ctx context.Context) (exported rules.Layers, lastAt time.Time, err error) {
	rows, err := s.state.QueryContext(ctx, `SELECT created_at, exported FROM exports ORDER BY id`)
	if err != nil {
		return rules.Layers{}, time.Time{}, fmt.Errorf("export history: %w", mapErr(err))
	}
	defer func() { _ = rows.Close() }()
	var found bool
	for rows.Next() {
		var createdAt, body string
		if err := rows.Scan(&createdAt, &body); err != nil {
			return rules.Layers{}, time.Time{}, fmt.Errorf("export history: %w", mapErr(err))
		}
		at, err := time.Parse(time.RFC3339Nano, createdAt)
		if err != nil {
			return rules.Layers{}, time.Time{}, fmt.Errorf("export history: created_at: %w", err)
		}
		var layers rules.Layers
		if err := json.Unmarshal([]byte(body), &layers); err != nil {
			return rules.Layers{}, time.Time{}, fmt.Errorf("export history: decode rules: %w", err)
		}
		for _, sr := range layers.Rules() {
			exported = exported.Add(sr)
		}
		if at.After(lastAt) {
			lastAt = at
		}
		found = true
	}
	if err := rows.Err(); err != nil {
		return rules.Layers{}, time.Time{}, fmt.Errorf("export history: %w", mapErr(err))
	}
	if !found {
		return rules.Layers{}, time.Time{}, fmt.Errorf("export history: %w", ErrNotFound)
	}
	return exported, lastAt, nil
}
