-- +migrate Up
ALTER TABLE job_run ADD COLUMN slept INTEGER NOT NULL DEFAULT 0;

-- +migrate Down
ALTER TABLE job_run DROP COLUMN slept;
