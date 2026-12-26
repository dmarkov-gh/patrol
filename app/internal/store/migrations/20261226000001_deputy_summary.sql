-- +migrate Up
CREATE TABLE user_presence (
    id         INTEGER PRIMARY KEY CHECK (id = 1),
    at         INTEGER NOT NULL DEFAULT 0, -- the last beat of any patrol page
    back_at    INTEGER NOT NULL DEFAULT 0, -- the beat that ended the last break
    away_since INTEGER NOT NULL DEFAULT 0, -- the beat before that break
    asked_at   INTEGER NOT NULL DEFAULT 0  -- when the user last asked for a summary
) STRICT;

CREATE TABLE deputy_summary (
    id      INTEGER PRIMARY KEY AUTOINCREMENT, -- names the run's session, so a freed one never returns
    since   INTEGER NOT NULL,
    until   INTEGER NOT NULL,
    cause   TEXT NOT NULL CHECK (cause IN ('return', 'asked')),
    facts   TEXT NOT NULL CHECK (json_valid(facts)),
    opening TEXT NOT NULL DEFAULT '',
    lines   TEXT NOT NULL DEFAULT '[]' CHECK (json_valid(lines)),
    tokens  INTEGER NOT NULL DEFAULT 0,
    end_why TEXT NOT NULL DEFAULT '', -- why the run gave no answer
    started INTEGER NOT NULL,
    ended   INTEGER NOT NULL DEFAULT 0, -- 0 while it is written
    read_at INTEGER NOT NULL DEFAULT 0
) STRICT;

-- +migrate StatementBegin
CREATE TRIGGER journal_deputy_summary_new AFTER INSERT ON deputy_summary
BEGIN
    INSERT INTO event (at, kind, actor, payload)
    VALUES (unixepoch(), 'deputy.summary', 'deputy', json_object('id', NEW.id, 'state', 'started', 'cause', NEW.cause));
END;
-- +migrate StatementEnd

-- +migrate StatementBegin
CREATE TRIGGER journal_deputy_summary_end AFTER UPDATE OF ended ON deputy_summary
WHEN OLD.ended = 0 AND NEW.ended > 0
BEGIN
    INSERT INTO event (at, kind, actor, payload)
    VALUES (unixepoch(), 'deputy.summary', 'deputy',
        json_object('id', NEW.id, 'state', 'ended', 'tokens', NEW.tokens, 'why', NEW.end_why));
END;
-- +migrate StatementEnd

-- +migrate StatementBegin
CREATE TRIGGER journal_deputy_summary_read AFTER UPDATE OF read_at ON deputy_summary
WHEN OLD.read_at = 0 AND NEW.read_at > 0
BEGIN
    INSERT INTO event (at, kind, actor, payload)
    VALUES (unixepoch(), 'deputy.summary', 'user', json_object('id', NEW.id, 'state', 'read'));
END;
-- +migrate StatementEnd

-- +migrate Down
DROP TRIGGER journal_deputy_summary_read;
DROP TRIGGER journal_deputy_summary_end;
DROP TRIGGER journal_deputy_summary_new;
DROP TABLE deputy_summary;
DROP TABLE user_presence;
