package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"time"

	"patrol/internal/journal"
	"patrol/internal/secret"
	"patrol/internal/store"
)

// The statuses of a query.
const (
	StatusRunning   = "running"
	StatusOK        = "ok"
	StatusError     = "error"
	StatusTimeout   = "timeout"
	StatusCancelled = "cancelled"
	StatusRefused   = "refused"
	StatusLost      = "lost"
)

type (
	// Repository keeps the db_query rows.
	Repository struct{ db *sql.DB }

	// Ended is how a query ended: Wait is the time of the credentials and the tunnel, Run the query's own.
	Ended struct {
		Status    string
		Wait, Run time.Duration
		Rows      int
		Bytes     int64
		SQLState  string
		plan      *plan
	}

	// Query is one row as the list shows it: SQL is masked, Who the member that asked, At in unix seconds, Wait and Run
	// in milliseconds and 0 while it runs.
	Query struct {
		ID      int64  `json:"id"`
		Call    int64  `json:"call,omitempty"`
		At      int64  `json:"at"`
		Target  string `json:"target"`
		Who     string `json:"who"`
		Session string `json:"session,omitempty"`
		Task    string `json:"task,omitempty"`
		SQL     string `json:"sql"`
		Status  string `json:"status"`
		Wait    int64  `json:"wait"`
		Run     int64  `json:"run"`
		Rows    int    `json:"rows"`
	}

	// Last is the newest query of one target name.
	Last struct {
		Status string
		At     int64
	}
)

// NewRepository is the repository over db.
func NewRepository(db *sql.DB) *Repository { return &Repository{db: db} }

// Queries is every running query and the newest n ended ones, newest first.
func (r *Repository) Queries(ctx context.Context, n int) ([]Query, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT id, coalesce(call_id, 0), at, target, session, task, sql, status, wait_ms, run_ms, rows
		FROM db_query WHERE status = 'running' OR id IN (SELECT id FROM db_query WHERE status <> 'running' ORDER BY id DESC LIMIT ?)
		ORDER BY id DESC`, n)
	if err != nil {
		return nil, fmt.Errorf("list queries: %w", err)
	}
	defer rows.Close()

	out := []Query{}

	for rows.Next() {
		var q Query
		if err = rows.Scan(&q.ID, &q.Call, &q.At, &q.Target, &q.Session, &q.Task, &q.SQL, &q.Status, &q.Wait, &q.Run, &q.Rows); err != nil {
			return nil, fmt.Errorf("list queries: %w", err)
		}

		q.Who = journal.CallActor(q.Session)
		out = append(out, q)
	}

	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("list queries: %w", err)
	}

	return out, nil
}

// Status is the status of the row id; a refusal for none.
func (r *Repository) Status(ctx context.Context, id int64) (string, error) {
	var status string

	err := r.db.QueryRowContext(ctx, `SELECT status FROM db_query WHERE id = ?`, id).Scan(&status)
	if errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("%w: no query #%d", errTarget, id)
	}

	if err != nil {
		return "", fmt.Errorf("status of a query: %w", err)
	}

	return status, nil
}

// LastByTarget is the newest query of each target name, the part of a target before its '/'.
func (r *Repository) LastByTarget(ctx context.Context) (map[string]Last, error) {
	// max(id) makes SQLite take status and at from the newest row of the group.
	rows, err := r.db.QueryContext(ctx, `SELECT CASE WHEN instr(target, '/') > 0 THEN substr(target, 1, instr(target, '/') - 1)
		ELSE target END AS name, status, at, max(id) FROM db_query GROUP BY name`)
	if err != nil {
		return nil, fmt.Errorf("last queries: %w", err)
	}
	defer rows.Close()

	out := map[string]Last{}

	for rows.Next() {
		var (
			name string
			l    Last
			id   int64
		)

		if err = rows.Scan(&name, &l.Status, &l.At, &id); err != nil {
			return nil, fmt.Errorf("last queries: %w", err)
		}

		out[name] = l
	}

	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("last queries: %w", err)
	}

	return out, nil
}

// Start records r at now with status and returns the row's id. It joins the row to the session's task and to the newest
// unanswered `patrol db` call of the session no other row has, the one holding r.SQL first.
func (r *Repository) Start(ctx context.Context, q *Request, status string, now time.Time) (int64, error) {
	const callAge = int64(time.Hour / time.Second)

	var id int64

	err := store.Tx(ctx, r.db, func(ctx context.Context, tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `INSERT INTO db_query (target, session, sql, at, status, task, call_id)
			SELECT @target, @session, @sql, @at, @status,
				coalesce(nullif((SELECT task_key FROM session WHERE name = @session), ''),
					(SELECT i.task FROM item_step s JOIN item i ON i.id = s.item WHERE s.session = @session ORDER BY s.id DESC LIMIT 1), ''),
				(SELECT c.id FROM call c WHERE @session <> '' AND c.session = @session AND c.at >= @at - @age AND c.status = ''
					AND c.verdict <> 'deny' AND instr(c.command, 'patrol db ') > 0
					AND NOT EXISTS (SELECT 1 FROM db_query q WHERE q.call_id = c.id)
					ORDER BY instr(c.command, @sql) > 0 DESC, c.id DESC LIMIT 1)`,
			sql.Named("target", q.Target), sql.Named("session", q.Session), sql.Named("sql", secret.Mask(q.SQL)),
			sql.Named("at", now.Unix()), sql.Named("status", status), sql.Named("age", callAge))
		if err != nil {
			return fmt.Errorf("start query: %w", err)
		}

		id, err = res.LastInsertId()
		if err != nil {
			return fmt.Errorf("start query: %w", err)
		}

		return nil
	})

	return id, err
}

// Finish ends the running row id.
func (r *Repository) Finish(ctx context.Context, id int64, e *Ended) error {
	var cost, rows any
	if e.plan != nil {
		cost, rows = e.plan.cost, e.plan.rows
	}

	return store.Tx(ctx, r.db, func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE db_query SET status = ?, wait_ms = ?, run_ms = ?, rows = ?, bytes = ?, sqlstate = ?,
			cost = ?, est_rows = ? WHERE id = ? AND status = 'running'`,
			e.Status, e.Wait.Milliseconds(), e.Run.Milliseconds(), e.Rows, e.Bytes, e.SQLState, cost, rows, id)
		if err != nil {
			return fmt.Errorf("finish query: %w", err)
		}

		return nil
	})
}

