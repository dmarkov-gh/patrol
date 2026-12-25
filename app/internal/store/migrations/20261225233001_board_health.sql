-- +migrate Up
CREATE TABLE board_finding (
    id      INTEGER PRIMARY KEY,
    leader  TEXT    NOT NULL,
    rule    TEXT    NOT NULL,
    subject TEXT    NOT NULL,
    item    INTEGER REFERENCES item(id) ON DELETE CASCADE,
    text    TEXT    NOT NULL,
    since   INTEGER NOT NULL,
    UNIQUE (leader, rule, subject)
) STRICT;
CREATE INDEX board_finding_item ON board_finding(item);

-- day is the start of the UTC day; a day's value is sum / n
CREATE TABLE board_figure (
    id     INTEGER PRIMARY KEY,
    leader TEXT    NOT NULL,
    name   TEXT    NOT NULL,
    day    INTEGER NOT NULL,
    sum    REAL    NOT NULL,
    n      INTEGER NOT NULL,
    UNIQUE (leader, name, day)
) STRICT;

ALTER TABLE item_step ADD COLUMN brief TEXT NOT NULL DEFAULT '';

-- +migrate Down
ALTER TABLE item_step DROP COLUMN brief;
DROP TABLE board_figure;
DROP TABLE board_finding;
