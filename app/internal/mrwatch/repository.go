package mrwatch

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"
)

type Repository struct {
	db        *sql.DB
	goneGrace time.Duration
}

// EventRetention drops events both handed over and seen; goneGrace holds the events of a task whose row is not there yet.
const (
	EventRetention = 30 * 24 * time.Hour
	goneGrace      = 24 * time.Hour
)

func NewRepository(db *sql.DB) *Repository {
	return &Repository{db: db, goneGrace: goneGrace}
}

// WithGoneGrace sets how long the events of a task with no row yet stay; zero keeps the default.
func (r *Repository) WithGoneGrace(d time.Duration) *Repository {
	r.goneGrace = cmp.Or(d, goneGrace)

	return r
}

func (r *Repository) Snapshots(ctx context.Context) (map[string]Snapshot, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT url, state, sha, pipeline, merge_status, approved_by, unapproved, todo, pipeline_id FROM mr`)
	if err != nil {
		return nil, fmt.Errorf("select mr: %w", err)
	}
	defer func() { _ = rows.Close() }()

	out := map[string]Snapshot{}

	for rows.Next() {
		var (
			url, approved, lost, todo string
			pipeline                  sql.NullString
			s                         Snapshot
		)

		err = rows.Scan(&url, &s.State, &s.SHA, &pipeline, &s.MergeStatus, &approved, &lost, &todo, &s.PipelineID)
		if err != nil {
			return nil, fmt.Errorf("scan mr: %w", err)
		}

		if pipeline.Valid {
			s.Pipeline = &pipeline.String
		}

		err = json.Unmarshal([]byte(approved), &s.ApprovedBy)
		if err == nil {
			err = json.Unmarshal([]byte(lost), &s.Unapproved)
		}

		if err == nil {
			err = json.Unmarshal([]byte(todo), &s.Todo)
		}

		if err != nil {
			return nil, fmt.Errorf("decode mr %s: %w", url, err)
		}

		out[url] = s
	}

	if rerr := rows.Err(); rerr != nil {
		return out, fmt.Errorf("read snapshots: %w", rerr)
	}

	return out, nil
}

// ReplaceSnapshots keeps only this run's MRs plus the keep urls that failed to load; one that drops out and returns
// reports its open threads and a finished pipeline, like one seen for the first time.
func (r *Repository) ReplaceSnapshots(ctx context.Context, tx *sql.Tx, mrs []MR, keep []string) error {
	kept, err := json.Marshal(nonNil(keep))
	if err != nil {
		return fmt.Errorf("encode kept urls: %w", err)
	}

	_, err = tx.ExecContext(ctx, `DELETE FROM mr WHERE url NOT IN (SELECT value FROM json_each(?))`, string(kept))
	if err != nil {
		return fmt.Errorf("delete mr: %w", err)
	}

	for i := range mrs {
		m := &mrs[i]

		s := m.Snapshot()

		var approved, lost, todo []byte

		approved, err = json.Marshal(nonNil(s.ApprovedBy))
		if err != nil {
			return fmt.Errorf("encode approved_by %s: %w", m.URL, err)
		}

		lost, err = json.Marshal(nonNil(s.Unapproved))
		if err != nil {
			return fmt.Errorf("encode unapproved %s: %w", m.URL, err)
		}

		todo, err = json.Marshal(nonNil(s.Todo))
		if err != nil {
			return fmt.Errorf("encode todo %s: %w", m.URL, err)
		}

		_, err = tx.ExecContext(ctx,
			`INSERT OR REPLACE INTO mr (url, state, sha, pipeline, merge_status, approved_by, unapproved, todo, pipeline_id)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			m.URL, s.State, s.SHA, s.Pipeline, s.MergeStatus, string(approved), string(lost), string(todo), s.PipelineID)
		if err != nil {
			return fmt.Errorf("insert mr %s: %w", m.URL, err)
		}
	}

	return nil
}

// Retried marks the MR's pipeline running, so a rerun that fails on the same pipeline id still fires ci-failed.
func (r *Repository) Retried(ctx context.Context, url string) error {
	if _, err := r.db.ExecContext(ctx, `UPDATE mr SET pipeline = 'running' WHERE url = ?`, url); err != nil {
		return fmt.Errorf("mark retried %s: %w", url, err)
	}

	return nil
}

