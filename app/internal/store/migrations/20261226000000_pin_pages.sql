-- +migrate Up
DELETE FROM pin WHERE page IN ('issues', 'tasks', 'reviews', 'task');

-- +migrate Down
