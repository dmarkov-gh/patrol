package issueflow

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"patrol/internal/contract"
	"patrol/internal/engine"
	"patrol/internal/flow"
	"patrol/internal/proposal"
	"patrol/internal/session"
	"patrol/internal/store/storetest"
	"patrol/internal/testkit"
	"patrol/internal/tracker"
)

// gitUsers counts the readers of one lane's index at a time and the most it saw.
type gitUsers struct {
	mu        sync.Mutex
	now, most int
}

func (g *gitUsers) enter() {
	g.mu.Lock()
	defer g.mu.Unlock()

	g.now++
	g.most = max(g.most, g.now)
}

func (g *gitUsers) leave() {
	g.mu.Lock()
	defer g.mu.Unlock()

	g.now--
}

func (g *gitUsers) peak() int {
	g.mu.Lock()
	defer g.mu.Unlock()

	return g.most
}

// heldGate is a fake's wait: entered closes once the first call waits, release lets it go on.
type heldGate struct {
	entered chan struct{}
	release func()
	gate    chan struct{}
	first   atomic.Bool
}

func newHeldGate(t *testing.T) *heldGate {
	t.Helper()

	g := &heldGate{entered: make(chan struct{}), gate: make(chan struct{})}
	g.release = sync.OnceFunc(func() { close(g.gate) })
	t.Cleanup(g.release)

	return g
}

// hold makes the first call wait for release; later calls go on at once.
func (g *heldGate) hold(t *testing.T) {
	t.Helper()

	if g.first.CompareAndSwap(false, true) {
		close(g.entered)
		testkit.Await(t, "the gate's release", g.gate)
	}
}

// gateEnds makes r's end flights wait in endReader for g, counted as users of the lane's index.
func gateEnds(t *testing.T, r *Runner, g *heldGate, users *gitUsers) {
	t.Helper()

	plain := r.endReader
	r.endReader = func(ctx context.Context, st *tracker.Step, i *tracker.Item, stop bool) endFound {
		users.enter()
		defer users.leave()

		g.hold(t)

		return plain(ctx, st, i, stop)
	}
}

// endingLane is a taken issue with a step whose session is gone and whose log holds a, the worktree holding files.
func endingLane(t *testing.T, step, role string, a *answer, files ...string) (r *Runner, id int64, st tracker.Step) {
	t.Helper()

	r, _, _ = newRunner(t)
	id = takeLane(t, r)

	for _, p := range files {
		put(t, filepath.Join(r.Worktree(id), p), p+" edited\n")
	}

	st, err := r.t.StartStep(hostCtx(t, r), id, step, role, tracker.Tier{})
	noErr(t, err)
	put(t, r.stepLog(&st), resultLog(t, false, a))

	return r, id, st
}

// liveCode runs an issue to its code step, whose claude runs on with no answer yet.
func liveCode(t *testing.T) (r *Runner, f *fakeSessions, id int64, st tracker.Step) {
	t.Helper()

	r, f, _ = newRunner(t)
	id = fileBug(t, r, "typo in docs")

	f.answers["lead"] = ans(tracker.ResGroomed, groomed("docs/a.md"))
	f.answers[tracker.RoleCoder] = func(string) (answer, func()) { return answer{}, func() { f.live = true } }
	clean := cleanReview(contract.ModeIssue)
	f.answers[tracker.RoleReviewer] = ans(tracker.ResClean, &clean)
	stub(r).aliveFn = func(*session.Session) bool { return true }

	for k := 0; k < 8 && !slices.Contains(f.ran, tracker.RoleCoder); k++ {
		ticks(t, r, 1)
	}

	st = newestStepOf(t, r, id)
	if st.Step != tracker.StepCode || st.Ended != 0 {
		t.Fatalf("step %+v, ran %v; want an open code step", st, f.ran)
	}

	return r, f, id, st
}

// stepOf is the item's step with the id.
func stepOf(t *testing.T, r *Runner, item, id int64) tracker.Step {
	t.Helper()

	steps := allSteps(t, r, item)

	k := slices.IndexFunc(steps, func(s tracker.Step) bool { return s.ID == id })
	if k < 0 {
		t.Fatalf("no step %d in %+v", id, steps)
	}

	return steps[k]
}

// quickTick ticks once and fails when the tick held the runner lock 1s or more.
func quickTick(t *testing.T, r *Runner) {
	t.Helper()

	from := time.Now()

	r.Tick(hostCtx(t, r))

	if d := time.Since(from); d >= time.Second {
		t.Fatalf("the tick took %s, want under 1s", d)
	}
}

