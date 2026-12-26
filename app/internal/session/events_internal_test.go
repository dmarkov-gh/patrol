package session

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"patrol/internal/bus"
	"patrol/internal/paths"
	"patrol/internal/store/storetest"
)

// A message to a session that does not run waits for its next start, and is replayed once.
var errGone = errors.New("gone")

func newSessions(t *testing.T) *Sessions {
	t.Helper()

	dir := t.TempDir()
	p := &paths.Paths{Root: dir, Work: filepath.Join(dir, "_work"), Run: filepath.Join(dir, ".run"), DB: filepath.Join(dir, "patrol.db")}

	db, err := storetest.Open(t, p)
	if err != nil {
		t.Fatal(err)
	}

	m := New(p, db).WithRoles(testRoles)
	// The real one would outlive the test by minutes.
	m.holdRun = func(int) (func(), error) { return func() {}, nil }
	m.readLowPower = func(context.Context) bool { return false }

	return m
}

func TestSayQueuesAndReplays(t *testing.T) {
	t.Parallel()
	m := newSessions(t)
	ctx := t.Context()

	err := m.Put(ctx, &Session{Name: "KEY", Kind: KindPlanner, Task: "KEY", State: StateEnded})
	if err != nil {
		t.Fatal(err)
	}

	now, err := m.Say(ctx, "KEY", "KEY:pictures", "KEY:pictures done")
	if err != nil || now {
		t.Fatalf("say: now %v, err %v", now, err)
	}

	missed, err := m.Pending(ctx, "KEY")
	if err != nil || len(missed) != 1 || missed[0].Sender != "KEY:pictures" || missed[0].Text != "KEY:pictures done" {
		t.Fatalf("pending %+v %v", missed, err)
	}

	if err = m.Delivered(ctx, missed[0].ID); err != nil {
		t.Fatal(err)
	}

	if again, _ := m.Pending(ctx, "KEY"); len(again) != 0 {
		t.Errorf("replayed twice: %+v", again)
	}
}

// A note to a planner running in its tab is handed over at once and leaves nothing waiting.
func TestSayHandsOverToRunningHQ(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	ctx := t.Context()

	f.put(t, Session{Name: "KEY", Kind: KindPlanner, Task: "KEY"}, true, false)

	now, err := f.m.Say(ctx, "KEY", "user", "how is it going?")
	if err != nil || !now {
		t.Fatalf("say: now %v, err %v", now, err)
	}

	var delivered int64
	if err = f.m.db.QueryRowContext(ctx, `SELECT delivered_at FROM delivery WHERE recipient = 'KEY'`).Scan(&delivered); err != nil || delivered <= 0 {
		t.Fatalf("delivered_at %d, %v", delivered, err)
	}

	if pending, perr := f.m.Pending(ctx, "KEY"); perr != nil || len(pending) != 0 {
		t.Errorf("pending %+v, %v", pending, perr)
	}

	if f.index("say KEY") < 0 {
		t.Errorf("not sent to the tab: %v", f.events)
	}
}

// A handover of any row starts with its #ID, whoever sent it.
func TestDeliverTagsEveryRow(t *testing.T) {
	t.Parallel()
	m := newSessions(t)
	ctx := t.Context()
	m.alive = func(*Session) bool { return true }

	var sent []string

	m.message = func(_ context.Context, _, _, text string) error {
		sent = append(sent, text)

		return nil
	}

	if err := m.Put(ctx, &Session{Name: "A", Kind: KindPlanner, State: StateRunning, Workspace: "ws"}); err != nil {
		t.Fatal(err)
	}

	for _, say := range [][2]string{{"user", "from user"}, {bus.SubscriberPatrol, "from patrol"}} {
		if _, err := m.Say(ctx, "A", say[0], say[1]); err != nil {
			t.Fatal(err)
		}
	}

	var first, second int64
	if err := m.db.QueryRowContext(ctx, `SELECT min(id), max(id) FROM delivery`).Scan(&first, &second); err != nil {
		t.Fatal(err)
	}

	if want := []string{fmt.Sprintf("#%d from user", first), fmt.Sprintf("#%d from patrol", second)}; !slices.Equal(sent, want) {
		t.Errorf("sent %q; want %q", sent, want)
	}
}

