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
	var row exportRow
	err := s.state.QueryRowContext(ctx,
		`SELECT set_id, created_at, exported, content_sha FROM exports ORDER BY id DESC LIMIT 1`).
		Scan(&row.setID, &row.createdAt, &row.exported, &row.contentSHA)
	if errors.Is(err, sql.ErrNoRows) {
		return ExportRecord{}, fmt.Errorf("latest export: %w", ErrNotFound)
	}
	if err != nil {
		return ExportRecord{}, fmt.Errorf("latest export: %w", mapErr(err))
	}
	rec, err := row.record()
	if err != nil {
		return ExportRecord{}, fmt.Errorf("latest export: %w", err)
	}
	return rec, nil
}

// ExportHistory returns every export, oldest id first. Records outlive their pruned suggestion
// sets, so a rule that a human removed after any earlier export can still be recognised.
// ErrNotFound if nothing was exported yet.
func (s *Store) ExportHistory(ctx context.Context) ([]ExportRecord, error) {
	rows, err := s.state.QueryContext(ctx,
		`SELECT set_id, created_at, exported, content_sha FROM exports ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("export history: %w", mapErr(err))
	}
	defer func() { _ = rows.Close() }()
	var history []ExportRecord
	for rows.Next() {
		var row exportRow
		if err := rows.Scan(&row.setID, &row.createdAt, &row.exported, &row.contentSHA); err != nil {
			return nil, fmt.Errorf("export history: %w", mapErr(err))
		}
		rec, err := row.record()
		if err != nil {
			return nil, fmt.Errorf("export history: %w", err)
		}
		history = append(history, rec)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("export history: %w", mapErr(err))
	}
	if len(history) == 0 {
		return nil, fmt.Errorf("export history: %w", ErrNotFound)
	}
	return history, nil
}

// errBadTimestamp replaces time.Parse errors, which quote the stored value.
var errBadTimestamp = errors.New("not an RFC 3339 timestamp")

// exportRow is one exports row as stored.
type exportRow struct {
	setID      int64
	createdAt  string
	exported   string
	contentSHA string
}

// record decodes the row. Errors name the column, never the stored value.
func (r exportRow) record() (ExportRecord, error) {
	createdAt, err := time.Parse(time.RFC3339Nano, r.createdAt)
	if err != nil {
		return ExportRecord{}, fmt.Errorf("created_at: %w", errBadTimestamp)
	}
	var exported rules.Layers
	if err := json.Unmarshal([]byte(r.exported), &exported); err != nil {
		return ExportRecord{}, fmt.Errorf("decode rules: %w", err)
	}
	return ExportRecord{SetID: r.setID, CreatedAt: createdAt, Exported: exported, ContentSHA: r.contentSHA}, nil
}
