package issueflow

import (
	"context"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"patrol/internal/queue"
	"patrol/internal/session"
	"patrol/internal/store/storetest"
	"patrol/internal/tracker"
)

// Rows of idleFleet: the states an unchanged working issue waits in.
const (
	rowStep     = "step running"
	rowHeavy    = "step running over large checks outputs"
	rowChecks   = "patrol checks running"
	rowSlot     = "waiting for a slot on a full checks limit"
	rowTicket   = "waiting for the land ticket"
	rowClaimBar = "barred by the claim"
	rowHolder   = "claim holder"
	rowCarried  = "carried Land answer over a conflict ref"
	rowDirty    = "live local/ edit refusing the land"
)

// idleFleet is a runner whose working issues, by row, stay as they are tick after tick.
type idleFleet struct {
	r    *Runner
	f    *fakeSessions
	rows map[string][]int64
}

// cleanLane is a working issue whose lane changes file, coded, checked and reviewed clean on its tree.
func cleanLane(tb testing.TB, r *Runner, file string) int64 {
	tb.Helper()

	id := takeLane(tb, r)
	put(tb, filepath.Join(r.Worktree(id), filepath.FromSlash(file)), "lane\n")

	_, tree, err := r.state(hostCtx(tb, r), id)
	noErr(tb, err)

	endRound(tb, r, id, tracker.StepCode, tracker.RoleCoder, tracker.ResDone, "", &tracker.Output{Subject: "Fix"})
	endRound(tb, r, id, tracker.StepChecks, tracker.RolePatrol, tracker.ResPassed, tree, &tracker.Output{})
	endRound(tb, r, id, tracker.StepReview, tracker.RoleReviewer, tracker.ResClean, tree, &tracker.Output{})

	return id
}

// heavyRuns are checks runs as large as a ui and go checks step records.
func heavyRuns() []tracker.CheckRun {
	run := tracker.CheckRun{Cmd: "make check", Result: tracker.ResPassed, Seconds: 300}
	for k := range 600 {
		run.Files = append(run.Files, tracker.FileTime{File: fmt.Sprintf("src/pages/file%03d.test.tsx", k), Duration: k})
		run.Tests = append(run.Tests, tracker.TestTime{Pkg: "patrol/internal/issueflow", Test: fmt.Sprintf("TestCase%03d", k)})
	}

	return []tracker.CheckRun{run, run}
}

// runningCode opens the issue's code step with its session running, alive past session.StartGrace.
func runningCode(tb testing.TB, f *fakeSessions, id int64) tracker.Step {
	tb.Helper()

	stub(f.r).aliveFn = func(s *session.Session) bool { return s.PID == os.Getpid() }

	st := openStepOf(tb, f.r, id, tracker.StepCode, tracker.RoleCoder)
	if f.rows == nil {
		f.rows = map[string]*session.Session{}
	}

	maps.Copy(f.rows, stepRow(&st, session.StateRunning, os.Getpid(), time.Now().Add(-2*session.StartGrace)))

	return st
}

// newIdleFleet is a fleet with steps issues running a code step and waiters waiting for the land ticket beside one of
// each other row but the dirty one; a claim holder, running its code step over docs/a.md, holds the claim.
func newIdleFleet(tb testing.TB, steps, waiters int) *idleFleet {
	tb.Helper()

	r, f, _ := newRunner(tb)
	f.live = true
	f.answers[tracker.RoleCoder] = ans(tracker.ResDone, &tracker.Output{Subject: "Fix"})
	f.answers[tracker.RoleReviewer] = ans(tracker.ResClean, &tracker.Output{})
	r.Running().Slots[tracker.KindIssue] = 40
	r.Levels().Steps[tracker.StepChecks] = queue.Step{Parallel: 2}

	fl := &idleFleet{r: r, f: f, rows: map[string][]int64{}}
	add := func(row string, id int64) { fl.rows[row] = append(fl.rows[row], id) }

	holder := takeLane(tb, r)
	put(tb, filepath.Join(r.Worktree(holder), "docs", "a.md"), "holder\n")
	runningCode(tb, f, holder)
	r.land.Yield(holder, 1)
	r.land.Yield(holder, 2)
	add(rowHolder, holder)

	busy := takeLane(tb, r)
	runningCode(tb, f, busy)
	r.land.Hold(busy)
	add(rowStep, busy)

	for k := range steps {
		id := takeLane(tb, r)
		put(tb, filepath.Join(r.Worktree(id), "docs", fmt.Sprintf("step%d.md", k)), "coding\n")
		runningCode(tb, f, id)
		add(rowStep, id)
	}

	heavy := takeLane(tb, r)
	for range 6 {
		endRound(tb, r, heavy, tracker.StepChecks, tracker.RolePatrol, tracker.ResPassed, "", &tracker.Output{Runs: heavyRuns()})
	}

	runningCode(tb, f, heavy)
	add(rowHeavy, heavy)

	for range 2 {
		id := codedIssue(tb, r)
		openStepOf(tb, r, id, tracker.StepChecks, tracker.RolePatrol)
		r.inflight[id] = true
		add(rowChecks, id)
	}

	for range 2 {
		id := codedIssue(tb, r)
		unqueue(tb, r, id)
		add(rowSlot, id)
	}

	for k := range waiters {
		add(rowTicket, cleanLane(tb, r, fmt.Sprintf("docs/ticket%d.md", k)))
	}

	add(rowClaimBar, cleanLane(tb, r, "docs/a.md"))

	carried := cleanLane(tb, r, "docs/carried.md")
	carriedLand(tb, r, carried)
	add(rowCarried, carried)

	return fl
}

