-- +migrate Up
ALTER TABLE item ADD COLUMN caused_by INTEGER NOT NULL DEFAULT 0;
ALTER TABLE item ADD COLUMN missed_by TEXT NOT NULL DEFAULT '';

-- +migrate Down
ALTER TABLE item DROP COLUMN missed_by;
ALTER TABLE item DROP COLUMN caused_by;
