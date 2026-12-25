package tracker

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// StoredSweep is a finished design sweep and the lane state and script key it ran on.
type StoredSweep struct {
	Tree, Base, ScriptKey, Report, File string
	Empty                               bool
}

// SaveSweep replaces the item's stored sweep; a closed item keeps none.
func (s *Store) SaveSweep(ctx context.Context, item int64, sw *StoredSweep) error {
	return s.change(ctx, func(t *txn) error {
		_, err := t.ExecContext(ctx, `INSERT OR REPLACE INTO item_sweep (item, tree, base, script_key, report, file, empty)
			SELECT id, ?, ?, ?, ?, ?, ? FROM item WHERE id = ? AND closed = 0`,
			sw.Tree, sw.Base, sw.ScriptKey, sw.Report, sw.File, sw.Empty, item)
		if err != nil {
			return fmt.Errorf("save the sweep of #%d: %w", item, err)
		}

		return nil
	})
}

// StoredSweep is the item's stored sweep, false when none.
func (s *Store) StoredSweep(ctx context.Context, item int64) (StoredSweep, bool, error) {
	var sw StoredSweep

	err := s.db.QueryRowContext(ctx, `SELECT tree, base, script_key, report, file, empty FROM item_sweep WHERE item = ?`,
		item).Scan(&sw.Tree, &sw.Base, &sw.ScriptKey, &sw.Report, &sw.File, &sw.Empty)
	if errors.Is(err, sql.ErrNoRows) {
		return StoredSweep{}, false, nil
	}

	if err != nil {
		return StoredSweep{}, false, fmt.Errorf("stored sweep of #%d: %w", item, err)
	}

	return sw, true, nil
}

// DropSweep forgets the item's stored sweep.
func (s *Store) DropSweep(ctx context.Context, item int64) error {
	return s.change(ctx, func(t *txn) error {
		if _, err := t.ExecContext(ctx, `DELETE FROM item_sweep WHERE item = ?`, item); err != nil {
			return fmt.Errorf("drop the sweep of #%d: %w", item, err)
		}

		return nil
	})
}
