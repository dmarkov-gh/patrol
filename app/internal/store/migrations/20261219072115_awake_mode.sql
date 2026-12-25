-- +migrate Up
CREATE TABLE awake_mode (
    id       INTEGER PRIMARY KEY CHECK (id = 1),
    mode     TEXT    NOT NULL DEFAULT '' CHECK (mode IN ('', 'system', 'display')),
    until_at INTEGER NOT NULL DEFAULT 0,
    by       TEXT    NOT NULL DEFAULT '',
    at       INTEGER NOT NULL DEFAULT 0
) STRICT;

-- +migrate StatementBegin
CREATE TRIGGER journal_awake_mode_new AFTER INSERT ON awake_mode BEGIN
    INSERT INTO event (at, kind, actor, payload)
    VALUES (unixepoch(), 'awake.mode', coalesce(nullif(NEW.by, ''), 'patrol'),
            json_object('mode', NEW.mode, 'until', NEW.until_at));
END;
-- +migrate StatementEnd

-- +migrate StatementBegin
CREATE TRIGGER journal_awake_mode_set AFTER UPDATE OF mode, until_at ON awake_mode
    WHEN NEW.mode != OLD.mode OR NEW.until_at != OLD.until_at BEGIN
    INSERT INTO event (at, kind, actor, payload)
    VALUES (unixepoch(), 'awake.mode', coalesce(nullif(NEW.by, ''), 'patrol'),
            json_object('mode', NEW.mode, 'until', NEW.until_at));
END;
-- +migrate StatementEnd

-- +migrate Down
DROP TRIGGER journal_awake_mode_set;
DROP TRIGGER journal_awake_mode_new;
DROP TABLE awake_mode;
