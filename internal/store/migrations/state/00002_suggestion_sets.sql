-- +goose Up
CREATE TABLE suggestion_sets (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    created_at TEXT    NOT NULL,
    body       TEXT    NOT NULL
) STRICT;

-- +goose Down
DROP TABLE suggestion_sets;
