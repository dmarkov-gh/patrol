-- +migrate Up
ALTER TABLE session ADD COLUMN remote INTEGER NOT NULL DEFAULT 0;
ALTER TABLE session ADD COLUMN bridge TEXT NOT NULL DEFAULT '';

-- +migrate Down
ALTER TABLE session DROP COLUMN bridge;
ALTER TABLE session DROP COLUMN remote;
