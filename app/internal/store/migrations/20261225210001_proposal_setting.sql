-- +migrate Up
ALTER TABLE proposal ADD COLUMN setting TEXT NOT NULL DEFAULT '';
ALTER TABLE proposal ADD COLUMN recommendation TEXT NOT NULL DEFAULT '';

-- +migrate Down
ALTER TABLE proposal DROP COLUMN recommendation;
ALTER TABLE proposal DROP COLUMN setting;
