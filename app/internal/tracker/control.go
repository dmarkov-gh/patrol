package tracker

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
)

// EventControl journals the run and the level of an item.
const EventControl = "item.control"

// ErrUserLevel refuses an agent's change of a level the user set.
var ErrUserLevel = errors.New("the user set this level")

// SetLevel sets the open item's queue level, "" the default, as actor's, why its reason; only the user changes the user's.
func (s *Store) SetLevel(ctx context.Context, id int64, actor, level, why string) error {
	if actor == "" {
		return invalid("author %q", actor)
	}

	return s.control(ctx, id, func(t *txn, by string) error {
		if by == AuthorUser && actor != AuthorUser {
			return fmt.Errorf("%w: #%d", ErrUserLevel, id)
		}

		if _, err := t.ExecContext(ctx, `UPDATE item SET level = ?, level_by = ?, updated = ? WHERE id = ?`,
			level, actor, t.at, id); err != nil {
			return fmt.Errorf("item %d: %w", id, err)
		}

		return t.log(ctx, EventControl, actor, id, 0, map[string]any{"level": level, "why": why})
	})
}

func (s *Store) setControl(ctx context.Context, id int64, actor, set string, value any, payload map[string]any) error {
	if !slices.Contains(authors(), actor) {
		return invalid("author %q", actor)
	}

	return s.control(ctx, id, func(t *txn, _ string) error {
		if _, err := t.ExecContext(ctx, `UPDATE item SET `+set+`, updated = ? WHERE id = ?`, value, t.at, id); err != nil {
			return fmt.Errorf("item %d: %w", id, err)
		}

		return t.log(ctx, EventControl, actor, id, 0, payload)
	})
}

// control runs do on the open item in one transaction with its level's author.
func (s *Store) control(ctx context.Context, id int64, do func(t *txn, levelBy string) error) error {
	return s.change(ctx, func(t *txn) error {
		var (
			state State
			by    string
		)

		err := t.QueryRowContext(ctx, `SELECT state, level_by FROM item WHERE id = ?`, id).Scan(&state, &by)
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("%w %d", ErrNoItem, id)
		}

		if err != nil {
			return fmt.Errorf("item %d: %w", id, err)
		}

		if settled(state) {
			return fmt.Errorf("%w: #%d is %s", ErrState, id, state)
		}

		return do(t, by)
	})
}
