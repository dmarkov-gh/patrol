-- +migrate Up
-- The conversation that wrote each report of _work/tasks/research/SLUG.
CREATE TABLE report_chat (
    slug      TEXT    PRIMARY KEY,
    claude_id TEXT    NOT NULL CHECK (claude_id != ''),
    profile   TEXT    NOT NULL DEFAULT '',
    cwd       TEXT    NOT NULL,
    at        INTEGER NOT NULL
) STRICT;

-- +migrate Down
DROP TABLE report_chat;