func TestSlowStopEndsOutsideLock(t *testing.T) {
	t.Parallel()

	for _, row := range []struct {
		name    string
		prepare func(t *testing.T, r *Runner, st *tracker.Step)
		result  string
		report  string
	}{
		{"answered", func(t *testing.T, r *Runner, st *tracker.Step) {
			t.Helper()
			put(t, filepath.Join(r.Worktree(st.Item), "docs", "a.md"), "b\n")
			put(t, r.stepLog(st), resultLog(t, false, &answer{Result: tracker.ResDone, Subject: "Fix docs typo",
				Lines: []string{"docs read right"}}))
		}, tracker.ResDone, ""},
		{"timeout", func(_ *testing.T, r *Runner, _ *tracker.Step) { r.StepTimeout = time.Nanosecond }, tracker.ResLost, timeoutReport},
	} {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()

			r, f, id, st := liveCode(t)
			keys, _ := sinkKeys(r)
			g := newHeldGate(t)
			f.stopHook = func(name string) {
				if name == SessionName(&st) {
					g.hold(t)
				}
			}
			r.EndWait = 50 * time.Millisecond

			row.prepare(t, r, &st)
			quickTick(t, r)

			d, _, err := r.t.Decision(t.Context(), id)
			noErr(t, err)

			if got := stepOf(t, r, id, st.ID); got.Ended != 0 || d.Reason != engine.ReasonStepEnding {
				t.Fatalf("step %+v, reason %q; want it open while its session stops, waiting %q", got, d.Reason, engine.ReasonStepEnding)
			}

			g.release()
			r.waitEnd(id)
			ticks(t, r, 1)

			got := stepOf(t, r, id, st.ID)
			if got.Result != row.result || !strings.HasPrefix(got.Output.Report, row.report) || slices.Contains(*keys, "runner-step") {
				t.Fatalf("step %+v, errors %q; want %s %q", got, *keys, row.result, row.report)
			}

			if next := newestStepOf(t, r, id); next.ID == st.ID {
				t.Errorf("newest step %+v, want the next one launched", next)
			}
		})
	}
}

func TestSlowWorktreeReadEndsOutsideLock(t *testing.T) {
	t.Parallel()

	clean := cleanReview(contract.ModeIssue)

	for _, row := range []struct {
		name, step, role string
		answer           answer
		want             string
	}{
		{"code done", tracker.StepCode, tracker.RoleCoder,
			answer{Result: tracker.ResDone, Subject: "Fix docs", Lines: []string{"docs read right"}}, tracker.ResDone},
		{"review clean", tracker.StepReview, tracker.RoleReviewer, answer{Result: contract.VerdictApprove, Output: clean},
			tracker.ResClean},
	} {
		t.Run(strings.ReplaceAll(row.name, " ", "_"), func(t *testing.T) {
			t.Parallel()

			r, id, st := endingLane(t, row.step, row.role, &row.answer, "docs/a.md", "docs/extra.md")
			ctx := hostCtx(t, r)
			g := newHeldGate(t)
			gateEnds(t, r, g, &gitUsers{})
			r.EndWait = 50 * time.Millisecond

			quickTick(t, r)
			testkit.Await(t, "the end flight reads", g.entered)

			if got := stepOf(t, r, id, st.ID); got.Ended != 0 {
				t.Fatalf("step %+v, want it open while its worktree is read", got)
			}

			g.release()
			r.waitEnd(id)

			_, tree, err := r.state(ctx, id)
			noErr(t, err)
			base, err := r.laneBase(ctx, r.Worktree(id))
			noErr(t, err)

			var outside []string

			if row.step == tracker.StepCode {
				found := r.outsidePlan(ctx, id, tracker.KindIssue)
				for _, f := range found {
					outside = append(outside, f.Path)
				}
			}

			r.settle(ctx, false)

			got := stepOf(t, r, id, st.ID)

			var findings []string
			for _, f := range got.Output.Findings {
				findings = append(findings, f.Path)
			}

			if got.Result != row.want || got.Tree != tree || got.Base != base || !slices.Equal(findings, outside) {
				t.Fatalf("step %s %q tree %s base %s findings %q; want %s tree %s base %s findings %q", got.Result,
					got.Output.Report, got.Tree, got.Base, findings, row.want, tree, base, outside)
			}

			i := &tracker.Item{ID: id, Kind: tracker.KindIssue}
			if row.step == tracker.StepReview && !r.ReviewedBy(ctx, i, st.ID) {
				t.Errorf("the reviewed ref does not name review step %d", st.ID)
			}
		})
	}
}

