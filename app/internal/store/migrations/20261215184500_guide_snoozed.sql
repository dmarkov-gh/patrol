-- +migrate Up
ALTER TABLE instruction_repo ADD COLUMN snoozed_at INTEGER NOT NULL DEFAULT 0;

-- +migrate Down
ALTER TABLE instruction_repo DROP COLUMN snoozed_at;
