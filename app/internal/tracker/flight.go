package tracker

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// HoldFlight records that process pid runs a lane flight of kind on the issue outside the tick.
func (s *Store) HoldFlight(ctx context.Context, id int64, kind string, pid int) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT OR REPLACE INTO item_flight (item, kind, pid, started) SELECT id, ?, ?, ? FROM item WHERE id = ?`,
		kind, pid, time.Now().Unix(), id)
	if err != nil {
		return fmt.Errorf("flight of #%d: %w", id, err)
	}

	return nil
}

// DropFlight ends the issue's recorded lane flight.
func (s *Store) DropFlight(ctx context.Context, id int64) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM item_flight WHERE item = ?`, id); err != nil {
		return fmt.Errorf("flight of #%d: %w", id, err)
	}

	return nil
}

// FlightOf is the kind and process of the issue's recorded lane flight; ok false for none.
func (s *Store) FlightOf(ctx context.Context, id int64) (kind string, pid int, ok bool, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT kind, pid FROM item_flight WHERE item = ?`, id).Scan(&kind, &pid)
	if errors.Is(err, sql.ErrNoRows) {
		return "", 0, false, nil
	}

	if err != nil {
		return "", 0, false, fmt.Errorf("flight of #%d: %w", id, err)
	}

	return kind, pid, true, nil
}
