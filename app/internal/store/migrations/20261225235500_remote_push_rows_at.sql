-- +migrate Up
ALTER TABLE remote_push ADD COLUMN issues_at INTEGER NOT NULL DEFAULT 0;
ALTER TABLE remote_push ADD COLUMN tasks_at INTEGER NOT NULL DEFAULT 0;
ALTER TABLE remote_push ADD COLUMN reviews_at INTEGER NOT NULL DEFAULT 0;

-- +migrate Down
ALTER TABLE remote_push DROP COLUMN reviews_at;
ALTER TABLE remote_push DROP COLUMN tasks_at;
ALTER TABLE remote_push DROP COLUMN issues_at;
