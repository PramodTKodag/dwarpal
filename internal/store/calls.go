package store

import (
	"context"
	"errors"
	"fmt"
	"iter"
	"math"
	"time"

	"github.com/PramodTKodag/dwarpal/internal/toolcall"
)

// Sentinel errors for input the store refuses to persist.
var (
	ErrMissingToolUseID = errors.New("tool call has no tool_use_id")
	ErrTimeOutOfRange   = errors.New("time outside the storable range")
)

var (
	minStorable = time.Unix(0, math.MinInt64)
	maxStorable = time.Unix(0, math.MaxInt64)
)

// SQL literals for the decision values the merge rules depend on, built from the toolcall
// constants so the SQL cannot drift from them. humanRejectSourcesSQL lists the sources
// toolcall.Call.HumanRejected accepts.
const (
	rejectSQL             = `'` + string(toolcall.DecisionReject) + `'`
	humanRejectSourcesSQL = `('` + string(toolcall.SourceUserReject) + `', '` + string(toolcall.SourceUserAbort) + `')`
)

// upsertCall merges a call into tool_calls. First write wins: a later half only fills fields
// that are still empty (occurred_at = 0 counts as empty) and never overwrites a stored value,
// so one ingest token holder cannot re-attribute, rewrite or re-date a call already recorded.
//
// A reject is sticky (ADR 0008): once a call is rejected a later accept never clears it, and a
// later reject replaces an earlier accept or unknown decision together with its own source.
// When both halves are rejects, a human source replaces a non-human or empty one, never the
// reverse. SQLite evaluates every SET expression against the row as it was before the update.
const upsertCall = `
INSERT INTO tool_calls (tool_use_id, occurred_at, user_key, session_id, repo, tool_name, command,
    file_path, repo_path, url_domain, decision, decision_source, permission_mode)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (tool_use_id) DO UPDATE SET
    occurred_at     = CASE WHEN tool_calls.occurred_at = 0 THEN excluded.occurred_at
                           ELSE tool_calls.occurred_at END,
    user_key        = coalesce(nullif(tool_calls.user_key, ''), excluded.user_key),
    session_id      = coalesce(nullif(tool_calls.session_id, ''), excluded.session_id),
    repo            = coalesce(nullif(tool_calls.repo, ''), excluded.repo),
    tool_name       = coalesce(nullif(tool_calls.tool_name, ''), excluded.tool_name),
    command         = coalesce(nullif(tool_calls.command, ''), excluded.command),
    file_path       = coalesce(nullif(tool_calls.file_path, ''), excluded.file_path),
    repo_path       = coalesce(nullif(tool_calls.repo_path, ''), excluded.repo_path),
    url_domain      = coalesce(nullif(tool_calls.url_domain, ''), excluded.url_domain),
    decision        = CASE WHEN excluded.decision = ` + rejectSQL + ` THEN ` + rejectSQL + `
                           ELSE coalesce(nullif(tool_calls.decision, ''), excluded.decision) END,
    decision_source = CASE WHEN excluded.decision = ` + rejectSQL + ` AND tool_calls.decision <> ` + rejectSQL + `
                           THEN excluded.decision_source
                           WHEN excluded.decision = ` + rejectSQL + `
                                AND excluded.decision_source IN ` + humanRejectSourcesSQL + `
                                AND tool_calls.decision_source NOT IN ` + humanRejectSourcesSQL + `
                           THEN excluded.decision_source
                           ELSE coalesce(nullif(tool_calls.decision_source, ''), excluded.decision_source) END,
    permission_mode = coalesce(nullif(tool_calls.permission_mode, ''), excluded.permission_mode)`

const selectCallsSince = `
SELECT tool_use_id, occurred_at, user_key, session_id, repo, tool_name, command, file_path,
    repo_path, url_domain, decision, decision_source, permission_mode
FROM tool_calls
WHERE occurred_at >= ?
ORDER BY occurred_at, tool_use_id`

// UpsertCalls merges calls in one BEGIN IMMEDIATE transaction. Halves of one call that fill
// different fields merge to the same row in either order; where both set a field, the stored
// value depends on arrival order. See upsertCall for the first-write-wins and sticky-reject rules.
func (s *Store) UpsertCalls(ctx context.Context, calls []toolcall.Call) error {
	if len(calls) == 0 {
		return nil
	}
	rows, err := toRows(calls)
	if err != nil {
		return fmt.Errorf("upsert calls: %w", err)
	}
	tx, err := s.events.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("upsert calls: %w", mapErr(err))
	}
	defer func() { _ = tx.Rollback() }()
	stmt, err := tx.PrepareContext(ctx, upsertCall)
	if err != nil {
		return fmt.Errorf("upsert calls: %w", mapErr(err))
	}
	defer func() { _ = stmt.Close() }()
	for _, r := range rows {
		if _, err := stmt.ExecContext(ctx, r.toolUseID, r.occurredAt, r.userKey, r.sessionID,
			r.repo, r.toolName, r.command, r.filePath, r.repoPath, r.urlDomain,
			r.decision, r.decisionSource, r.permissionMode); err != nil {
			return fmt.Errorf("upsert calls: %w", mapErr(err))
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("upsert calls: %w", mapErr(err))
	}
	return nil
}

