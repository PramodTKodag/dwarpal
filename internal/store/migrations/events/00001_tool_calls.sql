-- +goose Up
CREATE TABLE tool_calls (
    tool_use_id     TEXT    NOT NULL PRIMARY KEY,
    occurred_at     INTEGER NOT NULL DEFAULT 0, -- unix nanoseconds, UTC; 0 = unknown
    user_key        TEXT    NOT NULL DEFAULT '',
    session_id      TEXT    NOT NULL DEFAULT '',
    repo            TEXT    NOT NULL DEFAULT '',
    tool_name       TEXT    NOT NULL DEFAULT '',
    command         TEXT    NOT NULL DEFAULT '',
    file_path       TEXT    NOT NULL DEFAULT '',
    repo_path       TEXT    NOT NULL DEFAULT '',
    url_domain      TEXT    NOT NULL DEFAULT '',
    decision        TEXT    NOT NULL DEFAULT '',
    decision_source TEXT    NOT NULL DEFAULT '',
    permission_mode TEXT    NOT NULL DEFAULT ''
) STRICT;

CREATE INDEX tool_calls_by_time ON tool_calls (occurred_at, tool_use_id);

-- +goose Down
DROP TABLE tool_calls;
