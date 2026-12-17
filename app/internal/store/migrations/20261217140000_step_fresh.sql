-- +migrate Up
ALTER TABLE item_step ADD COLUMN fresh TEXT NOT NULL DEFAULT '';

-- +migrate Down
ALTER TABLE item_step DROP COLUMN fresh;
