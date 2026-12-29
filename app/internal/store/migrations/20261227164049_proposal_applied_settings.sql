-- +migrate Up
ALTER TABLE proposal ADD COLUMN applied_settings TEXT NOT NULL DEFAULT '';

-- +migrate Down
ALTER TABLE proposal DROP COLUMN applied_settings;
