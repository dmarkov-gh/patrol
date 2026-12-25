-- +migrate Up
CREATE TABLE remote_push_key (
    id          INTEGER PRIMARY KEY CHECK (id = 1),
    private_key BLOB NOT NULL -- the P-256 scalar of patrol's VAPID key
) STRICT;

CREATE TABLE remote_push (
    device_id INTEGER PRIMARY KEY REFERENCES remote_devices(id),
    endpoint  TEXT NOT NULL,
    p256dh    BLOB NOT NULL,
    auth      BLOB NOT NULL
) STRICT;

-- +migrate StatementBegin
CREATE TRIGGER remote_push_revoked AFTER UPDATE OF revoked ON remote_devices
WHEN NEW.revoked <> 0
BEGIN
    DELETE FROM remote_push WHERE device_id = NEW.id;
END;
-- +migrate StatementEnd

-- +migrate Down
DROP TRIGGER remote_push_revoked;
DROP TABLE remote_push;
DROP TABLE remote_push_key;
