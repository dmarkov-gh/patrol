-- +migrate Up
CREATE TABLE prompt_audit (
    model TEXT    PRIMARY KEY,
    asked INTEGER NOT NULL
) STRICT;

INSERT INTO prompt_audit (model, asked) VALUES ('claude-opus-5-6', unixepoch()), ('claude-sonnet-5-6', unixepoch());

-- +migrate Down
DROP TABLE prompt_audit;
