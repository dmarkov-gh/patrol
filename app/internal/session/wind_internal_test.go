package session

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"patrol/internal/cmux"
	"patrol/internal/paths"
	"patrol/internal/store/storetest"
)

// fake plays the claude sessions of a test: live ones run, an asked one saves unless mute, a ready one ends its turn;
// a deaf one cannot be messaged.
type fake struct {
	m      *Sessions
	mu     sync.Mutex
	live   map[string]bool
	mute   map[string]bool
	deaf   map[string]bool
	events []string
	ended  map[string]bool
}

func newFake(t *testing.T) *fake {
	t.Helper()

	dir := t.TempDir()
	p := &paths.Paths{Root: dir, Work: filepath.Join(dir, "_work"), Run: filepath.Join(dir, ".run"), DB: filepath.Join(dir, "patrol.db")}

	db, err := storetest.Open(t, p)
	if err != nil {
		t.Fatal(err)
	}

	f := &fake{m: New(p, db).WithRoles(testRoles), live: map[string]bool{}, mute: map[string]bool{}, deaf: map[string]bool{}, ended: map[string]bool{}}
	f.m.windPoll = 5 * time.Millisecond
	f.m.waits.Start = 50 * time.Millisecond
	unstubbed := func(seam string) error { return fmt.Errorf("%w: %s not stubbed", errCmux, seam) }

	f.m.create = func(context.Context, *cmux.NewWorkspace) (string, error) { return "", unstubbed("create") }
	f.m.surfaces = func(context.Context, string) ([]cmux.Surface, error) { return nil, unstubbed("surfaces") }
	f.m.show = func(context.Context, string) ([]cmux.Surface, error) { return nil, unstubbed("show") }
	f.m.focusTab = func(context.Context, string, string) error { return unstubbed("focusTab") }
	f.m.alive = func(s *Session) bool {
		f.mu.Lock()
		defer f.mu.Unlock()

		return f.live[s.Name]
	}
	f.m.message = func(_ context.Context, ws, from, _ string) error {
		name := strings.TrimPrefix(ws, "ws:")
		f.log("say " + name)

		if f.deaf[name] && from == "patrol" {
			return errors.New("unreachable")
		}

		return nil
	}
	f.m.kill = func(ctx context.Context, name string) error {
		f.mu.Lock()
		f.live[name] = false
		f.mu.Unlock()
		f.log("kill " + name)

		return f.m.Ended(ctx, name)
	}

	return f
}

func (f *fake) log(e string) {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.events = append(f.events, e)
}

// put records a running session; busy has a prompt newer than its last turn end.
func (f *fake) put(t *testing.T, s Session, alive, busy bool) { //nolint:gocritic // copy is intended: state is set on it
	t.Helper()

	s.State, s.Workspace, s.StartedAt, s.BusyAt, s.IdleAt = StateRunning, "ws:"+s.Name, 1, 1, 2
	if busy {
		s.BusyAt = 3
	}

	if err := f.m.Put(t.Context(), &s); err != nil {
		t.Fatal(err)
	}

	f.live[s.Name] = alive
}

// play saves the asked sessions that are not mute and ends the turns of ready ones, as their hooks would.
func (f *fake) play(ctx context.Context) {
	for ctx.Err() == nil {
		list, _ := f.m.List(ctx, `wind IN (?, ?)`, WindAsked, WindReady)
		for _, s := range list { //nolint:gocritic // copy is intended
			switch {
			case s.Wind == WindAsked && !f.mute[s.Name]:
				_, _ = f.m.Saved(ctx, s.Name)
			case s.Wind == WindReady:
				_ = f.m.TurnEnded(ctx, &s)
			}
		}

		time.Sleep(time.Millisecond)
	}
}

func (f *fake) wind(ctx context.Context, names ...string) error {
	return f.m.Wind(ctx, names, func(s Session, midTurn bool) {
		f.mu.Lock()
		defer f.mu.Unlock()

		f.ended[s.Name] = midTurn
	})
}

func (f *fake) index(e string) int {
	f.mu.Lock()
	defer f.mu.Unlock()

	return slices.Index(f.events, e)
}

func (f *fake) wait(name, wind string) bool {
	for range 5000 {
		if s, _ := f.m.Get(context.Background(), name); s != nil && s.Wind == wind {
			return true
		}

		time.Sleep(time.Millisecond)
	}

	return false
}

