-- +migrate Up
CREATE TABLE feature_known (
    feature TEXT    PRIMARY KEY,
    at      INTEGER NOT NULL
) STRICT;

-- Only the user deletes a row, whoever wrote it.
DROP TRIGGER journal_feature_off_gone;

-- +migrate StatementBegin
CREATE TRIGGER journal_feature_off_gone AFTER DELETE ON feature_off BEGIN
    INSERT INTO event (at, kind, actor, payload)
    VALUES (unixepoch(), 'feature.on', 'user', json_object('feature', OLD.feature));
END;
-- +migrate StatementEnd

-- +migrate StatementBegin
CREATE TRIGGER journal_feature_off_by AFTER UPDATE OF by ON feature_off WHEN NEW.by <> OLD.by BEGIN
    INSERT INTO event (at, kind, actor, payload)
    VALUES (unixepoch(), 'feature.off', coalesce(nullif(NEW.by, ''), 'user'), json_object('feature', NEW.feature));
END;
-- +migrate StatementEnd

-- +migrate Down
DROP TRIGGER journal_feature_off_by;
DROP TRIGGER journal_feature_off_gone;

-- +migrate StatementBegin
CREATE TRIGGER journal_feature_off_gone AFTER DELETE ON feature_off BEGIN
    INSERT INTO event (at, kind, actor, payload)
    VALUES (unixepoch(), 'feature.on', coalesce(nullif(OLD.by, ''), 'user'), json_object('feature', OLD.feature));
END;
-- +migrate StatementEnd

DROP TABLE feature_known;
