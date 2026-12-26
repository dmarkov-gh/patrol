package issueflow

import (
	"context"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"patrol/internal/engine"
	"patrol/internal/flow"
	"patrol/internal/proc"
	"patrol/internal/queue"
	"patrol/internal/testkit"
	"patrol/internal/tracker"
)

// limitIssue is a working issue with its step open.
func limitIssue(t *testing.T, r *Runner, step string) (id, stepID int64) {
	t.Helper()

	id = groomedIssue(t, r)
	noErr(t, r.t.SetState(t.Context(), id, tracker.RolePatrol, tracker.StateWorking, tracker.Waiting{}))

	st, err := r.t.StartStep(t.Context(), id, step, tracker.RolePatrol, tracker.Tier{})
	noErr(t, err)

	return id, st.ID
}

// launchKind is the kind launchMove answers for the issue's next step with a free slot.
func launchKind(t *testing.T, r *Runner, id int64, step string) string {
	t.Helper()

	i, err := r.t.Get(t.Context(), id)
	noErr(t, err)

	in, err := r.Input(t.Context(), &i)
	noErr(t, err)

	f := r.final(t.Context(), in, &flow.Decision{Kind: flow.Launch, Step: step, Role: tracker.RoleCoder}, true)
	kind, err := r.launchMove(t.Context(), in, &f, true)
	noErr(t, err)

	return kind
}

// stepWaitsOf is stepWaits of the slot outcome DecideMove gives the launch d of in.
func stepWaitsOf(ctx context.Context, r *Runner, in *flow.Input, d *flow.Decision, free bool) bool {
	in.Gates.Slot = r.slotGate(ctx, in, d, free, false)
	f := flow.DecideMove(in, d)

	return r.StepWaits(in, &f)
}

func TestHeavyGateHoldsThirdHeavyStep(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	r.Running().Slots[tracker.KindIssue] = 4
	r.Waiting, r.LimitWait = map[int64]string{}, map[int64]bool{}

	a, stepA := limitIssue(t, r, tracker.StepChecks)
	b, _ := limitIssue(t, r, tracker.StepChecks)
	c := groomedIssue(t, r)
	noErr(t, r.t.SetState(t.Context(), c, tracker.RolePatrol, tracker.StateWorking, tracker.Waiting{}))

	if got := r.limitHolders(t.Context()); !slices.Equal(got, []LimitHold{{a, tracker.StepChecks}, {b, tracker.StepChecks}}) {
		t.Fatalf("holders %v, want #%d and #%d checks", got, a, b)
	}

	if kind := launchKind(t, r, c, tracker.StepChecks); kind != engine.WaitSlot || !r.LimitWait[c] {
		t.Fatalf("third heavy step: %q, heavy wait %v; want a wait for a heavy slot", kind, r.LimitWait)
	}

	_, err := r.t.EndStep(t.Context(), stepA, &tracker.End{Result: tracker.ResPassed})
	noErr(t, err)

	if r.stepFull(t.Context(), tracker.StepChecks) {
		t.Fatal("heavy slots full after one step ended")
	}

	delete(r.LimitWait, c)

	if kind := launchKind(t, r, c, tracker.StepChecks); kind == engine.WaitSlot || r.LimitWait[c] {
		t.Fatalf("third heavy step: %q, heavy wait %v; want it started once a heavy slot freed", kind, r.LimitWait)
	}

	r.flights.Wait()

	if st, err := r.t.Steps(t.Context(), c, 0); err != nil || !slices.ContainsFunc(st, func(s tracker.Step) bool { return s.Step == tracker.StepChecks }) {
		t.Fatalf("steps of #%d: %v %v, want a checks step", c, st, err)
	}
}

func TestLoweredLimitHoldsNewSteps(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	f.live = true
	f.answers["coder"] = ans(tracker.ResDone, &tracker.Output{Subject: "Fix"})
	r.Waiting, r.LimitWait = map[int64]string{}, map[int64]bool{}

	// limits puts slots issue slots and a code limit of code in effect.
	limits := func(slots, code int) {
		disk := queue.Default()
		disk.Parallel = slots
		disk.Steps[tracker.StepCode] = queue.Step{Parallel: code}
		levels := r.Levels().WithLive(disk)
		r.SetRunning(&engine.Running{Slots: map[tracker.Kind]int{tracker.KindIssue: levels.Slots()}, Levels: levels})
	}
	limits(4, 3)

	a, _ := limitIssue(t, r, tracker.StepCode)
	b, _ := limitIssue(t, r, tracker.StepCode)
	next := groomedIssue(t, r)

	for _, low := range [][2]int{{4, 1}, {1, 0}} {
		limits(low[0], low[1])
		ticks(t, r, 2)

		if got := openStepIDs(t, r); !slices.Equal(got, []int64{a, b}) {
			t.Fatalf("%d slots, code limit %d: open steps of %v, want those of #%d and #%d alone", low[0], low[1], got, a, b)
		}
	}

	limits(4, 3)
	ticks(t, r, 2)

	if len(allSteps(t, r, next)) == 0 {
		t.Errorf("#%d has no step under the raised limits", next)
	}
}

// launchChecks moves the issue to its checks with a free slot and keeps the move, as a tick does.
func launchChecks(t *testing.T, r *Runner, id int64, quick bool) (kind, reason string) {
	t.Helper()

	i, err := r.t.Get(t.Context(), id)
	noErr(t, err)

	in, err := r.Input(t.Context(), &i)
	noErr(t, err)

	f := r.final(t.Context(), in, &flow.Decision{Kind: flow.Launch, Step: tracker.StepChecks, Role: tracker.RoleCoder, Quick: quick}, true)
	r.keepMove(id, &f.Move)

	kind, err = r.launchMove(t.Context(), in, &f, true)
	noErr(t, err)

	return kind, f.Reason
}

// launchHeld is a quick round launched and seen before its flight can end.
func launchHeld(t *testing.T, r *Runner, id int64) {
	t.Helper()

	r.mu.Lock()
	kind, reason := launchChecks(t, r, id, true)
	open, err := r.OpenStepsOf(t.Context(), tracker.KindIssue)
	marked := r.land.RunsChecks(id)
	r.mu.Unlock()
	r.flights.Wait()
	noErr(t, err)

	if !slices.ContainsFunc(open, func(s tracker.OpenStep) bool { return s.Item == id && s.Quick }) || marked {
		t.Fatalf("quick round of #%d: %q %q, open %v, slot-free mark %v; want an open quick step and no mark",
			id, kind, reason, open, marked)
	}
}

