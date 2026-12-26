-- +migrate Up
CREATE TABLE deputy_verdict_new (
    id            INTEGER PRIMARY KEY AUTOINCREMENT, -- names the run's session, so a freed one never returns
    item          INTEGER NOT NULL REFERENCES item(id) ON DELETE CASCADE,
    ask           INTEGER NOT NULL,
    approver      TEXT NOT NULL CHECK (approver IN ('steward', 'guard', 'sage', 'deputy')),
    level         INTEGER NOT NULL,             -- the level the ask takes
    panel         INTEGER NOT NULL DEFAULT 1,   -- how many approvers it takes
    mode          TEXT NOT NULL CHECK (mode IN ('trial', 'act')),
    tree          TEXT NOT NULL DEFAULT '',
    card          INTEGER NOT NULL DEFAULT 0,
    offers        TEXT NOT NULL DEFAULT '[]' CHECK (json_valid(offers)), -- the options the approver may pick
    result        TEXT NOT NULL DEFAULT '' CHECK (result IN ('', 'passed', 'unsure')),
    pick          TEXT NOT NULL DEFAULT '',
    action        TEXT NOT NULL DEFAULT '',
    note          TEXT NOT NULL DEFAULT '',     -- what a picked reply says
    decides       TEXT NOT NULL DEFAULT '',
    reason        TEXT NOT NULL DEFAULT '',
    facts         TEXT NOT NULL DEFAULT '[]' CHECK (json_valid(facts)),
    tokens        INTEGER NOT NULL DEFAULT 0,
    end_why       TEXT NOT NULL DEFAULT '',     -- why patrol itself ended the run unsure
    started       INTEGER NOT NULL,
    ended         INTEGER NOT NULL DEFAULT 0,   -- 0 while the run is open
    answer_key    TEXT NOT NULL DEFAULT '',
    answer_action TEXT NOT NULL DEFAULT '',
    answered_at   INTEGER NOT NULL DEFAULT 0,   -- 0 until the user answers the ask
    matched       INTEGER NOT NULL DEFAULT -1,  -- -1 until compared with the user's answer
    late          INTEGER NOT NULL DEFAULT 0,
    model         TEXT NOT NULL DEFAULT '',     -- the model the run had
    UNIQUE (ask, approver, tree, card)
) STRICT;

INSERT INTO deputy_verdict_new (id, item, ask, approver, level, panel, mode, tree, card, offers, result, pick, action, note,
    decides, reason, facts, tokens, end_why, started, ended, answer_key, answer_action, answered_at, matched, late)
SELECT id, item, ask, approver, level, panel, mode, tree, card, offers, result, pick, action, note,
    decides, reason, facts, tokens, end_why, started, ended, answer_key, answer_action, answered_at, matched, late
FROM deputy_verdict;

DELETE FROM sqlite_sequence WHERE name = 'deputy_verdict_new';
INSERT INTO sqlite_sequence (name, seq)
SELECT 'deputy_verdict_new', seq FROM sqlite_sequence WHERE name = 'deputy_verdict';

DROP TABLE deputy_verdict;
ALTER TABLE deputy_verdict_new RENAME TO deputy_verdict;

CREATE INDEX deputy_verdict_item ON deputy_verdict (item);

-- The verdict itself stays out of the first two events: the user reads the feed before they answer.
-- +migrate StatementBegin
CREATE TRIGGER journal_deputy_verdict_new AFTER INSERT ON deputy_verdict
BEGIN
    INSERT INTO event (at, kind, actor, item, payload)
    VALUES (unixepoch(), 'deputy.verdict', 'deputy', NEW.item,
        json_object('ask', NEW.ask, 'approver', NEW.approver, 'state', 'asked'));
END;
-- +migrate StatementEnd

-- +migrate StatementBegin
CREATE TRIGGER journal_deputy_verdict_end AFTER UPDATE OF ended ON deputy_verdict
WHEN OLD.ended = 0 AND NEW.ended > 0
BEGIN
    INSERT INTO event (at, kind, actor, item, payload)
    VALUES (unixepoch(), 'deputy.verdict', 'deputy', NEW.item,
        json_object('ask', NEW.ask, 'approver', NEW.approver, 'state', 'ended'));
END;
-- +migrate StatementEnd

-- +migrate StatementBegin
CREATE TRIGGER journal_deputy_verdict_compared AFTER UPDATE OF matched ON deputy_verdict
WHEN OLD.matched < 0 AND NEW.matched >= 0
BEGIN
    INSERT INTO event (at, kind, actor, item, payload)
    VALUES (unixepoch(), 'deputy.verdict', 'deputy', NEW.item,
        json_object('ask', NEW.ask, 'approver', NEW.approver, 'state', 'compared', 'result', NEW.result, 'pick', NEW.pick,
            'reason', NEW.reason, 'matched', NEW.matched, 'late', NEW.late));
