-- +migrate Up
CREATE INDEX delivery_item ON delivery (item, id);

-- +migrate Down
DROP INDEX delivery_item;