// TestSettleCodeGitOutsideLock has the end flight settle the lane, so the apply only records it.
func TestSettleCodeGitOutsideLock(t *testing.T) {
	t.Parallel()

	const rule = ".claude/agents/x.md"

	resolving := func(text string) func(t *testing.T) (*Runner, int64) {
		return func(t *testing.T) (*Runner, int64) {
			t.Helper()

			r, _, root := newRunner(t)
			id := conflictLane(t, r, root)
			checkConflict(t, r, root, id, r.refresh(t.Context(), id))

			if text != "" {
				put(t, filepath.Join(r.Worktree(id), "docs", "a.md"), text)
			}

			return r, id
		}
	}
	proposing := func(rel string) func(t *testing.T) (*Runner, int64) {
		return func(t *testing.T) (*Runner, int64) {
			t.Helper()

			r, _, _ := newRunner(t)
			id := takeLane(t, r)

			_, err := store(t, r).Add(t.Context(), &proposal.Draft{Issue: id, Author: "item:1:coder:1",
				Target: proposal.Lane, Root: r.Worktree(id), Path: rel, Why: "why", Data: []byte("rule\n")})
			noErr(t, err)

			return r, id
		}
	}

	for _, row := range []struct {
		name     string
		setup    func(t *testing.T) (*Runner, int64)
		limited  bool
		result   string // "" leaves the step open
		conflict []string
		unmerged []string
		settled  func(t *testing.T, r *Runner, id int64)
	}{
		{name: "resolved conflict", setup: resolving("both\n"), result: tracker.ResDone, conflict: []string{"docs/a.md"}},
		{name: "markers left", setup: resolving(""), result: tracker.ResBlocked, conflict: []string{"docs/a.md"},
			unmerged: []string{"docs/a.md"}},
		{name: "old migration", setup: func(t *testing.T) (*Runner, int64) {
			t.Helper()

			r, _, root := newRunner(t)
			moveMain(t, root, migrationsDir+mainStamp, "-- main\n")
			id := takeLane(t, r)
			put(t, filepath.Join(r.Worktree(id), migrationsDir, oldStamp), "-- lane\n")
			put(t, filepath.Join(r.Worktree(id), oldStampRef), `const m = "20190101000000_lane.sql" // 20190101000000_lane`+"\n")

			return r, id
		}, result: tracker.ResDone, settled: func(t *testing.T, r *Runner, id int64) {
			t.Helper()
			wantRestamped(t, r.Worktree(id), strings.Join(patrolNotes(t, r, id), "\n"))
		}},
		{name: "proposed file", setup: proposing(rule), result: tracker.ResDone,
			settled: func(t *testing.T, r *Runner, id int64) {
				t.Helper()

				if _, err := os.Stat(filepath.Join(r.Worktree(id), rule)); err != nil {
					t.Errorf("the proposed file is not in the lane: %v", err)
				}
			}},
		{name: "refused proposal", setup: proposing("docs/x.md"), result: tracker.ResLost},
		{name: "usage limit", setup: resolving("both\n"), limited: true, unmerged: []string{"docs/a.md"}},
	} {
		t.Run(strings.ReplaceAll(row.name, " ", "_"), func(t *testing.T) {
			t.Parallel()

			r, id := row.setup(t)
			ctx := hostCtx(t, r)

			st, err := r.t.StartStep(ctx, id, tracker.StepCode, tracker.RoleCoder, tracker.Tier{})
			noErr(t, err)

			put(t, r.stepLog(&st),
				resultLog(t, false, &answer{Result: tracker.ResDone, Subject: "Fix docs", Lines: []string{"docs read right"}}))

			// A settle holds a limited step before any flight, so that row reads the end itself.
			if row.limited {
				reset := strconv.FormatInt(time.Now().Add(time.Hour).Unix(), 10)
				put(t, r.stepLog(&st),
					strings.Replace(limitedLog(reset), `"usage":`, `"structured_output":{"result":"done"},"usage":`, 1))

				i, gerr := r.t.Get(ctx, id)
				noErr(t, gerr)

				if f := r.readEnd(ctx, &st, &i, false); f.Settled != nil || !f.Log.Limits.Rejected {
					t.Fatalf("end read %+v, want a limited step's lane left alone", f)
				}
			} else {
				g := newHeldGate(t)
				gateEnds(t, r, g, &gitUsers{})
				r.EndWait = 50 * time.Millisecond

				quickTick(t, r)
				testkit.Await(t, "the end flight reads", g.entered)
				g.release()
				r.waitEnd(id)
			}

			if left := r.conflicted(ctx, id); !slices.Equal(left, row.unmerged) {
				t.Fatalf("unmerged %q after the flight, want %q", left, row.unmerged)
			}

			if row.settled != nil {
				row.settled(t, r, id)
			}

			_, tree, err := r.state(ctx, id)
			noErr(t, err)
			base, err := r.laneBase(ctx, r.Worktree(id))
			noErr(t, err)

			r.settle(ctx, false)

			got := stepOf(t, r, id, st.ID)
			if got.Result != row.result || !slices.Equal(got.Output.Conflict, row.conflict) {
				t.Fatalf("step %q %q conflict %q, want %q conflict %q", got.Result, got.Output.Report, got.Output.Conflict,
					row.result, row.conflict)
			}

			if row.result == tracker.ResDone && (got.Tree != tree || got.Base != base) {
				t.Errorf("tree %s base %s, want %s %s", got.Tree, got.Base, tree, base)
			}
		})
	}
}