func TestQuickChecksHaveTheirOwnPlace(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	ctx := t.Context()
	r.Running().Slots[tracker.KindIssue] = 8
	r.Levels().Steps[tracker.StepChecks] = queue.Step{Parallel: 1}
	r.Waiting, r.LimitWait = map[int64]string{}, map[int64]bool{}

	full, fullStep := limitIssue(t, r, tracker.StepChecks)

	launchHeld(t, r, workingIssue(t, r))

	first := workingIssue(t, r)
	st, err := r.t.StartQuickChecks(ctx, first)
	noErr(t, err)

	second := workingIssue(t, r)
	if kind, reason := launchChecks(t, r, second, true); kind != engine.WaitSlot ||
		!strings.Contains(reason, fmt.Sprintf("1 of 1 busy, held by #%d", first)) {
		t.Errorf("second quick round: %q %q, want a wait for #%d", kind, reason, first)
	}

	other := workingIssue(t, r)
	r.order = []int64{second, other}

	if kind, reason := launchChecks(t, r, other, false); kind != engine.WaitSlot ||
		!strings.HasSuffix(reason, fmt.Sprintf("1 of 1 busy, held by #%d", full)) {
		t.Errorf("second full round: %q %q, want a wait for #%d alone", kind, reason, full)
	}

	delete(r.LimitWait, other)

	_, err = r.t.EndStep(ctx, fullStep, &tracker.End{Result: tracker.ResPassed})
	noErr(t, err)

	if r.stepFull(ctx, tracker.StepChecks) || r.limitAhead(ctx, other, tracker.StepChecks) || (checksHost{r}).Wanted(ctx) {
		t.Errorf("waiting quick round #%d bars full checks or claims them wanted", second)
	}

	_, err = r.t.EndStep(ctx, st.ID, &tracker.End{Result: tracker.ResPassed})
	noErr(t, err)

	holder := workingIssue(t, r)
	r.land.Hold(holder)
	launchHeld(t, r, holder)
}

func TestLateQuickRoundSaysWhatItWaited(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	ctx := t.Context()
	lines, _ := idleLines(r)
	start := time.Now()

	var offset atomic.Int64

	offset.Store(int64(2 * time.Minute))

	r.Clock = func() time.Time { return start.Add(time.Duration(offset.Load())) }
	r.Waiting, r.LimitWait = map[int64]string{}, map[int64]bool{}

	limitIssue(t, r, tracker.StepChecks) // a gated step, so the Mac holds
	id := workingIssue(t, r)
	overload(r)

	kind, reason := launchChecks(t, r, id, true)
	if kind != engine.WaitSlot {
		t.Fatalf("quick round on an overloaded Mac: %q %q, want a wait", kind, reason)
	}

	r.StoreReason(ctx, id, tracker.StepChecks, reason)

	i, err := r.t.Get(ctx, id)
	noErr(t, err)

	r.logIdle(ctx, []tracker.Item{i})
	wantIdleLine(t, *lines, id, "CPU")

	*lines = nil
	stub(r).overload = func() string { return "" }

	r.mu.Lock()
	r.beginWork(id, "move onto main")
	r.StoreReason(ctx, id, tracker.StepChecks, flow.ReasonOutsideTick)
	offset.Store(int64(5 * time.Minute))
	r.prepAway(ctx, id, func(context.Context) bool { return false })
	r.mu.Unlock()
	r.flights.Wait()

	launchHeld(t, r, id)

	got := strings.Join(linesFor(*lines, id), "\n")
	for _, want := range []string{"CPU", "move onto main for 3m0s"} {
		if !strings.Contains(got, want) {
			t.Errorf("lines %q at the late start of #%d lack %q", got, id, want)
		}
	}
}

func TestIdleLineNamesLaneWork(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	f.answers[tracker.RoleCoder] = ans(tracker.ResDone, &tracker.Output{Subject: "Fix"}) // the step after the move
	ctx := t.Context()
	lines, _ := idleLines(r)
	id := takeLane(t, r)
	start := time.Now()

	var offset atomic.Int64

	r.Clock = func() time.Time { return start.Add(time.Duration(offset.Load())) }

	i, err := r.t.Get(ctx, id)
	noErr(t, err)

	in, err := r.Input(ctx, &i)
	noErr(t, err)

	r.mu.Lock()
	defer r.flights.Wait()
	defer r.mu.Unlock() // the flight cannot end while mu is held

	if due, ok := r.refreshDue(ctx, in); !due && !r.moving[id] {
		t.Fatalf("no move onto main: due %t, ok %t", due, ok)
	}

	r.StoreReason(ctx, id, tracker.StepCode, flow.ReasonOutsideTick)

	for _, at := range []time.Duration{6 * time.Minute, 7 * time.Minute} {
		offset.Store(int64(at))
		r.logIdle(ctx, []tracker.Item{i})
	}

	wantIdleLine(t, *lines, id, flow.ReasonOutsideTick+": move onto main for 6m0s")
}

func TestHeavyWaitKeepsSlot(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	f.live = true
	r.Running().Slots[tracker.KindIssue] = 2
	r.Levels().Steps[tracker.StepCode] = queue.Step{Parallel: 1}

	running, _ := limitIssue(t, r, tracker.StepCode)
	waiting := groomedIssue(t, r)
	noErr(t, r.t.SetState(t.Context(), waiting, tracker.RolePatrol, tracker.StateWorking, tracker.Waiting{}))
	fresh := groomedIssue(t, r)

	for tick := range 3 {
		ticks(t, r, 1)

		if got := r.SlotHolders(); !slices.Contains(got, waiting) || !slices.Contains(got, running) {
			t.Fatalf("tick %d: holders %v, want #%d waiting for the code limit kept beside #%d", tick, got, waiting, running)
		}

		if _, heavy := r.LimitHolds(); !slices.Contains(heavy, waiting) {
			t.Fatalf("tick %d: heavy waits %v, want #%d", tick, heavy, waiting)
		}
	}

	if got := len(allSteps(t, r, fresh)); got != 0 || len(launchedFor(f, fresh)) != 0 {
		t.Errorf("#%d has %d steps, launched %v; want no step while both slots are held", fresh, got, launchedFor(f, fresh))
	}

	r.LimitWait = map[int64]bool{7: true}
	p := &pool{limit: 4, used: 2, ids: []int64{7}}
	r.seatMove(&tracker.Item{ID: 7, Kind: tracker.KindIssue}, engine.WaitSlot, true, p)

	if p.open() || !p.holds(7) {
		t.Errorf("pool open %v, holds #7 %v; want a wait for the step limit to keep its slot and close intake", p.open(), p.holds(7))
	}
}

func TestOffPoolChecksWaiterLeavesGroomedTake(t *testing.T) {
	t.Parallel()

	r, _, _ := liveRunner(t, 3, 0)
	r.Levels().Steps[tracker.StepChecks] = queue.Step{Parallel: 1}

	waiter := groomedIssue(t, r)
	ticks(t, r, 3)

	limitIssue(t, r, tracker.StepChecks)
	endOpenSteps(t, r, waiter)
	unqueue(t, r, waiter)
	r.unseat(waiter)

	medium := groomedIssue(t, r)
	noErr(t, r.t.SetLevel(t.Context(), medium, tracker.AuthorUser, "medium", ""))
	ticks(t, r, 2) // the first tick reads the waiter's lane outside it, a wait that still counts

	_, heavy := r.LimitHolds()
	if held := r.SlotHolders(); !slices.Contains(heavy, waiter) || !slices.Contains(held, waiter) {
		t.Fatalf("holders %v, heavy waits %v; want #%d waiting for checks in a free slot", held, heavy, waiter)
	}

	wantState(t, r, medium, tracker.StateWorking)
}