// carriedLand answers Land on the issue's code step, then sets a lane commit aside under its conflict ref.
func carriedLand(tb testing.TB, r *Runner, id int64) {
	tb.Helper()

	ctx := tb.Context()
	steps, err := r.t.Steps(ctx, id, 0)
	noErr(tb, err)

	ask, err := r.t.AskUser(ctx, &tracker.Ask{Item: id, Step: steps[0].ID, Question: "Land?", Land: []byte("{}"),
		Options: []tracker.Option{{Key: "Land", Label: "Land", Action: tracker.ActLand}}})
	noErr(tb, err)

	_, err = r.t.Answer(ctx, ask, "Land", "")
	noErr(tb, err)

	wt := r.Worktree(id)
	git(tb, wt, "add", "-A")
	git(tb, wt, "commit", "-q", "-m", "lane")
	git(tb, wt, "update-ref", conflictRef(id), "HEAD")
}

// dirtyFleet is a fleet of one clean-reviewed issue proposing local/claude/a.md, its Land answered, whose land the
// live file's uncommitted edit refuses.
func dirtyFleet(t *testing.T) *idleFleet {
	t.Helper()

	r, f, local, in := dirtyLandLane(t)
	id := in.Item.ID
	fl := &idleFleet{r: r, f: f, rows: map[string][]int64{rowDirty: {id}}}

	reviewClean(t, r, id)
	put(t, filepath.Join(local, "claude", "a.md"), "edited\n")
	ticks(t, r, 2)

	asks, err := r.t.Asks(t.Context(), id)
	noErr(t, err)

	for k := range asks {
		if asks[k].Answered == 0 {
			_, err = r.t.Answer(t.Context(), asks[k].ID, "Land", "")
			noErr(t, err)
		}
	}

	ticks(t, r, 2)
	expireLandDelay(t, r, id)

	return fl
}

// pass is the advance phase of one tick over the open items, as Tick runs it; during, when set, runs before it and
// what it returns after it.
func (fl *idleFleet) pass(ctx context.Context, during func() func()) time.Duration {
	r := fl.r

	r.mu.Lock()
	defer r.mu.Unlock()

	list, hold, held, ok := r.StartTick(ctx)
	if !ok {
		return 0
	}

	if during != nil {
		defer during()()
	}

	from := time.Now()

	r.AdvanceAll(ctx, list, hold, held)

	return time.Since(from)
}

// rowOf names the fleet's row whose issue's worktree dir is, else dir itself.
func (fl *idleFleet) rowOf(dir string) string {
	for row, ids := range fl.rows {
		if slices.ContainsFunc(ids, func(id int64) bool { return fl.r.Worktree(id) == dir }) {
			return row
		}
	}

	return dir
}

// holdWriter takes the write lock of r's database on another connection until the returned func.
func holdWriter(t *testing.T, r *Runner) func() {
	t.Helper()

	db, err := storetest.Open(t, r.paths)
	noErr(t, err)

	conn, err := db.Conn(t.Context())
	noErr(t, err)

	_, err = conn.ExecContext(t.Context(), `BEGIN IMMEDIATE`)
	noErr(t, err)

	return func() {
		_, _ = conn.ExecContext(context.WithoutCancel(t.Context()), `ROLLBACK`)
		_ = conn.Close()
	}
}

// writeWait bounds an advance under a held writer: a write waits for it past this.
const writeWait = 5 * time.Second

func TestIdleAdvanceStartsNoGitAndNoWrite(t *testing.T) {
	t.Parallel()

	for _, fl := range []*idleFleet{newIdleFleet(t, 1, 1), dirtyFleet(t)} {
		ctx := hostCtx(t, fl.r)
		ticksIn(ctx, t, fl.r, 2)

		var (
			mu    sync.Mutex
			spawn []string
		)

		stop := fl.f.host.TraceGit(func(dir string, args []string) {
			mu.Lock()
			defer mu.Unlock()

			spawn = append(spawn, fl.rowOf(dir)+": git "+strings.Join(args, " "))
		})

		wctx, cancel := context.WithTimeout(ctx, writeWait)
		fl.pass(wctx, func() func() { return holdWriter(t, fl.r) })

		late := wctx.Err()

		cancel()
		stop()

		if len(spawn) > 0 {
			t.Errorf("an unchanged advance ran git:\n%s", strings.Join(spawn, "\n"))
		}

		if late != nil {
			t.Errorf("an unchanged advance of %v waited for the held writer", slices.Collect(maps.Keys(fl.rows)))
		}

		for row, ids := range fl.rows {
			for _, id := range ids {
				if got := stateOf(t, fl.r, id); got != tracker.StateWorking {
					t.Errorf("%s #%d is %s, want it still working", row, id, got)
				}
			}
		}
	}
}