// A turn cmux saw start stamps busy_at, but never lowers it nor lands before a later Stop.
func TestTurnSeen(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	ctx := t.Context()

	f.put(t, Session{Name: "KEY", Kind: KindPlanner, Task: "KEY"}, true, false)
	_ = f.m.Set(ctx, "KEY", map[string]any{"busy_at": 1000, "idle_at": 2000})

	for _, c := range []struct {
		name       string
		at, wantAt int64
		moved      bool
	}{
		{"before the stop", 1500, 1000, false},
		{"after the stop", 3000, 3000, true},
		{"older than busy", 2500, 3000, false},
	} {
		moved, err := f.m.TurnSeen(ctx, "KEY", c.at)
		if err != nil {
			t.Fatal(err)
		}

		if moved != c.moved {
			t.Errorf("%s: moved %v, want %v", c.name, moved, c.moved)
		}

		if s, _ := f.m.Get(ctx, "KEY"); s.BusyAt != c.wantAt {
			t.Errorf("%s: busy_at %d", c.name, s.BusyAt)
		}
	}
}

// A stop sends an on-call the planner, which has no tab, no message and ends it.
func TestWindEndsOnCallWithoutMessage(t *testing.T) {
	t.Parallel()
	f := newFake(t)

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	f.put(t, Session{Name: "KEY", Kind: KindPlanner, Task: "KEY"}, true, false)

	if err := f.m.Set(ctx, "KEY", map[string]any{colWorkspace: ""}); err != nil {
		t.Fatal(err)
	}

	if err := f.wind(ctx, "KEY"); err != nil {
		t.Fatal(err)
	}

	if f.index("say KEY") >= 0 || f.index("kill KEY") < 0 {
		t.Errorf("events %v", f.events)
	}

	if s, _ := f.m.Get(ctx, "KEY"); s.State != StateEnded {
		t.Errorf("state %s", s.State)
	}
}

// A stop ends idle sessions at once and has busy ones save first.
func TestWindCascade(t *testing.T) {
	t.Parallel()
	f := newFake(t)

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	f.put(t, Session{Name: "KEY", Kind: KindPlanner, Task: "KEY"}, true, false)
	f.put(t, Session{Name: "KEY:busy", Kind: KindChat, Task: "KEY"}, true, true)
	f.put(t, Session{Name: "KEY:idle", Kind: KindChat, Task: "KEY"}, true, false)
	f.put(t, Session{Name: "KEY:dead", Kind: KindChat, Task: "KEY"}, false, true)

	go f.play(ctx)

	err := f.wind(ctx, "KEY", "KEY:busy", "KEY:idle", "KEY:dead")
	if err != nil {
		t.Fatal(err)
	}

	for _, e := range []string{"kill KEY:dead", "kill KEY:idle", "say KEY:busy", "kill KEY:busy", "say KEY", "kill KEY"} {
		if f.index(e) < 0 {
			t.Errorf("no %q in %v", e, f.events)
		}
	}

	checkEndedClean(t, f.ended)

	list, _ := f.m.List(ctx, `state = ? OR wind != ''`, StateRunning)
	if len(list) != 0 {
		t.Errorf("left running or marked: %+v", list)
	}
}

// checkEndedClean: the cascade ended three sessions, the dead one aside, none mid-turn.
func checkEndedClean(t *testing.T, ended map[string]bool) {
	t.Helper()

	for name, cut := range ended {
		if cut {
			t.Errorf("%s cut mid-turn", name)
		}
	}

	if _, ok := ended["KEY:dead"]; ok || len(ended) != 3 {
		t.Errorf("ended %v", ended)
	}
}

// A session that never saves ends on force, reported as cut mid-turn.
func TestWindForce(t *testing.T) {
	t.Parallel()
	f := newFake(t)

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	f.put(t, Session{Name: "KEY:w", Kind: KindChat, Task: "KEY"}, true, true)
	f.mute["KEY:w"] = true

	go f.play(ctx)
	go func() {
		if !f.wait("KEY:w", WindAsked) {
			t.Error("never asked")
		}

		if n, err := f.m.Force(ctx, []string{"KEY:w", "KEY:other"}); n != 1 || err != nil {
			t.Errorf("force: %d %v", n, err)
		}
	}()

	if err := f.wind(ctx, "KEY:w"); err != nil {
		t.Fatal(err)
	}

	if cut, ok := f.ended["KEY:w"]; !ok || !cut {
		t.Errorf("ended %v", f.ended)
	}
}

