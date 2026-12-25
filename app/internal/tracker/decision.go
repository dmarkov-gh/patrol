package tracker

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// GroomHold is the open after:groom approval that keeps the groomed issue untaken, nil for none.
func (i *Item) GroomHold() *Approval {
	if a := i.Approving(BindAfterGroom); i.State == StateGroomed && a != nil && a.Open {
		return a
	}

	return nil
}

// WaitReason is the approval holding a groomed issue, else the reason of its stored decision d, the first thing that
// keeps the item from its next step; "" when none is known.
func WaitReason(i *Item, d Decided) string {
	a := i.GroomHold()

	switch {
	case a == nil:
		return d.Reason
	case a.Handed:
		return "waits for the user's approval after groom, handed over by " + a.By
	}

	return a.Wait()
}

// SetDecision stores the item's decision; decided_at moves only when the step or the reason changes. It touches no item,
// and an unchanged decision runs no write, which would take the writer lock.
func (s *Store) SetDecision(ctx context.Context, id int64, step, reason string, at int64) error {
	if d, ok, err := s.Decision(ctx, id); err != nil || ok && d.Step == step && d.Reason == reason {
		return err
	}

	_, err := s.db.ExecContext(ctx, `INSERT INTO item_decision (item, next_step, reason, decided_at) VALUES (?, ?, ?, ?)
		ON CONFLICT (item) DO UPDATE SET next_step = excluded.next_step, reason = excluded.reason, decided_at = excluded.decided_at
		WHERE next_step IS NOT excluded.next_step OR reason IS NOT excluded.reason`, id, step, reason, at)
	if err != nil {
		return fmt.Errorf("decision of #%d: %w", id, err)
	}

	return nil
}

// Decision is the item's stored decision; false when none is stored.
func (s *Store) Decision(ctx context.Context, id int64) (Decided, bool, error) {
	var d Decided

	err := s.readDB().QueryRowContext(ctx, `SELECT next_step, reason, decided_at FROM item_decision WHERE item = ?`, id).
		Scan(&d.Step, &d.Reason, &d.At)
	if errors.Is(err, sql.ErrNoRows) {
		return Decided{}, false, nil
	}

	if err != nil {
		return Decided{}, false, fmt.Errorf("decision of #%d: %w", id, err)
	}

	return d, true, nil
}

// Decisions are the stored decisions of the items ids, by id.
func (s *Store) Decisions(ctx context.Context, ids []int64) (map[int64]Decided, error) {
	out := map[int64]Decided{}
	if len(ids) == 0 {
		return out, nil
	}

	args := make([]any, len(ids))
	for k, id := range ids {
		args[k] = id
	}

	err := s.eachRow(ctx, `SELECT item, next_step, reason, decided_at FROM item_decision WHERE item IN (`+marks(len(ids))+`)`, args,
		func(scan func(...any) error) error {
			var (
				id int64
				d  Decided
			)

			if err := scan(&id, &d.Step, &d.Reason, &d.At); err != nil {
				return err
			}

			out[id] = d

			return nil
		})
	if err != nil {
		return nil, fmt.Errorf("decisions: %w", err)
	}

	return out, nil
}

// withDecisions sets each view's stored decision, read after the card caches, which never hold one.
func (s *Store) withDecisions(ctx context.Context, views []ItemView) error {
	ids := make([]int64, len(views))
	for k := range views {
		ids[k] = views[k].ID
	}

	got, err := s.Decisions(ctx, ids)
	if err != nil {
		return err
	}

	for k := range views {
		views[k].Decided = nil

		if d, ok := got[views[k].ID]; ok {
			views[k].Decided = &d
		}
	}

	return nil
}
