-- +migrate Up
CREATE INDEX call_page ON call (at, session, kind, target, status, verdict);
DROP INDEX call_at;

-- +migrate Down
CREATE INDEX call_at ON call (at);
DROP INDEX call_page;