// A session the message cannot reach ends at its turn end without saving.
func TestWindUnreachable(t *testing.T) {
	t.Parallel()
	f := newFake(t)

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	f.put(t, Session{Name: "KEY:w", Kind: KindChat, Task: "KEY"}, true, true)
	f.deaf["KEY:w"], f.mute["KEY:w"] = true, true

	go f.play(ctx)

	if err := f.wind(ctx, "KEY:w"); err != nil {
		t.Fatal(err)
	}

	if cut, ok := f.ended["KEY:w"]; !ok || cut {
		t.Errorf("ended %v", f.ended)
	}
}

// A plain agent chat is asked for no `session saved` and ends at its turn end; a worktree chat still is.
func TestWindAgentChat(t *testing.T) {
	t.Parallel()
	f := newFake(t)

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	f.m.HandInSchema = func(_ context.Context, agent string) string {
		if agent == "renovator" {
			return "{}"
		}

		return ""
	}

	f.put(t, Session{Name: "chat-agent-renovator", Kind: KindChat}, true, true)
	f.put(t, Session{Name: "chat-agent-coder", Kind: KindChat}, true, true)

	go f.play(ctx)

	if err := f.wind(ctx, "chat-agent-renovator", "chat-agent-coder"); err != nil {
		t.Fatal(err)
	}

	if f.index("say chat-agent-renovator") >= 0 || f.index("say chat-agent-coder") < 0 {
		t.Errorf("events %v", f.events)
	}

	if cut, ok := f.ended["chat-agent-renovator"]; !ok || cut {
		t.Errorf("ended %v", f.ended)
	}
}

// A cancelled stop lets its sessions go: they keep running, unmarked.
func TestWindCancel(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	ctx, cancel := context.WithCancel(t.Context())

	f.put(t, Session{Name: "KEY:w", Kind: KindChat, Task: "KEY"}, true, true)

	go func() {
		if !f.wait("KEY:w", WindAsked) {
			t.Error("never asked")
		}

		cancel()
	}()

	if err := f.wind(ctx, "KEY:w"); !errors.Is(err, context.Canceled) {
		t.Fatalf("err %v", err)
	}

	s, _ := f.m.Get(t.Context(), "KEY:w")
	if s.State != StateRunning || s.Wind != "" || f.index("kill KEY:w") >= 0 {
		t.Errorf("after cancel %+v, %v", s, f.events)
	}
}

// Messages to a session a stop holds wait until the hold ends.
func TestSayWaitsWhileHeld(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	ctx := t.Context()

	f.put(t, Session{Name: "KEY", Kind: KindPlanner, Task: "KEY"}, true, false)

	if err := f.m.Set(ctx, "KEY", map[string]any{"wind": WindHeld}); err != nil {
		t.Fatal(err)
	}

	if now, err := f.m.Say(ctx, "KEY", "KEY:w", "KEY:w done"); err != nil || now {
		t.Fatalf("say: now %v, err %v", now, err)
	}

	if err := f.m.Deliver(ctx); err != nil || f.index("say KEY") >= 0 {
		t.Fatalf("delivered while held: %v %v", err, f.events)
	}

	if err := f.m.Set(ctx, "KEY", map[string]any{"wind": ""}); err != nil {
		t.Fatal(err)
	}

	if err := f.m.Deliver(ctx); err != nil || f.index("say KEY") < 0 {
		t.Errorf("not delivered after the hold: %v %v", err, f.events)
	}
}

// Held lists the running sessions with a stop mark and drops the marks of the others.
func TestHeld(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	ctx := t.Context()

	f.put(t, Session{Name: "KEY", Kind: KindPlanner, Task: "KEY"}, true, false)
	f.put(t, Session{Name: "KEY:w", Kind: KindChat, Task: "KEY"}, true, false)
	f.put(t, Session{Name: "KEY:gone", Kind: KindChat, Task: "KEY"}, true, false)

	for name, wind := range map[string]string{"KEY": WindAsked, "KEY:gone": WindHeld} {
		if err := f.m.Set(ctx, name, map[string]any{"wind": wind}); err != nil {
			t.Fatal(err)
		}
	}

	if err := f.m.Ended(ctx, "KEY:gone"); err != nil {
		t.Fatal(err)
	}

	if err := f.m.Set(ctx, "KEY:gone", map[string]any{"wind": WindHeld}); err != nil {
		t.Fatal(err)
	}

	held, err := f.m.Held(ctx)
	if err != nil || len(held) != 1 || held[0].Name != "KEY" {
		t.Fatalf("held %+v, %v", held, err)
	}

	if s, _ := f.m.Get(ctx, "KEY:gone"); s.Wind != "" {
		t.Errorf("ended session keeps its mark: %q", s.Wind)
	}
}

