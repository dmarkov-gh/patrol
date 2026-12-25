-- +migrate Up
-- An asking issue keeps its approval: an open Go ask is the user's. So does one a step added itself.
UPDATE item SET updated = unixepoch(), approvals = (
    SELECT json_group_array(json(a.value)) FROM json_each(item.approvals) a
    WHERE NOT (a.value ->> 'bind' = 'after:groom' AND a.value ->> 'by' = 'user'))
WHERE origin = 'area:renovator' AND state NOT IN ('done', 'wontfix', 'merged', 'asking')
    AND EXISTS (SELECT 1 FROM json_each(item.approvals) a
        WHERE a.value ->> 'bind' = 'after:groom' AND a.value ->> 'by' = 'user')
    AND NOT EXISTS (SELECT 1 FROM item_step s, json_each(s.output, '$.approve') a
        WHERE s.item = item.id AND a.value = 'after:groom:user')
    AND NOT EXISTS (SELECT 1 FROM item_step s, json_each(s.output, '$.others') o, json_each(o.value, '$.approve') a
        WHERE o.value ->> 'issue' = item.id AND a.value = 'after:groom:user');

-- +migrate Down
