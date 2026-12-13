package dashboard

import (
	"context"
	"database/sql"
	"fmt"

	"patrol/internal/checks"
	"patrol/internal/store"
	"patrol/internal/web"
)

// CheckRunKeep is the attempts without a state change check_run keeps per check; state changes all stay.
const CheckRunKeep = 100

// SaveCheckRuns writes attempts to check_run and prunes each check it touched to its newest keep plain attempts.
func SaveCheckRuns(ctx context.Context, db *sql.DB, attempts []checks.Attempt, keep int) error {
	if len(attempts) == 0 {
		return nil
	}

	err := store.Tx(ctx, db, func(ctx context.Context, tx *sql.Tx) error {
		touched := map[string]bool{}

		for i := range attempts {
			a := &attempts[i]
			if _, err := tx.ExecContext(ctx, `INSERT INTO check_run (name, at, state, ok, output, changed)
				VALUES (?, ?, ?, ?, ?, ?)`, a.Name, a.At.Unix(), string(a.State), bit(a.OK), a.Output, bit(a.Changed)); err != nil {
				return fmt.Errorf("insert %s: %w", a.Name, err)
			}

			touched[a.Name] = true
		}

		for name := range touched {
			if _, err := tx.ExecContext(ctx, `DELETE FROM check_run WHERE name = ? AND changed = 0 AND id < (
				SELECT id FROM check_run WHERE name = ? AND changed = 0 ORDER BY id DESC LIMIT 1 OFFSET ?)`,
				name, name, keep-1); err != nil {
				return fmt.Errorf("prune %s: %w", name, err)
			}
		}

		return nil
	})
	if err != nil {
		return fmt.Errorf("save check runs: %w", err)
	}

	return nil
}

func bit(b bool) int {
	if b {
		return 1
	}

	return 0
}

// CheckRunLog serves the page's check-runs route.
type CheckRunLog struct{ DB *sql.DB }

// CheckRuns is a page of one check's attempts, newest first, below id before (0: the newest).
func (l CheckRunLog) CheckRuns(ctx context.Context, check string, before int64) (*web.CheckRunPage, error) {
	runs, err := store.All(ctx, l.DB, func(s store.Scanner) (web.CheckRun, error) {
		var r web.CheckRun

		err := s.Scan(&r.ID, &r.At, &r.State, &r.OK, &r.Output, &r.Changed)

		return r, err
	}, `SELECT id, at, state, ok, output, changed FROM check_run
		WHERE name = ? AND (? = 0 OR id < ?) ORDER BY id DESC LIMIT ?`, check, before, before, web.CheckRunsPage)
	if err != nil {
		return nil, fmt.Errorf("check runs: %w", err)
	}

	page := &web.CheckRunPage{Runs: runs}
	if page.Runs == nil {
		page.Runs = []web.CheckRun{}
	}

	err = l.DB.QueryRowContext(ctx, `SELECT count(*) FROM check_run WHERE name = ?`, check).Scan(&page.Total)
	if err != nil {
		return nil, fmt.Errorf("check runs total: %w", err)
	}

	return page, nil
}
