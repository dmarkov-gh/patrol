-- +migrate Up
ALTER TABLE rollout_check ADD COLUMN report TEXT NOT NULL DEFAULT '';

-- +migrate Down
ALTER TABLE rollout_check DROP COLUMN report;
