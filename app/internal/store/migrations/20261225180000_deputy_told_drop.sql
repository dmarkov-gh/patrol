-- +migrate Up
-- A record that goes with its item is the prune's, not the user's.
-- +migrate StatementBegin
CREATE TRIGGER journal_deputy_told_drop AFTER DELETE ON deputy_told
WHEN EXISTS (SELECT 1 FROM item WHERE id = OLD.item)
BEGIN
    INSERT INTO event (at, kind, actor, item, payload)
    VALUES (unixepoch(), 'deputy.told', 'user', OLD.item, json_object('ask', OLD.ask, 'key', OLD.key, 'state', 'dropped'));
END;
-- +migrate StatementEnd

-- +migrate Down
DROP TRIGGER journal_deputy_told_drop;