// A stop resumed on a session already asked does not ask again, and ends it after it saved.
func TestWindResumes(t *testing.T) {
	t.Parallel()
	f := newFake(t)

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	f.put(t, Session{Name: "KEY", Kind: KindPlanner, Task: "KEY"}, true, true)

	if err := f.m.Set(ctx, "KEY", map[string]any{"wind": WindAsked}); err != nil {
		t.Fatal(err)
	}

	go f.play(ctx)

	if err := f.wind(ctx, "KEY"); err != nil {
		t.Fatal(err)
	}

	if _, ok := f.ended["KEY"]; !ok || f.index("say KEY") >= 0 {
		t.Errorf("ended %v, events %v", f.ended, f.events)
	}
}

// The hooks move a session between busy and idle, and only a saved one reaches done at its turn end.
func TestTurns(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	ctx := t.Context()

	f.put(t, Session{Name: "KEY", Kind: KindPlanner, Task: "KEY"}, true, false)

	if _, err := f.m.Saved(ctx, "KEY"); !errors.Is(err, ErrNotWinding) {
		t.Errorf("saved without a stop: %v", err)
	}

	get := func() *Session {
		s, _ := f.m.Get(ctx, "KEY")

		return s
	}

	_ = f.m.TurnStarted(ctx, "KEY")

	if !get().Busy() {
		t.Error("not busy after a prompt")
	}

	_ = f.m.TurnEnded(ctx, get())

	if s := get(); s.Busy() || s.Wind != "" {
		t.Errorf("after the turn %+v", s)
	}

	_ = f.m.Set(ctx, "KEY", map[string]any{"wind": WindAsked})
	_ = f.m.TurnEnded(ctx, get())

	if get().Wind != WindAsked {
		t.Error("an unsaved turn end moved the stop on")
	}

	if _, err := f.m.Saved(ctx, "KEY"); err != nil {
		t.Fatal(err)
	}

	_ = f.m.TurnEnded(ctx, get())

	if get().Wind != WindDone {
		t.Errorf("saved turn end: %q", get().Wind)
	}
}

// A stop ends idle sessions at once, asks busy ones, and asks a planner.
func TestWindNext(t *testing.T) {
	t.Parallel()

	busy, idle := Session{BusyAt: 2, IdleAt: 1}, Session{BusyAt: 1, IdleAt: 2}

	for _, c := range []struct {
		name  string
		s     Session
		alive bool
		want  windMove
	}{
		{"exited", Session{Kind: KindChat, Wind: WindHeld}, false, windEnd},
		{"forced", Session{Kind: KindPlanner, Wind: WindForce}, true, windEnd},
		{"turn ended", Session{Kind: KindChat, Wind: WindDone}, true, windEnd},
		{"asked", Session{Kind: KindChat, Wind: WindAsked, Workspace: "w"}, true, windWait},
		{"idle chat", Session{Kind: KindChat, Wind: WindHeld, Workspace: "w", BusyAt: idle.BusyAt, IdleAt: idle.IdleAt}, true, windEnd},
		{"busy chat", Session{Kind: KindChat, Wind: WindHeld, Workspace: "w", BusyAt: busy.BusyAt, IdleAt: busy.IdleAt}, true, windAsk},
		{"chat before hooks", Session{Kind: KindChat, Wind: WindHeld, Workspace: "w"}, true, windAsk},
		{"headless chat", Session{Kind: KindChat, Wind: WindHeld}, true, windTurn},
		{"idle planner", Session{Kind: KindPlanner, Wind: WindHeld, Workspace: "w", BusyAt: idle.BusyAt, IdleAt: idle.IdleAt}, true, windAsk},
		{"idle on-call planner", Session{Kind: KindPlanner, Wind: WindHeld, BusyAt: idle.BusyAt, IdleAt: idle.IdleAt}, true, windEnd},
		{"busy on-call planner", Session{Kind: KindPlanner, Wind: WindHeld, BusyAt: busy.BusyAt, IdleAt: busy.IdleAt}, true, windTurn},
		{"dead on-call planner", Session{Kind: KindPlanner, Wind: WindHeld, BusyAt: busy.BusyAt, IdleAt: busy.IdleAt}, false, windEnd},
	} {
		if got := windNext(&c.s, c.alive); got != c.want {
			t.Errorf("%s: got %d, want %d", c.name, got, c.want)
		}
	}
}

