// Package mrs is the MR service a feature follows MRs and their events through.
package mrs

import (
	"context"
	"database/sql"
	"time"

	"patrol/internal/features"
	"patrol/internal/forge"
	"patrol/internal/mrwatch"
	"patrol/internal/store"
)

type (
	// Output is what one run of the MR watch saw.
	Output = mrwatch.Output
	// TaskOut is one task's news.
	TaskOut = mrwatch.TaskOut
	// MR is one watched MR.
	MR = mrwatch.MR
)

// The MR states.
const (
	StateOpened = mrwatch.StateOpened
	StateMerged = mrwatch.StateMerged
)

// The statuses of a pipeline not yet over.
const (
	StatusRunning = forge.StatusRunning
	StatusPending = forge.StatusPending
	StatusCreated = forge.StatusCreated
)

// EventRetention is how long a seen event stays by default.
const EventRetention = mrwatch.EventRetention

// StaleEvents counts the events PruneEvents deletes.
func StaleEvents(ctx context.Context, db features.Conn, goneGrace time.Duration, now time.Time, keep time.Duration) (int64, error) {
	return mrwatch.NewRepository(features.ServiceDB(db, features.Reads)).WithGoneGrace(goneGrace).StaleEvents(ctx, now, keep)
}

// PruneEvents deletes the seen events past keep and those of a task with no row for goneGrace.
func PruneEvents(ctx context.Context, db features.Conn, goneGrace time.Duration, now time.Time, keep time.Duration) error {
	rw := features.ServiceDB(db, features.Deletes)
	repo := mrwatch.NewRepository(rw).WithGoneGrace(goneGrace)

	return store.Tx(ctx, rw, func(ctx context.Context, tx *sql.Tx) error { return repo.Prune(ctx, tx, now, keep) })
}
