package cmux

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"patrol/internal/checks"
	"patrol/internal/dashboard"
	"patrol/internal/dispatch"
	"patrol/internal/paths"
	"patrol/internal/session"
	"patrol/internal/store/storetest"
	"patrol/sdk"
)

// fakeHost is the core the module reads: the sessions are real, the rest records what the module did.
type fakeHost struct {
	sessions *session.Sessions
	board    *dashboard.Keeper

	mu       sync.Mutex
	ran      []string
	inferred map[string]int64
	journal  []string
}

var (
	errNone         = errors.New("none")
	errStreamClosed = errors.New("event stream closed")
)

func newFakeHost(t *testing.T) *fakeHost {
	t.Helper()

	dir := t.TempDir()
	pp := &paths.Paths{Root: dir, Work: filepath.Join(dir, "_work"), Run: filepath.Join(dir, ".run"), DB: filepath.Join(dir, "patrol.db")}

	db, err := storetest.Open(t, pp)
	if err != nil {
		t.Fatal(err)
	}

	return &fakeHost{sessions: session.New(pp, db), board: dashboard.NewKeeper("", nil, nil), inferred: map[string]int64{}}
}

func (h *fakeHost) Store(string) *sdk.Store {
	return nil
}
func (*fakeHost) CheckRegistry() *checks.Registry                { return nil }
func (*fakeHost) Ready(string) bool                              { return true }
func (*fakeHost) Failf(context.Context, string, string, ...any)  {}
func (*fakeHost) Dismiss(string)                                 {}
func (*fakeHost) Push(...string)                                 {}
func (*fakeHost) ApplyChecks(context.Context, time.Time) error   { return nil }
func (h *fakeHost) Board() *dashboard.Keeper                     { return h.board }
func (*fakeHost) Workspace() string                              { return "P" }
func (*fakeHost) PageURL() string                                { return "" }
func (h *fakeHost) Sessions() *session.Sessions                  { return h.sessions }
func (h *fakeHost) Journal(_ context.Context, _, _, text string) { h.note(&h.journal, text) }
func (h *fakeHost) RunNow(ids ...string)                         { h.note(&h.ran, ids...) }

func (h *fakeHost) MarkInferred(name string, at int64) {
	h.mu.Lock()
	defer h.mu.Unlock()

	h.inferred[name] = at
}

func (h *fakeHost) note(list *[]string, items ...string) {
	h.mu.Lock()
	defer h.mu.Unlock()

	*list = append(*list, items...)
}

func (h *fakeHost) snapshot(list *[]string) []string {
	h.mu.Lock()
	defer h.mu.Unlock()

	return slices.Clone(*list)
}

func (h *fakeHost) inferredOf(name string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()

	_, ok := h.inferred[name]

	return ok
}

// idleFor returns the millisecond stamp of d ago.
func idleFor(d time.Duration) int64 { return time.Now().Add(-d).UnixMilli() }

func TestTurnStart(t *testing.T) {
	t.Parallel()

	rec := func(life string, at float64) *hookSession { return &hookSession{AgentLifecycle: life, UpdatedAt: at} }

	for _, c := range []struct {
		name string
		s    session.Session
		h    *hookSession
		want bool
	}{
		{"running after idle", session.Session{BusyAt: 1000, IdleAt: 2000}, rec("running", 3), true},
		{"needs input after idle", session.Session{BusyAt: 1000, IdleAt: 2000}, rec("needsInput", 3), true},
		{"record before idle", session.Session{BusyAt: 1000, IdleAt: 4000}, rec("running", 3), false},
		{"already busy", session.Session{BusyAt: 3000, IdleAt: 2000}, rec("running", 3), false},
		{"idle lifecycle", session.Session{IdleAt: 2000}, rec("idle", 3), false},
		{"settled record", session.Session{BusyAt: 1000, IdleAt: 2000}, &hookSession{AgentLifecycle: "running", UpdatedAt: 3, TurnSettled: true}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			at, ok := turnStart(&c.s, c.h)
			if ok != c.want || at != 3000 {
				t.Fatalf("%d %v", at, ok)
			}
		})
	}
}

