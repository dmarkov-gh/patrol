package tracker

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"patrol/internal/store"
)

// OweSleep adds seconds the Mac slept, by step, to those not yet on their step.
func (s *Store) OweSleep(ctx context.Context, seconds map[int64]int64) error {
	const q = `INSERT INTO step_sleep (step, seconds) VALUES (?, ?)
		ON CONFLICT (step) DO UPDATE SET seconds = seconds + excluded.seconds`

	return store.Tx(ctx, s.db, func(ctx context.Context, tx *sql.Tx) error {
		for step, secs := range seconds {
			if _, err := tx.ExecContext(ctx, q, step, secs); err != nil {
				return fmt.Errorf("owe sleep of step %d: %w", step, err)
			}
		}

		return nil
	})
}

// CreditOwedSleep moves the owed sleep onto the steps still open and drops the rest.
func (s *Store) CreditOwedSleep(ctx context.Context) error {
	var owed bool

	if err := s.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM step_sleep)`).Scan(&owed); err != nil {
		return fmt.Errorf("owed sleep: %w", err)
	}

	if !owed {
		return nil
	}

	return store.Tx(ctx, s.db, func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE item_step SET slept = slept + (SELECT seconds FROM step_sleep WHERE step = item_step.id)
			WHERE ended = 0 AND id IN (SELECT step FROM step_sleep)`)
		if err != nil {
			return fmt.Errorf("credit sleep: %w", err)
		}

		if _, err = tx.ExecContext(ctx, `DELETE FROM step_sleep`); err != nil {
			return fmt.Errorf("credit sleep: %w", err)
		}

		return nil
	})
}

// SleptSeconds is the seconds the Mac slept while an open step ran, those not yet on the step included.
func (s *Store) SleptSeconds(ctx context.Context, stepID int64) (int64, error) {
	var secs int64

	err := s.db.QueryRowContext(ctx, `SELECT slept + coalesce((SELECT seconds FROM step_sleep WHERE step = item_step.id), 0)
		FROM item_step WHERE id = ? AND ended = 0`, stepID).Scan(&secs)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, fmt.Errorf("%w %d (or ended)", ErrNoStep, stepID)
	}

	if err != nil {
		return 0, fmt.Errorf("step %d slept: %w", stepID, err)
	}

	return secs, nil
}
