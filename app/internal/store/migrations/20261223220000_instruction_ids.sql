-- +migrate Up
CREATE TABLE instruction_new (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    text       TEXT    NOT NULL CHECK (text != ''),
    detail     TEXT    NOT NULL DEFAULT '',
    target     TEXT    NOT NULL DEFAULT '',
    source     TEXT    NOT NULL,
    state      TEXT    NOT NULL DEFAULT 'on' CHECK (state IN ('proposed', 'on', 'off-asked', 'off')),
    ask_off    INTEGER NOT NULL DEFAULT 0 CHECK (ask_off IN (0, 1)),
    reason     TEXT    NOT NULL DEFAULT '',
    asker      TEXT    NOT NULL DEFAULT '',
    repo       TEXT    NOT NULL DEFAULT '',
    rejected   TEXT    NOT NULL DEFAULT '',
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL
) STRICT;

CREATE TABLE instruction_repo_new (
    instruction_id INTEGER NOT NULL REFERENCES instruction_new (id),
    repo           TEXT    NOT NULL,
    task_key       TEXT    NOT NULL DEFAULT '',
    mr_url         TEXT    NOT NULL DEFAULT '',
    note           TEXT    NOT NULL DEFAULT '',
    done_at        INTEGER NOT NULL DEFAULT 0,
    offer          INTEGER REFERENCES request_offer (id),
    snoozed_at     INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (instruction_id, repo)
) STRICT;

INSERT INTO instruction_new (id, text, detail, target, source, state, ask_off, reason, asker, repo, rejected, created_at, updated_at)
SELECT id, text, detail, target, source, state, ask_off, reason, asker, repo, rejected, created_at, updated_at FROM instruction;

INSERT INTO instruction_repo_new (instruction_id, repo, task_key, mr_url, note, done_at, offer, snoozed_at)
SELECT instruction_id, repo, task_key, mr_url, note, done_at, offer, snoozed_at FROM instruction_repo;

DROP TABLE instruction_repo;
DROP TABLE instruction;
ALTER TABLE instruction_new RENAME TO instruction;
ALTER TABLE instruction_repo_new RENAME TO instruction_repo;

CREATE INDEX instruction_repo_task ON instruction_repo (task_key);
CREATE INDEX instruction_repo_offer ON instruction_repo (offer);

-- +migrate StatementBegin
CREATE TRIGGER journal_instruction_new AFTER INSERT ON instruction BEGIN
    INSERT INTO event (at, kind, actor, text, session, payload)
    VALUES (NEW.created_at, 'instruction.added',
            (SELECT CASE
                 WHEN n = '' THEN 'user'
                 WHEN c IN (SELECT name FROM actor_name) THEN c
                 ELSE 'patrol'
             END
             FROM (SELECT n, CASE
                       WHEN n GLOB 'task:*' THEN 'planner'
                       WHEN n GLOB '[A-Z]*-[0-9]*' AND n NOT GLOB '*-*-*' AND n NOT GLOB '*[^A-Z0-9-]*'
                            AND substr(n, instr(n, '-') + 1) NOT GLOB '*[^0-9]*' THEN 'planner'
                       WHEN n GLOB 'chat-agent-*' THEN substr(n, 12)
                       WHEN n GLOB 'chat-review-*' THEN 'reviewer'
                       WHEN n GLOB 'chat-*' THEN 'chat'
                       WHEN n GLOB 'rollout:*' THEN 'rollout'
                       WHEN n GLOB 'review:*' THEN 'review'
                       WHEN n GLOB 'duty:*' THEN 'patrol'
                       WHEN n GLOB 'item:*' AND k = 3 THEN substr(r2, 1, instr(r2 || ':', ':') - 1)
                       WHEN n GLOB 'area:*' AND k IN (1, 2) OR n GLOB 'ask:*' AND k = 2 THEN substr(r1, 1, instr(r1 || ':', ':') - 1)
                       ELSE n
                   END AS c
                   FROM (SELECT n, r1, substr(r1, instr(r1, ':') + 1) AS r2, length(n) - length(replace(n, ':', '')) AS k
                         FROM (SELECT n, substr(n, instr(n, ':') + 1) AS r1 FROM (SELECT NEW.source AS n))))),
            NEW.text,
            CASE
                WHEN NEW.source GLOB 'item:*' OR NEW.source GLOB 'ask:*' OR NEW.source GLOB 'chat-*' OR NEW.source GLOB 'rollout:*'
                     OR NEW.source GLOB 'area:*:*'
                     OR NEW.source GLOB '[A-Z]*-*[0-9]' AND NEW.source NOT GLOB '*[^A-Z0-9-]*' THEN NEW.source
                ELSE ''
            END,
            json_object('instruction', NEW.id, 'target', NEW.target, 'state', NEW.state));
END;
-- +migrate StatementEnd

-- ids that survive only in the journal stay taken
DELETE FROM sqlite_sequence WHERE name = 'instruction';
INSERT INTO sqlite_sequence (name, seq)
SELECT 'instruction', max(
    coalesce((SELECT max(id) FROM instruction), 0),
    coalesce((SELECT max(payload ->> '$.instruction') FROM event WHERE kind GLOB 'instruction.*'), 0));

-- +migrate StatementBegin
CREATE TRIGGER journal_instruction_gone AFTER DELETE ON instruction BEGIN
    INSERT INTO event (at, kind, actor, text, payload)
    VALUES (unixepoch(), 'instruction.removed', 'user', OLD.text,
            json_object('instruction', OLD.id, 'target', OLD.target, 'state', OLD.state, 'source', OLD.source, 'detail', OLD.detail));
END;
-- +migrate StatementEnd

-- +migrate Down
DROP TRIGGER journal_instruction_gone;
