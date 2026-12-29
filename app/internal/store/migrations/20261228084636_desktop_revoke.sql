-- +migrate Up
-- Their tokens lived in cookies, which a browser sends to every port of the host.
UPDATE remote_devices SET revoked = unixepoch() WHERE kind = 'desktop' AND revoked = 0;

-- +migrate Down
-- A revoked token stays revoked.
SELECT 1;