func (r *Repository) AddEvents(ctx context.Context, tx *sql.Tx, m *MR, events []Event, now time.Time) error {
	for _, e := range events {
		_, err := tx.ExecContext(ctx, `INSERT INTO mr_event (task_key, text, action, at) VALUES (?, ?, ?, ?)`,
			m.Key, e.Text, e.Action, now.Unix())
		if err != nil {
			return fmt.Errorf("insert event: %w", err)
		}
	}

	return nil
}

// Stamped is an event text and the unix time it was recorded.
type Stamped struct {
	ID   int64
	Text string
	At   int64
}

// Pending lists action events not yet handed to the planner; Fresh, events not yet seen in the sidebar.
func (r *Repository) Pending(ctx context.Context) (map[string][]Stamped, error) {
	return r.texts(ctx, `SELECT task_key, id, text, at FROM mr_event WHERE action = 1 AND cleared_at = 0 ORDER BY id`)
}

func (r *Repository) Fresh(ctx context.Context) (map[string][]Stamped, error) {
	return r.texts(ctx, `SELECT task_key, id, text, at FROM mr_event WHERE seen_at = 0 ORDER BY id`)
}

func (r *Repository) History(ctx context.Context, key string) ([]Stamped, error) {
	all, err := r.texts(ctx, `SELECT task_key, id, text, at FROM mr_event WHERE task_key = ? ORDER BY id`, key)

	return all[key], err
}

func (r *Repository) Clear(ctx context.Context, key string, now time.Time) error {
	_, err := r.db.ExecContext(ctx, `UPDATE mr_event SET cleared_at = ? WHERE task_key = ? AND action = 1 AND cleared_at = 0`,
		now.Unix(), key)
	if err != nil {
		return fmt.Errorf("clear %s: %w", key, err)
	}

	return nil
}

// Seen marks the task's events up to id seen, all of them when upTo is 0.
func (r *Repository) Seen(ctx context.Context, key string, upTo int64, now time.Time) error {
	_, err := r.db.ExecContext(ctx, `UPDATE mr_event SET seen_at = ? WHERE task_key = ? AND seen_at = 0 AND (? = 0 OR id <= ?)`,
		now.Unix(), key, upTo, upTo)
	if err != nil {
		return fmt.Errorf("seen %s: %w", key, err)
	}

	return nil
}

// staleEvents are the seen events past their keep and those of a task with no row for a day.
const staleEvents = `FROM mr_event WHERE (seen_at > 0 AND (action = 0 OR cleared_at > 0) AND at < ?1)
	OR (task_key NOT IN (SELECT key FROM task) AND at < ?2)`

func (r *Repository) Prune(ctx context.Context, tx *sql.Tx, now time.Time, keep time.Duration) error {
	seen, gone := r.staleCutoffs(now, keep)

	if _, err := tx.ExecContext(ctx, `DELETE `+staleEvents, seen, gone); err != nil {
		return fmt.Errorf("prune events: %w", err)
	}

	return nil
}

// StaleEvents counts the events Prune deletes.
func (r *Repository) StaleEvents(ctx context.Context, now time.Time, keep time.Duration) (int64, error) {
	var n int64

	seen, gone := r.staleCutoffs(now, keep)

	if err := r.db.QueryRowContext(ctx, `SELECT count(*) `+staleEvents, seen, gone).Scan(&n); err != nil {
		return 0, fmt.Errorf("count stale events: %w", err)
	}

	return n, nil
}

func (r *Repository) Empty(ctx context.Context) (bool, error) {
	var n int

	err := r.db.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM mr) + (SELECT count(*) FROM mr_event)`).Scan(&n)
	if err != nil {
		return false, fmt.Errorf("count: %w", err)
	}

	return n == 0, nil
}

func (r *Repository) texts(ctx context.Context, query string, args ...any) (map[string][]Stamped, error) {
	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("select events: %w", err)
	}
	defer func() { _ = rows.Close() }()

	out := map[string][]Stamped{}

	for rows.Next() {
		var (
			key string
			e   Stamped
		)

		err = rows.Scan(&key, &e.ID, &e.Text, &e.At)
		if err != nil {
			return nil, fmt.Errorf("scan event: %w", err)
		}

		out[key] = append(out[key], e)
	}

	if rerr := rows.Err(); rerr != nil {
		return out, fmt.Errorf("read stamped texts: %w", rerr)
	}

	return out, nil
}

func nonNil[T any](s []T) []T {
	if s == nil {
		return []T{}
	}

	return s
}

func (r *Repository) staleCutoffs(now time.Time, keep time.Duration) (seen, gone int64) {
	return now.Add(-keep).Unix(), now.Add(-min(cmp.Or(r.goneGrace, goneGrace), keep)).Unix()
}