// CallsSince yields calls with occurred_at >= since, ordered by occurred_at then tool_use_id.
// On error it yields one (zero Call, err) pair and stops.
func (s *Store) CallsSince(ctx context.Context, since time.Time) iter.Seq2[toolcall.Call, error] {
	return func(yield func(toolcall.Call, error) bool) {
		sinceNanos, err := toNanos(since)
		if err != nil {
			yield(toolcall.Call{}, fmt.Errorf("calls since: %w", err))
			return
		}
		rows, err := s.events.QueryContext(ctx, selectCallsSince, sinceNanos)
		if err != nil {
			yield(toolcall.Call{}, fmt.Errorf("calls since: %w", mapErr(err)))
			return
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var (
				c                        toolcall.Call
				nanos                    int64
				decision, decisionSource string
			)
			if err := rows.Scan(&c.ToolUseID, &nanos, &c.UserKey, &c.SessionID, &c.Repo, &c.ToolName,
				&c.Command, &c.FilePath, &c.RepoPath, &c.URLDomain, &decision, &decisionSource,
				&c.PermissionMode); err != nil {
				yield(toolcall.Call{}, fmt.Errorf("calls since: %w", err))
				return
			}
			c.OccurredAt = fromNanos(nanos)
			c.Decision = toolcall.Decision(decision)
			c.DecisionSource = toolcall.DecisionSource(decisionSource)
			if !yield(c, nil) {
				return
			}
		}
		if err := rows.Err(); err != nil {
			yield(toolcall.Call{}, fmt.Errorf("calls since: %w", mapErr(err)))
		}
	}
}

// DeleteCallsBefore deletes calls with occurred_at < cutoff and returns how many were removed.
func (s *Store) DeleteCallsBefore(ctx context.Context, cutoff time.Time) (int64, error) {
	cutoffNanos, err := toNanos(cutoff)
	if err != nil {
		return 0, fmt.Errorf("delete calls: %w", err)
	}
	res, err := s.events.ExecContext(ctx, `DELETE FROM tool_calls WHERE occurred_at < ?`, cutoffNanos)
	if err != nil {
		return 0, fmt.Errorf("delete calls: %w", mapErr(err))
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("delete calls: %w", err)
	}
	return n, nil
}

// callRow is one tool_calls row in storage form.
type callRow struct {
	toolUseID, userKey, sessionID, repo, toolName, command                  string
	filePath, repoPath, urlDomain, decision, decisionSource, permissionMode string
	occurredAt                                                              int64
}

// toRows validates every call before any write, so a bad call rejects the whole batch.
// Errors name the position, never the call's content.
func toRows(calls []toolcall.Call) ([]callRow, error) {
	rows := make([]callRow, len(calls))
	for i, c := range calls {
		if c.ToolUseID == "" {
			return nil, fmt.Errorf("call %d: %w", i, ErrMissingToolUseID)
		}
		nanos, err := toNanos(c.OccurredAt)
		if err != nil {
			return nil, fmt.Errorf("call %d: %w", i, err)
		}
		rows[i] = callRow{
			toolUseID: c.ToolUseID, occurredAt: nanos, userKey: c.UserKey, sessionID: c.SessionID,
			repo: c.Repo, toolName: c.ToolName, command: c.Command, filePath: c.FilePath,
			repoPath: c.RepoPath, urlDomain: c.URLDomain, decision: string(c.Decision),
			decisionSource: string(c.DecisionSource), permissionMode: c.PermissionMode,
		}
	}
	return rows, nil
}

// toNanos converts to Unix nanoseconds, 0 for the zero time. UnixNano is undefined outside
// years 1678 to 2262, so such times are refused instead of being stored as garbage.
func toNanos(t time.Time) (int64, error) {
	if t.IsZero() {
		return 0, nil
	}
	if t.Before(minStorable) || t.After(maxStorable) {
		return 0, ErrTimeOutOfRange
	}
	return t.UnixNano(), nil
}

func fromNanos(n int64) time.Time {
	if n == 0 {
		return time.Time{}
	}
	return time.Unix(0, n).UTC()
}
