// Package journal is what happened in patrol, in order: every part records its events here and the page plays them.
package journal

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"

	"patrol/internal/store"
)

// JSON is v as a payload; a v that does not marshal is a programming error.
func JSON(v any) json.RawMessage {
	b, err := json.Marshal(v)
	if err != nil {
		panic(fmt.Sprintf("journal payload: %v", err))
	}

	return b
}

// ErrActor refuses an event whose actor is no registry member, a session name included.
var ErrActor = errors.New("journal: actor is not a member")

// Record appends e; At defaults to now. It runs on q, so it joins the caller's transaction.
func Record(ctx context.Context, q store.Querier, e *Event) (int64, error) {
	if !isMember(e.Actor) {
		return 0, fmt.Errorf("record %s: %w: %q", e.Kind, ErrActor, e.Actor)
	}

	at := e.At
	if at == 0 {
		at = time.Now().Unix()
	}

	payload := "{}"
	if len(e.Payload) > 0 {
		payload = string(e.Payload)
	}

	res, err := store.Exec(ctx, q,
		`INSERT INTO event (at, kind, actor, text, item, step, task, session, payload)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		at, e.Kind, e.Actor, e.Text, e.Item, e.Step, e.Task, e.Session, payload)
	if err != nil {
		return 0, fmt.Errorf("record %s: %w", e.Kind, err)
	}

	seq, err := res.LastInsertId()
	if err != nil {
		return 0, fmt.Errorf("record %s: %w", e.Kind, err)
	}

	return seq, nil
}

// Query selects events; zero fields do not filter. Items match beside Task: a row of either is selected.
type Query struct {
	After   int64
	Before  int64
	Item    int64
	Task    string
	Items   []int64
	Session string
	// Agent selects the events whose actor is the agent, whichever of its sessions recorded them.
	Agent string
	Kinds []string
	// KindPrefixes select every kind starting with one of them, each ending in a dot, beside Kinds.
	KindPrefixes []string
	// ItemKinds select the events whose item is of one of these kinds, beside Kinds and KindPrefixes.
	ItemKinds []string
	Skip      []string
	// Payload selects events whose payload holds each key with its value; a key outside [a-z_]+ selects none.
	Payload map[string]string
	// Limit caps the rows; with Newest they are the last ones, still returned oldest first.
	Limit  int
	Newest bool
	// Deliveries asks bus.Journal to fill each event's Deliveries, one query for the page.
	Deliveries bool
}

// List is the events q selects, oldest first.
func List(ctx context.Context, db store.Querier, q *Query) ([]Event, error) {
	where, args := filters(q)

	order := "ASC"
	if q.Newest {
		order = "DESC"
	}

	query := `SELECT seq, at, kind, actor, text, item, step, task, session, payload FROM event WHERE ` +
		strings.Join(where, " AND ") + ` ORDER BY seq ` + order

	if q.Limit > 0 {
		query += ` LIMIT ?`

		args = append(args, q.Limit)
	}

	events, err := store.All(ctx, db, scan, query, args...)
	if err != nil {
		return nil, fmt.Errorf("journal: %w", err)
	}

	if q.Newest {
		slices.Reverse(events)
	}

	return events, nil
}

// filters are the WHERE clauses of q and their arguments, in order.
func filters(q *Query) (where []string, args []any) {
	where, args = []string{"seq > ?"}, []any{q.After}

	for _, f := range []struct {
		clause string
		v      any
		on     bool
	}{
		{"seq < ?", q.Before, q.Before != 0},
		{"item = ?", q.Item, q.Item != 0},
		{"session = ?", q.Session, q.Session != ""},
		{"actor = ?", q.Agent, q.Agent != ""},
	} {
		if f.on {
			where = append(where, f.clause)
			args = append(args, f.v)
		}
	}

	if clause, own := ownerFilter(q); clause != "" {
		where = append(where, clause)
		args = append(args, own...)
	}

	if clause, own := kindFilter(q); clause != "" {
		where = append(where, clause)
		args = append(args, own...)
	}

	if len(q.Skip) > 0 {
		where = append(where, "kind NOT IN (?"+strings.Repeat(", ?", len(q.Skip)-1)+")")

		for _, k := range q.Skip {
			args = append(args, k)
		}
	}

	for _, key := range slices.Sorted(maps.Keys(q.Payload)) {
		if !payloadKey.MatchString(key) {
			where = append(where, "0")

			continue
		}

		where = append(where, "json_extract(payload, '$.' || ?) = ?")
		args = append(args, key, q.Payload[key])
	}

	return where, args
}

var payloadKey = regexp.MustCompile(`^[a-z_]+$`)

// kindFilter is the clause for q's Kinds, KindPrefixes and ItemKinds, "" for none, and its arguments.
func kindFilter(q *Query) (clause string, args []any) {
	var parts []string

	if len(q.Kinds) > 0 {
		parts = append(parts, "kind IN (?"+strings.Repeat(", ?", len(q.Kinds)-1)+")")

		for _, k := range q.Kinds {
			args = append(args, k)
		}
	}

	for _, p := range q.KindPrefixes {
		parts = append(parts, "kind GLOB ?")
		args = append(args, p+"*")
	}

	if len(q.ItemKinds) > 0 {
		parts = append(parts, "item IN (SELECT id FROM item WHERE kind IN (?"+strings.Repeat(", ?", len(q.ItemKinds)-1)+"))")

		for _, k := range q.ItemKinds {
			args = append(args, k)
		}
	}

	switch len(parts) {
	case 0:
		return "", nil
	case 1:
		return parts[0], args
	}

	return "(" + strings.Join(parts, " OR ") + ")", args
}

// ownerFilter is the clause for q's Task and Items, "" for neither, and its arguments.
func ownerFilter(q *Query) (clause string, args []any) {
	var owner []string

	if q.Task != "" {
		owner, args = append(owner, "task = ?"), append(args, q.Task)
	}

	if len(q.Items) > 0 {
		owner = append(owner, "item IN (?"+strings.Repeat(", ?", len(q.Items)-1)+")")

		for _, id := range q.Items {
			args = append(args, id)
		}
	}

	if len(owner) == 0 {
		return "", nil
	}

	return "(" + strings.Join(owner, " OR ") + ")", args
}

// Last is the newest event's seq, 0 for none.
func Last(ctx context.Context, db store.Querier) (int64, error) {
	seq, err := store.One(ctx, db, func(s store.Scanner) (int64, error) {
		var n int64

		err := s.Scan(&n)

		return n, err
	}, `SELECT coalesce(max(seq), 0) FROM event`)
	if err != nil {
		return 0, fmt.Errorf("journal seq: %w", err)
	}

	return seq, nil
}

// Chatter is what happens every turn: the page plays it, a reader of a timeline skips it.
func Chatter() []string {
	return []string{SessionBusy, SessionIdle, SayQueued, SayDelivered, SayRead, SayFailed, SayAnswered, SayClosed, CallAllowed,
		CallPassed, CallAnswered}
}

// HistoryKeep is how long any line stays where no config sets a keep.
const HistoryKeep = 365 * 24 * time.Hour

// stale is the lines Prune drops and its arguments at now; hold is the SQL condition on an event row that keeps it.
func stale(now time.Time, keep, chatterKeep time.Duration, hold string) (where string, args []any) {
	chatter := Chatter()

	args = slices.Grow([]any{now.Add(-keep).Unix(), now.Add(-min(keep, chatterKeep)).Unix()}, len(chatter))
	for _, k := range chatter {
		args = append(args, k)
	}

	return `FROM event WHERE (at < ? OR (at < ? AND kind IN (?` + strings.Repeat(", ?", len(chatter)-1) + `)))
		AND ` + hold + `
		AND NOT (item != 0 AND item IN (SELECT id FROM item WHERE state NOT IN ('done', 'wontfix', 'merged')))
		AND NOT (task != '' AND task IN (SELECT key FROM task WHERE stage != 'done'))`, args
}

// Stale counts the lines Prune drops.
func Stale(ctx context.Context, db store.Querier, now time.Time, keep, chatter time.Duration, hold string) (int64, error) {
	where, args := stale(now, keep, chatter, hold)

	var n int64
	if err := db.QueryRowContext(ctx, `SELECT count(*) `+where, args...).Scan(&n); err != nil {
		return 0, fmt.Errorf("count stale journal: %w", err)
	}

	return n, nil
}

// Prune drops chatter past chatter and all past keep, but what hold, an unsettled item or a live task holds.
func Prune(ctx context.Context, db store.Querier, now time.Time, keep, chatter time.Duration, hold string) (int64, error) {
	where, args := stale(now, keep, chatter, hold)

	res, err := store.Exec(ctx, db, `DELETE `+where, args...)
	if err != nil {
		return 0, fmt.Errorf("prune journal: %w", err)
	}

	n, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("prune journal: %w", err)
	}

	return n, nil
}

// Log reads one database's journal.
type Log struct {
	DB store.Querier
}

// After is the events after seq, oldest first, at most limit.
func (l Log) After(ctx context.Context, seq int64, limit int) ([]Event, error) {
	return List(ctx, l.DB, &Query{After: seq, Limit: limit})
}

func (l Log) Last(ctx context.Context) (int64, error) { return Last(ctx, l.DB) }

func (l Log) List(ctx context.Context, q *Query) ([]Event, error) { return List(ctx, l.DB, q) }

func (l Log) Record(ctx context.Context, e *Event) (int64, error) { return Record(ctx, l.DB, e) }

func scan(s store.Scanner) (Event, error) {
	var (
		e       Event
		payload string
	)

	err := s.Scan(&e.Seq, &e.At, &e.Kind, &e.Actor, &e.Text, &e.Item, &e.Step, &e.Task, &e.Session, &payload)
	e.Payload = json.RawMessage(payload)

	return e, err
}
