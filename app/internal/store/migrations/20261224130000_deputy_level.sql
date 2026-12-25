-- +migrate Up
CREATE TABLE deputy_level (
    id    INTEGER PRIMARY KEY CHECK (id = 1),
    level INTEGER NOT NULL CHECK (level BETWEEN 0 AND 3),
    by    TEXT NOT NULL CHECK (by = 'user'),
    at    INTEGER NOT NULL
) STRICT;

-- +migrate StatementBegin
CREATE TRIGGER journal_deputy_level_new AFTER INSERT ON deputy_level
BEGIN
    INSERT INTO event (at, kind, actor, payload)
    VALUES (unixepoch(), 'deputy.level', NEW.by, json_object('level', NEW.level));
END;
-- +migrate StatementEnd

-- +migrate StatementBegin
CREATE TRIGGER journal_deputy_level AFTER UPDATE OF level ON deputy_level
WHEN NEW.level != OLD.level
BEGIN
    INSERT INTO event (at, kind, actor, payload)
    VALUES (unixepoch(), 'deputy.level', NEW.by, json_object('level', NEW.level));
END;
-- +migrate StatementEnd

-- +migrate Down
DROP TRIGGER journal_deputy_level;
DROP TRIGGER journal_deputy_level_new;
DROP TABLE deputy_level;
