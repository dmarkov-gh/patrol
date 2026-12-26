// Package db is the db feature: the loop that answers `patrol db`, off while no target is configured.
package db

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"

	"patrol/sdk"
	"patrol/sdk/db"
)

// Name is the db feature and JobQueries its loop.
const (
	Name       = "db"
	JobQueries = "db-queries"

	// CmdCancel is the page's Stop of a running query.
	CmdCancel = "db-cancel"
	// CmdClose is the page's Close of a kept access.
	CmdClose = "db-close"
	// KeyQueries is the board key of the targets and the queries.
	KeyQueries = "db_queries"

	kindQuery = "db.query"
	// shown is how many ended queries the block gets.
	shown = 20
)

var errNotRunning = errors.New("the database queries loop is not running")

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

	mu sync.Mutex
	// server is the loop's, nil while it does not run.
	server *db.Server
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
			Does: []string{"answers patrol db", "keeps tunnels open for a while", "ends leftover tunnels at start"}}},
		Commands: sdk.PageCommandsWith([]sdk.Arg{sdk.Field("id", sdk.ArgID)}, CmdCancel, CmdClose),
		Sections: []sdk.BoardSection{{Key: KeyQueries, Routes: []string{"patrol"}, Kinds: []string{kindQuery},
			View: (*QueriesView)(nil)}},
	}
}

// Module is Declaration with the loop's run, the page commands and the section's build set.
func (d *DB) Module() sdk.Module {
	m := Declaration()
	m.Jobs[0].Run = d.run
	m.Commands[0].Run = d.cancel
	m.Commands[1].Run = d.closeKept
	m.Sections[0].Build = func(ctx context.Context) (any, error) { return d.view(ctx) }

	return m
}

func (d *DB) run(ctx context.Context) error {
	path, err := d.socket()
	if err != nil {
		return err
	}

	server := db.New(d.sec.config(), d.h.Store(Name).Write(), &db.Options{
		Dir: filepath.Join(filepath.Dir(path), Name),
		Off: func(ctx context.Context) bool {
			_, off := sdk.FeatureUserOff(ctx, d.h.Store(Name).Read())[Name]

			return off
		},
		Fail:    func(ctx context.Context, err error) { d.h.Failf(ctx, JobQueries, "%v", err) },
		Changed: func() { d.h.Push(KeyQueries) },
	})

	d.serving(server)
	defer d.serving(nil)

	return server.Serve(ctx, path)
}

func (d *DB) serving(s *db.Server) {
	d.mu.Lock()
	defer d.mu.Unlock()

	d.server = s
}

func (d *DB) running() *db.Server {
	d.mu.Lock()
	defer d.mu.Unlock()

	return d.server
}

// cancel is the page's Stop; it does not wait for the query to end.
func (d *DB) cancel(ctx context.Context, arg string) (bool, error) {
	s, id, err := d.pick(arg)
	if err != nil {
		return false, err
	}

	_, err = s.Stop(ctx, id, "")

	return false, err
}

// closeKept is the page's Close; it does not wait for the tunnel to end.
func (d *DB) closeKept(_ context.Context, arg string) (bool, error) {
	s, id, err := d.pick(arg)
	if err != nil {
		return false, err
	}

	return false, s.Close(id)
}

// pick is the running server and the id a page command names.
func (d *DB) pick(arg string) (s *db.Server, id int64, err error) {
	if id, err = strconv.ParseInt(arg, 10, 64); err != nil {
		return nil, 0, fmt.Errorf("id: %w", err)
	}

	if s = d.running(); s == nil {
		return nil, 0, errNotRunning
	}

	return s, id, nil
}

func (d *DB) view(ctx context.Context) (*QueriesView, error) {
	queries, last, err := db.Recent(ctx, d.h.Store(Name).Read(), shown)
	if err != nil {
		return nil, err
	}

	v := &QueriesView{Targets: []TargetView{}, Open: []OpenView{}, Running: []QueryView{}, Last: []QueryView{}}

	if s := d.running(); s != nil {
		for _, o := range s.Opened() {
			v.Open = append(v.Open, OpenView{ID: o.ID, Target: o.Target, Session: o.Session, Who: o.Who, Until: o.Until.Unix()})
		}
	}

	running := map[string]int{}

	for i := range queries {
		q := &queries[i]
		row := QueryView{ID: q.ID, Call: q.Call, At: q.At, Target: q.Target, Who: q.Who, Session: q.Session, Task: q.Task,
			Status: q.Status, Wait: q.Wait, Run: q.Run, Rows: q.Rows}

		if q.Status == db.StatusRunning {
			name, _, _ := strings.Cut(q.Target, "/")
			running[name]++

			v.Running = append(v.Running, row)
		} else {
			v.Last = append(v.Last, row)
		}
	}

	for _, name := range slices.Sorted(maps.Keys(d.sec.Targets)) {
		t := d.sec.Targets[name]
		way := wayDirect

		switch {
		case t.Pod != nil:
			way = wayPod
		case t.SSH != nil:
			way = waySSH
		}

		v.Targets = append(v.Targets, TargetView{Name: name, Way: way, Running: running[name],
			Status: last[name].Status, At: last[name].At})
	}

	return v, nil
}
