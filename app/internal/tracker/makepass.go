package tracker

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// MakePass is a passed `patrol make` of a code step, on the tree it ran on.
type MakePass struct {
	Step      int64
	Round     int
	Tree, Log string
}

// KeepMakePass records that target passed in the step on tree, with its log.
func (s *Store) KeepMakePass(ctx context.Context, step int64, target, tree, log string) error {
	return s.change(ctx, func(t *txn) error {
		_, err := t.ExecContext(ctx, `INSERT INTO make_pass (step, target, tree, log) VALUES (?, ?, ?, ?)
			ON CONFLICT (step, target) DO UPDATE SET tree = excluded.tree, log = excluded.log`, step, target, tree, log)
		if err != nil {
			return fmt.Errorf("keep the pass of make %s: %w", target, err)
		}

		return nil
	})
}

// DropMakePass forgets the step's pass of target.
func (s *Store) DropMakePass(ctx context.Context, step int64, target string) error {
	return s.change(ctx, func(t *txn) error {
		_, err := t.ExecContext(ctx, `DELETE FROM make_pass WHERE step = ? AND target = ?`, step, target)
		if err != nil {
			return fmt.Errorf("drop the pass of make %s: %w", target, err)
		}

		return nil
	})
}

// MakePass is the pass of target by the item's newest code step, only when that step ended done and nobody reran the
// checks since.
func (s *Store) MakePass(ctx context.Context, item int64, target string) (MakePass, bool, error) {
	var p MakePass

	err := s.db.QueryRowContext(ctx, `SELECT s.id, s.round, p.tree, p.log FROM make_pass p JOIN item_step s ON s.id = p.step
		WHERE p.target = ? AND s.result = ? AND s.id = (SELECT max(id) FROM item_step WHERE item = ? AND step = ?)
		AND NOT EXISTS (SELECT 1 FROM event e WHERE e.item = s.item AND e.kind = ? AND e.payload ->> 'step' = ?
			AND e.payload ->> 'after' >= s.id)`,
		target, ResDone, item, StepCode, EventRetried, StepChecks).Scan(&p.Step, &p.Round, &p.Tree, &p.Log)
	if errors.Is(err, sql.ErrNoRows) {
		return MakePass{}, false, nil
	}

	if err != nil {
		return MakePass{}, false, fmt.Errorf("pass of make %s for #%d: %w", target, item, err)
	}

	return p, true, nil
}
