-- +migrate Up
CREATE TABLE request_offer (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    title      TEXT    NOT NULL CHECK (title != ''),
    why        TEXT    NOT NULL DEFAULT '',
    state      TEXT    NOT NULL CHECK (state IN ('open', 'started', 'declined', 'closed')),
    session    TEXT    NOT NULL DEFAULT '',
    reason     TEXT    NOT NULL DEFAULT '',
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL
) STRICT;

ALTER TABLE instruction_repo ADD COLUMN offer INTEGER REFERENCES request_offer (id);

CREATE INDEX instruction_repo_offer ON instruction_repo (offer);

-- +migrate Down
DROP INDEX instruction_repo_offer;
ALTER TABLE instruction_repo DROP COLUMN offer;
DROP TABLE request_offer;
