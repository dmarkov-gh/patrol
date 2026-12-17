// Package jobrun keeps one row per job run: when it ran, how long it took and how it ended.
package jobrun

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"patrol/internal/store"
)

// Statuses of a run.
const (
	StatusRunning = "running"
	StatusDone    = "done"
	StatusFailed  = "failed"
	StatusLost    = "lost"
)

type Repository struct{ db *sql.DB }

func NewRepository(db *sql.DB) *Repository { return &Repository{db: db} }

// Open starts a run of job and returns its id.
func (r *Repository) Open(ctx context.Context, job, owner, feature string, at time.Time) (int64, error) {
	res, err := store.Exec(ctx, r.db, `INSERT INTO job_run (job, owner, feature, started) VALUES (?, ?, ?, ?)`,
		job, owner, feature, at.Unix())
	if err != nil {
		return 0, fmt.Errorf("open job run: %w", err)
	}

	id, err := res.LastInsertId()
	if err != nil {
		return 0, fmt.Errorf("open job run: %w", err)
	}

	return id, nil
}

// Finish ends the open run id with its status and error; a run already ended stays as it is.
func (r *Repository) Finish(ctx context.Context, id int64, status, errText string, at time.Time, took time.Duration) error {
	_, err := store.Exec(ctx, r.db,
		`UPDATE job_run SET status = ?, error = ?, ended = ?, took = ? WHERE id = ? AND status = ?`,
		status, errText, at.Unix(), took.Milliseconds(), id, StatusRunning)
	if err != nil {
		return fmt.Errorf("finish job run: %w", err)
	}

	return nil
}

// End ends the open run id of a Go job with its exit and output: status done for exit 0, else failed, so an exit without
// output reads as Faulty.
func (r *Repository) End(ctx context.Context, id int64, exit int, output, errText string, at time.Time, took time.Duration) error {
	status := StatusDone
	if exit != 0 {
		status = StatusFailed
	}

	_, err := store.Exec(ctx, r.db,
		`UPDATE job_run SET status = ?, exit = ?, output = ?, error = ?, ended = ?, took = ? WHERE id = ? AND status = ?`,
		status, exit, output, errText, at.Unix(), took.Milliseconds(), id, StatusRunning)
	if err != nil {
		return fmt.Errorf("end job run: %w", err)
	}

	return nil
}

// Add inserts a run that has already ended.
func (r *Repository) Add(ctx context.Context, job, owner, feature, status, errText string, started, ended time.Time) error {
	_, err := store.Exec(ctx, r.db,
		`INSERT INTO job_run (job, owner, feature, status, error, started, ended, took) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		job, owner, feature, status, errText, started.Unix(), ended.Unix(), ended.Sub(started).Milliseconds())
	if err != nil {
		return fmt.Errorf("add job run: %w", err)
	}

	return nil
}

// Detach stores the pid, run directory and kill time of the detached script of the open run id.
func (r *Repository) Detach(ctx context.Context, id int64, pid int, spool string, deadline time.Time) error {
	_, err := store.Exec(ctx, r.db, `UPDATE job_run SET pid = ?, spool = ?, deadline = ? WHERE id = ? AND status = ?`,
		pid, spool, ceilUnix(deadline), id, StatusRunning)
	if err != nil {
		return fmt.Errorf("detach job run: %w", err)
	}

	return nil
}

// MarkLost ends every open run without a detached script as lost, which the next start adopts; it returns how many.
func (r *Repository) MarkLost(ctx context.Context, at time.Time) (int64, error) {
	res, err := store.Exec(ctx, r.db,
		`UPDATE job_run SET status = ?, ended = ?, took = MAX(0, (? - started) * 1000) WHERE status = ? AND pid IS NULL`,
		StatusLost, at.Unix(), at.Unix(), StatusRunning)
	if err != nil {
		return 0, fmt.Errorf("mark job runs lost: %w", err)
	}

	n, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("mark job runs lost: %w", err)
	}

	return n, nil
}

// CloseRunning ends the open runs of the jobs without a detached script as done at the time; it returns how many.
func (r *Repository) CloseRunning(ctx context.Context, jobs []string, at time.Time) (int64, error) {
	if len(jobs) == 0 {
		return 0, nil
	}

	args := []any{StatusDone, at.Unix(), at.Unix(), StatusRunning}

	for _, j := range jobs {
		args = append(args, j)
	}

	res, err := store.Exec(ctx, r.db,
		`UPDATE job_run SET status = ?, ended = ?, took = MAX(0, (? - started) * 1000) WHERE status = ? AND pid IS NULL AND job IN (?`+
			strings.Repeat(", ?", len(jobs)-1)+`)`, args...)
	if err != nil {
		return 0, fmt.Errorf("close job runs: %w", err)
	}

	n, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("close job runs: %w", err)
	}

	return n, nil
}

// LastDone is the start of the newest run of job done by the second of before, the zero time without one.
func (r *Repository) LastDone(ctx context.Context, job string, before time.Time) (time.Time, error) {
	var started sql.NullInt64

	err := r.db.QueryRowContext(ctx, `SELECT max(started) FROM job_run WHERE job = ? AND status = ? AND ended <= ?`,
		job, StatusDone, before.Unix()).Scan(&started)
	if err != nil {
		return time.Time{}, fmt.Errorf("last done job run: %w", err)
	}

	if !started.Valid {
		return time.Time{}, nil
	}

	return time.Unix(started.Int64, 0), nil
}

// Active says job has a running run or one that ended after the second of since.
func (r *Repository) Active(ctx context.Context, job string, since time.Time) (bool, error) {
	var n int

	err := r.db.QueryRowContext(ctx,
		`SELECT count(*) FROM job_run WHERE job = ? AND (status = ? OR ended > ?)`, job, StatusRunning, since.Unix()).Scan(&n)
	if err != nil {
		return false, fmt.Errorf("active job run: %w", err)
	}

	return n > 0, nil
}

const stale = `FROM job_run WHERE started < ? AND status <> ? AND id NOT IN (SELECT max(id) FROM job_run GROUP BY job)`

// Stale counts the runs Prune drops.
func (r *Repository) Stale(ctx context.Context, before time.Time) (int64, error) {
	var n int64

	err := r.db.QueryRowContext(ctx, `SELECT count(*) `+stale, before.Unix(), StatusRunning).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("count stale job runs: %w", err)
	}

	return n, nil
}

// Prune drops the ended runs that started before the time; a running run and the newest run of each job stay.
func (r *Repository) Prune(ctx context.Context, before time.Time) (int64, error) {
	res, err := store.Exec(ctx, r.db, `DELETE `+stale, before.Unix(), StatusRunning)
	if err != nil {
		return 0, fmt.Errorf("prune job runs: %w", err)
	}

	n, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("prune job runs: %w", err)
	}

	return n, nil
}
