-- +migrate Up
ALTER TABLE item ADD COLUMN replies_read INTEGER NOT NULL DEFAULT 0;
UPDATE item SET replies_read = json_array_length(replies) WHERE kind = 'review' AND state != 'waiting';

-- +migrate Down
ALTER TABLE item DROP COLUMN replies_read;
