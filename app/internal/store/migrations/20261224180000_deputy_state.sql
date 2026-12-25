-- +migrate Up
CREATE TABLE deputy_standing (
    id       INTEGER PRIMARY KEY,
    decision TEXT NOT NULL,
    by       TEXT NOT NULL CHECK (by = 'user'),
    at       INTEGER NOT NULL,
    ended    INTEGER NOT NULL DEFAULT 0 -- 0 while it stands
) STRICT;

CREATE TABLE deputy_check (
    id   INTEGER PRIMARY KEY,
    item INTEGER NOT NULL REFERENCES item(id) ON DELETE CASCADE,
    what TEXT NOT NULL,
    due  INTEGER NOT NULL,
    by   TEXT NOT NULL CHECK (by = 'user'),
    at   INTEGER NOT NULL,
    done INTEGER NOT NULL DEFAULT 0 -- 0 while it is open
) STRICT;

CREATE INDEX deputy_check_item ON deputy_check (item);

CREATE TABLE deputy_told (
    id      INTEGER PRIMARY KEY,
    key     TEXT NOT NULL UNIQUE,
    mode    TEXT NOT NULL CHECK (mode IN ('trial', 'act')),
    item    INTEGER NOT NULL REFERENCES item(id) ON DELETE CASCADE,
    ask     INTEGER NOT NULL DEFAULT 0, -- 0 for none
    act     TEXT NOT NULL CHECK (act IN ('answer', 'retry', 'idle')),
    outcome TEXT NOT NULL CHECK (outcome IN ('would', 'did', 'left', 'held')),
    pick    TEXT NOT NULL DEFAULT '',
    why     TEXT NOT NULL DEFAULT '',
    at      INTEGER NOT NULL
) STRICT;

CREATE INDEX deputy_told_item ON deputy_told (item);

-- +migrate StatementBegin
CREATE TRIGGER journal_deputy_standing_new AFTER INSERT ON deputy_standing
BEGIN
    INSERT INTO event (at, kind, actor, payload)
    VALUES (unixepoch(), 'deputy.standing', NEW.by, json_object('id', NEW.id, 'decision', NEW.decision, 'ended', NEW.ended));
END;
-- +migrate StatementEnd

-- +migrate StatementBegin
CREATE TRIGGER journal_deputy_standing AFTER UPDATE OF ended ON deputy_standing
WHEN NEW.ended != OLD.ended
BEGIN
    INSERT INTO event (at, kind, actor, payload)
    VALUES (unixepoch(), 'deputy.standing', NEW.by, json_object('id', NEW.id, 'decision', NEW.decision, 'ended', NEW.ended));
END;
-- +migrate StatementEnd

-- +migrate StatementBegin
CREATE TRIGGER journal_deputy_check_new AFTER INSERT ON deputy_check
BEGIN
    INSERT INTO event (at, kind, actor, item, payload)
    VALUES (unixepoch(), 'deputy.check', NEW.by, NEW.item,
        json_object('id', NEW.id, 'what', NEW.what, 'due', NEW.due, 'done', NEW.done));
END;
-- +migrate StatementEnd

-- +migrate StatementBegin
CREATE TRIGGER journal_deputy_check AFTER UPDATE OF done ON deputy_check
WHEN NEW.done != OLD.done
BEGIN
    INSERT INTO event (at, kind, actor, item, payload)
    VALUES (unixepoch(), 'deputy.check', NEW.by, NEW.item,
        json_object('id', NEW.id, 'what', NEW.what, 'due', NEW.due, 'done', NEW.done));
END;
-- +migrate StatementEnd

-- +migrate StatementBegin
CREATE TRIGGER journal_deputy_told AFTER INSERT ON deputy_told
BEGIN
    INSERT INTO event (at, kind, actor, item, payload)
    VALUES (unixepoch(), 'deputy.told', 'deputy', NEW.item,
        json_object('ask', NEW.ask, 'act', NEW.act, 'outcome', NEW.outcome, 'pick', NEW.pick, 'why', NEW.why));
END;
-- +migrate StatementEnd

-- +migrate Down
DROP TRIGGER journal_deputy_told;
DROP TRIGGER journal_deputy_check;
DROP TRIGGER journal_deputy_check_new;
DROP TRIGGER journal_deputy_standing;
DROP TRIGGER journal_deputy_standing_new;
DROP TABLE deputy_told;
DROP TABLE deputy_check;
DROP TABLE deputy_standing;