func TestInFlight(t *testing.T) {
	t.Parallel()

	mate := BackgroundTask{Type: "teammate", Status: "running"}

	for _, c := range []struct {
		name  string
		tasks []BackgroundTask
		want  bool
	}{
		{"none", nil, false},
		{"teammates", []BackgroundTask{mate, mate}, false},
		{"subagent", []BackgroundTask{{Type: "subagent", Status: "running"}}, true},
		{"shell", []BackgroundTask{{Type: "shell", Status: "running"}}, true},
		{"teammate and subagent", []BackgroundTask{mate, {Type: "subagent", Status: "running"}}, true},
		{"finished subagent", []BackgroundTask{{Type: "subagent", Status: "completed"}}, false},
		{"finished shell", []BackgroundTask{{Type: "shell", Status: "killed"}}, false},
		{"finished and running", []BackgroundTask{{Type: "subagent", Status: "failed"}, {Type: "shell", Status: "running"}}, true},
	} {
		if got := InFlight(c.tasks); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

func TestInFlightAgents(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		name  string
		tasks []BackgroundTask
		want  bool
	}{
		{"none", nil, false},
		{"preview shell", []BackgroundTask{{Type: "local_bash", Status: "running"}}, false},
		{"teammate", []BackgroundTask{{Type: "teammate", Status: "running"}}, false},
		{"shell and agent", []BackgroundTask{{Type: "local_bash"}, {Type: "local_agent", Status: "running"}}, true},
		{"finished agent", []BackgroundTask{{Type: "local_agent", Status: "completed"}}, false},
		{"finished shell", []BackgroundTask{{Type: "local_bash", Status: "completed"}}, false},
		{"finished and running agents", []BackgroundTask{{Type: "local_agent", Status: "failed"}, {Type: "local_agent", Status: "running"}}, true},
	} {
		if got := InFlightAgents(c.tasks); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

func TestAskToStopTargetsSurface(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	ctx := t.Context()

	f.put(t, Session{Name: "KEY", Kind: KindPlanner, Task: "KEY", Surface: "s1"}, true, false)

	var got string

	f.m.message = func(_ context.Context, target, _, _ string) error {
		got = target

		return nil
	}

	s, err := f.m.Get(ctx, "KEY")
	if err != nil {
		t.Fatal(err)
	}

	if err = f.m.askToStop(ctx, s, false); err != nil || got != "s1" {
		t.Errorf("target %q, err %v", got, err)
	}

	if state, _ := sayState(t, f.m, "KEY"); state != "read" {
		t.Errorf("the stop request is logged %s; want read", state)
	}
}

func TestWindRefused(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	ctx := t.Context()

	f.put(t, Session{Name: "KEY", Kind: KindPlanner, Task: "KEY"}, true, false)

	if err := f.m.Refuse(ctx, "KEY", "why"); !errors.Is(err, ErrNotWinding) {
		t.Fatalf("refuse without a hold: %v", err)
	}

	f.mute["KEY"] = true

	done := make(chan error, 1)

	go func() { done <- f.m.WindRelease(ctx, []string{"KEY"}, nil) }()

	if !f.wait("KEY", WindAsked) {
		t.Fatal("KEY was not asked")
	}

	if err := f.m.Refuse(ctx, "KEY", "why"); err != nil {
		t.Fatal(err)
	}

	err := <-done
	if !errors.Is(err, ErrRefused) || !strings.Contains(err.Error(), "why") {
		t.Fatalf("wind: %v", err)
	}

	s, gerr := f.m.Get(ctx, "KEY")
	if gerr != nil {
		t.Fatal(gerr)
	}

	if s.State != StateRunning || s.Wind != "" || s.WindNote != "" {
		t.Errorf("state %q wind %q note %q, want running with neither", s.State, s.Wind, s.WindNote)
	}
}

func TestStopText(t *testing.T) {
	t.Parallel()

	m := New(&paths.Paths{Root: "/planner"}, nil).WithRoles(testRoles)

	for _, tc := range []struct {
		kind    Kind
		release bool
		has     []string
		not     []string
	}{
		{KindChat, false, []string{"/planner/bin/patrol session saved"}, nil},
		{KindPlanner, false, []string{"scripts/patrol session saved", "user asked:"}, nil},
		{KindPlanner, true, []string{"session refuse", "session saved"}, []string{"update task.md"}},
	} {
		text := m.stopText(&Session{Kind: tc.kind}, tc.release)

		for _, w := range tc.has {
			if !strings.Contains(text, w) {
				t.Errorf("%s text lacks %q: %s", tc.kind, w, text)
			}
		}

		for _, w := range tc.not {
			if strings.Contains(text, w) {
				t.Errorf("%s text has %q: %s", tc.kind, w, text)
			}
		}
	}
}
