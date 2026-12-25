-- +migrate Up
ALTER TABLE devkube_lease ADD COLUMN ui TEXT NOT NULL DEFAULT '';

-- +migrate Down
ALTER TABLE devkube_lease DROP COLUMN ui;
