// Package db is the db feature: the loop that answers `patrol db`, off while no target is configured.
package db

import (
	"context"
	"path/filepath"

	"patrol/sdk"
	"patrol/sdk/db"
)

// Name is the db feature and JobQueries its loop.
const (
	Name       = "db"
	JobQueries = "db-queries"

	kindQuery = "db.query"
)

// Row is the feature's built-in row.
func Row() sdk.Entry {
	const order = 125

	return sdk.Entry{
		Caps:      []sdk.Capability{sdk.CapStoreOwn, sdk.CapStoreRead},
		Order:     order,
		What:      "Read-only SQL queries on the site's databases, one at a time through patrol db, each in the journal",
		Icon:      sdk.IconFileText,
		Publishes: []sdk.Publish{{Kind: kindQuery, Keys: []string{"target", "status"}}},
		Grants: []sdk.Grant{{Verb: "db", To: []string{
			sdk.GrantSession(sdk.SessionPlanner), sdk.GrantSession(sdk.SessionChat), sdk.GrantSession(sdk.SessionRollout),
			sdk.GrantSeat("sage", Name),
		}}},
		Seats: []sdk.Seat{{Agent: "sage"}},
	}
}

// DB is the module over h; socket is the path it answers on, beside which it keeps the files of open tunnels.
type DB struct {
	h      sdk.CoreHost
	sec    *Section
	socket func() (string, error)
}

// New is the module over h; a nil sec is the default section, which names no target.
func New(h sdk.CoreHost, sec *Section, socket func() (string, error)) *DB {
	if sec == nil {
		sec = DefaultSection()
	}

	return &DB{h: h, sec: sec, socket: socket}
}

// Declaration is the module with no run bound.
func Declaration() sdk.Module {
	return sdk.Module{Name: Name, Feature: Row(), Section: func() any { return DefaultSection() },
		Jobs: []sdk.Job{{ID: JobQueries, Rank: 455, Class: sdk.JobClassLoop, Label: "Database queries",
			Does: []string{"answers patrol db", "opens a tunnel for each query", "ends leftover tunnels at start"}}},
	}
}

// Module is Declaration with the loop's run set.
func (d *DB) Module() sdk.Module {
	m := Declaration()
	m.Jobs[0].Run = d.run

	return m
}

func (d *DB) run(ctx context.Context) error {
	path, err := d.socket()
	if err != nil {
		return err
	}

	return db.New(d.sec.config(), d.h.Store(Name).Write(), &db.Options{
		Dir: filepath.Join(filepath.Dir(path), Name),
		Off: func(ctx context.Context) bool {
			_, off := sdk.FeatureUserOff(ctx, d.h.Store(Name).Read())[Name]

			return off
		},
		Fail: func(ctx context.Context, err error) { d.h.Failf(ctx, JobQueries, "%v", err) },
	}).Serve(ctx, path)
}
