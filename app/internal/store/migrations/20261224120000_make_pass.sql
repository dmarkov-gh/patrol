-- +migrate Up
CREATE TABLE make_pass (
    step   INTEGER NOT NULL REFERENCES item_step(id) ON DELETE CASCADE,
    target TEXT NOT NULL,
    tree   TEXT NOT NULL,
    log    TEXT NOT NULL,
    PRIMARY KEY (step, target)
) STRICT;

-- +migrate Down
DROP TABLE make_pass;
