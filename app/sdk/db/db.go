// Package db is the db service a feature answers `patrol db` through and prunes its rows with.
package db

import (
	"context"

	"patrol/internal/db"
	"patrol/internal/features"
)

type (
	// Target is one Postgres database and the way to it.
	Target = db.Target
	// Config is the targets and the limits.
	Config = db.Config
	// Options are what the server takes of the loop.
	Options = db.Options
	// Server answers the queries.
	Server = db.Server
	// Open is a target's access kept for one session.
	Open = db.Open
	// Query is one journaled query.
	Query = db.Query
	// Last is the newest query of one target name.
	Last = db.Last
)

// StatusRunning is the status of a query still at work.
const StatusRunning = db.StatusRunning

// Recent is every running query and the newest n ended ones, and the newest query of each target name.
func Recent(ctx context.Context, conn features.Conn, n int) (queries []Query, last map[string]Last, err error) {
	repo := db.NewRepository(features.ServiceDB(conn, features.Reads))

	if queries, err = repo.Queries(ctx, n); err != nil {
		return nil, nil, err
	}

	last, err = repo.LastByTarget(ctx)

	return queries, last, err
}

// New is the server of c's targets, journaling into conn.
func New(c *Config, conn features.Conn, o *Options) *Server {
	return db.New(c, features.ServiceDB(conn, features.Writes), o)
}

// Stale counts the query rows Prune would delete.
func Stale(ctx context.Context, conn features.Conn, before int64) (int64, error) {
	return db.NewRepository(features.ServiceDB(conn, features.Reads)).Stale(ctx, before)
}

// Prune deletes the query rows before before.
func Prune(ctx context.Context, conn features.Conn, before int64) (int64, error) {
	return db.NewRepository(features.ServiceDB(conn, features.Deletes)).Prune(ctx, before)
}
