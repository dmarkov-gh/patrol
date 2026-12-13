// Package taskitem keeps a task's Next items, the checklist the planner and the user close.
package taskitem

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"patrol/internal/lang"
	"patrol/internal/store"
)

const (
	KindPlain   = "plain"
	KindRollout = "rollout"

	StateOpen    = "open"
	StateDone    = "done"
	StateDropped = "dropped"

	ByPlanner = "planner"
	ByUser    = "user"
	ByPatrol  = "patrol"
)

// ErrNotOpen refuses to close an item that is closed or not the task's.
var ErrNotOpen = errors.New("no such open item")

type (
	// Item is one line of a task's Next checklist; a rollout item names the deploy patrol checks.
	Item struct {
		ID                         int64
		Task, Kind                 string
		Env, Service, Part         string
		Text, State, ClosedBy, Why string
		CreatedAt, ClosedAt        int64
		AfterParts, AfterItems     []int64 // the parts and Next items it waits on
	}

	Store struct {
		db  *sql.DB
		now func() time.Time
	}
)

func New(db *sql.DB) *Store { return &Store{db: db, now: time.Now} }

const (
	cols   = `id, task_key, kind, env, service, part, text, state, closed_by, why, created_at, closed_at`
	insert = `INSERT INTO task_item (task_key, kind, env, service, part, text, state, closed_by, why, created_at, closed_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`
)

// Add files an open item with its deps and returns its id; an empty kind is plain.
func (s *Store) Add(ctx context.Context, it *Item) (int64, error) {
	kind := cmp.Or(it.Kind, KindPlain)

	if err := lang.CheckText(it.Text); err != nil {
		return 0, fmt.Errorf("add item to %s: text: %w", it.Task, err)
	}

	var id int64

	err := store.Tx(ctx, s.db, func(ctx context.Context, tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, insert, it.Task, kind, it.Env, it.Service, it.Part, it.Text,
			or(it.State, StateOpen), it.ClosedBy, it.Why, or64(it.CreatedAt, s.now().Unix()), it.ClosedAt)
		if err != nil {
			return fmt.Errorf("insert: %w", err)
		}

		id, err = res.LastInsertId()
		if err != nil {
			return fmt.Errorf("id: %w", err)
		}

		for _, p := range it.AfterParts {
			_, err = tx.ExecContext(ctx, `INSERT INTO task_item_dep (item, part) VALUES (?, ?)`, id, p)
			if err != nil {
				return fmt.Errorf("dep on part %d: %w", p, err)
			}
		}

		for _, n := range it.AfterItems {
			_, err = tx.ExecContext(ctx, `INSERT INTO task_item_dep (item, on_item) VALUES (?, ?)`, id, n)
			if err != nil {
				return fmt.Errorf("dep on Next item %d: %w", n, err)
			}
		}

		return nil
	})
	if err != nil {
		return 0, fmt.Errorf("add item to %s: %w", it.Task, err)
	}

	return id, nil
}

// Close sets the task's open item to done or dropped, by who, with an optional why.
func (s *Store) Close(ctx context.Context, key string, id int64, state, by, why string) error {
	if state != StateDone && state != StateDropped {
		return fmt.Errorf("close item %d: %w %q", id, ErrNotOpen, state)
	}

	res, err := s.db.ExecContext(ctx, `UPDATE task_item SET state = ?, closed_by = ?, why = ?, closed_at = ?
		WHERE id = ? AND task_key = ? AND state = ?`, state, by, why, s.now().Unix(), id, key, StateOpen)
	if err != nil {
		return fmt.Errorf("close item %d of %s: %w", id, key, err)
	}

	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("%s Next item #%d: %w", key, id, ErrNotOpen)
	}

	return nil
}

// List is the task's items, oldest first.
func (s *Store) List(ctx context.Context, key string) ([]Item, error) {
	return s.query(ctx, `task_key = ?`, key)
}

// Open is the task's open items.
func (s *Store) Open(ctx context.Context, key string) ([]Item, error) {
	return s.query(ctx, `task_key = ? AND state = ?`, key, StateOpen)
}

