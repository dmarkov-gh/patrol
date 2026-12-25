-- +migrate Up
CREATE TABLE remote_push_row (
    delivery_id INTEGER PRIMARY KEY REFERENCES delivery(id) ON DELETE CASCADE,
    at          INTEGER NOT NULL
) STRICT;

ALTER TABLE remote_push ADD COLUMN detail INTEGER NOT NULL DEFAULT 0;
ALTER TABLE remote_push ADD COLUMN warned INTEGER NOT NULL DEFAULT 0;
ALTER TABLE remote_push ADD COLUMN failed_at INTEGER NOT NULL DEFAULT 0;
ALTER TABLE remote_push ADD COLUMN failed TEXT NOT NULL DEFAULT '';

-- +migrate Down
ALTER TABLE remote_push DROP COLUMN failed;
ALTER TABLE remote_push DROP COLUMN failed_at;
ALTER TABLE remote_push DROP COLUMN warned;
ALTER TABLE remote_push DROP COLUMN detail;
DROP TABLE remote_push_row;