// A message whose send fails stays pending, and a failed target does not hold up the others.
func TestDeliverSkipsFailedTarget(t *testing.T) {
	t.Parallel()
	m := newSessions(t)
	ctx := t.Context()
	m.alive = func(*Session) bool { return true }

	var sent []string

	m.message = func(_ context.Context, workspace, _, text string) error {
		if workspace == "bad" {
			return errGone
		}

		sent = append(sent, text)

		return nil
	}

	for _, s := range []*Session{{Name: "A", Kind: KindPlanner, State: StateRunning, Workspace: "bad"}, {Name: "B", Kind: KindPlanner, State: StateRunning, Workspace: "ok"}} {
		if err := m.Put(ctx, s); err != nil {
			t.Fatal(err)
		}
	}

	m.alive = func(*Session) bool { return false }

	for _, say := range [][2]string{{"A", "a1"}, {"B", "b1"}, {"A", "a2"}} {
		if _, err := m.Say(ctx, say[0], "user", say[1]); err != nil {
			t.Fatal(err)
		}
	}

	m.alive = func(*Session) bool { return true }

	if err := m.Deliver(ctx); err == nil {
		t.Fatal("a failed send went unreported")
	}

	if len(sent) != 1 || !strings.HasSuffix(sent[0], " b1") {
		t.Errorf("sent %v", sent)
	}

	left, _ := m.Pending(ctx, "A")
	if len(left) != 2 {
		t.Errorf("A's messages: %+v", left)
	}
}

func TestSayTargetsSurfaceElseWorkspace(t *testing.T) {
	t.Parallel()
	m := newSessions(t)
	ctx := t.Context()
	m.alive = func(*Session) bool { return true }

	var got []string

	m.message = func(_ context.Context, target, _, _ string) error {
		got = append(got, target)

		return nil
	}

	for _, s := range []*Session{
		{Name: "A", Kind: KindPlanner, State: StateRunning, Workspace: "w1", Surface: "s1"},
		{Name: "B", Kind: KindPlanner, State: StateRunning, Workspace: "w2"},
	} {
		if err := m.Put(ctx, s); err != nil {
			t.Fatal(err)
		}

		if _, err := m.Say(ctx, s.Name, "user", "hi"); err != nil {
			t.Fatal(err)
		}
	}

	if len(got) != 2 || got[0] != "s1" || got[1] != "w2" {
		t.Errorf("targets %v", got)
	}
}

func TestSayWaitsWhileClearPending(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	ctx := t.Context()

	f.put(t, Session{Name: "KEY", Kind: KindPlanner, Task: "KEY"}, true, false)

	if err := f.m.Set(ctx, "KEY", map[string]any{"clear": "ready"}); err != nil {
		t.Fatal(err)
	}

	if now, err := f.m.Say(ctx, "KEY", "KEY:w", "KEY:w done"); err != nil || now {
		t.Fatalf("say: now %v, err %v", now, err)
	}

	if err := f.m.Deliver(ctx); err != nil || f.index("say KEY") >= 0 {
		t.Fatalf("delivered during clear: %v %v", err, f.events)
	}

	if err := f.m.Set(ctx, "KEY", map[string]any{"clear": ""}); err != nil {
		t.Fatal(err)
	}

	if err := f.m.Deliver(ctx); err != nil || f.index("say KEY") < 0 {
		t.Errorf("not delivered after the clear: %v %v", err, f.events)
	}
}

func TestSayFlowsWhileClearAsked(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	ctx := t.Context()

	f.put(t, Session{Name: "KEY", Kind: KindPlanner, Task: "KEY"}, true, false)

	if err := f.m.Set(ctx, "KEY", map[string]any{"clear": "asked"}); err != nil {
		t.Fatal(err)
	}

	if now, err := f.m.Say(ctx, "KEY", "KEY:w", "KEY:w done"); err != nil || !now {
		t.Errorf("held while only asked to clear: now %v, err %v", now, err)
	}
}

func sayState(t *testing.T, m *Sessions, recipient string) (state string, attempts int) {
	t.Helper()

	err := m.db.QueryRowContext(t.Context(), `SELECT transport, attempts FROM delivery WHERE channel = 'session' AND recipient = ?
		ORDER BY id DESC LIMIT 1`, recipient).Scan(&state, &attempts)
	if err != nil {
		t.Fatal(err)
	}

	return state, attempts
}

