// Package store is the store service a feature reaches the database and its backups through.
package store

import (
	"context"

	"patrol/internal/features"
	"patrol/internal/store"
)

// Querier is the database handle a service reads and writes through.
type Querier = store.Querier

// Backup writes the day's backup of the database at dbPath into dir and keeps the newest keep.
func Backup(ctx context.Context, dbPath, dir, day string, keep int) error {
	return store.Backup(ctx, dbPath, dir, day, keep)
}

// Compact vacuums db when at least minFree of it is free and returns its size before and after.
func Compact(ctx context.Context, db features.Conn, minFree float64) (before, after int64, err error) {
	return store.Compact(ctx, features.ServiceDB(db, features.Writes), minFree)
}

// OldBackups lists the backups in dir past the newest keep.
func OldBackups(dir string, keep int) ([]string, error) { return store.OldBackups(dir, keep) }

// PruneBackups deletes the backups in dir past the newest keep.
func PruneBackups(dir string, keep int) error { return store.PruneBackups(dir, keep) }

// Pruner drops the classes of a feature that its prune job owns.
type Pruner interface {
	Prune(ctx context.Context, feature string) error
}

// Maintenance is the database and file cleanup the store feature runs.
type Maintenance interface {
	// QuietSteps holds new steps while none is open; ok is false while one is, release ends the hold.
	QuietSteps(ctx context.Context) (release func(), ok bool, err error)
	// Cleanup drops the class arg names, or every class for "all", and vacuums the database.
	Cleanup(ctx context.Context, arg string) error
	// RefreshCleanup counts what Cleanup would drop from each class.
	RefreshCleanup(ctx context.Context) error
	// Reset drops the history down to the open work and restarts patrol.
	Reset(ctx context.Context) error
}
