-- +migrate Up
ALTER TABLE call ADD COLUMN tool TEXT NOT NULL DEFAULT 'Bash';
ALTER TABLE call ADD COLUMN tool_use_id TEXT NOT NULL DEFAULT '';
ALTER TABLE call ADD COLUMN status TEXT NOT NULL DEFAULT '';
ALTER TABLE call ADD COLUMN exit_code INTEGER;
ALTER TABLE call ADD COLUMN run_ms INTEGER;
ALTER TABLE call ADD COLUMN output_bytes INTEGER;
CREATE INDEX call_tool_use ON call (tool_use_id) WHERE tool_use_id <> '';

-- +migrate Down
