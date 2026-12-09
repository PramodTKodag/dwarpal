-- +goose Up
-- Replay reports hold sample commands, so they are pruned with their suggestion set (ADR 0007).
CREATE TABLE replays (
    id     INTEGER PRIMARY KEY AUTOINCREMENT,
    set_id INTEGER NOT NULL REFERENCES suggestion_sets (id) ON DELETE CASCADE,
    passed INTEGER NOT NULL CHECK (passed IN (0, 1)),
    report TEXT    NOT NULL
) STRICT;
CREATE INDEX replays_by_set ON replays (set_id, id);

-- set_id has no foreign key on purpose: export history must outlive pruned suggestion sets,
-- because human removals are detected against every earlier export.
CREATE TABLE exports (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    set_id      INTEGER NOT NULL,
    created_at  TEXT    NOT NULL,
    exported    TEXT    NOT NULL,
    content_sha TEXT    NOT NULL CHECK (length(content_sha) = 64)
) STRICT;

-- +goose Down
DROP TABLE exports;
DROP INDEX replays_by_set;
DROP TABLE replays;
