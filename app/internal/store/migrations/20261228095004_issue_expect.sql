-- +migrate Up
CREATE TABLE issue_expect (
    item     INTEGER PRIMARY KEY,        -- no REFERENCES: the row outlives its item, which the prune deletes
    title    TEXT NOT NULL,              -- the item's, shown once the item is deleted
    filer    TEXT NOT NULL,              -- the origin of the item it was set on, whom a worse verdict is told
    figure   TEXT NOT NULL,
    label    TEXT NOT NULL,
    was      TEXT NOT NULL,              -- in the figure's unit
    target   TEXT NOT NULL,
    days     INTEGER NOT NULL CHECK (days > 0),
    landed   INTEGER NOT NULL DEFAULT 0, -- 0 until the item lands
    due      INTEGER NOT NULL DEFAULT 0,
    extended INTEGER NOT NULL DEFAULT 0 CHECK (extended IN (0, 1)),
    verdict  TEXT NOT NULL DEFAULT '' CHECK (verdict IN ('', 'met', 'missed', 'worse', 'scant')),
    value    TEXT NOT NULL DEFAULT '',   -- the figure read at due
    n        INTEGER NOT NULL DEFAULT 0, -- the samples it was read over
    settled  INTEGER NOT NULL DEFAULT 0
) STRICT;

-- +migrate StatementBegin
CREATE TRIGGER journal_issue_expect_set AFTER INSERT ON issue_expect
BEGIN
    INSERT INTO event (at, kind, actor, item, payload)
    VALUES (unixepoch(), 'item.expect', 'patrol', NEW.item, json_object('state', 'set'));
END;
-- +migrate StatementEnd

-- +migrate StatementBegin
CREATE TRIGGER journal_issue_expect_changed AFTER UPDATE OF figure, was, target, days ON issue_expect
WHEN OLD.figure != NEW.figure OR OLD.was != NEW.was OR OLD.target != NEW.target OR OLD.days != NEW.days
BEGIN
    INSERT INTO event (at, kind, actor, item, payload)
    VALUES (unixepoch(), 'item.expect', 'patrol', NEW.item, json_object('state', 'set'));
END;
-- +migrate StatementEnd

-- +migrate StatementBegin
CREATE TRIGGER journal_issue_expect_settled AFTER UPDATE OF verdict ON issue_expect
WHEN OLD.verdict = '' AND NEW.verdict != ''
BEGIN
    INSERT INTO event (at, kind, actor, item, payload)
    VALUES (unixepoch(), 'item.expect', 'patrol', NEW.item, json_object('state', NEW.verdict));
END;
-- +migrate StatementEnd

-- +migrate Down
DROP TRIGGER journal_issue_expect_settled;
DROP TRIGGER journal_issue_expect_changed;
DROP TRIGGER journal_issue_expect_set;
DROP TABLE issue_expect;