// laneReads records the git subcommands run in dir under h until the test ends; taken returns and forgets them.
func laneReads(t *testing.T, h *proc.Host, dir string) (taken func() []string) {
	t.Helper()

	var (
		mu    sync.Mutex
		calls []string
	)

	t.Cleanup(h.TraceGit(func(at string, args []string) {
		if at == dir {
			mu.Lock()
			defer mu.Unlock()

			calls = append(calls, args[0])
		}
	}))

	return func() []string {
		mu.Lock()
		defer mu.Unlock()

		out := calls
		calls = nil

		return out
	}
}

// readsLane says the calls hold a read of the lane.
func readsLane(calls []string) bool {
	return slices.Contains(calls, "add") || slices.Contains(calls, "merge-base")
}

func TestInputCachesLaneWhileWaiting(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	r.Running().Slots[tracker.KindIssue] = 3
	r.Levels().Steps[tracker.StepChecks] = queue.Step{Parallel: 1}
	r.Levels().Steps[queue.StepLand] = queue.Step{} // no checks run outside the limit
	limitIssue(t, r, tracker.StepChecks)

	id := groomedIssue(t, r)
	f.answers["coder"] = func(string) (answer, func()) {
		return answer{Result: tracker.ResDone, Subject: "Fix"},
			func() { put(t, filepath.Join(r.Worktree(id), "docs", "b.md"), "lane\n") }
	}

	h := proc.NewHost()
	ctx := proc.With(t.Context(), h)

	ticksIn(ctx, t, r, 4)

	if _, heavy := r.LimitHolds(); !slices.Contains(heavy, id) {
		t.Fatalf("heavy waits %v, want #%d waiting for checks, ran %q", heavy, id, f.ran)
	}

	i, err := r.t.Get(ctx, id)
	noErr(t, err)

	first, err := r.Input(ctx, &i)
	noErr(t, err)

	taken := laneReads(t, h, r.Worktree(id))

	second, err := r.Input(ctx, &i)
	noErr(t, err)

	if calls := taken(); readsLane(calls) {
		t.Errorf("second input ran %v, want no read of the lane", calls)
	}

	if second.Tree != first.Tree || second.Base != first.Base || !slices.Equal(second.Changed, []string{"docs/b.md"}) {
		t.Errorf("second input read %q on %q %v, first %q on %q", second.Tree, second.Base, second.Changed, first.Tree, first.Base)
	}

	ticksIn(ctx, t, r, 1)

	if calls := taken(); len(calls) > 0 {
		t.Errorf("a waiting tick ran %v in the lane, want none: the lane key comes from the ref files", calls)
	}
}

func TestInputRereadsLaneAfterStepEnds(t *testing.T) {
	t.Parallel()

	r, _, root := newRunner(t)
	local := localRepo(t, r, root, map[string]string{"claude/a.md": "old\n"})
	id := takeLane(t, r)
	wt := r.Worktree(id)

	h := proc.NewHost()
	input := func() *flow.Input {
		t.Helper()

		i, err := r.t.Get(t.Context(), id)
		noErr(t, err)

		in, err := r.Input(proc.With(t.Context(), h), &i)
		noErr(t, err)

		return in
	}

	input()

	taken := laneReads(t, h, wt)

	for _, c := range []struct {
		what   string
		change func()
		check  func(was, now *flow.Input) bool
	}{
		{"a step ends", func() {
			st, err := r.t.StartStep(t.Context(), id, tracker.StepCode, tracker.RoleCoder, tracker.Tier{})
			noErr(t, err)
			put(t, filepath.Join(wt, "docs", "a.md"), "coded\n")
			_, err = r.t.EndStep(t.Context(), st.ID, &tracker.End{Result: tracker.ResDone})
			noErr(t, err)
		}, func(was, now *flow.Input) bool { return now.Tree != was.Tree }},
		{"the lane commits", func() {
			git(t, wt, "commit", "-q", "-a", "-m", "lane")
		}, func(was, now *flow.Input) bool { return now.Tree == was.Tree }},
		{"main moves", func() {
			git(t, root, "commit", "-q", "--allow-empty", "-m", "main moves")
		}, func(_, now *flow.Input) bool { return now.Behind }},
		{"a local file is proposed", func() {
			put(t, filepath.Join(r.proposedLocalDir(id), "claude", "a.md"), "new\n")
		}, func(was, now *flow.Input) bool {
			return slices.Contains(now.Changed, "local/claude/a.md") && now.Tree != was.Tree
		}},
		{"the live local repo takes it", func() {
			put(t, filepath.Join(local, "claude", "a.md"), "new\n")
			git(t, local, "commit", "-q", "-a", "-m", "taken")
		}, func(_, now *flow.Input) bool { return !slices.Contains(now.Changed, "local/claude/a.md") }},
		{"the index changes", func() {
			put(t, filepath.Join(wt, "docs", "c.md"), "staged\n")
			git(t, wt, "add", "docs/c.md")
		}, func(_, now *flow.Input) bool { return slices.Contains(now.Changed, "docs/c.md") }},
	} {
		was := input()

		c.change()
		taken() // the change's own git

		now := input()
		if calls := taken(); !readsLane(calls) || !c.check(was, now) {
			t.Errorf("after %s: ran %v, tree %q was %q, changed %v, behind %t", c.what, calls, now.Tree, was.Tree, now.Changed, now.Behind)
		}
	}
}

func TestHeavyQueueTakesLandPathFirst(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	r.Levels().Steps[tracker.StepChecks] = queue.Step{Parallel: 1}
	r.Waiting, r.LimitWait = map[int64]string{}, map[int64]bool{}

	plain := groomedIssue(t, r)
	land := groomedIssue(t, r)

	for _, id := range []int64{plain, land} {
		noErr(t, r.t.SetState(t.Context(), id, tracker.RolePatrol, tracker.StateWorking, tracker.Waiting{}))
	}

	r.toldMu.Lock()
	r.land.Seam().Path[land] = true
	r.toldMu.Unlock()

	list := make([]tracker.Item, 0, 2)

	for _, id := range []int64{plain, land} {
		i, err := r.t.Get(t.Context(), id)
		noErr(t, err)

		list = append(list, i)
	}

	ordered, _ := r.aheadFirst(t.Context(), list)
	if ordered[0].ID != land {
		t.Fatalf("order %d, %d; want land path #%d first", ordered[0].ID, ordered[1].ID, land)
	}

	if kind := launchKind(t, r, ordered[0].ID, tracker.StepChecks); kind == engine.WaitSlot {
		t.Fatal("land path waited for the free heavy slot")
	}

	r.flights.Wait()

	limitIssue(t, r, tracker.StepChecks) // the land path's checks hold the one heavy slot

	if kind := launchKind(t, r, ordered[1].ID, tracker.StepChecks); kind != engine.WaitSlot || !r.LimitWait[plain] {
		t.Fatalf("ordinary checks: %q, heavy wait %v; want it to wait behind the land path", kind, r.LimitWait)
	}
}

func TestLandTicketHolderTakesCheckSlot(t *testing.T) {
	t.Parallel()

	wantTakesCheckSlot(t, func(r *Runner, id int64) { r.land.Hold(id) })
}

func TestYieldedConflictTakesSlot(t *testing.T) {
	t.Parallel()

	wantTakesCheckSlot(t, func(r *Runner, id int64) { r.land.Yield(id, 0) })
}

