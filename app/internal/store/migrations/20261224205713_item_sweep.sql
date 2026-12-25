-- +migrate Up
CREATE TABLE item_sweep (
  item INTEGER PRIMARY KEY REFERENCES item(id) ON DELETE CASCADE,
  tree TEXT NOT NULL,
  base TEXT NOT NULL,
  script_key TEXT NOT NULL,
  report TEXT NOT NULL,
  file TEXT NOT NULL,
  empty INTEGER NOT NULL CHECK (empty IN (0, 1))
) STRICT;

-- +migrate StatementBegin
CREATE TRIGGER item_sweep_closed AFTER UPDATE OF closed ON item WHEN NEW.closed > 0
BEGIN
  DELETE FROM item_sweep WHERE item = NEW.id;
END;
-- +migrate StatementEnd

-- +migrate Down
DROP TRIGGER item_sweep_closed;
DROP TABLE item_sweep;