// putSession stores a running planner KEY with the stamps of s.
func putSession(t *testing.T, h *fakeHost, s *session.Session) {
	t.Helper()

	s.Name, s.Kind, s.Task, s.Workspace, s.Surface, s.State = "KEY", session.KindPlanner, "KEY", "ws", "sf", session.StateRunning
	if err := h.sessions.Put(t.Context(), s); err != nil {
		t.Fatal(err)
	}
}

// A turn a hook marked busy stays busy as cmux's record advances: no inferred stamp, no journal line.
func TestStampMissedTurnHookConfirmed(t *testing.T) {
	t.Parallel()

	h := newFakeHost(t)
	c := New(h, Config{})

	putSession(t, h, &session.Session{BusyAt: idleFor(20 * time.Minute), IdleAt: idleFor(time.Hour)})

	s := session.Session{Name: "KEY", Task: "KEY", BusyAt: idleFor(20 * time.Minute), IdleAt: idleFor(time.Hour)}

	for range 2 {
		last := &hookSession{UpdatedAt: float64(time.Now().Unix()), AgentLifecycle: lifeRunning, HookEventName: "PreToolUse"}
		if err := c.stampMissedTurn(t.Context(), &s, last); err != nil {
			t.Fatal(err)
		}
	}

	if h.inferredOf("KEY") {
		t.Error("a hook-confirmed turn got an inferred stamp")
	}

	if n := len(h.snapshot(&h.journal)); n != 0 {
		t.Errorf("journaled %d inferred stamps for a hook-confirmed turn, want 0", n)
	}
}

// A turn the hooks missed is stamped and journaled once.
func TestStampMissedTurnInferred(t *testing.T) {
	t.Parallel()

	h := newFakeHost(t)
	c := New(h, Config{})

	putSession(t, h, &session.Session{BusyAt: idleFor(2 * time.Hour), IdleAt: idleFor(time.Hour)})

	s := session.Session{Name: "KEY", Task: "KEY", BusyAt: idleFor(2 * time.Hour), IdleAt: idleFor(time.Hour)}
	last := &hookSession{UpdatedAt: float64(time.Now().Unix()), AgentLifecycle: lifeRunning}

	if err := c.stampMissedTurn(t.Context(), &s, last); err != nil {
		t.Fatal(err)
	}

	if !h.inferredOf("KEY") {
		t.Error("a missed turn got no inferred stamp")
	}

	if got := h.snapshot(&h.journal); len(got) != 1 || got[0] != "busy_at set from a cmux record, not a hook: KEY" {
		t.Errorf("journaled %q, want one inferred stamp", got)
	}
}

// feedLoop has the loop see the focused workspace and then events, and ends the loop once they are sent.
func feedLoop(c *Cmux, cancel context.CancelFunc, focused string, events [][2]string) {
	c.current = func(context.Context) (string, error) { return focused, nil }
	c.stream = func(_ context.Context, _ []string, fn func(name, workspace string)) error {
		for _, e := range events {
			fn(e[0], e[1])
		}

		cancel()

		return nil
	}
}

func TestSubscribeFansOutEvents(t *testing.T) {
	t.Parallel()

	h := newFakeHost(t)
	c := New(h, Config{})
	ctx, cancel := context.WithCancel(t.Context())

	var selected, closed []Event

	c.Subscribe([]string{Selected}, func(_ context.Context, ev Event) { selected = append(selected, ev) })
	c.Subscribe([]string{SurfaceClosed, WorkspaceClosed}, func(_ context.Context, ev Event) { closed = append(closed, ev) })

	feedLoop(c, cancel, "W0", [][2]string{{Selected, "W1"}, {SurfaceClosed, "W1"}, {"agent.turn.started", "W2"}, {WorkspaceClosed, "W3"}})
	c.events(ctx)

	if want := []Event{{Name: Selected, Workspace: "W0", Seed: true}, {Name: Selected, Workspace: "W1"}}; !slices.Equal(selected, want) {
		t.Errorf("selected subscriber got %+v, want %+v", selected, want)
	}

	if want := []Event{{Name: SurfaceClosed, Workspace: "W1"}, {Name: WorkspaceClosed, Workspace: "W3"}}; !slices.Equal(closed, want) {
		t.Errorf("closed subscriber got %+v, want %+v", closed, want)
	}
}

