-- +migrate Up
DROP TRIGGER journal_deputy_check;
DROP TRIGGER journal_deputy_check_new;
DROP TABLE deputy_check;

-- +migrate Down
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
