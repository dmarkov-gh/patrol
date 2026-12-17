-- +migrate Up
ALTER TABLE jira_issue ADD COLUMN priority TEXT NOT NULL DEFAULT '';
ALTER TABLE jira_issue ADD COLUMN priority_id INTEGER NOT NULL DEFAULT 0;
ALTER TABLE jira_issue ADD COLUMN created INTEGER NOT NULL DEFAULT 0;
ALTER TABLE jira_issue ADD COLUMN updated INTEGER NOT NULL DEFAULT 0;

-- +migrate Down
ALTER TABLE jira_issue DROP COLUMN updated;
ALTER TABLE jira_issue DROP COLUMN created;
ALTER TABLE jira_issue DROP COLUMN priority_id;
ALTER TABLE jira_issue DROP COLUMN priority;