// codedIssue is a working issue whose code step is done and reviewed clean, so its checks are next.
func codedIssue(tb testing.TB, r *Runner) int64 {
	tb.Helper()

	id := takeLane(tb, r)
	reviewClean(tb, r, id)

	return id
}

// unqueue leaves the issues a before:land approval open, so their checks run outside the land queue.
func unqueue(tb testing.TB, r *Runner, ids ...int64) {
	tb.Helper()

	for _, id := range ids {
		noErr(tb, r.t.AddApprovals(tb.Context(), id, []tracker.Approval{{Bind: tracker.BindBeforeLand, By: "guard"}}))
	}
}

// reviewClean ends a done code step and a clean review of the issue's tree.
func reviewClean(tb testing.TB, r *Runner, id int64) {
	tb.Helper()

	_, tree, err := r.state(hostCtx(tb, r), id)
	noErr(tb, err)

	endRound(tb, r, id, tracker.StepCode, tracker.RoleCoder, tracker.ResDone, tree, &tracker.Output{})
	endRound(tb, r, id, tracker.StepReview, tracker.RoleReviewer, tracker.ResClean, tree, &tracker.Output{})
}

// holderBesideFullSlots is a runner whose two issue slots are held, first's by its open checks, beside the land ticket
// holder whose recheck is next, with one of the two checks places free.
func holderBesideFullSlots(t *testing.T) (r *Runner, root string, first, yielder, holder int64) {
	t.Helper()

	r, f, root := newRunner(t)
	f.live = true
	f.answers["coder"] = ans(tracker.ResDone, &tracker.Output{Subject: "Fix"})
	ctx := t.Context()
	r.Running().Slots[tracker.KindIssue] = 2
	r.Levels().Steps[tracker.StepChecks] = queue.Step{Parallel: 2}

	landed, first, yielder, holder := codedIssue(t, r), codedIssue(t, r), codedIssue(t, r), codedIssue(t, r)

	for _, id := range []int64{first, yielder, holder} {
		noErr(t, r.t.SetLevel(ctx, id, tracker.AuthorUser, "medium", ""))
	}

	noErr(t, r.t.SetState(ctx, landed, tracker.RolePatrol, tracker.StateWontfix, tracker.Waiting{}))
	openStepOf(t, r, first, tracker.StepChecks, tracker.RolePatrol)
	r.seated(first)
	r.seated(yielder)
	r.unseat(holder)
	r.land.Hold(holder)

	r.toldMu.Lock()
	r.land.Seam().Path[holder] = true
	r.toldMu.Unlock()

	r.SetMove(holder, engine.LastMove{Kind: flow.Launch, Step: tracker.StepChecks})
	standStill(r, first)
	stub(r).sketching = func(_ context.Context, id int64) bool { return id == first || id == yielder }

	return r, root, first, yielder, holder
}

// wantSlotsKept says first and yielder alone hold the two issue slots.
func wantSlotsKept(t *testing.T, r *Runner, first, yielder int64) {
	t.Helper()

	if got := r.SlotHolders(); !slices.Equal(slices.Sorted(slices.Values(got)), []int64{first, yielder}) {
		t.Errorf("slot holders %v, want #%d and #%d", got, first, yielder)
	}

	if _, busy, _ := r.Slots(tracker.KindIssue); busy != 2 {
		t.Errorf("busy %d, want 2", busy)
	}
}

func TestLandChecksMoveTakesNoSlot(t *testing.T) {
	t.Parallel()

	r, _, first, yielder, holder := holderBesideFullSlots(t)
	ctx := t.Context()

	unlock, err := r.lockMain()
	noErr(t, err)

	h, err := r.t.Get(ctx, holder)
	noErr(t, err)

	// A read flight would wait for the move it starts, which the held main lock keeps from ending.
	_, err = r.Input(ctx, &h)
	noErr(t, err)

	r.Tick(ctx)
	r.Tick(ctx)

	r.mu.Lock()
	moving := r.moving[holder]
	r.mu.Unlock()

	if !moving {
		t.Error("the holder's lane is not moving onto main")
	}

	want := []LimitHold{{first, tracker.StepChecks}, {holder, tracker.StepChecks}}
	if got := r.limitHolders(ctx); !slices.Equal(got, want) || !r.stepFull(ctx, tracker.StepChecks) {
		t.Errorf("limit holders %v, want %v filling the limit while the lane moves", got, want)
	}

	wantSlotsKept(t, r, first, yielder)
	unlock()
	r.flights.Wait()

	if !slices.ContainsFunc(allSteps(t, r, holder), func(s tracker.Step) bool { return s.Step == tracker.StepChecks }) {
		t.Error("no checks of the holder after the move")
	}
}

func TestLandChecksMoveConflictWaitsForSlot(t *testing.T) {
	t.Parallel()

	r, root, first, yielder, holder := holderBesideFullSlots(t)
	put(t, filepath.Join(r.Worktree(holder), "docs", "a.md"), "lane\n")
	reviewClean(t, r, holder)
	mainEdits(t, root)

	before := len(allSteps(t, r, holder))

	ticks(t, r, 1)

	if r.land.RunsChecks(holder) {
		t.Error("the mark outlives a move that ran no checks")
	}

	if got := allSteps(t, r, holder); len(got) != before {
		t.Errorf("steps of #%d %v; want the conflict's step waiting for a slot", holder, got)
	}

	r.mu.Lock()
	next := r.Waiting[holder]
	r.mu.Unlock()

	if next != tracker.StepCode {
		t.Errorf("#%d waits to start %q, want code", holder, next)
	}

	ticks(t, r, 1)
	wantSlotsWithin(t, r)

	if _, busy, _ := r.Slots(tracker.KindIssue); busy > 2 {
		t.Errorf("busy %d over the limit, #%d and #%d held it", busy, first, yielder)
	}
}

func TestLandChecksRunBesideFirstChecks(t *testing.T) {
	t.Parallel()

	r, _, first, yielder, holder := holderBesideFullSlots(t)
	ctx := t.Context()

	started, release := make(chan struct{}, 1), make(chan struct{})
	r.checks.Exec = func(context.Context, string, []string, io.Writer) (int, error) {
		select {
		case started <- struct{}{}:
		default:
		}

		<-release

		return 0, nil
	}

	testkit.Eventually(t, "the holder's checks start", func() bool {
		r.Tick(ctx)

		select {
		case <-started:
			return true
		default:
			return false
		}
	})

	want := []LimitHold{{first, tracker.StepChecks}, {holder, tracker.StepChecks}}
	if got := r.limitHolders(ctx); !slices.Equal(got, want) {
		t.Errorf("limit holders %v, want %v", got, want)
	}

	r.Tick(ctx)
	wantSlotsKept(t, r, first, yielder)

	if open := openStepIDs(t, r); !slices.Contains(open, first) || !slices.Contains(open, holder) {
		t.Errorf("open steps of %v, want the checks of #%d and #%d at once", open, first, holder)
	}

	close(release)
	r.flights.Wait()

	if r.land.RunsChecks(holder) {
		t.Error("the run outside the shared slots is still marked after its end")
	}
}

