-- +migrate Up
UPDATE delivery SET transport = 'failed', reason = 'unanswered', failed_at = unixepoch(),
    last_error = 'run ' || taken_by_run || ' ended without answering'
WHERE channel = 'run' AND transport = 'delivered'
    AND taken_by_run IN (SELECT id FROM area_run WHERE ended > 0)
    AND NOT (expects = 'none' OR expects = 'ack' AND reply_to > 0);

-- +migrate Down
