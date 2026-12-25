-- +migrate Up
ALTER TABLE jira_issue ADD COLUMN foreign_owner INTEGER NOT NULL DEFAULT 0 CHECK (foreign_owner IN (0, 1));

-- +migrate Down
ALTER TABLE jira_issue DROP COLUMN foreign_owner;