func TestSayStatesInDelivery(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	ctx := t.Context()

	f.put(t, Session{Name: "KEY", Kind: KindPlanner, Task: "KEY"}, true, false)

	if _, err := f.m.Say(ctx, "KEY", "user", "hi"); err != nil {
		t.Fatal(err)
	}

	if state, _ := sayState(t, f.m, "KEY"); state != "delivered" {
		t.Errorf("after the cmux send: %s", state)
	}

	if err := f.m.Read(ctx, "KEY"); err != nil {
		t.Fatal(err)
	}

	if state, _ := sayState(t, f.m, "KEY"); state != "delivered" {
		t.Errorf("after the prompt: %s", state)
	}

	endTurn(t, f.m, "KEY")

	if state, _ := sayState(t, f.m, "KEY"); state != "delivered" {
		t.Errorf("after the turn end: %s", state)
	}
}

func endTurn(t *testing.T, m *Sessions, name string) {
	t.Helper()

	s, err := m.Get(t.Context(), name)
	if err != nil || s == nil {
		t.Fatalf("session %s: %v", name, err)
	}

	if err = m.TurnEnded(t.Context(), s); err != nil {
		t.Fatal(err)
	}
}

// The turn end reads nothing: a row the turn saw stays delivered until marked. Typed logs a read row, Sent a delivered one.
func TestTurnEndReadsNothing(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	ctx := t.Context()

	f.put(t, Session{Name: "KEY", Kind: KindPlanner, Task: "KEY"}, true, false)

	if _, err := f.m.Say(ctx, "KEY", "user", "first"); err != nil {
		t.Fatal(err)
	}

	if err := f.m.Read(ctx, "KEY"); err != nil {
		t.Fatal(err)
	}

	if _, err := f.m.Say(ctx, "KEY", "user", "second"); err != nil {
		t.Fatal(err)
	}

	endTurn(t, f.m, "KEY")

	open, err := f.m.Open(ctx)
	if err != nil || len(open) != 2 || open[0].Transport != "delivered" || open[1].Transport != "delivered" {
		t.Fatalf("open after the turn end: %+v, %v; want both rows delivered", open, err)
	}

	f.m.Typed(ctx, "KEY", "patrol", "stop")

	if state, _ := sayState(t, f.m, "KEY"); state != "read" {
		t.Errorf("typed row is %s; want read", state)
	}

	f.m.Sent(ctx, "KEY", "patrol", "nudge")

	if state, _ := sayState(t, f.m, "KEY"); state != "delivered" {
		t.Errorf("sent row is %s; want delivered", state)
	}
}

func TestReplayKeepsQueuedMessageDelivered(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	ctx := t.Context()

	f.put(t, Session{Name: "OLD", Kind: KindPlanner, Task: "OLD", State: StateEnded}, false, false)

	if _, err := f.m.Say(ctx, "OLD", "user", "later"); err != nil {
		t.Fatal(err)
	}

	missed, err := f.m.Pending(ctx, "OLD")
	if err != nil || len(missed) != 1 {
		t.Fatalf("pending %+v, %v", missed, err)
	}

	if state, _ := sayState(t, f.m, "OLD"); state != "queued" {
		t.Errorf("not running: %s", state)
	}

	if err = f.m.Delivered(ctx, missed[0].ID); err != nil {
		t.Fatal(err)
	}

	if state, _ := sayState(t, f.m, "OLD"); state != "delivered" {
		t.Errorf("after the replay: %s", state)
	}

	f.put(t, Session{Name: "OLD", Kind: KindPlanner, Task: "OLD"}, true, false)
	endTurn(t, f.m, "OLD")

	if state, _ := sayState(t, f.m, "OLD"); state != "delivered" {
		t.Errorf("after the turn end: %s", state)
	}
}

func TestFailedSendReturnsToQueued(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	ctx := t.Context()

	f.put(t, Session{Name: "KEY", Kind: KindPlanner, Task: "KEY"}, true, false)
	f.deaf["KEY"] = true

	if _, err := f.m.Say(ctx, "KEY", "patrol", "hi"); err == nil {
		t.Fatal("a failed send went unreported")
	}

	if state, attempts := sayState(t, f.m, "KEY"); state != "queued" || attempts != 1 {
		t.Errorf("state %s, attempts %d; want queued, 1", state, attempts)
	}
}