// fullChecks is a runner whose two checks places first and second hold, beside an ordinary waiter and the land ticket
// holder, both with checks next and waiting for a place after two ticks; ends frees first's place, later runs held.
type fullChecks struct {
	r                             *Runner
	first, second, waiter, holder int64
	ends                          func()
	endsAs                        func(t *testing.T, result string)
	free                          func()
}

func fullChecksLimit(t *testing.T) *fullChecks {
	t.Helper()

	r, f, _ := newRunner(t)
	f.live = true
	ctx := t.Context()
	r.Running().Slots[tracker.KindIssue] = 3
	r.Levels().Steps[tracker.StepChecks] = queue.Step{Parallel: 2}

	first, second, waiter, holder := codedIssue(t, r), codedIssue(t, r), codedIssue(t, r), codedIssue(t, r)
	for _, id := range []int64{first, second, waiter, holder} {
		noErr(t, r.t.SetLevel(ctx, id, tracker.AuthorUser, "medium", ""))
	}

	unqueue(t, r, waiter)

	checks := openStepOf(t, r, first, tracker.StepChecks, tracker.RolePatrol)
	openStepOf(t, r, second, tracker.StepChecks, tracker.RolePatrol)

	for _, id := range []int64{first, second, waiter} {
		r.seated(id)
	}

	r.unseat(holder)
	r.land.Hold(holder)

	r.toldMu.Lock()
	r.land.Seam().Path[holder] = true
	r.toldMu.Unlock()

	r.SetMove(holder, engine.LastMove{Kind: flow.Launch, Step: tracker.StepChecks})
	standStill(r, first, second)

	var held atomic.Bool

	release := make(chan struct{})
	free := sync.OnceFunc(func() { close(release) })
	t.Cleanup(free)

	r.checks.Exec = func(context.Context, string, []string, io.Writer) (int, error) {
		if held.Load() {
			<-release
		}

		return 0, nil
	}

	fc := &fullChecks{r: r, first: first, second: second, waiter: waiter, holder: holder, free: free}
	fc.endsAs = func(t *testing.T, result string) {
		t.Helper()
		held.Store(true)

		_, err := r.t.EndStep(ctx, checks.ID, &tracker.End{Result: result})
		noErr(t, err)
	}
	fc.ends = func() { fc.endsAs(t, tracker.ResPassed) }

	for tick := range 2 {
		ticks(t, r, 1)

		if _, waits := r.LimitHolds(); !slices.Contains(waits, holder) || !slices.Contains(waits, waiter) ||
			fc.checksOf(t, holder)+fc.checksOf(t, waiter) != 0 {
			t.Fatalf("tick %d: limit waits %v, checks of #%d %d, of #%d %d; want both waiting for the full limit",
				tick, waits, holder, fc.checksOf(t, holder), waiter, fc.checksOf(t, waiter))
		}
	}

	return fc
}

func (fc *fullChecks) checksOf(t *testing.T, id int64) int {
	t.Helper()

	return len(slices.DeleteFunc(allSteps(t, fc.r, id), func(s tracker.Step) bool { return s.Step != tracker.StepChecks }))
}

// holderChecksFirst ticks until the holder's checks start, failing when the waiter's started.
func (fc *fullChecks) holderChecksFirst(t *testing.T) {
	t.Helper()

	testkit.Eventually(t, "the holder's checks take the freed place", func() bool {
		fc.r.Tick(t.Context())

		return fc.checksOf(t, fc.holder) == 1
	})

	if n := fc.checksOf(t, fc.waiter); n != 0 {
		t.Errorf("checks of #%d %d, want the holder's first", fc.waiter, n)
	}
}

// waitsOn makes a new issue wait on dep.
func waitsOn(t *testing.T, r *Runner, dep int64) {
	t.Helper()

	id := groomedIssue(t, r)
	noErr(t, r.t.SetState(t.Context(), id, tracker.RolePatrol, tracker.StateWaiting,
		tracker.Waiting{Reason: tracker.WaitDep, Ref: fmt.Sprintf("#%d", dep)}))
}

func TestBlockerTakesFreedCheckPlace(t *testing.T) {
	t.Parallel()

	for name, row := range map[string]struct {
		blocks bool
		result string
	}{
		"blocker":               {blocks: true, result: tracker.ResPassed},
		"after a blocked round": {blocks: true, result: tracker.ResBlocked},
		"nothing waits on it":   {result: tracker.ResPassed},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			fc := fullChecksLimit(t)
			r := fc.r
			noErr(t, r.t.SetLevel(t.Context(), fc.waiter, tracker.AuthorUser, "next", ""))

			if row.blocks {
				waitsOn(t, r, fc.waiter)
			}

			fc.endsAs(t, row.result)

			if row.result == tracker.ResBlocked {
				standStill(r, fc.second) // first's next round is due
			}

			if !row.blocks {
				fc.holderChecksFirst(t)
			} else {
				testkit.Eventually(t, "some checks take the freed place", func() bool {
					r.Tick(t.Context())

					return fc.checksOf(t, fc.waiter)+fc.checksOf(t, fc.holder)+fc.checksOf(t, fc.first) > 1
				})

				if w, h, f := fc.checksOf(t, fc.waiter), fc.checksOf(t, fc.holder), fc.checksOf(t, fc.first); w != 1 || h != 0 || f != 1 {
					t.Errorf("checks of the blocker %d, of the holder %d, of #%d %d; want the blocker's alone", w, h, fc.first, f)
				}
			}

			fc.free()
			r.flights.Wait()
		})
	}
}

func TestPreparingWaiterKeepsChecksPlace(t *testing.T) {
	t.Parallel()

	const ahead = 9999

	r, _, _ := newRunner(t)
	r.Levels().Steps[tracker.StepChecks] = queue.Step{Parallel: 1}
	id := codedIssue(t, r)
	unqueue(t, r, id)

	r.mu.Lock()
	r.order, r.inflight[ahead] = []int64{ahead, id}, true
	r.laneLeft(ahead, &flow.Final{Move: flow.Decision{Kind: flow.Launch, Step: tracker.StepChecks}}, flow.Launch)
	r.mu.Unlock()

	if kind := launchKind(t, r, id, tracker.StepChecks); kind != engine.WaitSlot {
		t.Fatalf("checks behind the preparing #%d: %q; want a wait", ahead, kind)
	}

	mustContain(t, "idle reason", limitReason(t, r), fmt.Sprintf("1 of 1 busy, held by #%d", ahead))

	r.mu.Lock()
	delete(r.inflight, ahead)
	delete(r.LimitWait, id)
	delete(r.Waiting, id)
	r.mu.Unlock()

	if kind := launchKind(t, r, id, tracker.StepChecks); kind == engine.WaitSlot {
		t.Errorf("checks once #%d is neither in flight nor read: %q; want them started", ahead, kind)
	}

	r.flights.Wait()
}

