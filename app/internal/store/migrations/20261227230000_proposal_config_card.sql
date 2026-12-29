-- +migrate Up
ALTER TABLE proposal ADD COLUMN card INTEGER NOT NULL DEFAULT 0 CHECK (card IN (0, 1));
ALTER TABLE proposal ADD COLUMN base_content BLOB NOT NULL DEFAULT x'';
ALTER TABLE proposal ADD COLUMN check_tree TEXT NOT NULL DEFAULT '';
ALTER TABLE proposal ADD COLUMN check_file TEXT NOT NULL DEFAULT '';
ALTER TABLE proposal ADD COLUMN agreed_at INTEGER NOT NULL DEFAULT 0;

-- +migrate Down
ALTER TABLE proposal DROP COLUMN agreed_at;
ALTER TABLE proposal DROP COLUMN check_file;
ALTER TABLE proposal DROP COLUMN check_tree;
ALTER TABLE proposal DROP COLUMN base_content;
ALTER TABLE proposal DROP COLUMN card;