// MarkLost ends the rows a killed patrol left running.
func (r *Repository) MarkLost(ctx context.Context) error {
	return store.Tx(ctx, r.db, func(ctx context.Context, tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `UPDATE db_query SET status = 'lost' WHERE status = 'running'`); err != nil {
			return fmt.Errorf("lost queries: %w", err)
		}

		return nil
	})
}

// ResultOf is the outcome of the query a call made: its rows, else its status; "" for a call that made none.
func (r *Repository) ResultOf(ctx context.Context, session, toolUseID string) (string, error) {
	var (
		status string
		rows   int
	)

	// `tool_use_id <> ''` lets SQLite use the partial index.
	err := r.db.QueryRowContext(ctx, `SELECT q.status, q.rows FROM call c JOIN db_query q ON q.call_id = c.id
		WHERE c.tool_use_id = ? AND c.tool_use_id <> '' AND c.session = ? ORDER BY q.id DESC LIMIT 1`, toolUseID, session).
		Scan(&status, &rows)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}

	if err != nil {
		return "", fmt.Errorf("query of a call: %w", err)
	}

	if status != StatusOK {
		return status, nil
	}

	return strconv.Itoa(rows) + " rows", nil
}

// Stale counts the rows Prune drops.
func (r *Repository) Stale(ctx context.Context, before int64) (int64, error) {
	var n int64

	if err := r.db.QueryRowContext(ctx, `SELECT count(*) FROM db_query WHERE at < ?`, before).Scan(&n); err != nil {
		return 0, fmt.Errorf("count queries: %w", err)
	}

	return n, nil
}

// Prune drops the rows before the unix time and returns how many.
func (r *Repository) Prune(ctx context.Context, before int64) (int64, error) {
	var n int64

	err := store.Tx(ctx, r.db, func(ctx context.Context, tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `DELETE FROM db_query WHERE at < ?`, before)
		if err != nil {
			return fmt.Errorf("prune queries: %w", err)
		}

		if n, err = res.RowsAffected(); err != nil {
			return fmt.Errorf("prune queries: %w", err)
		}

		return nil
	})

	return n, err
}