func TestPreparingBlockerTakesOneCheckPlace(t *testing.T) {
	t.Parallel()

	const blocker = 9999

	for name, row := range map[string]struct {
		limit       int
		busy, waits bool
	}{
		"two free places": {limit: 2},
		"no checks limit": {},
		"one free place":  {limit: 2, busy: true, waits: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			r, _, _ := newRunner(t)
			r.Levels().Steps[tracker.StepChecks] = queue.Step{Parallel: row.limit}
			id := codedIssue(t, r)
			unqueue(t, r, id)

			var busy int64

			if row.busy {
				busy = codedIssue(t, r)
				openStepOf(t, r, busy, tracker.StepChecks, tracker.RolePatrol)
			}

			r.mu.Lock()
			r.order = []int64{blocker, id}
			r.checksPrep[blocker], r.inflight[blocker] = true, true
			r.mu.Unlock()

			if kind := launchKind(t, r, id, tracker.StepChecks); (kind == engine.WaitSlot) != row.waits {
				t.Fatalf("checks below the preparing blocker: %q; want a wait %t", kind, row.waits)
			}

			if row.waits {
				mustContain(t, "idle reason", limitReason(t, r),
					fmt.Sprintf("2 of 2 busy, held by #%d, #%d", busy, blocker))
			}

			r.flights.Wait()
		})
	}
}

func TestLandChecksWaitForFullLimit(t *testing.T) {
	t.Parallel()

	fc := fullChecksLimit(t)
	r, second, holder := fc.r, fc.second, fc.holder
	ctx := t.Context()

	fc.ends()
	fc.holderChecksFirst(t)

	if slices.Contains(r.SlotHolders(), holder) {
		t.Errorf("slot holders %v; want the holder's checks in no shared slot", r.SlotHolders())
	}

	holds := r.stepHolders(ctx)
	if !slices.Contains(holds, LimitHold{holder, tracker.StepChecks}) {
		t.Errorf("limit holders %v, want #%d", holds, holder)
	}

	reason := limitReason(t, r)
	mustContain(t, "waiter's idle reason", reason, fmt.Sprintf("held by #%d, #%d", second, holder))

	fc.free()
	r.flights.Wait()
}

// settleRead reads the issue's lane outside the tick, as a tick's snapshot miss would, and waits until its move is done.
func settleRead(t *testing.T, r *Runner, id int64) {
	t.Helper()

	ctx := t.Context()

	i, err := r.t.Get(ctx, id)
	noErr(t, err)

	in, err := r.Input(ctx, &i)
	noErr(t, err)

	key, keyed := r.laneKeyOf(ctx, in)

	r.mu.Lock()
	r.readAway(ctx, in, key, keyed, readFor{free: true})
	r.mu.Unlock()

	testkit.Eventually(t, "the read settles", func() bool {
		r.mu.Lock() // readSettled holds mu through the move
		defer r.mu.Unlock()

		return !r.readPending(id)
	})
}

// checksLimitWait says the issue's last move waits for the checks limit.
func checksLimitWait(r *Runner, id int64) bool {
	r.mu.Lock()
	defer r.mu.Unlock()

	return r.LimitWait[id] && r.Waiting[id] == tracker.StepChecks
}

func TestSettledReadYieldsToChecksWaiter(t *testing.T) {
	t.Parallel()

	fc := fullChecksLimit(t)

	fc.ends()
	settleRead(t, fc.r, fc.waiter)

	if n := fc.checksOf(t, fc.waiter); n != 0 || !checksLimitWait(fc.r, fc.waiter) {
		t.Fatalf("checks of #%d %d, limit wait %t; want its settled read to wait behind the holder",
			fc.waiter, n, checksLimitWait(fc.r, fc.waiter))
	}

	fc.holderChecksFirst(t)
	fc.free()
	fc.r.flights.Wait()
}

// plantChecksWaiter puts an issue waiting for the checks limit at the head of the queue.
func plantChecksWaiter(r *Runner, ahead int64) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.Waiting == nil {
		r.Waiting, r.LimitWait = map[int64]string{}, map[int64]bool{}
	}

	r.order = append([]int64{ahead}, r.order...)
	r.LimitWait[ahead], r.Waiting[ahead] = true, tracker.StepChecks
}

func TestPrepAwayAndBatchYieldToChecksWaiter(t *testing.T) {
	t.Parallel()

	const ahead = 9999

	t.Run("prepAway", func(t *testing.T) {
		t.Parallel()

		r, _, _ := newRunner(t)
		id := codedIssue(t, r)
		unqueue(t, r, id)
		plantChecksWaiter(r, ahead)
		settleRead(t, r, id) // a fresh snapshot, so the prep's move reads no lane

		r.mu.Lock()
		delete(r.LimitWait, id)
		delete(r.Waiting, id)
		r.prepAway(t.Context(), id, func(context.Context) bool { return true })
		r.mu.Unlock()

		testkit.Eventually(t, "the prep's move is done", func() bool {
			r.mu.Lock()
			defer r.mu.Unlock()

			return !r.inflight[id]
		})

		if steps := allSteps(t, r, id); slices.ContainsFunc(steps, func(s tracker.Step) bool { return s.Step == tracker.StepChecks }) ||
			!checksLimitWait(r, id) || r.readPending(id) {
			t.Errorf("steps %v, limit wait %t; want the checks after the prep waiting behind #%d", steps, checksLimitWait(r, id), ahead)
		}
	})

	t.Run("failed read ahead", func(t *testing.T) {
		t.Parallel()

		r, _, _ := newRunner(t)
		id := codedIssue(t, r)
		unqueue(t, r, id)
		plantChecksWaiter(r, ahead)

		r.toldMu.Lock()
		r.readErrs[ahead] = true
		r.toldMu.Unlock()

		kind := launchKind(t, r, id, tracker.StepChecks)
		r.flights.Wait()

		if kind == engine.WaitSlot || checksLimitWait(r, id) {
			t.Errorf("checks %q, limit wait %t; want them started past #%d, whose lane read failed", kind, checksLimitWait(r, id), ahead)
		}
	})

	t.Run("batch", func(t *testing.T) {
		t.Parallel()

		r, _, _ := newRunner(t)
		ids, release := readyBatch(t, r, "docs/one.md", "docs/two.md")
		release()
		plantChecksWaiter(r, ahead)
		settleRead(t, r, ids[0])

		r.toldMu.Lock()
		batch := *r.land.Seam().Held
		r.toldMu.Unlock()

		if batch != nil || len(batchRuns(t, r, ids[0])) != 0 || !checksLimitWait(r, ids[0]) {
			t.Errorf("batch %v, runs %v, limit wait %t; want no batch while #%d waits ahead", batch,
				batchRuns(t, r, ids[0]), checksLimitWait(r, ids[0]), ahead)
		}
	})
}

