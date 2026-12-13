package patrol

import (
	"context"
	"path/filepath"
	"testing"

	"patrol/internal/dashboard"
	"patrol/internal/devkube"
	"patrol/internal/paths"
	"patrol/internal/roles/rolestest"
	"patrol/internal/session"
	"patrol/internal/store/storetest"
	"patrol/internal/tasks"
)

type fakeSay struct{ n int }

// leasePatrol has A-1 holding ns core and B-2 queued behind it; A-1's stage is stage and its planner runs when planner.
func leasePatrol(t *testing.T, stage string, planner bool) (*Patrol, *fakeSay) {
	t.Helper()

	dir := t.TempDir()
	pp := &paths.Paths{Root: dir, Work: filepath.Join(dir, "_work"), Run: filepath.Join(dir, ".run"), DB: filepath.Join(dir, "patrol.db")}

	db, err := storetest.Open(t, pp)
	if err != nil {
		t.Fatal(err)
	}

	sessions := session.New(pp, db).WithRoles(rolestest.Must())
	p := &Patrol{manifest: testManifest(), cfg: &Config{Tuning: *DefaultTuning()}, db: db, sessions: sessions, tasks: tasks.New(pp, db, sessions, nil, nil), board: dashboard.NewKeeper(filepath.Join(dir, "patrol.json"), testManifest(), jobSpecs())}

	for _, k := range []string{"A-1", "B-2", "C-3"} {
		ph := "parts"
		if k == "A-1" {
			ph = stage
		}

		if _, err = db.ExecContext(t.Context(), `INSERT INTO task (key, stage) VALUES (?, ?)`, k, ph); err != nil {
			t.Fatal(err)
		}
	}

	if planner {
		s := &session.Session{Name: "A-1", Kind: session.KindPlanner, State: session.StateRunning, PID: fakeClaude(t, dir)}
		if err = sessions.Put(t.Context(), s); err != nil {
			t.Fatal(err)
		}
	}

	leases := devkube.NewLeases(db, nil)
	for _, k := range []string{"A-1", "B-2"} {
		_, err = leases.Take(t.Context(), &devkube.Claim{Context: "kind-dev", Namespace: "core", Task: k, Worktree: "/w/" + k, Session: k},
			func(devkube.Lease) string { return "" })
		if err != nil {
			t.Fatal(err)
		}
	}

	f := &fakeSay{}
	p.say = func(context.Context, string, string, string) (bool, error) {
		f.n++

		return true, nil
	}

	return p, f
}

func TestCheckLeasesTellsHeadOnce(t *testing.T) {
	t.Parallel()

	p, f := leasePatrol(t, tasks.StageDone, true)

	for range 2 {
		rows, err := p.checkLeases(t.Context())
		if err != nil {
			t.Fatal(err)
		}

		if len(rows) != 1 || rows[0].Holder != "A-1" || rows[0].Stale == "" || len(rows[0].Waiting) != 1 || rows[0].Waiting[0].Task != "B-2" {
			t.Fatalf("rows = %+v", rows)
		}
	}

	if f.n != 1 {
		t.Fatalf("told %d times, want once", f.n)
	}
}