END;
-- +migrate StatementEnd

-- +migrate Down
DELETE FROM deputy_verdict WHERE approver = 'deputy';

CREATE TABLE deputy_verdict_old (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    item          INTEGER NOT NULL REFERENCES item(id) ON DELETE CASCADE,
    ask           INTEGER NOT NULL,
    approver      TEXT NOT NULL CHECK (approver IN ('steward', 'guard', 'sage')),
    level         INTEGER NOT NULL,
    panel         INTEGER NOT NULL DEFAULT 1,
    mode          TEXT NOT NULL CHECK (mode IN ('trial', 'act')),
    tree          TEXT NOT NULL DEFAULT '',
    card          INTEGER NOT NULL DEFAULT 0,
    offers        TEXT NOT NULL DEFAULT '[]' CHECK (json_valid(offers)),
    result        TEXT NOT NULL DEFAULT '' CHECK (result IN ('', 'passed', 'unsure')),
    pick          TEXT NOT NULL DEFAULT '',
    action        TEXT NOT NULL DEFAULT '',
    note          TEXT NOT NULL DEFAULT '',
    decides       TEXT NOT NULL DEFAULT '',
    reason        TEXT NOT NULL DEFAULT '',
    facts         TEXT NOT NULL DEFAULT '[]' CHECK (json_valid(facts)),
    tokens        INTEGER NOT NULL DEFAULT 0,
    end_why       TEXT NOT NULL DEFAULT '',
    started       INTEGER NOT NULL,
    ended         INTEGER NOT NULL DEFAULT 0,
    answer_key    TEXT NOT NULL DEFAULT '',
    answer_action TEXT NOT NULL DEFAULT '',
    answered_at   INTEGER NOT NULL DEFAULT 0,
    matched       INTEGER NOT NULL DEFAULT -1,
    late          INTEGER NOT NULL DEFAULT 0,
    UNIQUE (ask, approver, tree, card)
) STRICT;

INSERT INTO deputy_verdict_old (id, item, ask, approver, level, panel, mode, tree, card, offers, result, pick, action, note,
    decides, reason, facts, tokens, end_why, started, ended, answer_key, answer_action, answered_at, matched, late)
SELECT id, item, ask, approver, level, panel, mode, tree, card, offers, result, pick, action, note,
    decides, reason, facts, tokens, end_why, started, ended, answer_key, answer_action, answered_at, matched, late
FROM deputy_verdict;

DELETE FROM sqlite_sequence WHERE name = 'deputy_verdict_old';
INSERT INTO sqlite_sequence (name, seq)
SELECT 'deputy_verdict_old', seq FROM sqlite_sequence WHERE name = 'deputy_verdict';

DROP TABLE deputy_verdict;
ALTER TABLE deputy_verdict_old RENAME TO deputy_verdict;

CREATE INDEX deputy_verdict_item ON deputy_verdict (item);

-- +migrate StatementBegin
CREATE TRIGGER journal_deputy_verdict_new AFTER INSERT ON deputy_verdict
BEGIN
    INSERT INTO event (at, kind, actor, item, payload)
    VALUES (unixepoch(), 'deputy.verdict', 'deputy', NEW.item,
        json_object('ask', NEW.ask, 'approver', NEW.approver, 'state', 'asked'));
END;
-- +migrate StatementEnd

-- +migrate StatementBegin
CREATE TRIGGER journal_deputy_verdict_end AFTER UPDATE OF ended ON deputy_verdict
WHEN OLD.ended = 0 AND NEW.ended > 0
BEGIN
    INSERT INTO event (at, kind, actor, item, payload)
    VALUES (unixepoch(), 'deputy.verdict', 'deputy', NEW.item,
        json_object('ask', NEW.ask, 'approver', NEW.approver, 'state', 'ended'));
END;
-- +migrate StatementEnd

-- +migrate StatementBegin
CREATE TRIGGER journal_deputy_verdict_compared AFTER UPDATE OF matched ON deputy_verdict
WHEN OLD.matched < 0 AND NEW.matched >= 0
BEGIN
    INSERT INTO event (at, kind, actor, item, payload)
    VALUES (unixepoch(), 'deputy.verdict', 'deputy', NEW.item,
        json_object('ask', NEW.ask, 'approver', NEW.approver, 'state', 'compared', 'result', NEW.result, 'pick', NEW.pick,
            'reason', NEW.reason, 'matched', NEW.matched, 'late', NEW.late));
END;
-- +migrate StatementEnd