func TestStepEndInFlightYields(t *testing.T) {
	t.Parallel()

	done := answer{Result: tracker.ResDone, Subject: "Fix docs", Lines: []string{"docs read right"}}

	for _, row := range []struct {
		name   string
		during func(t *testing.T, r *Runner, id int64, users *gitUsers) (after func())
		result string
		report string
	}{
		{"close", func(t *testing.T, r *Runner, id int64, _ *gitUsers) func() {
			t.Helper()

			return inBackground(t, func() error { return r.Close(hostCtx(t, r), id, "not needed") })
		}, tracker.ResStopped, reportStopped},
		{"user stop", func(t *testing.T, r *Runner, id int64, _ *gitUsers) func() {
			t.Helper()

			return inBackground(t, func() error { return r.StopIssue(hostCtx(t, r), id, "") })
		}, tracker.ResStopped, reportStopped},
		{"new attempt", func(t *testing.T, r *Runner, id int64, _ *gitUsers) func() {
			t.Helper()

			db, err := storetest.Open(t, r.paths)
			noErr(t, err)
			_, err = db.ExecContext(t.Context(), `UPDATE item SET attempt = attempt + 1 WHERE id = ?`, id)
			noErr(t, err)

			return func() {}
		}, tracker.ResStopped, "a new attempt began"},
		{"lane read", func(t *testing.T, r *Runner, id int64, users *gitUsers) func() {
			t.Helper()

			var reads atomic.Int32

			r.laneReader = func(ctx context.Context, in *flow.Input) error {
				users.enter()
				defer users.leave()

				reads.Add(1)

				return r.readLane(ctx, in)
			}

			if !r.readPending(id) {
				t.Error("the lane is not pending while its step's end is read")
			}

			i, err := r.t.Get(t.Context(), id)
			noErr(t, err)

			wait := inBackground(t, func() error { return r.keptLane(hostCtx(t, r), &flow.Input{Item: i}) })

			return func() {
				wait()

				if reads.Load() == 0 {
					t.Error("the input read no lane")
				}
			}
		}, tracker.ResDone, ""},
		{"restart", func(t *testing.T, r *Runner, _ int64, _ *gitUsers) func() {
			t.Helper()

			f, ok := r.sessions.(*fakeSessions)
			if !ok {
				t.Fatal("no fake sessions")
			}

			restub(r, f, &Config{Proposals: r.proposals, Awake: r.Keeper}, nil).Recover(hostCtx(t, r))

			return func() {}
		}, tracker.ResDone, ""},
	} {
		t.Run(strings.ReplaceAll(row.name, " ", "_"), func(t *testing.T) {
			t.Parallel()

			r, id, st := endingLane(t, tracker.StepCode, tracker.RoleCoder, &done, "docs/a.md")
			ctx := hostCtx(t, r)
			keys, _ := sinkKeys(r)
			users := &gitUsers{}
			g := newHeldGate(t)
			gateEnds(t, r, g, users)
			r.EndWait = 50 * time.Millisecond

			quickTick(t, r)
			testkit.Await(t, "the end flight reads", g.entered)

			after := row.during(t, r, id, users)

			g.release()
			after()
			r.waitEnd(id)
			r.flights.Wait()
			r.settle(ctx, false)

			got := stepOf(t, r, id, st.ID)
			if got.Result != row.result || got.Output.Report != row.report && row.report != "" {
				t.Fatalf("step %s %q, want %s %q", got.Result, got.Output.Report, row.result, row.report)
			}

			if slices.Contains(*keys, "runner-step") || users.peak() > 1 {
				t.Errorf("errors %q, %d git users of the lane at once; want none and one", *keys, users.peak())
			}
		})
	}
}