// decided is the issue's stored decision as its next step and reason.
func decided(t *testing.T, r *Runner, id int64) string {
	t.Helper()

	d, _, err := r.t.Decision(t.Context(), id)
	noErr(t, err)

	return d.Step + ": " + d.Reason
}

func TestIdleIssueMovesOnChange(t *testing.T) {
	t.Parallel()

	fl := newIdleFleet(t, 1, 5)
	r := fl.r
	ctx := hostCtx(t, r)
	steps, waiters := fl.rows[rowStep], fl.rows[rowTicket]

	localRepo(t, r, r.paths.Root, map[string]string{"claude/a.md": "old\n"})
	ticksIn(ctx, t, r, 2)

	for _, c := range []struct {
		what   string
		id     int64
		change func(id int64)
	}{
		{"its step ends", steps[1], func(id int64) {
			open := slices.DeleteFunc(allSteps(t, r, id), func(s tracker.Step) bool { return s.Ended != 0 })
			_, err := r.t.EndStep(ctx, open[0].ID, &tracker.End{Result: tracker.ResDone, Output: tracker.Output{Subject: "Fix"}})
			noErr(t, err)
		}},
		{"the user answers its ask", waiters[4], func(id int64) {
			all := allSteps(t, r, id)
			ask, err := r.t.AskUser(ctx, &tracker.Ask{Item: id, Step: all[len(all)-1].ID, Question: "Drop?",
				Options: []tracker.Option{{Key: "drop", Label: "Drop", Action: tracker.ActDrop}}})
			noErr(t, err)
			ticksIn(ctx, t, r, 2)
			_, err = r.t.Answer(ctx, ask, "drop", "")
			noErr(t, err)
		}},
		{"the user comments", waiters[0], func(id int64) {
			_, err := r.t.AddComment(ctx, id, tracker.AuthorUser, "Please also fix the title.", 0)
			noErr(t, err)
		}},
		{"its lane commits", waiters[1], func(id int64) {
			commitLane(t, r, id, "docs/later.md")
		}},
		{"its lane stages an edit", waiters[2], func(id int64) {
			put(t, filepath.Join(r.Worktree(id), "docs", "staged.md"), "staged\n")
			git(t, r.Worktree(id), "add", "docs/staged.md")
		}},
		{"a proposal waits", waiters[3], func(id int64) {
			proposeLocal(t, r, id, "claude/a.md", "new\n")
		}},
	} {
		was := decided(t, r, c.id)
		before := len(allSteps(t, r, c.id))

		c.change(c.id)
		ticksIn(ctx, t, r, 1)

		if now := decided(t, r, c.id); now == was && len(allSteps(t, r, c.id)) == before {
			t.Errorf("after %s #%d stays at %q", c.what, c.id, now)
		}
	}
}

func TestRepeatClaimSeesEditDuringStep(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	f.live = true

	holder := takeLane(t, r)
	put(t, filepath.Join(r.Worktree(holder), "docs", "a.md"), "holder\n")
	runningCode(t, f, holder)
	r.land.Yield(holder, 1)
	r.land.Yield(holder, 2)

	other := takeLane(t, r)
	put(t, filepath.Join(r.Worktree(other), "docs", "new.md"), "other\n")
	code := runningCode(t, f, other)

	ticks(t, r, 2)

	put(t, filepath.Join(r.Worktree(holder), "docs", "new.md"), "holder\n")

	_, tree, err := r.state(hostCtx(t, r), other)
	noErr(t, err)

	_, err = r.t.EndStep(t.Context(), code.ID, &tracker.End{Result: tracker.ResDone, Output: tracker.Output{Subject: "Add"}})
	noErr(t, err)
	endRound(t, r, other, tracker.StepChecks, tracker.RolePatrol, tracker.ResPassed, tree, &tracker.Output{})
	endRound(t, r, other, tracker.StepReview, tracker.RoleReviewer, tracker.ResClean, tree, &tracker.Output{})

	ticks(t, r, 2)

	if got := stateOf(t, r, other); got != tracker.StateWorking || r.land.HoldsTicket(other) {
		t.Fatalf("#%d %s, ticket %t; want it barred by the claim of #%d over docs/new.md", other, got, r.land.HoldsTicket(other), holder)
	}

	if why := decided(t, r, other); !strings.Contains(why, "claim") {
		t.Fatalf("#%d decided %q, want the claim's wait", other, why)
	}
}

// BenchmarkIdleAdvance times the advance phase of a tick over the fleet's 30 unchanged working issues.
func BenchmarkIdleAdvance(b *testing.B) {
	fl := newIdleFleet(b, 15, 6)
	ctx := hostCtx(b, fl.r)

	ticksIn(ctx, b, fl.r, 3)

	var spent time.Duration

	for b.Loop() {
		spent += fl.pass(ctx, nil)
	}

	b.ReportMetric(float64(spent.Microseconds())/float64(b.N)/1000, "advance-ms/op")
}
