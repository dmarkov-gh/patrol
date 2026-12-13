package tracker

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"patrol/internal/store"
)

// The phases of a direct land's stored intent: main moved to SHA, or local/ committed as Local after it.
const (
	LandPhaseMain  = "main"
	LandPhaseLocal = "local"
)

// LandIntent is the last irreversible step of an issue's direct land not yet recorded: SHA is the full main commit,
// "" for a local-only land, and Local the short live local/ commit.
type LandIntent struct {
	Item              int64
	Phase, SHA, Local string
}

// SetLandIntent stores the issue's land intent, replacing an earlier one; it touches no item.
func (s *Store) SetLandIntent(ctx context.Context, li LandIntent) error {
	return store.Tx(ctx, s.db, func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO land_intent (item, phase, sha, local) VALUES (?, ?, ?, ?)
			ON CONFLICT (item) DO UPDATE SET phase = excluded.phase, sha = excluded.sha, local = excluded.local`,
			li.Item, li.Phase, li.SHA, li.Local)
		if err != nil {
			return fmt.Errorf("land intent: %w", err)
		}

		return nil
	})
}

// LandIntent is the issue's stored land intent; ok is false for none.
func (s *Store) LandIntent(ctx context.Context, id int64) (li LandIntent, ok bool, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT item, phase, sha, local FROM land_intent WHERE item = ?`, id).
		Scan(&li.Item, &li.Phase, &li.SHA, &li.Local)

	switch {
	case errors.Is(err, sql.ErrNoRows):
		return LandIntent{}, false, nil
	case err != nil:
		return LandIntent{}, false, fmt.Errorf("land intent: %w", err)
	}

	return li, true, nil
}

// LandIntents are every stored land intent, sorted by item.
func (s *Store) LandIntents(ctx context.Context) ([]LandIntent, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT item, phase, sha, local FROM land_intent ORDER BY item`)
	if err != nil {
		return nil, fmt.Errorf("land intent: %w", err)
	}

	defer func() { _ = rows.Close() }()

	var out []LandIntent

	for rows.Next() {
		var li LandIntent
		if err = rows.Scan(&li.Item, &li.Phase, &li.SHA, &li.Local); err != nil {
			return nil, fmt.Errorf("land intent: %w", err)
		}

		out = append(out, li)
	}

	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("land intent: %w", err)
	}

	return out, nil
}

// ClearLandIntent drops the issue's land intent; it touches no item.
func (s *Store) ClearLandIntent(ctx context.Context, id int64) error {
	return store.Tx(ctx, s.db, func(ctx context.Context, tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM land_intent WHERE item = ?`, id); err != nil {
			return fmt.Errorf("land intent: %w", err)
		}

		return nil
	})
}