// inBackground runs run off the test goroutine; the returned wait fails the test on its error.
func inBackground(t *testing.T, run func() error) (wait func()) {
	t.Helper()

	var err error

	finished := make(chan struct{})

	go func() {
		err = run()

		close(finished)
	}()

	return func() {
		t.Helper()

		if testkit.Await(t, "the call returns", finished) && err != nil {
			t.Errorf("the call failed: %v", err)
		}
	}
}

func TestTickStageNamedInSlowLine(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)

	var lines []string

	stub(r).warnSink = func(_ string, _ int64, _, format string, args ...any) {
		lines = append(lines, fmt.Sprintf(format, args...))
	}
	r.SlowTick = time.Nanosecond

	slow := time.Now().Add(-time.Second)

	r.TickStage("outside", slow)

	pass := r.BeginTick()

	r.TickStage("input", time.Now())
	r.TickStage("move", slow)
	r.TickStage("close remove", slow)
	r.TickStage("forge approve", slow)
	r.EndTick(pass)

	if len(lines) != 1 {
		t.Fatalf("slow tick lines %q, want one", lines)
	}

	for _, want := range []string{"stage move", "stage close remove", "stage forge approve"} {
		if !strings.Contains(lines[0], want) {
			t.Errorf("the slow tick line lacks %q: %s", want, lines[0])
		}
	}

	for _, not := range []string{"stage outside", "stage input"} {
		if strings.Contains(lines[0], not) {
			t.Errorf("the slow tick line holds %q: %s", not, lines[0])
		}
	}

	lines = nil
	pass = r.BeginTick()

	r.TickMove("advance", tracker.KindPart, 7, slow)
	r.EndTick(pass)

	if len(lines) != 1 || !strings.Contains(lines[0], "stage unnamed") {
		t.Errorf("an advance over a second with no stage lacks stage unnamed: %q", lines)
	}

	lines = nil
	pass = r.BeginTick()

	r.TickStage("move", slow)
	r.TickMove("advance", tracker.KindPart, 7, slow)
	r.EndTick(pass)

	if len(lines) != 1 || strings.Contains(lines[0], "stage unnamed") {
		t.Errorf("an advance with a named stage holds stage unnamed: %q", lines)
	}
}

func TestSlowTickNamesStartParts(t *testing.T) {
	t.Parallel()

	good := &answer{Result: tracker.ResGroomed, Output: *groomed("docs/a.md")}
	r, f, st := liveGroom(t, resultLog(t, false, good))

	var (
		mu    sync.Mutex
		lines []string
	)

	stub(r).warnSink = func(key string, _ int64, _, format string, args ...any) {
		mu.Lock()
		defer mu.Unlock()

		lines = append(lines, key+" "+fmt.Sprintf(format, args...))
	}
	r.SlowTick = time.Nanosecond
	stub(r).readyFn = func(tracker.Kind) bool { return false }

	g := newHeldGate(t)
	f.stopHook = func(string) { g.hold(t) }

	ticked := inBackground(t, func() error {
		r.Tick(hostCtx(t, r))

		return nil
	})

	testkit.Await(t, "the session stop", g.entered)

	stopped := time.Now()

	testkit.Eventually(t, "the stop takes 150ms", func() bool { return time.Since(stopped) >= 150*time.Millisecond })
	g.release()
	ticked()

	mu.Lock()
	line := strings.Join(lines, "\n")
	mu.Unlock()

	// No kind is ready: the tick ends after its start phase.
	for _, want := range []string{"; start ", "slow: ", "start settle ", fmt.Sprintf("settle issue #%d ", st.Item)} {
		if !strings.Contains(line, want) {
			t.Errorf("the slow tick line lacks %q: %s", want, line)
		}
	}

	if got := onlyStep(t, r, st.Item); got.Result != tracker.ResGroomed {
		t.Errorf("step %s %q, want it groomed", got.Result, got.Output.Report)
	}
}
