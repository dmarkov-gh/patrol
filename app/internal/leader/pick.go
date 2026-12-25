package leader

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"patrol/internal/tasks"
)

// Picker starts the foreman's next tasks: the user's open Jira issues in a startable status with no task row.
type Picker struct {
	DB        *sql.DB
	Startable func(status string) bool
	Start     func(ctx context.Context, key string) error
}

// Pick starts issues in Jira order while the foreman's intake is on and the active unheld tasks are fewer than slots;
// it returns the keys it started and the joined failures: an issue whose Start fails is skipped, not blocking the
// queue behind it. Start must leave a task row, else the next pick takes the issue again.
func (p *Picker) Pick(ctx context.Context, slots int) ([]string, error) {
	if !(&Intake{DB: p.DB}).On(ctx, Foreman) {
		return nil, nil
	}

	var active int

	err := p.DB.QueryRowContext(ctx, `SELECT count(*) FROM task WHERE stage != 'done' AND hold = '' AND run != 'stop'`).Scan(&active)
	if err != nil {
		return nil, fmt.Errorf("active tasks: %w", err)
	}

	if active >= slots {
		return nil, nil
	}

	queue, err := p.queue(ctx)
	if err != nil {
		return nil, err
	}

	var started []string

	var failed error

	for _, key := range queue {
		if active >= slots {
			break
		}

		if err = p.Start(ctx, key); err != nil {
			failed = errors.Join(failed, fmt.Errorf("autostart %s: %w", key, err))

			continue
		}

		started = append(started, key)
		active++
	}

	return started, failed
}

// queue is the startable issues with no task row, no autostart hold and no open blocker, in Jira order.
func (p *Picker) queue(ctx context.Context) ([]string, error) {
	rows, err := p.DB.QueryContext(ctx, `SELECT key, status FROM jira_issue
		WHERE open = 1 AND is_epic = 0 AND key NOT IN (SELECT key FROM task)
			AND NOT EXISTS (SELECT 1 FROM mark WHERE name = ? || jira_issue.key)
			AND key NOT IN (SELECT key FROM jira_epic_child WHERE blocked_by NOT IN ('', '[]', 'null')) ORDER BY rank, key`,
		tasks.AutostartHoldMark)
	if err != nil {
		return nil, fmt.Errorf("autostart queue: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var out []string

	for rows.Next() {
		var key, status string
		if err = rows.Scan(&key, &status); err != nil {
			return nil, fmt.Errorf("autostart queue: %w", err)
		}

		if p.Startable(status) {
			out = append(out, key)
		}
	}

	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("autostart queue: %w", err)
	}

	return out, nil
}
