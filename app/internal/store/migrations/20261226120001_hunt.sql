-- +migrate Up
CREATE TABLE hunt (
    id      INTEGER PRIMARY KEY,
    at      INTEGER NOT NULL,
    head    TEXT    NOT NULL,           -- the commit its files are read at
    message INTEGER NOT NULL,           -- the delivery that asks for it
    run     INTEGER NOT NULL DEFAULT 0, -- the area run that ended it, 0 for none
    ended   INTEGER NOT NULL DEFAULT 0, -- 0 while it is open
    result  TEXT    NOT NULL DEFAULT '',
    tokens  INTEGER NOT NULL DEFAULT 0,
    issues  TEXT    NOT NULL DEFAULT '[]' CHECK (json_valid(issues)),
    CHECK ((ended = 0) = (result = ''))
) STRICT;

CREATE UNIQUE INDEX hunt_open ON hunt (ended) WHERE ended = 0;

CREATE TABLE hunt_file (
    hunt    INTEGER NOT NULL REFERENCES hunt (id),
    package TEXT    NOT NULL,
    path    TEXT    NOT NULL,
    first   INTEGER NOT NULL,           -- the first line it reads, from 1
    lines   INTEGER NOT NULL,
    done    INTEGER NOT NULL DEFAULT 0 CHECK (done IN (0, 1)) -- 1 when the lines reach the file's end
) STRICT;

CREATE INDEX hunt_file_path ON hunt_file (path);
CREATE INDEX hunt_file_hunt ON hunt_file (hunt);

-- +migrate StatementBegin
CREATE TRIGGER journal_hunt_new AFTER INSERT ON hunt
BEGIN
    INSERT INTO event (at, kind, actor, payload)
    VALUES (unixepoch(), 'errors.hunt', 'patrol', json_object('hunt', NEW.id, 'run', NEW.run, 'result', NEW.result));
END;
-- +migrate StatementEnd

-- +migrate StatementBegin
CREATE TRIGGER journal_hunt_end AFTER UPDATE OF ended ON hunt
WHEN OLD.ended = 0 AND NEW.ended > 0
BEGIN
    INSERT INTO event (at, kind, actor, payload)
    VALUES (unixepoch(), 'errors.hunt', 'patrol', json_object('hunt', NEW.id, 'run', NEW.run, 'result', NEW.result));
END;
-- +migrate StatementEnd

-- +migrate Down
DROP TRIGGER journal_hunt_end;
DROP TRIGGER journal_hunt_new;
DROP TABLE hunt_file;
DROP TABLE hunt;
