package tracker

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
)

// Early is an MR or rollout event kept for the step of its item that is not open yet.
type Early struct {
	Item int64
	Step string
	End  End
	At   int64
}

// KeepEarly keeps the event for the item's step, replacing the one kept before; a kept threads stays over an approved.
func (s *Store) KeepEarly(ctx context.Context, item int64, step string, e *End) error {
	raw, err := json.Marshal(e.Output)
	if err != nil {
		return fmt.Errorf("early %s of %d: %w", step, item, err)
	}

	return s.change(ctx, func(t *txn) error {
		_, err := t.ExecContext(ctx, `INSERT INTO item_early (item, step, result, output, at) VALUES (?, ?, ?, ?, ?)
			ON CONFLICT (item, step) DO UPDATE SET result = excluded.result, output = excluded.output, at = excluded.at
			WHERE NOT (item_early.result = ? AND excluded.result = ?)`, item, step, e.Result, string(raw), t.at,
			ResThreads, ResApproved)
		if err != nil {
			return fmt.Errorf("keep early %s of %d: %w", step, item, err)
		}

		return nil
	})
}

// TakeEarly removes and returns the event kept for the item's step; false when none is.
func (s *Store) TakeEarly(ctx context.Context, item int64, step string) (End, bool, error) {
	var (
		e  End
		ok bool
	)

	err := s.change(ctx, func(t *txn) error {
		var raw string

		err := t.QueryRowContext(ctx, `SELECT result, output FROM item_early WHERE item = ? AND step = ?`, item, step).
			Scan(&e.Result, &raw)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}

		if err != nil {
			return fmt.Errorf("early %s of %d: %w", step, item, err)
		}

		if err = json.Unmarshal([]byte(raw), &e.Output); err != nil {
			return fmt.Errorf("early %s of %d: %w", step, item, err)
		}

		if _, err = t.ExecContext(ctx, `DELETE FROM item_early WHERE item = ? AND step = ?`, item, step); err != nil {
			return fmt.Errorf("take early %s of %d: %w", step, item, err)
		}

		ok = true

		return nil
	})

	return e, ok, err
}

// DropEarly forgets every event kept for the item.
func (s *Store) DropEarly(ctx context.Context, item int64) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM item_early WHERE item = ?`, item); err != nil {
		return fmt.Errorf("drop early of %d: %w", item, err)
	}

	return nil
}

// DropVerdicts forgets the item's kept CI and team review results but threads.
func (s *Store) DropVerdicts(ctx context.Context, item int64) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM item_early WHERE item = ? AND step IN (?, ?) AND result <> ?`,
		item, StepCI, StepTeamReview, ResThreads); err != nil {
		return fmt.Errorf("drop early verdicts of %d: %w", item, err)
	}

	return nil
}

// KeptEvents is every kept event, oldest first.
func (s *Store) KeptEvents(ctx context.Context) ([]Early, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT item, step, result, output, at FROM item_early ORDER BY at, item`)
	if err != nil {
		return nil, fmt.Errorf("early events: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var out []Early

	for rows.Next() {
		var (
			x   Early
			raw string
		)

		if err = rows.Scan(&x.Item, &x.Step, &x.End.Result, &raw, &x.At); err != nil {
			return nil, fmt.Errorf("early events: %w", err)
		}

		if err = json.Unmarshal([]byte(raw), &x.End.Output); err != nil {
			return nil, fmt.Errorf("early %s of %d: %w", x.Step, x.Item, err)
		}

		out = append(out, x)
	}

	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("early events: %w", err)
	}

	return out, nil
}
