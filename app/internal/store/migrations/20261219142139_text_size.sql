-- +migrate Up
CREATE TABLE text_size (
    id   INTEGER PRIMARY KEY CHECK (id = 1),
    size TEXT NOT NULL CHECK (size IN ('default', 'large', 'larger'))
) STRICT;

-- +migrate Down
DROP TABLE text_size;
