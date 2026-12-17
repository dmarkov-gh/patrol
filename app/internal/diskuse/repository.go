package diskuse

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"patrol/internal/store"
)

const growthSpan = 24 * 60 * 60

type (
	Repository struct{ db *sql.DB }

	// Sample is a class's newest row with its growth over the day before: nil when no sample is that old.
	Sample struct {
		Usage

		Growth *int64
	}
)

func NewRepository(db *sql.DB) *Repository { return &Repository{db: db} }

func (r *Repository) Insert(ctx context.Context, at int64, rows []Usage) error {
	return store.Tx(ctx, r.db, func(ctx context.Context, tx *sql.Tx) error {
		for _, u := range rows {
			_, err := store.Exec(ctx, tx, `INSERT OR REPLACE INTO disk_sample (at, class, bytes, files, oldest_at) VALUES (?, ?, ?, ?, ?)`,
				at, u.Class, u.Bytes, u.Files, u.OldestAt)
			if err != nil {
				return fmt.Errorf("insert disk sample: %w", err)
			}
		}

		return nil
	})
}

func (r *Repository) Prune(ctx context.Context, before int64) error {
	if _, err := store.Exec(ctx, r.db, `DELETE FROM disk_sample WHERE at < ?`, before); err != nil {
		return fmt.Errorf("prune disk samples: %w", err)
	}

	return nil
}

// Stale counts the rows Prune deletes.
func (r *Repository) Stale(ctx context.Context, before int64) (int64, error) {
	var n int64

	if err := r.db.QueryRowContext(ctx, `SELECT count(*) FROM disk_sample WHERE at < ?`, before).Scan(&n); err != nil {
		return 0, fmt.Errorf("count disk samples: %w", err)
	}

	return n, nil
}

// PastSince is when class's current run of samples past budget began, zero when its newest sample is not past it.
func (r *Repository) PastSince(ctx context.Context, class string, budget int64) (time.Time, error) {
	var at int64

	err := r.db.QueryRowContext(ctx, `SELECT COALESCE(MIN(at), 0) FROM disk_sample WHERE class = ?
		AND at > COALESCE((SELECT MAX(at) FROM disk_sample WHERE class = ? AND bytes <= ?), 0)`, class, class, budget).Scan(&at)
	if err != nil {
		return time.Time{}, fmt.Errorf("read past budget since: %w", err)
	}

	if at == 0 {
		return time.Time{}, nil
	}

	return time.Unix(at, 0), nil
}

// Latest is each class's newest row by class name, with the growth since its newest row at least 24 h older.
func (r *Repository) Latest(ctx context.Context) ([]Sample, error) {
	rows, err := store.All(ctx, r.db, func(s store.Scanner) (Sample, error) {
		var (
			out  Sample
			prev sql.NullInt64
		)

		err := s.Scan(&out.Class, &out.Bytes, &out.Files, &out.OldestAt, &prev)
		if prev.Valid {
			g := out.Bytes - prev.Int64
			out.Growth = &g
		}

		return out, err
	}, `SELECT cur.class, cur.bytes, cur.files, cur.oldest_at, prev.bytes
		FROM disk_sample cur
		LEFT JOIN disk_sample prev ON prev.class = cur.class
		 AND prev.at = (SELECT MAX(at) FROM disk_sample WHERE class = cur.class AND at <= cur.at - ?)
		WHERE cur.at = (SELECT MAX(at) FROM disk_sample WHERE class = cur.class)
		ORDER BY cur.class`, growthSpan)
	if err != nil {
		return nil, fmt.Errorf("read disk samples: %w", err)
	}

	return rows, nil
}
