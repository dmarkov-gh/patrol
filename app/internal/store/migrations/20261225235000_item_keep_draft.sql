-- +migrate Up
ALTER TABLE item ADD COLUMN keep_draft INTEGER NOT NULL DEFAULT 0;

-- +migrate Down
ALTER TABLE item DROP COLUMN keep_draft;
