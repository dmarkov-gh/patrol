-- +migrate Up
ALTER TABLE remote_push DROP COLUMN detail;

-- +migrate Down
ALTER TABLE remote_push ADD COLUMN detail INTEGER NOT NULL DEFAULT 0;
