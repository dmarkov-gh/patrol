package preview

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

var ErrNoDebrief = errors.New("no debrief")

// Debrief is a purged task's journal for the steward to read.
type Debrief struct {
	Task    string `json:"task"`
	At      int64  `json:"at"`
	Journal string `json:"journal"`
	DoneAt  int64  `json:"done_at,omitempty"`
}

// Debriefs are the purged tasks the steward has not read yet.
func (s *Host) Debriefs(ctx context.Context) ([]Debrief, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT task_key, at, journal, done_at FROM debrief WHERE done_at = 0 ORDER BY at`)
	if err != nil {
		return nil, fmt.Errorf("debriefs: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var out []Debrief

	for rows.Next() {
		var d Debrief

		err = rows.Scan(&d.Task, &d.At, &d.Journal, &d.DoneAt)
		if err != nil {
			return nil, fmt.Errorf("scan debrief: %w", err)
		}

		out = append(out, d)
	}

	if rerr := rows.Err(); rerr != nil {
		return out, fmt.Errorf("read debriefs: %w", rerr)
	}

	return out, nil
}

func (s *Host) Debrief(ctx context.Context, key string) (Debrief, error) {
	var d Debrief

	err := s.db.QueryRowContext(ctx, `SELECT task_key, at, journal, done_at FROM debrief WHERE task_key = ?`, key).
		Scan(&d.Task, &d.At, &d.Journal, &d.DoneAt)
	if errors.Is(err, sql.ErrNoRows) {
		return d, fmt.Errorf("%w for %s", ErrNoDebrief, key)
	}

	if err != nil {
		return d, fmt.Errorf("debrief %s: %w", key, err)
	}

	return d, nil
}

// Debriefed records that the steward read the task and filed what it found.
func (s *Host) Debriefed(ctx context.Context, key string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE debrief SET done_at = ? WHERE task_key = ?`, s.now().Unix(), key)
	if err != nil {
		return fmt.Errorf("debriefed %s: %w", key, err)
	}

	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("%w for %s", ErrNoDebrief, key)
	}

	return nil
}
