-- +migrate Up
CREATE TABLE deputy_recheck (
    item     INTEGER PRIMARY KEY,        -- no REFERENCES: the row outlives its item, which the prune deletes
    ask      INTEGER NOT NULL,           -- the newest Land ask the deputy answered
    answers  TEXT NOT NULL DEFAULT '[]' CHECK (json_valid(answers)),
    tap      TEXT NOT NULL DEFAULT '[]' CHECK (json_valid(tap)),
    files    TEXT NOT NULL DEFAULT '[]' CHECK (json_valid(files)),
    at       INTEGER NOT NULL,           -- the first answer
    title    TEXT NOT NULL DEFAULT '',
    sha      TEXT NOT NULL DEFAULT '',
    reworks  INTEGER NOT NULL DEFAULT 0, -- the user's Reworks after the first answer
    settled  INTEGER NOT NULL DEFAULT 0, -- 0 until the issue landed or closed
    batch    INTEGER NOT NULL DEFAULT 0, -- the first message of its check, 0 until sent
    message  INTEGER NOT NULL DEFAULT 0, -- the newest message
    sends    INTEGER NOT NULL DEFAULT 0,
    sent     INTEGER NOT NULL DEFAULT 0, -- when the first message went
    answered INTEGER NOT NULL DEFAULT 0, -- 0 until guard answered
    "right"  INTEGER NOT NULL DEFAULT 0 CHECK ("right" IN (0, 1)),
    widened  INTEGER NOT NULL DEFAULT 0 CHECK (widened IN (0, 1)),
    why      TEXT NOT NULL DEFAULT '',
    filed    INTEGER NOT NULL DEFAULT 0  -- the issue filed for guard's finding, 0 for none
) STRICT;

CREATE INDEX deputy_recheck_batch ON deputy_recheck (batch);

-- +migrate StatementBegin
CREATE TRIGGER journal_deputy_recheck_counted AFTER UPDATE OF settled ON deputy_recheck
WHEN OLD.settled = 0 AND NEW.settled > 0
BEGIN
    INSERT INTO event (at, kind, actor, item, payload)
    VALUES (unixepoch(), 'deputy.recheck', 'patrol', NEW.item, json_object('state', 'counted'));
END;
-- +migrate StatementEnd

-- +migrate StatementBegin
CREATE TRIGGER journal_deputy_recheck_sent AFTER UPDATE OF batch ON deputy_recheck
WHEN OLD.batch = 0 AND NEW.batch > 0
    AND NOT EXISTS (SELECT 1 FROM deputy_recheck WHERE batch = NEW.batch AND item != NEW.item)
BEGIN
    INSERT INTO event (at, kind, actor, payload)
    VALUES (unixepoch(), 'deputy.recheck', 'patrol', json_object('state', 'sent', 'message', NEW.batch));
END;
-- +migrate StatementEnd

-- +migrate StatementBegin
CREATE TRIGGER journal_deputy_recheck_answered AFTER UPDATE OF answered ON deputy_recheck
WHEN OLD.answered = 0 AND NEW.answered > 0
BEGIN
    INSERT INTO event (at, kind, actor, item, payload)
    VALUES (unixepoch(), 'deputy.recheck', 'guard', NEW.item,
        json_object('state', 'answered', 'right', NEW."right", 'widened', NEW.widened, 'filed', NEW.filed));
END;
-- +migrate StatementEnd

-- +migrate Down
DROP TRIGGER journal_deputy_recheck_answered;
DROP TRIGGER journal_deputy_recheck_sent;
DROP TRIGGER journal_deputy_recheck_counted;
DROP TABLE deputy_recheck;
