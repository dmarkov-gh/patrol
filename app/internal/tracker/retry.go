package tracker

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"

	"patrol/internal/store"
)

// MarkAPIRetried records that the step was rerun once after an API error.
func (s *Store) MarkAPIRetried(ctx context.Context, step int64) error {
	const q = `INSERT INTO step_retry (step, api) VALUES (?, 1) ON CONFLICT (step) DO UPDATE SET api = 1`

	if _, err := s.db.ExecContext(ctx, q, step); err != nil {
		return fmt.Errorf("mark step %d rerun after an API error: %w", step, err)
	}

	return nil
}

// APIRetried says the step was rerun once after an API error.
func (s *Store) APIRetried(ctx context.Context, step int64) (bool, error) {
	var set bool

	err := s.db.QueryRowContext(ctx, `SELECT api FROM step_retry WHERE step = ?`, step).Scan(&set)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}

	if err != nil {
		return false, fmt.Errorf("step %d retry mark: %w", step, err)
	}

	return set, nil
}

// MarkCut records that the step ended while its kind was not live, to rerun once it is; it writes only when unmarked.
func (s *Store) MarkCut(ctx context.Context, step int64) error {
	var set bool

	err := s.db.QueryRowContext(ctx, `SELECT cut FROM step_retry WHERE step = ?`, step).Scan(&set)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("step %d cut mark: %w", step, err)
	}

	if set {
		return nil
	}

	const q = `INSERT INTO step_retry (step, cut) VALUES (?, 1) ON CONFLICT (step) DO UPDATE SET cut = 1`

	if _, err := s.db.ExecContext(ctx, q, step); err != nil {
		return fmt.Errorf("mark step %d cut: %w", step, err)
	}

	return nil
}

