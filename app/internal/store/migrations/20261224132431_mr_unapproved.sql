-- +migrate Up
ALTER TABLE mr ADD COLUMN unapproved TEXT NOT NULL DEFAULT '[]'
    CHECK (json_valid(unapproved) AND json_type(unapproved) = 'array');

-- +migrate Down
ALTER TABLE mr DROP COLUMN unapproved;
