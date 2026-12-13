package tasks

import (
	"path/filepath"
	"testing"

	"patrol/internal/card"
	"patrol/internal/paths"
	"patrol/internal/session"
	"patrol/internal/store/storetest"
	"patrol/internal/tasktracker"
)

// clearFixture is a task K-1 whose the planner runs, busy or idle, with the clear process stubbed to a counter.
func clearFixture(t *testing.T, busyAt int64) (*Tasks, *session.Sessions, *int) {
	t.Helper()

	dir := t.TempDir()

	p := &paths.Paths{Root: dir, Work: filepath.Join(dir, "_work"), Run: filepath.Join(dir, ".run"), DB: filepath.Join(dir, "patrol.db")}
	sh(t, dir, "mkdir -p _work/tasks/K-1 && git -C _work init -q && touch _work/tasks/K-1/task.md")

	db, err := storetest.Open(t, p)
	if err != nil {
		t.Fatal(err)
	}

	ss := session.New(p, db)
	starts := new(int)

	ss.SetClearStarter(func(string) error {
		*starts++

		return nil
	})

	s := &session.Session{
		Name: "K-1", Kind: session.KindPlanner, Task: "K-1", State: session.StateRunning, Workspace: "ws:K-1",
		StartedAt: 1, BusyAt: busyAt, IdleAt: 2,
	}

	if err = ss.Put(t.Context(), s); err != nil {
		t.Fatal(err)
	}

	tk := New(p, db, ss, nil, card.New(&card.Config{Tracker: tasktracker.Settings{Site: "https://x"}}, p, db))

	return tk, ss, starts
}

func TestClearIdleRunsNow(t *testing.T) {
	t.Parallel()

	tk, ss, starts := clearFixture(t, 1)

	now, err := tk.Clear(t.Context(), "K-1")
	if err != nil || !now {
		t.Fatalf("now %v, err %v", now, err)
	}

	checkCleared(t, tk, ss, "clearing", "context clear: running now")

	if *starts != 1 {
		t.Errorf("%d starts, want 1", *starts)
	}
}

func TestClearBusyQueues(t *testing.T) {
	t.Parallel()

	tk, ss, starts := clearFixture(t, 3)

	now, err := tk.Clear(t.Context(), "K-1")
	if err != nil || now {
		t.Fatalf("now %v, err %v", now, err)
	}

	checkCleared(t, tk, ss, "ready", "context clear: queued for turn end")

	if *starts != 0 {
		t.Errorf("%d starts, want 0", *starts)
	}
}

func checkCleared(t *testing.T, tk *Tasks, ss *session.Sessions, state, note string) {
	t.Helper()

	s, err := ss.Get(t.Context(), "K-1")
	if err != nil || s.Clear != state {
		t.Errorf("session %+v, err %v; want clear %q", s, err, state)
	}

	ev, err := tk.Journal(t.Context(), "K-1", 5)
	if err != nil || len(ev) == 0 || ev[len(ev)-1].Text != note {
		t.Errorf("journal %+v: %v; want it to end with %q", ev, err, note)
	}
}
