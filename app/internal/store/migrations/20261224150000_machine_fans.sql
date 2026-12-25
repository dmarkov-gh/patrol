-- +migrate Up
ALTER TABLE machine_sample ADD COLUMN fans TEXT;

-- +migrate Down
ALTER TABLE machine_sample DROP COLUMN fans;
