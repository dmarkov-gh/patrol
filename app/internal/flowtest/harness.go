package flowtest

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"patrol/internal/awake"
	"patrol/internal/engine"
	"patrol/internal/flow"
	"patrol/internal/paths"
	"patrol/internal/proc"
	"patrol/internal/proposal"
	"patrol/internal/store/storetest"
	"patrol/internal/tracker"
)

// Harness is an engine on a copy of the template, a test database, fake sessions and stubs; a flow's tests register
// their flow with E.Handle.
type Harness struct {
	E     *engine.Engine
	F     *Sessions
	St    *Stubs
	Root  string
	Paths *paths.Paths
	T     *tracker.Store

	db *sql.DB
}

// New is a harness whose engine is built on c, its nil deps on the harness's stubs; nil c is an empty config.
func New(tb testing.TB, c *engine.Config) *Harness {
	tb.Helper()

	root := tb.TempDir()
	if err := os.CopyFS(root, os.DirFS(template.Repo)); err != nil {
		tb.Fatal(err)
	}

	p := &paths.Paths{Root: root, Work: filepath.Join(root, "_work"), Run: filepath.Join(root, ".run"),
		DB: filepath.Join(tb.TempDir(), "patrol.db")}

	db, err := storetest.Open(tb, p)
	if err != nil {
		tb.Fatal(err)
	}

	f := &Sessions{TB: tb, Host: proc.NewTestHost(), Answers: map[string]func(string) (engine.Answer, func()){}}
	runs := &taskRuns{m: map[string]tracker.Run{}}
	st := &Stubs{OnSettings: func(string) (string, error) { return "settings.json", nil }, OnTaskRun: runs.get,
		OnSetTaskRun: runs.set}

	h := &Harness{F: f, St: st, Root: root, Paths: p, T: tracker.New(db), db: db}
	h.E = h.build(c)

	return h
}

// Restart is a new engine on c over h's paths, database, sessions and stubs, as patrol after a restart.
func (h *Harness) Restart(c *engine.Config) *Harness {
	again := *h
	again.E = h.build(c)

	return &again
}

// Ticks runs n ticks under HostCtx, each followed by its flights.
func (h *Harness) Ticks(tb testing.TB, n int) {
	tb.Helper()

	h.TicksIn(h.HostCtx(tb), tb, n)
}

// TicksIn is Ticks under ctx.
func (h *Harness) TicksIn(ctx context.Context, tb testing.TB, n int) {
	tb.Helper()

	for range n {
		h.E.Tick(ctx)
		h.E.Flights().Wait()
	}
}

// HostCtx is tb.Context() with the one proc.Host of the fake sessions, so its git checks stay cached between calls.
func (h *Harness) HostCtx(tb testing.TB) context.Context {
	tb.Helper()

	return proc.With(tb.Context(), h.F.Host)
}

// Take takes the part or review i as the user does and waits for its checkout; an error fails tb.
func (h *Harness) Take(tb testing.TB, i *tracker.Item) {
	tb.Helper()

	mu, _ := h.E.Locks()

	mu.Lock()
	err := h.E.TakeUser(tb.Context(), i)
	mu.Unlock()

	if err != nil {
		tb.Fatal(err)
	}

	h.E.Flights().Wait()
}

// StopOpen stops the open step, ends it as end says and puts the item back to work, as the user's skip does.
func (h *Harness) StopOpen() engine.StopOpen {
	return func(ctx context.Context, i *tracker.Item, open *tracker.Step, end *tracker.End) error {
		if _, err := h.E.StopStep(ctx, open, end); err != nil {
			return err
		}

		return flow.BackToWork(ctx, h.T, i)
	}
}

func (h *Harness) build(c *engine.Config) *engine.Engine {
	cfg := engine.Config{}
	if c != nil {
		cfg = *c
	}

	cfg.Board, cfg.Gates, cfg.Asks, cfg.Steps = orStub(cfg.Board, h.St), orStub(cfg.Gates, h.St), orStub(cfg.Asks, h.St),
		orStub(cfg.Steps, h.St)
	cfg.Tunables = cfg.Tunables.WithDefaults(&engine.Tunables{ShipTimeout: engine.FlightTimeout, LimitGrace: engine.LimitGrace})

	if cfg.Awake == nil {
		cfg.Awake = awake.NewKeeper(func(int) (func(), error) { return func() {}, nil })
	}

	e := engine.Build(h.Paths, h.T, h.F, &cfg)
	e.EndWait = time.Hour
	e.SetProposals(proposal.New(h.db))

	return e
}

// orStub is d, else the harness's stubs.
func orStub[D comparable](d D, st *Stubs) D {
	var zero D
	if d != zero {
		return d
	}

	s, _ := any(st).(D)

	return s
}

// taskRuns keeps the tests' task runs in memory.
type taskRuns struct {
	mu sync.Mutex
	m  map[string]tracker.Run
}

func (c *taskRuns) get(_ context.Context, task string) tracker.Run {
	c.mu.Lock()
	defer c.mu.Unlock()

	return c.m[task]
}

func (c *taskRuns) set(_ context.Context, task string, run tracker.Run) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.m[task] = run

	return nil
}