func TestLandHolderOnChecksLimitReleasesSlot(t *testing.T) {
	t.Parallel()

	const holder, plain, stepping, onMac = 7, 8, 9, 10

	for name, row := range map[string]struct {
		landLane int
		freed    []int64
	}{
		"land lane on":  {landLane: 1, freed: []int64{holder}},
		"land lane off": {landLane: 0},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			r, _, _ := newRunner(t)
			r.Levels().Steps[queue.StepLand] = queue.Step{Parallel: row.landLane}
			r.Waiting = map[int64]string{holder: tracker.StepChecks, plain: tracker.StepChecks, stepping: tracker.StepChecks, onMac: tracker.StepChecks}
			r.LimitWait = map[int64]bool{holder: true, plain: true, stepping: true, onMac: true}
			r.MacWait = map[int64]string{onMac: "hot"}

			r.toldMu.Lock()
			r.land.Seam().Path[holder], r.land.Seam().Path[stepping], r.land.Seam().Path[onMac] = true, true, true
			r.toldMu.Unlock()

			ids := []int64{holder, plain, stepping, onMac}
			p := &pool{limit: 5, used: 4, ids: slices.Clone(ids), stepping: map[int64]string{stepping: tracker.StepReview}}

			for _, id := range ids {
				r.seatMove(&tracker.Item{ID: id, Kind: tracker.KindIssue}, engine.WaitSlot, true, p)
			}

			for _, id := range ids {
				if p.holds(id) == slices.Contains(row.freed, id) {
					t.Errorf("holds #%d %t, want the slot freed only for %v", id, p.holds(id), row.freed)
				}
			}

			if p.waits != 1 {
				t.Errorf("waits %d, want the Mac's wait alone counted", p.waits)
			}
		})
	}
}

func TestLandChecksKeepPlaceWhileLaneRead(t *testing.T) {
	t.Parallel()

	r, root, first, _, holder := holderBesideFullSlots(t)
	ctx := t.Context()
	moveMain(t, root, "docs/other.md", "other\n")
	head := git(t, root, "rev-parse", mainBranch)

	gate, blocked := make(chan struct{}), make(chan struct{}, 1)
	release := sync.OnceFunc(func() { close(gate) })
	t.Cleanup(release)

	r.laneReader = func(rctx context.Context, in *flow.Input) error {
		if _, err := proc.Git(rctx, r.Worktree(in.Item.ID), "merge-base", "--is-ancestor", head, "HEAD"); in.Item.ID == holder && err == nil {
			select {
			case blocked <- struct{}{}:
			default:
			}

			<-gate
		}

		return r.readLane(rctx, in)
	}

	testkit.Eventually(t, "the holder's lane is read after its move onto main", func() bool {
		r.Tick(ctx)

		select {
		case <-blocked:
			return true
		default:
			return false
		}
	})

	want := []LimitHold{{first, tracker.StepChecks}, {holder, tracker.StepChecks}}
	if got := r.limitHolders(ctx); !slices.Equal(got, want) || !r.stepFull(ctx, tracker.StepChecks) {
		t.Errorf("limit holders %v during the read, want %v filling the limit", got, want)
	}

	release()
	r.flights.Wait()

	if !slices.ContainsFunc(allSteps(t, r, holder), func(s tracker.Step) bool { return s.Step == tracker.StepChecks }) {
		t.Error("no checks of the holder after the read")
	}

	if got := checksHolds(r.limitHolders(ctx)); slices.Contains(got, LimitHold{holder, tracker.StepChecks}) && !slices.Contains(openStepIDs(t, r), holder) {
		t.Errorf("limit holders %v keep #%d after its read and checks", got, holder)
	}
}

func TestQueuedChecksOnFullLimitKeepTicketWaits(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	ctx := t.Context()
	r.Levels().Steps[tracker.StepChecks] = queue.Step{Parallel: 1}
	r.Waiting, r.LimitWait, r.Slotless = map[int64]string{}, map[int64]bool{}, map[int64]bool{}

	queued, claimer, other := codedIssue(t, r), codedIssue(t, r), codedIssue(t, r)
	limitIssue(t, r, tracker.StepChecks)

	launch := func(id int64) string {
		t.Helper()

		i, err := r.t.Get(ctx, id)
		noErr(t, err)

		in, err := r.Input(ctx, &i)
		noErr(t, err)

		f := r.final(ctx, in, &flow.Decision{Kind: flow.Launch, Step: tracker.StepChecks, Queued: true}, true)
		kind, err := r.launchMove(ctx, in, &f, true)
		noErr(t, err)

		return kind
	}

	r.land.Hold(other)

	if kind := launch(queued); kind != flow.Hold || !r.landWait[queued] || r.LimitWait[queued] {
		t.Errorf("behind another's ticket: %q, land wait %t, limit wait %t; want the land wait", kind, r.landWait[queued], r.LimitWait[queued])
	}

	r.land.Release(other)

	r.toldMu.Lock()
	r.land.SetClaimLocked(claimer, nil, false)
	r.toldMu.Unlock()

	kind := launch(claimer)

	r.toldMu.Lock()
	_, due := r.land.ClaimLocked()
	ticket := *r.land.Seam().Ticket
	r.toldMu.Unlock()

	if kind != engine.WaitSlot || !r.LimitWait[claimer] || !due || ticket != 0 {
		t.Errorf("claim holder on a full limit: %q, limit wait %t, due %t, ticket #%d; want a due claim waiting for the limit",
			kind, r.LimitWait[claimer], due, ticket)
	}
}

// openStepIDs are the items with an open step.
func openStepIDs(t *testing.T, r *Runner) []int64 {
	t.Helper()

	open, err := r.t.OpenSteps(t.Context())
	noErr(t, err)

	ids := make([]int64, len(open))
	for k := range open {
		ids[k] = open[k].Item
	}

	return ids
}

func TestLandChecksOneAtATime(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	ctx := t.Context()
	r.Levels().Steps[tracker.StepChecks] = queue.Step{Parallel: 2}
	r.Waiting, r.LimitWait, r.Slotless = map[int64]string{}, map[int64]bool{}, map[int64]bool{}

	first, second := codedIssue(t, r), codedIssue(t, r)
	exit, release := 0, make(chan struct{})
	r.checks.Exec = func(context.Context, string, []string, io.Writer) (int, error) {
		<-release

		return exit, nil
	}

	waits := func(id int64, free bool) bool {
		i, err := r.t.Get(ctx, id)
		noErr(t, err)

		return stepWaitsOf(ctx, r, &flow.Input{Item: i}, &flow.Decision{Kind: flow.Launch, Step: tracker.StepChecks}, free)
	}
	start := func(id int64) error {
		i, err := r.t.Get(ctx, id)
		noErr(t, err)

		r.mu.Lock()
		defer r.mu.Unlock()

		_, err = r.checkInPatrol(ctx, &i, tracker.StepChecks, false)

		return err
	}
	wantFree := func(after string) {
		t.Helper()

		r.land.Hold(second)

		if !r.land.ChecksFree(second, tracker.StepChecks) {
			t.Fatalf("after a %s run the next holder's checks wait for the limits", after)
		}
	}

	r.land.Hold(first)

	if waits(first, false) || !r.Slotless[first] {
		t.Fatal("the holder's checks wait with no free slot")
	}

	noErr(t, start(first))
	r.land.Hold(second)

	if got := checksHolds(r.limitHolders(ctx)); !slices.Equal(got, []LimitHold{{first, tracker.StepChecks}}) {
		t.Fatalf("checks holders %v, want the land lane run of #%d", got, first)
	}

	if r.land.ChecksFree(second, tracker.StepChecks) || !waits(second, false) {
		t.Fatal("a second holder's checks start with no free slot beside the land lane run")
	}

	if waits(second, true) {
		t.Fatal("a second holder's checks wait with a slot and the checks limit free")
	}

	_, other := limitIssue(t, r, tracker.StepChecks)

	if !waits(second, true) || !r.LimitWait[second] {
		t.Fatal("a second holder's checks pass the full checks limit")
	}

	_, err := r.t.EndStep(ctx, other, &tracker.End{Result: tracker.ResPassed})
	noErr(t, err)
	close(release)
	r.flights.Wait()
	wantFree("passed")

	exit = 1

	noErr(t, start(second))
	r.flights.Wait()
	wantFree("failed")

	r.Hold()
	noErr(t, start(second))
	r.Release()
	wantFree("held")
}