// TakeCut reads and clears the step's cut mark; true when it was set.
func (s *Store) TakeCut(ctx context.Context, step int64) (bool, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE step_retry SET cut = 0 WHERE step = ? AND cut = 1`, step)
	if err != nil {
		return false, fmt.Errorf("take cut mark of step %d: %w", step, err)
	}

	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("take cut mark of step %d: %w", step, err)
	}

	return n > 0, nil
}

// SetBlind records whether the step's last look at the page found no cmux; it writes only when the mark changes.
func (s *Store) SetBlind(ctx context.Context, step int64, blind bool) error {
	set, err := s.Blind(ctx, step)
	if err != nil || set == blind {
		return err
	}

	const q = `INSERT INTO step_retry (step, blind) VALUES (?, ?) ON CONFLICT (step) DO UPDATE SET blind = excluded.blind`

	if _, err = s.db.ExecContext(ctx, q, step, blind); err != nil {
		return fmt.Errorf("mark step %d blind %t: %w", step, blind, err)
	}

	return nil
}

// Blind says the step's last look at the page found no cmux.
func (s *Store) Blind(ctx context.Context, step int64) (bool, error) {
	var set bool

	err := s.db.QueryRowContext(ctx, `SELECT blind FROM step_retry WHERE step = ?`, step).Scan(&set)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}

	if err != nil {
		return false, fmt.Errorf("step %d blind mark: %w", step, err)
	}

	return set, nil
}

// CutStep is a step left open while the checks are stopped, with the lost end a resume gives it.
type CutStep struct {
	Item, Step int64
	Name       string
	Minutes    int
}

// AddCutStep stores a step StopChecks cut.
func (s *Store) AddCutStep(ctx context.Context, c CutStep) error {
	const q = `INSERT OR REPLACE INTO step_cut (step, item, name, minutes) VALUES (?, ?, ?, ?)`

	if _, err := s.db.ExecContext(ctx, q, c.Step, c.Item, c.Name, c.Minutes); err != nil {
		return fmt.Errorf("cut step %d: %w", c.Step, err)
	}

	return nil
}

// TakeCutSteps returns the stored cut steps and deletes them.
func (s *Store) TakeCutSteps(ctx context.Context) ([]CutStep, error) {
	rows, err := s.db.QueryContext(ctx, `DELETE FROM step_cut RETURNING step, item, name, minutes`)
	if err != nil {
		return nil, fmt.Errorf("take cut steps: %w", err)
	}

	defer rows.Close()

	var out []CutStep

	for rows.Next() {
		var c CutStep
		if err = rows.Scan(&c.Step, &c.Item, &c.Name, &c.Minutes); err != nil {
			return nil, fmt.Errorf("take cut steps: %w", err)
		}

		out = append(out, c)
	}

	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("take cut steps: %w", err)
	}

	slices.SortFunc(out, func(a, b CutStep) int { return cmp.Compare(a.Step, b.Step) })

	return out, nil
}

// Failure is a rerun or land whose rebase conflicted, with the state it met.
type Failure struct {
	Kind, Main, Tree, RetryStep string
	RetryAfter, RetrySeq        int64
}

// SetFailure stores the item's failure, replacing the old one.
func (s *Store) SetFailure(ctx context.Context, item int64, f *Failure) error {
	const q = `INSERT OR REPLACE INTO item_failure (item, kind, main_head, tree, retry_step, retry_after, retry_seq)
VALUES (?, ?, ?, ?, ?, ?, ?)`

	if _, err := s.db.ExecContext(ctx, q, item, f.Kind, f.Main, f.Tree, f.RetryStep, f.RetryAfter, f.RetrySeq); err != nil {
		return fmt.Errorf("failure of #%d: %w", item, err)
	}

	return nil
}

// Failure is the item's stored failure; false for none.
func (s *Store) Failure(ctx context.Context, item int64) (Failure, bool, error) {
	var f Failure

	const q = `SELECT kind, main_head, tree, retry_step, retry_after, retry_seq FROM item_failure WHERE item = ?`

	err := s.db.QueryRowContext(ctx, q, item).Scan(&f.Kind, &f.Main, &f.Tree, &f.RetryStep, &f.RetryAfter, &f.RetrySeq)
	if errors.Is(err, sql.ErrNoRows) {
		return Failure{}, false, nil
	}

	if err != nil {
		return Failure{}, false, fmt.Errorf("failure of #%d: %w", item, err)
	}

	return f, true, nil
}

// ClearFailure drops the item's stored failure; it writes only when one exists.
func (s *Store) ClearFailure(ctx context.Context, item int64) error {
	_, had, err := s.Failure(ctx, item)
	if err != nil {
		return err
	}

	if !had {
		return nil
	}

	if _, err := s.db.ExecContext(ctx, `DELETE FROM item_failure WHERE item = ?`, item); err != nil {
		return fmt.Errorf("clear failure of #%d: %w", item, err)
	}

	return nil
}

// SetFailedRun stores the newest failed checks command of item (0: main), replacing the old one.
func (s *Store) SetFailedRun(ctx context.Context, item int64, run string) error {
	if _, err := s.db.ExecContext(ctx, `INSERT OR REPLACE INTO item_failed_run (item, run) VALUES (?, ?)`, item, run); err != nil {
		return fmt.Errorf("failed run of #%d: %w", item, err)
	}

	return nil
}

// TakeFailedRun returns the stored failed run of item (0: main) and deletes it.
func (s *Store) TakeFailedRun(ctx context.Context, item int64) (run string, had bool, err error) {
	err = s.db.QueryRowContext(ctx, `DELETE FROM item_failed_run WHERE item = ? RETURNING run`, item).Scan(&run)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}

	if err != nil {
		return "", false, fmt.Errorf("take failed run of #%d: %w", item, err)
	}

	return run, true, nil
}

// SetMainFiled stores the main-red issue the last main run filed, replacing the old one.
func (s *Store) SetMainFiled(ctx context.Context, item int64) error {
	return store.Tx(ctx, s.db, func(ctx context.Context, tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM main_filed`); err != nil {
			return fmt.Errorf("main filed: %w", err)
		}

		if _, err := tx.ExecContext(ctx, `INSERT INTO main_filed (item) VALUES (?)`, item); err != nil {
			return fmt.Errorf("main filed #%d: %w", item, err)
		}

		return nil
	})
}

// TakeMainFiled returns the stored main-red issue and deletes it; 0 for none.
func (s *Store) TakeMainFiled(ctx context.Context) (int64, error) {
	var id int64

	err := s.db.QueryRowContext(ctx, `DELETE FROM main_filed RETURNING item`).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}

	if err != nil {
		return 0, fmt.Errorf("take main filed: %w", err)
	}

	return id, nil
}