func TestSettledDebouncesABurst(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		name  string
		event string
		stale bool
	}{
		{"workspace event", "workspace.created", true},
		{"agent event", "agent.state.changed", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			h := newFakeHost(t)

			synctest.Test(t, func(t *testing.T) {
				cm := New(h, Config{})
				cm.debounce = 20 * time.Millisecond
				ctx, cancel := context.WithCancel(t.Context())

				var settled atomic.Int32

				cm.OnSettled(func() { settled.Add(1) })

				feedLoop(cm, cancel, "", [][2]string{{c.event, "W"}, {c.event, "W"}, {c.event, "W"}})
				cm.events(ctx)
				time.Sleep(10 * cm.debounce)
				synctest.Wait()

				if n := settled.Load(); n != 1 {
					t.Errorf("settled %d times, want once", n)
				}

				if got := h.snapshot(&h.ran); !slices.Equal(got, []string{dispatch.JobWorkspacesDock}) {
					t.Errorf("ran %q, want the workspaces job once", got)
				}

				if got := cm.dockStale.Load(); got != c.stale {
					t.Errorf("Dock stale %v, want %v", got, c.stale)
				}
			})
		})
	}
}

func TestEventsFailureLevel(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name          string
		lives         []time.Duration // how long each stream lives before it fails; a negative one returns nil
		warns, errors int
	}{
		{"one drop", []time.Duration{0}, 1, 0},
		{"two in a row", []time.Duration{0, 0}, 2, 0},
		{"three in a row", []time.Duration{0, 0, 0}, 2, 1},
		{"four in a row", []time.Duration{0, 0, 0, 0}, 2, 2},
		{"a stable stream restarts the count", []time.Duration{0, 0, 30 * time.Millisecond, 0}, 4, 0},
		{"a clean end restarts the count", []time.Duration{0, 0, -1, 0, 0}, 4, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			h := newFakeHost(t)

			var buf bytes.Buffer

			h.board.SetLogger(slog.New(slog.NewTextHandler(&buf, nil)))

			c := New(h, Config{})
			c.retry, c.stable = time.Millisecond, 20*time.Millisecond
			c.current = func(context.Context) (string, error) { return "", errNone }

			ctx, cancel := context.WithCancel(t.Context())

			n := 0
			c.stream = func(context.Context, []string, func(string, string)) error {
				if n == len(tc.lives) {
					cancel()

					return nil
				}

				live := tc.lives[n]
				n++

				if live > 0 {
					time.Sleep(live)
				}

				if live < 0 {
					return nil
				}

				return errStreamClosed
			}

			c.events(ctx)

			out := buf.String()
			if w, e := strings.Count(out, "level=WARN"), strings.Count(out, "level=ERROR"); w != tc.warns || e != tc.errors {
				t.Errorf("%d warnings and %d errors, want %d and %d:\n%s", w, e, tc.warns, tc.errors, out)
			}
		})
	}
}

func TestConfigPacesUsed(t *testing.T) {
	t.Parallel()

	c := New(newFakeHost(t), Config{EventsRetry: 7 * time.Second, DockEvery: 9 * time.Minute})

	if c.retry != 7*time.Second || c.cfg.DockEvery != 9*time.Minute {
		t.Errorf("retry %v, dock_every %v; want 7s, 9m", c.retry, c.cfg.DockEvery)
	}
}
