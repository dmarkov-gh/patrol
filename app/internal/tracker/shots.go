package tracker

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"patrol/internal/bus"
)

func shotsDir(work string, id int64) string { return filepath.Join(ItemDir(work, id), "shots") }

// ShotDirs lists the ids of the issues settled before cutoff whose shots dir PruneShots removes.
func (s *Store) ShotDirs(ctx context.Context, work string, cutoff int64) ([]int64, error) {
	old, err := s.items(ctx, `WHERE kind = ? AND state IN ('done', 'wontfix', 'merged') AND closed < ?
		AND `+unheld+` AND `+notDep+` AND id NOT IN (`+bus.AskingItems()+`)
		AND (merged_into IS NULL OR merged_into NOT IN (SELECT id FROM item WHERE state NOT IN ('done', 'wontfix', 'merged')))`,
		KindIssue, cutoff)
	if err != nil {
		return nil, fmt.Errorf("shot dirs: %w", err)
	}

	var ids []int64

	for k := range old {
		if _, serr := os.Stat(shotsDir(work, old[k].ID)); serr == nil {
			ids = append(ids, old[k].ID)
		}
	}

	return ids, nil
}

// PruneShots deletes the shots dirs ShotDirs lists with their artifact rows; it returns their ids.
func (s *Store) PruneShots(ctx context.Context, work string, cutoff int64) ([]int64, error) {
	ids, err := s.ShotDirs(ctx, work, cutoff)
	if err != nil || len(ids) == 0 {
		return nil, err
	}

	err = s.change(ctx, func(t *txn) error {
		for _, id := range ids {
			if terr := t.touch(ctx, id); terr != nil {
				return terr
			}

			_, derr := t.ExecContext(ctx, `DELETE FROM item_artifact WHERE item = ? AND instr(path, ?) = 1`,
				id, shotsDir(work, id)+string(filepath.Separator))
			if derr != nil {
				return fmt.Errorf("prune shots of #%d: %w", id, derr)
			}
		}

		return nil
	})
	if err != nil {
		return nil, err
	}

	var errs []error

	for _, id := range ids {
		errs = append(errs, os.RemoveAll(shotsDir(work, id)))
	}

	return ids, errors.Join(errs...)
}
