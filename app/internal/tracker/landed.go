package tracker

import (
	"context"
	"errors"
	"fmt"
)

// Landed is a landed issue with the done_when lines of its latest groom.
type Landed struct {
	ID         int64
	Title, SHA string
	DoneWhen   []string
}

const uncheckedLanded = `kind = ? AND state = ? AND sha != '' AND done_checked = 0`

// UncheckedLanded is the oldest limit landed issues whose done_when lines nobody checked, and how many there are in all.
func (s *Store) UncheckedLanded(ctx context.Context, limit int) (list []Landed, total int, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT count(*) FROM item WHERE `+uncheckedLanded, KindIssue, StateDone).Scan(&total)
	if err != nil {
		return nil, 0, fmt.Errorf("unchecked landed: %w", err)
	}

	if list, err = s.oldestUnchecked(ctx, limit); err != nil {
		return nil, 0, err
	}

	for i := range list {
		var g Groom
		if gerr := s.LatestInto(ctx, list[i].ID, DocGroom, &g); gerr != nil && !errors.Is(gerr, ErrNoDoc) {
			return nil, 0, gerr
		}

		list[i].DoneWhen = g.DoneWhen
	}

	return list, total, nil
}

func (s *Store) oldestUnchecked(ctx context.Context, limit int) ([]Landed, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, title, sha FROM item WHERE `+uncheckedLanded+` ORDER BY closed, id LIMIT ?`,
		KindIssue, StateDone, limit)
	if err != nil {
		return nil, fmt.Errorf("unchecked landed: %w", err)
	}

	defer func() { _ = rows.Close() }()

	var list []Landed

	for rows.Next() {
		var l Landed
		if err = rows.Scan(&l.ID, &l.Title, &l.SHA); err != nil {
			return nil, fmt.Errorf("unchecked landed: %w", err)
		}

		list = append(list, l)
	}

	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("unchecked landed: %w", err)
	}

	return list, nil
}

// MarkLandedChecked records that the done_when lines of the unchecked landed issue id were checked.
func (s *Store) MarkLandedChecked(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `UPDATE item SET done_checked = ? WHERE id = ? AND `+uncheckedLanded,
		s.now().Unix(), id, KindIssue, StateDone)
	if err != nil {
		return fmt.Errorf("mark #%d checked: %w", id, err)
	}

	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("mark #%d checked: %w", id, err)
	}

	if n == 0 {
		return fmt.Errorf("%w: #%d is no landed issue waiting for a done-when check", ErrState, id)
	}

	return nil
}
