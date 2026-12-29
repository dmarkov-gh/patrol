-- +migrate Up
CREATE TABLE finding_class (
    id         INTEGER PRIMARY KEY,
    key        TEXT NOT NULL UNIQUE CHECK (key != ''), -- a rule id, a check, a test name or supervisor's slug
    kind       TEXT NOT NULL CHECK (kind IN ('rule', 'check', 'test', 'named')),
    name       TEXT NOT NULL DEFAULT '',
    count_only INTEGER NOT NULL DEFAULT 0 CHECK (count_only IN (0, 1)),
    state      TEXT NOT NULL DEFAULT 'counted' CHECK (state IN ('counted', 'sent', 'filed', 'resolved', 'returned', 'dismissed')),
    issues     INTEGER NOT NULL DEFAULT 0, -- distinct issues in the window
    before     INTEGER NOT NULL DEFAULT 0, -- issues when the newest message went
    message    INTEGER NOT NULL DEFAULT 0, -- the newest message to supervisor
    sends      INTEGER NOT NULL DEFAULT 0, -- messages since the class was counted or returned
    sent       INTEGER NOT NULL DEFAULT 0,
    filed      INTEGER NOT NULL DEFAULT 0, -- no REFERENCES: both tables outlive the items, steps and messages they name
    was        INTEGER NOT NULL DEFAULT 0, -- the issue whose rule did not help
    landed     INTEGER NOT NULL DEFAULT 0, -- when filed landed
    why        TEXT NOT NULL DEFAULT '',
    updated    INTEGER NOT NULL DEFAULT 0
) STRICT;

CREATE TABLE finding_hit (
    id         INTEGER PRIMARY KEY,
    item       INTEGER NOT NULL,
    step       INTEGER NOT NULL,
    class      INTEGER NOT NULL DEFAULT 0, -- 0 until supervisor groups it
    source     TEXT NOT NULL CHECK (source IN ('review', 'design', 'mockup', 'checks')),
    check_name TEXT NOT NULL,
    severity   TEXT NOT NULL DEFAULT '',
    text       TEXT NOT NULL,
    at         INTEGER NOT NULL,           -- the newest step that found it
    message    INTEGER NOT NULL DEFAULT 0, -- the newest message that listed it ungrouped
    sent       INTEGER NOT NULL DEFAULT 0,
    UNIQUE (item, source, check_name, text, class)
) STRICT;

CREATE INDEX finding_hit_class ON finding_hit (class, at);

-- +migrate StatementBegin
CREATE TRIGGER journal_finding_class AFTER UPDATE OF state ON finding_class
WHEN OLD.state != NEW.state
BEGIN
    INSERT INTO event (at, kind, actor, payload)
    VALUES (unixepoch(), 'issues.classes', 'patrol',
        json_object('state', NEW.state, 'class', NEW.key, 'issues', NEW.issues, 'filed', NEW.filed));
END;
-- +migrate StatementEnd

-- What items 2, 3, 7 and 8 of the plan flow close is only counted.
INSERT INTO finding_class (key, kind, count_only, filed, updated)
SELECT s.key, s.kind, 1, i.id, i.updated
FROM (
    SELECT 'TestNoGoFileOver1000Lines' AS key, 'test' AS kind, 'flow 2' AS ref
    UNION ALL SELECT 'TestNoGoTestFileOver1000Lines', 'test', 'flow 2'
    UNION ALL SELECT 'TestNoUIFileOver1000Lines', 'test', 'flow 2'
    UNION ALL SELECT 'simplicity', 'check', 'flow 3'
    UNION ALL SELECT 'states', 'check', 'flow 7'
    UNION ALL SELECT 'arrows-select', 'rule', 'flow 7'
    UNION ALL SELECT 'input-by-layout', 'rule', 'flow 7'
    UNION ALL SELECT 'layout', 'check', 'flow 8'
) s
JOIN item i ON i.id = (SELECT max(id) FROM item WHERE origin = 'area:renovator' AND plan_ref = s.ref);

-- +migrate Down
DROP TRIGGER journal_finding_class;
DROP TABLE finding_hit;
DROP TABLE finding_class;
