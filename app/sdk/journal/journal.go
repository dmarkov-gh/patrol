// Package journal is the journal service a feature records and reads events through.
package journal

import (
	"context"
	"encoding/json"
	"time"

	"patrol/internal/features"
	"patrol/internal/journal"
	"patrol/internal/store"
)

type (
	// Event is one journal row.
	Event = journal.Event
	// Query selects journal rows.
	Query = journal.Query
	// Querier is the database handle the service reads and writes through.
	Querier = store.Querier
)

// The kinds of a say and a queued say.
const (
	Say       = journal.Say
	SayQueued = journal.SayQueued
)

// List returns the rows q selects.
func List(ctx context.Context, db Querier, q *Query) ([]Event, error) {
	return journal.List(ctx, features.Service(db, features.Reads), q)
}

// Last is the newest row's seq.
func Last(ctx context.Context, db Querier) (int64, error) {
	return journal.Last(ctx, features.Service(db, features.Reads))
}

// LastCall is the newest call row's seq.
func LastCall(ctx context.Context, db Querier) (int64, error) {
	return journal.LastCall(ctx, features.Service(db, features.Reads))
}

// CallEvents returns the call rows after seq, at most limit, and the last seq.
func CallEvents(ctx context.Context, db Querier, after int64, limit int) (list []Event, last int64, err error) {
	return journal.CallEvents(ctx, features.Service(db, features.Reads), after, limit)
}

// Stale counts the rows Prune would delete.
func Stale(ctx context.Context, db Querier, now time.Time, keep, chatter time.Duration, hold string) (int64, error) {
	return journal.Stale(ctx, features.Service(db, features.Reads), now, keep, chatter, hold)
}

// Prune deletes the rows older than keep, chatter kinds older than chatter.
func Prune(ctx context.Context, db Querier, now time.Time, keep, chatter time.Duration, hold string) (int64, error) {
	return journal.Prune(ctx, features.Service(db, features.Deletes), now, keep, chatter, hold)
}

// Record stores e and returns its seq.
func Record(ctx context.Context, db Querier, e *Event) (int64, error) {
	return journal.Record(ctx, features.Service(db, features.Writes), e)
}

// JSON is v as a payload.
func JSON(v any) json.RawMessage { return journal.JSON(v) }

// Recorder records text under a kind and key.
type Recorder interface {
	Journal(ctx context.Context, kind, key, text string)
}
