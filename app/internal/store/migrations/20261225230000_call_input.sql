-- +migrate Up
ALTER TABLE call ADD COLUMN input_bytes INTEGER;

-- +migrate Down