func TestLeaseRepo(t *testing.T) {
	t.Parallel()

	for in, want := range map[string]string{
		"/repos/gitlab/demo/deploy/.claude/worktrees/A-1": "deploy",
		"/repos/pictures/.claude/worktrees/feat/x":        "pictures",
		"/elsewhere/A-1": "",
	} {
		if got := leaseRepo(in); got != want {
			t.Errorf("leaseRepo(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCheckLeasesToldWaiterNeverReturns(t *testing.T) {
	t.Parallel()

	p, f := leasePatrol(t, tasks.StageDone, true)
	leases := devkube.NewLeases(p.db, p.devkube)

	// B-2 was told past the grace and never ran up again; C-3 joins the queue behind it.
	if err := leases.Mark(t.Context(), "kind-dev", "core", "B-2", 0); err != nil {
		t.Fatal(err)
	}

	if _, err := p.db.ExecContext(t.Context(), `UPDATE devkube_wait SET told_at = told_at - ?`, int64(devkube.ToldGrace.Seconds())+60); err != nil {
		t.Fatal(err)
	}

	_, err := leases.Take(t.Context(), &devkube.Claim{Context: "kind-dev", Namespace: "core", Task: "C-3", Worktree: "/w/C-3", Session: "C-3"},
		func(devkube.Lease) string { return "" })
	if err != nil {
		t.Fatal(err)
	}

	var told []string

	p.say = func(_ context.Context, to, _, _ string) (bool, error) {
		told = append(told, to)

		return true, nil
	}

	if _, err = p.checkLeases(t.Context()); err != nil {
		t.Fatal(err)
	}

	if len(told) != 1 || told[0] != "C-3" || f.n != 0 {
		t.Fatalf("told %v, want only C-3", told)
	}
}

func TestCheckLeasesPrunesGoneWaiter(t *testing.T) {
	t.Parallel()

	p, f := leasePatrol(t, "parts", true)

	if _, err := p.db.ExecContext(t.Context(), `UPDATE task SET stage = 'done' WHERE key = 'B-2'`); err != nil {
		t.Fatal(err)
	}

	rows, err := p.checkLeases(t.Context())
	if err != nil || len(rows) != 1 || len(rows[0].Waiting) != 0 || f.n != 0 {
		t.Fatalf("rows = %+v, told %d, err %v", rows, f.n, err)
	}
}

func TestCheckLeasesEndedHQ(t *testing.T) {
	t.Parallel()

	p, f := leasePatrol(t, "parts", false)

	rows, err := p.checkLeases(t.Context())
	if err != nil || len(rows) != 1 || rows[0].Stale != "planner of A-1 ended" || f.n != 1 {
		t.Fatalf("rows = %+v, told %d, err %v", rows, f.n, err)
	}
}

func TestCheckLeasesEndedChat(t *testing.T) {
	t.Parallel()

	p, _ := leasePatrol(t, "parts", false)

	for _, q := range []string{
		`UPDATE devkube_lease SET session = 'chat-A-1'`,
		`UPDATE devkube_wait SET session = 'chat-B-2'`,
	} {
		if _, err := p.db.ExecContext(t.Context(), q); err != nil {
			t.Fatal(err)
		}
	}

	var told []string

	p.say = func(_ context.Context, to, _, _ string) (bool, error) {
		told = append(told, to)

		return true, nil
	}

	rows, err := p.checkLeases(t.Context())
	if err != nil || len(rows) != 1 || !rows[0].Chat || rows[0].Stale != "research chat of A-1 ended" {
		t.Fatalf("rows = %+v, err %v", rows, err)
	}

	if len(told) != 1 || told[0] != "chat-B-2" {
		t.Errorf("told %v, want the waiting chat", told)
	}
}

func TestCheckLeasesLiveLeaseQuiet(t *testing.T) {
	t.Parallel()

	p, f := leasePatrol(t, "parts", true)

	rows, err := p.checkLeases(t.Context())
	if err != nil || len(rows) != 1 || rows[0].Stale != "" || f.n != 0 {
		t.Fatalf("rows = %+v, told %d, err %v", rows, f.n, err)
	}
}

func TestCheckLeasesTellsFreeQueue(t *testing.T) {
	t.Parallel()

	p, _ := leasePatrol(t, "parts", true)
	leases := devkube.NewLeases(p.db, p.devkube)

	_, err := leases.Take(t.Context(), &devkube.Claim{Context: "kind-dev", Namespace: "core", Task: "C-3", Worktree: "/w/C-3", Session: "C-3"},
		func(devkube.Lease) string { return "" })
	if err != nil {
		t.Fatal(err)
	}

	// The holder released while telling B-2 failed: nobody was marked.
	if _, err = p.db.ExecContext(t.Context(), `DELETE FROM devkube_lease`); err != nil {
		t.Fatal(err)
	}

	var told []string

	p.say = func(_ context.Context, to, _, _ string) (bool, error) {
		told = append(told, to)

		return true, nil
	}

	for range 2 {
		freeQueueTick(t, p)
	}

	// B-2 never came back: past the grace C-3 is told.
	if _, err = p.db.ExecContext(t.Context(), `UPDATE devkube_wait SET told_at = told_at - ? WHERE task = 'B-2'`,
		int64(devkube.ToldGrace.Seconds())+60); err != nil {
		t.Fatal(err)
	}

	if _, err = p.checkLeases(t.Context()); err != nil {
		t.Fatal(err)
	}

	if len(told) != 2 || told[0] != "B-2" || told[1] != "C-3" {
		t.Fatalf("told %v, want B-2 then C-3", told)
	}
}

func takeAs(t *testing.T, p *Patrol, task string, part int64) devkube.Taken {
	t.Helper()

	got, err := devkube.NewLeases(p.db, p.devkube).Take(t.Context(),
		&devkube.Claim{Context: "kind-dev", Namespace: "core", Task: task, Part: part, Worktree: "/w/" + task, Session: task},
		func(devkube.Lease) string { return "" })
	if err != nil {
		t.Fatal(err)
	}

	return got
}

// A part waits by polling: a free namespace wakes the planner waiters, never a part's the planner for its part.
func TestTellHeadSkipsPart(t *testing.T) {
	t.Parallel()

	p, f := leasePatrol(t, "parts", true)
	takeAs(t, p, "C-3", 7)

	var told []string

	p.say = func(_ context.Context, to, _, _ string) (bool, error) {
		told = append(told, to)

		return true, nil
	}

	if _, err := p.db.ExecContext(t.Context(), `DELETE FROM devkube_lease`); err != nil {
		t.Fatal(err)
	}

	if _, err := p.checkLeases(t.Context()); err != nil {
		t.Fatal(err)
	}

	if len(told) != 1 || told[0] != "B-2" || f.n != 0 {
		t.Fatalf("told %v, want only the planner waiter B-2", told)
	}

	if _, err := p.db.ExecContext(t.Context(), `DELETE FROM devkube_wait WHERE part = 0`); err != nil {
		t.Fatal(err)
	}

	told = nil

	if _, err := p.checkLeases(t.Context()); err != nil || len(told) != 0 {
		t.Fatalf("a free namespace with only a part waiting told %v, %v", told, err)
	}
}

// A part's lease is judged by its step, not by its task's planner.
func TestPartLeaseWithHQEnded(t *testing.T) {
	t.Parallel()

	p, f := leasePatrol(t, "parts", false)

	if _, err := p.db.ExecContext(t.Context(), `DELETE FROM devkube_lease`); err != nil {
		t.Fatal(err)
	}

	if _, err := p.db.ExecContext(t.Context(), `DELETE FROM devkube_wait`); err != nil {
		t.Fatal(err)
	}

	if got := takeAs(t, p, "A-1", 7); !got.Got {
		t.Fatalf("part 7 not granted: %+v", got)
	}

	rows, err := p.checkLeases(t.Context())
	if err != nil || len(rows) != 1 || rows[0].Stale != "" || rows[0].Holder != "A-1" || f.n != 0 {
		t.Fatalf("rows = %+v, told %d, err %v", rows, f.n, err)
	}
}

func freeQueueTick(t *testing.T, p *Patrol) {
	t.Helper()

	rows, err := p.checkLeases(t.Context())
	if err != nil || len(rows) != 1 || rows[0].Holder != "" || len(rows[0].Waiting) != 2 {
		t.Fatalf("rows = %+v, err %v", rows, err)
	}
}