func TestLandChecksMarkDropped(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	ctx := t.Context()

	wantFree := func(id int64, after string) {
		t.Helper()

		r.land.Hold(id)

		if !r.land.ChecksFree(id, tracker.StepChecks) {
			t.Fatalf("after a %s run the next holder's checks wait for the limits", after)
		}
	}

	gone := &tracker.Item{ID: 999, Kind: tracker.KindIssue}
	r.land.Hold(gone.ID)

	if _, err := r.checkInPatrol(ctx, gone, tracker.StepChecks, false); err == nil {
		t.Fatal("checks of a missing issue started")
	}

	wantFree(gone.ID, "unstarted")

	id := codedIssue(t, r)
	r.checks.Exec = func(cctx context.Context, _ string, _ []string, _ io.Writer) (int, error) {
		engine.MarkCut(cctx)

		return 1, nil
	}

	i, err := r.t.Get(ctx, id)
	noErr(t, err)
	r.land.Hold(id)

	r.mu.Lock()
	_, err = r.checkInPatrol(ctx, &i, tracker.StepChecks, false)
	r.mu.Unlock()
	noErr(t, err)

	r.flights.Wait()
	wantFree(id, "cut")
}

func TestLandChecksWaitForTheMac(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	stub(r).overload = func() string { return "load" }
	id := codedIssue(t, r)
	r.land.Hold(id)
	limitIssue(t, r, tracker.StepChecks)

	i, err := r.t.Get(t.Context(), id)
	noErr(t, err)

	if !stepWaitsOf(t.Context(), r, &flow.Input{Item: i}, &flow.Decision{Kind: flow.Launch, Step: tracker.StepChecks}, true) {
		t.Fatal("the holder's checks start on an overloaded Mac with a gated step running")
	}
}

func TestRepeatClaimHolderKeepsSlotRight(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	ctx := t.Context()
	id := takeLane(t, r)
	noErr(t, r.t.SetLevel(ctx, id, tracker.AuthorUser, "medium", ""))

	i, err := r.t.Get(ctx, id)
	noErr(t, err)

	r.seated(id)

	if r.mayTake(&i) {
		t.Fatal("an ordinary medium issue may take a slot")
	}

	r.land.Yield(id, 1)
	r.land.Yield(id, 2)

	in := &flow.Input{Item: i, Steps: []tracker.Step{{ID: 2, Step: tracker.StepCode, Result: tracker.ResDone}}}

	for _, step := range []string{tracker.StepReview, tracker.StepDesign} {
		d := &flow.Decision{Kind: flow.Launch, Step: step}
		r.land.Keep(in, d)
		r.markLandPath(id, in, d)

		if r.land.OnPath(id) || !r.mayTake(&i) {
			t.Fatalf("%s: on the land path %t, may take %t; want the claim's slot right off it", step, r.land.OnPath(id), r.mayTake(&i))
		}
	}
}

// wantTakesCheckSlot says an issue on the land path, marked by mark, takes the slot of a yielder waiting for the checks
// limit once that limit is free.
func wantTakesCheckSlot(t *testing.T, mark func(*Runner, int64)) {
	t.Helper()

	r, f, _ := newRunner(t)
	f.live = true
	ctx := t.Context()
	r.Running().Slots[tracker.KindIssue] = 2
	r.Levels().Steps[tracker.StepChecks] = queue.Step{Parallel: 1}

	running, waiter, holder := codedIssue(t, r), codedIssue(t, r), codedIssue(t, r)

	for _, id := range []int64{running, waiter, holder} {
		noErr(t, r.t.SetLevel(ctx, id, tracker.AuthorUser, "medium", ""))
	}

	unqueue(t, r, waiter)
	r.Levels().Steps[queue.StepLand] = queue.Step{} // the holder's checks take a slot, not the land lane

	checks := openStepOf(t, r, running, tracker.StepChecks, tracker.RolePatrol)
	r.seated(running)
	r.seated(waiter)
	r.unseat(holder)
	mark(r, holder)

	r.toldMu.Lock()
	r.land.Seam().Path[holder] = true
	r.toldMu.Unlock()

	r.SetMove(holder, engine.LastMove{Kind: flow.Launch, Step: tracker.StepChecks})
	standStill(r, running)

	checksOf := func(id int64) int {
		return len(slices.DeleteFunc(allSteps(t, r, id), func(s tracker.Step) bool { return s.Step != tracker.StepChecks }))
	}

	for tick := range 3 {
		ticks(t, r, 1)

		got := r.SlotHolders()
		if !slices.Equal(slices.Sorted(slices.Values(got)), []int64{running, waiter}) || checksOf(holder)+checksOf(waiter) != 0 {
			t.Fatalf("tick %d: holders %v, checks of #%d %d, of #%d %d; want no slot lost while checks run",
				tick, got, holder, checksOf(holder), waiter, checksOf(waiter))
		}
	}

	_, err := r.t.EndStep(ctx, checks.ID, &tracker.End{Result: tracker.ResPassed})
	noErr(t, err)
	ticks(t, r, 1)

	if got := r.SlotHolders(); !slices.Contains(got, holder) || !slices.Contains(got, running) || slices.Contains(got, waiter) {
		t.Fatalf("holders %v, want #%d in the slot of #%d, taken last", got, holder, waiter)
	}

	if checksOf(holder) != 1 || checksOf(waiter) != 0 {
		t.Fatalf("checks of #%d %d, of #%d %d; want the land path issue's alone", holder, checksOf(holder), waiter, checksOf(waiter))
	}
}

func TestNormalStepStartsWhileHeavyFull(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	f.live = true
	f.answers["coder"] = ans(tracker.ResDone, &tracker.Output{Subject: "Fix"})
	r.Running().Slots[tracker.KindIssue] = 4
	r.Waiting, r.LimitWait = map[int64]string{}, map[int64]bool{}

	limitIssue(t, r, tracker.StepChecks)
	limitIssue(t, r, tracker.StepChecks)

	c := groomedIssue(t, r)
	noErr(t, r.t.SetState(t.Context(), c, tracker.RolePatrol, tracker.StateWorking, tracker.Waiting{}))

	if !r.stepFull(t.Context(), tracker.StepChecks) {
		t.Fatal("heavy slots free with two heavy steps open")
	}

	if kind := launchKind(t, r, c, tracker.StepCode); kind == engine.WaitSlot || r.LimitWait[c] {
		t.Fatalf("code step: %q, heavy wait %v; want it to start in a free slot", kind, r.LimitWait)
	}
}

func TestStepWithoutLimitIsNoHeavyHolder(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)

	limitIssue(t, r, tracker.StepCode)
	ticks(t, r, 1)

	if holders, waiting := r.LimitHolds(); holders != nil || waiting != nil {
		t.Fatalf("heavy %v %v with only a code step open, want none", holders, waiting)
	}
}
