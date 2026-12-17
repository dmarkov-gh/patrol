-- +migrate Up
UPDATE instruction SET target = CASE
    WHEN ' ' || target || ' ' GLOB '* agent:editor *' THEN 'tasks.texts'
    WHEN source = 'area:inspector' AND EXISTS (SELECT 1 FROM instruction_repo r WHERE r.instruction_id = instruction.id)
        THEN 'reviews.review'
    WHEN EXISTS (SELECT 1 FROM instruction_repo r WHERE r.instruction_id = instruction.id AND r.repo <> 'patrol')
        THEN 'tasks.request'
    ELSE ''
END;

INSERT INTO event (at, kind, actor, text, payload)
SELECT unixepoch(), 'instruction.changed', 'patrol', 'it has no target',
       json_object('instruction', id, 'from', state, 'to', 'off', 'repo', '', 'reason', 'it has no target')
FROM instruction WHERE target = '' AND state <> 'off' ORDER BY id;

UPDATE delivery SET conversation = 'answered', answered_at = unixepoch()
WHERE kind = 'instruction' AND conversation = 'open'
    AND ref IN (SELECT 'instruction:' || id FROM instruction WHERE target = '' AND state <> 'off');

UPDATE instruction SET state = 'off', rejected = 'it has no target', reason = '', asker = '', repo = '', updated_at = unixepoch()
WHERE target = '' AND state <> 'off';

-- +migrate Down
