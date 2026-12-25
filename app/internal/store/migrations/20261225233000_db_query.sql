-- +migrate Up
CREATE TABLE db_query (
    id       INTEGER PRIMARY KEY,
    target   TEXT    NOT NULL,
    session  TEXT    NOT NULL DEFAULT '',
    task     TEXT    NOT NULL DEFAULT '',
    call_id  INTEGER REFERENCES call (id) ON DELETE SET NULL,
    sql      TEXT    NOT NULL,
    at       INTEGER NOT NULL,
    status   TEXT    NOT NULL CHECK (status IN ('running', 'ok', 'error', 'timeout', 'cancelled', 'refused', 'lost')),
    wait_ms  INTEGER NOT NULL DEFAULT 0,
    run_ms   INTEGER NOT NULL DEFAULT 0,
    rows     INTEGER NOT NULL DEFAULT 0,
    bytes    INTEGER NOT NULL DEFAULT 0,
    sqlstate TEXT    NOT NULL DEFAULT '',
    cost     REAL,
    est_rows INTEGER
) STRICT;

CREATE INDEX db_query_call ON db_query (call_id) WHERE call_id IS NOT NULL;
CREATE INDEX db_query_at ON db_query (at);

-- +migrate StatementBegin
CREATE TRIGGER journal_db_query_new AFTER INSERT ON db_query BEGIN
    INSERT INTO event (at, kind, actor, payload)
    VALUES (unixepoch(), 'db.query', 'patrol', json_object('target', NEW.target, 'status', NEW.status));
END;
-- +migrate StatementEnd

-- +migrate StatementBegin
CREATE TRIGGER journal_db_query_end AFTER UPDATE OF status ON db_query WHEN NEW.status <> OLD.status BEGIN
    INSERT INTO event (at, kind, actor, payload)
    VALUES (unixepoch(), 'db.query', 'patrol', json_object('target', NEW.target, 'status', NEW.status));
END;
-- +migrate StatementEnd

-- +migrate Down
DROP TRIGGER journal_db_query_end;
DROP TRIGGER journal_db_query_new;
DROP TABLE db_query;