// Rollouts is the task's open rollout items.
func (s *Store) Rollouts(ctx context.Context, key string) ([]Item, error) {
	return s.query(ctx, `task_key = ? AND state = ? AND kind = ?`, key, StateOpen, KindRollout)
}

// Unimported are the keys of the cards whose prose `## Next` the import did not read yet.
func (s *Store) Unimported(ctx context.Context) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT key FROM task WHERE card = 1 AND next_imported = 0 ORDER BY key`)
	if err != nil {
		return nil, fmt.Errorf("select unimported cards: %w", err)
	}

	defer func() { _ = rows.Close() }()

	var keys []string

	for rows.Next() {
		var k string
		if err = rows.Scan(&k); err != nil {
			return nil, fmt.Errorf("scan unimported card: %w", err)
		}

		keys = append(keys, k)
	}

	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("unimported cards: %w", err)
	}

	return keys, nil
}

// MarkImported files the imported items of the task and marks its card as read, in one transaction.
func (s *Store) MarkImported(ctx context.Context, key string, items []Item) error {
	err := store.Tx(ctx, s.db, func(ctx context.Context, tx *sql.Tx) error {
		for i := range items {
			it := &items[i]

			now := s.now().Unix()

			_, err := tx.ExecContext(ctx, insert, key, it.Kind, it.Env, it.Service, it.Part, it.Text, it.State, it.ClosedBy, "", now,
				map[bool]int64{true: now}[it.State != StateOpen])
			if err != nil {
				return fmt.Errorf("item: %w", err)
			}
		}

		_, err := tx.ExecContext(ctx, `UPDATE task SET next_imported = 1 WHERE key = ?`, key)
		if err != nil {
			return fmt.Errorf("mark imported: %w", err)
		}

		return nil
	})
	if err != nil {
		return fmt.Errorf("import items of %s: %w", key, err)
	}

	return nil
}

func (s *Store) query(ctx context.Context, where string, args ...any) ([]Item, error) {
	//nolint:gosec // where is a const of this file
	rows, err := s.db.QueryContext(ctx, `SELECT `+cols+` FROM task_item WHERE `+where+` ORDER BY id`, args...)
	if err != nil {
		return nil, fmt.Errorf("select items: %w", err)
	}

	defer func() { _ = rows.Close() }()

	var out []Item

	for rows.Next() {
		var it Item

		err = rows.Scan(&it.ID, &it.Task, &it.Kind, &it.Env, &it.Service, &it.Part, &it.Text, &it.State, &it.ClosedBy, &it.Why,
			&it.CreatedAt, &it.ClosedAt)
		if err != nil {
			return nil, fmt.Errorf("scan item: %w", err)
		}

		out = append(out, it)
	}

	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("items: %w", err)
	}

	return out, s.fillDeps(ctx, out, where, args)
}

// fillDeps sets the deps of the items the where clause selects.
func (s *Store) fillDeps(ctx context.Context, items []Item, where string, args []any) error {
	if len(items) == 0 {
		return nil
	}

	//nolint:gosec // where is a const of this file
	rows, err := s.db.QueryContext(ctx, `SELECT item, part, on_item FROM task_item_dep
		WHERE item IN (SELECT id FROM task_item WHERE `+where+`) ORDER BY rowid`, args...)
	if err != nil {
		return fmt.Errorf("select item deps: %w", err)
	}

	defer func() { _ = rows.Close() }()

	byID := make(map[int64]*Item, len(items))
	for k := range items {
		byID[items[k].ID] = &items[k]
	}

	for rows.Next() {
		var (
			id           int64
			part, onItem sql.NullInt64
		)

		if err = rows.Scan(&id, &part, &onItem); err != nil {
			return fmt.Errorf("scan item dep: %w", err)
		}

		it := byID[id]
		if it == nil {
			continue
		}

		if part.Valid {
			it.AfterParts = append(it.AfterParts, part.Int64)
		} else {
			it.AfterItems = append(it.AfterItems, onItem.Int64)
		}
	}

	if err = rows.Err(); err != nil {
		return fmt.Errorf("item deps: %w", err)
	}

	return nil
}

func or(s, def string) string {
	if s == "" {
		return def
	}

	return s
}

func or64(n, def int64) int64 {
	if n == 0 {
		return def
	}

	return n
}
