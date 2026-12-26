-- +migrate Up
INSERT INTO instruction (text, target, source, state, created_at, updated_at)
SELECT decision, 'issues.deputy', 'user', 'on', at, at FROM deputy_standing WHERE ended = 0 ORDER BY id;

DROP TRIGGER journal_deputy_standing;
DROP TRIGGER journal_deputy_standing_new;
DROP TABLE deputy_standing;

-- +migrate Down
CREATE TABLE deputy_standing (
    id       INTEGER PRIMARY KEY,
    decision TEXT NOT NULL,
    by       TEXT NOT NULL CHECK (by = 'user'),
    at       INTEGER NOT NULL,
    ended    INTEGER NOT NULL DEFAULT 0 -- 0 while it stands
) STRICT;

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
