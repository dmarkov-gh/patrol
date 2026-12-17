package instruction

import (
	"context"
	"database/sql"
	"fmt"

	"patrol/internal/store"
)

const patrolActor = "patrol"

// closing is a held instruction a merge marks done in one repo, with the state and open ask it had.
type closing struct {
	id      int64
	target  string
	state   string
	askRepo string
	marks   []Mark // as they were before the merge
	off     bool
}

// Merged marks done, with mr, the repo instructions task took in repo, without the user's approval. The last repo turns
// an instruction off, which settles an ask; an ask that names this repo, with others left, falls back to on.
func (w *Instructions) Merged(ctx context.Context, task, repo, mr string) error {
	var off []closing

	err := store.Tx(ctx, w.db, func(ctx context.Context, tx *sql.Tx) error {
		held, err := closingBy(ctx, tx, task, repo)
		if err != nil {
			return err
		}

		at := w.now().Unix()

		for i := range held {
			c := &held[i]

			if serr := settle(ctx, tx, at, c, task, repo, mr); serr != nil {
				return serr
			}

			if c.off {
				off = append(off, *c)
			}
		}

		return closeEmptyOffers(ctx, tx, at)
	})
	if err != nil {
		return fmt.Errorf("mark instructions of %s in %s: %w", task, repo, err)
	}

	for _, c := range off {
		w.tell(ctx, w.audience(ctx, &Instruction{Target: c.target, State: c.state, Marks: c.marks}), removed(c.id))
	}

	return nil
}

// settle marks c's repo done by a merge at time at.
func settle(ctx context.Context, tx *sql.Tx, at int64, c *closing, task, repo, mr string) error {
	var err error
	if c.marks, err = marksOf(ctx, tx, c.id); err != nil {
		return err
	}

	_, err = tx.ExecContext(ctx, `UPDATE instruction_repo SET done_at = ?, mr_url = ? `+
		`WHERE instruction_id = ? AND task_key = ? AND repo = ? AND done_at = 0`, at, mr, c.id, task, repo)
	if err != nil {
		return fmt.Errorf("mark instruction repo done: %w", err)
	}

	var left int

	err = tx.QueryRowContext(ctx, `SELECT count(*) FROM instruction_repo WHERE instruction_id = ? AND done_at = 0`, c.id).Scan(&left)
	if err != nil {
		return fmt.Errorf("count open repos: %w", err)
	}

	to := c.state

	switch {
	case left == 0:
		to = StateOff
	case c.state == StateOffAsked && c.askRepo == repo:
		to = StateOn
	}

	c.off = to == StateOff

	if to == c.state {
		return recordChange(ctx, tx, at, c.id, c.state, to, patrolActor, repo, "")
	}

	x := Instruction{ID: c.id, State: c.state}

	return changeState(ctx, tx, at, &x, to, patrolActor, repo, "", `, reason = '', asker = '', repo = ''`)
}

// closingBy lists the held instructions, on or asked off, with a repo of task's open in repo.
func closingBy(ctx context.Context, tx *sql.Tx, task, repo string) ([]closing, error) {
	rows, err := tx.QueryContext(ctx, `SELECT id, target, state, repo FROM instruction WHERE state IN ('on', 'off-asked')
		AND id IN (SELECT instruction_id FROM instruction_repo WHERE task_key = ? AND repo = ? AND done_at = 0)`, task, repo)
	if err != nil {
		return nil, fmt.Errorf("select closing instructions: %w", err)
	}

	defer func() { _ = rows.Close() }()

	var out []closing

	for rows.Next() {
		var c closing
		if err = rows.Scan(&c.id, &c.target, &c.state, &c.askRepo); err != nil {
			return nil, fmt.Errorf("scan closing instruction: %w", err)
		}

		out = append(out, c)
	}

	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("read closing instructions: %w", err)
	}

	return out, nil
}

func marksOf(ctx context.Context, tx *sql.Tx, id int64) ([]Mark, error) {
	rows, err := tx.QueryContext(ctx, `SELECT repo, done_at FROM instruction_repo WHERE instruction_id = ?`, id)
	if err != nil {
		return nil, fmt.Errorf("select marks: %w", err)
	}

	defer func() { _ = rows.Close() }()

	var out []Mark

	for rows.Next() {
		var m Mark
		if err = rows.Scan(&m.Repo, &m.DoneAt); err != nil {
			return nil, fmt.Errorf("scan mark: %w", err)
		}

		out = append(out, m)
	}

	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("read marks: %w", err)
	}

	return out, nil
}
