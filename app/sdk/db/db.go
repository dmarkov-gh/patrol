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
)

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
