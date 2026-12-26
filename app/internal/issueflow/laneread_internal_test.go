package issueflow

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"patrol/internal/engine"
	"patrol/internal/flow"
	"patrol/internal/proc"
	"patrol/internal/session"
	"patrol/internal/testkit"
	"patrol/internal/tracker"
)

// codedLane runs an issue through its code step: the next tick finds its lane key changed.
func codedLane(t *testing.T) (r *Runner, root string, id int64) {
	t.Helper()

	r, f, root := newRunner(t)

	id, err := r.t.File(t.Context(), &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "typo"})
	noErr(t, err)

	f.answers["lead"] = ans(tracker.ResGroomed, groomed("docs/a.md"))
	f.answers["coder"] = func(string) (answer, func()) {
		return answer{Result: tracker.ResDone, Subject: "Fix docs typo", Lines: []string{"docs read right"}},
			func() { put(t, filepath.Join(r.Worktree(id), "docs", "a.md"), "b\n") }
	}

	ticks(t, r, 4)

	if !slices.Contains(f.ran, "coder") {
		t.Fatalf("ran %v, want the coder", f.ran)
	}

	return r, root, id
}

// tickHoldingReads ticks with every lane read held until release, failing when the tick waits for one; reads counts them.
func tickHoldingReads(t *testing.T, r *Runner) (release func(), reads *atomic.Int32) {
	t.Helper()

	gate, done := make(chan struct{}), make(chan struct{})
	reads = &atomic.Int32{}
	r.laneReader = func(ctx context.Context, in *flow.Input) error {
		reads.Add(1)
		<-gate

		return r.readLane(ctx, in)
	}

	release = sync.OnceFunc(func() { close(gate) })
	t.Cleanup(release)

	go func() {
		r.Tick(hostCtx(t, r))
		close(done)
	}()

	testkit.Eventually(t, "the tick returns while a lane read waits", func() bool {
		select {
		case <-done:
			return true
		default:
			return false
		}
	})

	return release, reads
}

func TestLaneReadLeavesTheTickFast(t *testing.T) {
	t.Parallel()

	r, _, id := codedLane(t)
	release, reads := tickHoldingReads(t, r)

	if !r.readPending(id) || !slices.Contains(r.SlotHolders(), id) || len(allSteps(t, r, id)) != 3 {
		t.Fatalf("pending %t, holders %v, %d steps; want the read pending, its slot kept and no new step",
			r.readPending(id), r.SlotHolders(), len(allSteps(t, r, id)))
	}

	release()
	r.flights.Wait()

	_, tree, err := r.state(t.Context(), id)
	noErr(t, err)

	steps := allSteps(t, r, id)
	if k := slices.IndexFunc(steps, func(s tracker.Step) bool { return s.Step == tracker.StepChecks }); k < 0 ||
		steps[k].Tree != tree || reads.Load() == 0 {
		t.Fatalf("steps %+v after %d reads, want checks of the lane's tree %s", steps, reads.Load(), tree)
	}

	before := reads.Load()

	ticks(t, r, 1)

	if n := reads.Load() - before; n != 2 || stateOf(t, r, id) != tracker.StateDone {
		t.Errorf("%d lane reads in the next tick, #%d %s; want the stale read and the land's reread, none from the checks flight, and the issue landed",
			n, id, stateOf(t, r, id))
	}
}

func TestReadSettlesWhileNotReady(t *testing.T) {
	t.Parallel()

	r, _, id := codedLane(t)
	release, _ := tickHoldingReads(t, r)

	stub(r).readyFn = func(tracker.Kind) bool { return false }
	r.Tick(hostCtx(t, r))

	release()
	r.flights.Wait()

	if r.readPending(id) {
		t.Fatalf("#%d read still pending", id)
	}
}

func TestReadingIssueKeepsItsSlot(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	r.Waiting, r.LimitWait, r.MacWait, r.landWait = map[int64]string{}, map[int64]bool{}, map[int64]string{}, map[int64]bool{}
	r.NextStep = map[int64]string{7: tracker.StepCode, 9: tracker.StepChecks}
	r.limitWaits, r.MacWaits = []int64{7, 9}, map[int64]string{7: "hot"}
	r.landKept = map[int64]bool{7: true}
	r.land.Seam().Path[8] = true

	if kind := r.keepWaits(7); kind != engine.WaitSlot || r.Waiting[7] != tracker.StepCode || !r.LimitWait[7] ||
		r.MacWait[7] != "hot" || !r.landWait[7] {
		t.Fatalf("kind %q, waiting %v, limit %v, mac %v, land %v; want last tick's waits kept", kind, r.Waiting,
			r.LimitWait, r.MacWait, r.landWait)
	}

	p := &pool{limit: 2, used: 1, ids: []int64{8}, stepping: map[int64]string{}}
	r.seatMove(&tracker.Item{ID: 7, Kind: tracker.KindIssue}, engine.WaitSlot, false, p)

	kind := r.keepWaits(8)
	r.seatMove(&tracker.Item{ID: 8, Kind: tracker.KindIssue}, kind, true, p)

	if kind != waitRead || !p.holds(8) || p.waits != 1 || p.open() {
		t.Errorf("kind %q, holds #8 %t, waits %d, open %t; want the reader's slot kept and no take beside either",
			kind, p.holds(8), p.waits, p.open())
	}

	kind = r.keepWaits(9)
	r.seatMove(&tracker.Item{ID: 9, Kind: tracker.KindIssue}, kind, false, p)

	if kind != engine.WaitSlot || p.waits != 1 {
		t.Errorf("kind %q, waits %d; want a carried checks limit wait counted as no slot wait", kind, p.waits)
	}

	r.order = []int64{7, 9, 10}

	for waiter, want := range map[int64][]int64{7: {7}, 9: nil} {
		r.SlotWait = map[tracker.Kind][]int64{tracker.KindIssue: {waiter}}
		if _, _, ahead := r.slotsAhead(10); !slices.Equal(ahead, want) {
			t.Errorf("ahead %v behind #%d, want %v", ahead, waiter, want)
		}
	}

	id := takeLane(t, r)
	lines, later := idleLines(r)
	later()
	r.logIdleBesideReads(t.Context())

	said := r.idleSaid[id]
	if said == "" || len(linesFor(*lines, id)) != 1 {
		t.Fatalf("idle lines %q, want one for #%d", *lines, id)
	}

	r.toldMu.Lock()
	r.reads[id] = &laneReading{done: make(chan struct{})}
	r.toldMu.Unlock()

	r.logIdleBesideReads(t.Context())

	r.toldMu.Lock()
	delete(r.reads, id)
	r.toldMu.Unlock()

	kept := r.idleSaid[id]
	r.logIdleBesideReads(t.Context())

	if kept != said || len(linesFor(*lines, id)) != 1 {
		t.Errorf("idle mark %q during the read, was %q; lines %q; want it kept and the line not repeated", kept, said, *lines)
	}
}

// The stored reason of a slot wait names who keeps the free slot: a pending read ahead, or a waiter ahead of a read
// settled outside the tick.
func TestReadSettledNamesKeptSlot(t *testing.T) {
	t.Parallel()

	wantReason := func(t *testing.T, r *Runner, id int64, part string) {
		t.Helper()

		d, ok, err := r.t.Decision(t.Context(), id)
		noErr(t, err)

		if !ok || !strings.Contains(d.Reason, part) {
			t.Errorf("reason of #%d %q, want it to hold %q", id, d.Reason, part)
		}
	}

	t.Run("pending read", func(t *testing.T) {
		t.Parallel()

		r, _, _, earlier, accepted := oneSlot(t)
		holdRead(t, r, earlier)

		for range 2 {
			r.Tick(hostCtx(t, r))
			testkit.Eventually(t, "the later issue's read settles", func() bool { return !r.readPending(accepted) })
		}

		wantReason(t, r, accepted, fmt.Sprintf("0 of 1 busy, held by none; 1 free kept for #%d", earlier))
	})

	t.Run("waiter ahead", func(t *testing.T) {
		t.Parallel()

		r, f, _ := newRunner(t)
		f.live = true
		f.answers[tracker.RoleCoder] = ans(tracker.ResDone, &tracker.Output{})
		id := findingsLane(t, r)
		release, _ := tickHoldingReads(t, r)
		ahead := id + 1

		r.mu.Lock()
		r.order = []int64{ahead, id}
		r.toldMu.Lock()
		r.Running().Slots[tracker.KindIssue] = 2
		r.Holders, r.Busy[tracker.KindIssue] = nil, 0
		r.SlotWait = map[tracker.Kind][]int64{tracker.KindIssue: {ahead}}
		r.toldMu.Unlock()
		r.mu.Unlock()

		release()
		r.flights.Wait()

		wantReason(t, r, id, fmt.Sprintf("0 of 2 busy, held by none; 2 free kept for #%d", ahead))
	})
}

func TestLaneReadErrorReportsAsBefore(t *testing.T) {
	t.Parallel()

	r, _, id := codedLane(t)
	keys, _ := sinkKeys(r)

	var wakes, reads atomic.Int32

	stub(r).wakeFn = func() { wakes.Add(1) }
	r.laneReader = func(context.Context, *flow.Input) error {
		reads.Add(1)

		return errors.New("lane read broke")
	}

	ticks(t, r, 1)

	got := problems(t, r, id)
	if !slices.Contains(*keys, "runner-advance") || len(got) != 1 || !strings.Contains(got[0], "lane read broke") {
		t.Fatalf("errors %q, problems %q; want the read's failure on both", *keys, got)
	}

	if wakes.Load() != 0 {
		t.Errorf("%d wakes after a failed read, want none", wakes.Load())
	}

	ticks(t, r, 1)

	if n := reads.Load(); n != 2 {
		t.Errorf("%d reads over two ticks, want one each", n)
	}
}

func TestLaneReadMainMovedDuringRead(t *testing.T) {
	t.Parallel()

	r, root, id := codedLane(t)
	release, reads := tickHoldingReads(t, r)

	moveMain(t, root, "docs/other.md", "other\n")
	head := git(t, root, "rev-parse", mainBranch)

	release()
	r.flights.Wait()

	r.toldMu.Lock()
	seen := r.lanes[id]
	r.toldMu.Unlock()

	if n := reads.Load(); n < 2 || !strings.Contains(seen.key.heads, head) {
		t.Fatalf("%d reads, snapshot at %q; want another read at main %s", n, seen.key.heads, head)
	}

	if slices.ContainsFunc(allSteps(t, r, id), func(s tracker.Step) bool { return s.Step == tracker.StepChecks && s.Base != head }) {
		t.Errorf("steps %+v, want no checks on the old main", allSteps(t, r, id))
	}
}

func TestCloseDuringLaneRead(t *testing.T) {
	t.Parallel()

	for name, end := range map[string]func(ctx context.Context, r *Runner, id int64) error{
		"close": func(ctx context.Context, r *Runner, id int64) error { return r.Close(ctx, id, "not needed") },
		"stop":  func(ctx context.Context, r *Runner, id int64) error { return r.StopIssue(ctx, id, "") },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			r, _, id := codedLane(t)
			keys, _ := sinkKeys(r)
			release, _ := tickHoldingReads(t, r)
			steps := len(allSteps(t, r, id))

			r.toldMu.Lock()
			gen, was := r.laneGen[id], r.lanes[id].key
			r.toldMu.Unlock()

			var err atomic.Value

			done := make(chan struct{})

			go func() {
				if eerr := end(t.Context(), r, id); eerr != nil {
					err.Store(eerr)
				}

				close(done)
			}()

			testkit.Eventually(t, "the end drops the read", func() bool {
				r.toldMu.Lock()
				defer r.toldMu.Unlock()

				return r.laneGen[id] != gen
			})

			release()
			<-done
			r.flights.Wait()

			r.toldMu.Lock()
			stored := r.lanes[id].key != was
			r.toldMu.Unlock()

			if e := err.Load(); e != nil || stored || len(allSteps(t, r, id)) != steps || len(*keys) != 0 {
				t.Fatalf("%s: %v, snapshot stored %t, %d steps were %d, errors %q; want the read dropped", name, e, stored,
					len(allSteps(t, r, id)), steps, *keys)
			}
		})
	}
}

func TestLandRereadsLaneOutsideTheLock(t *testing.T) {
	t.Parallel()

	r, root, id := codedLane(t)
	extra := filepath.Join(r.Worktree(id), "docs", "extra.md")

	ticks(t, r, 1) // the checks

	var reads atomic.Int32

	r.laneReader = func(ctx context.Context, in *flow.Input) error {
		err := r.readLane(ctx, in)

		if reads.Add(1) == 1 {
			put(t, extra, "outside\n")
		}

		return err
	}

	ticks(t, r, 4)

	if got := git(t, root, "show", "main:docs/extra.md"); got != "outside" || stateOf(t, r, id) != tracker.StateDone {
		t.Fatalf("main's extra %q, #%d %s; want the edit landed", got, id, stateOf(t, r, id))
	}

	if n := len(checkResults(t, r, id)); n != 2 {
		t.Errorf("%d checks, want the edit checked before its land", n)
	}

	type landHold struct {
		before, hold func(t *testing.T, r *Runner, id int64)
	}

	for name, c := range map[string]landHold{
		"delay": {hold: func(_ *testing.T, r *Runner, id int64) { r.land.DelayLand(id) }},
		"claim": {hold: func(t *testing.T, r *Runner, _ int64) {
			t.Helper()

			holder := takeLane(t, r)
			stub(r).sketching = func(_ context.Context, id int64) bool { return id == holder }

			r.toldMu.Lock()
			r.land.SetClaimLocked(holder, []string{"docs/held.md"}, true)
			r.toldMu.Unlock()
		}},
		"dirty local": {
			before: func(t *testing.T, r *Runner, id int64) {
				t.Helper()
				proposeLocal(t, r, id, "notes.md", "local\n")
			},
			hold: func(_ *testing.T, r *Runner, id int64) {
				r.toldMu.Lock()
				r.dirtyTold[id] = "notes.md"
				r.toldMu.Unlock()
			},
		},
		"hold": {hold: func(_ *testing.T, r *Runner, _ int64) {
			stub(r).frozenFn = func(context.Context, tracker.Kind) bool { return true }
		}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			hr, _, _ := newRunner(t)
			held := codedLaneAt(t, hr, c.before)
			hold := c.hold

			var heldReads atomic.Int32

			hr.laneReader = func(ctx context.Context, in *flow.Input) error {
				heldReads.Add(1)

				return hr.readLane(ctx, in)
			}

			hold(t, hr, held)
			ticks(t, hr, 3)

			if n := heldReads.Load(); n > 1 || stateOf(t, hr, held) == tracker.StateDone {
				t.Errorf("%d lane reads over three ticks, #%d %s; want the land held and at most the key change's read",
					n, held, stateOf(t, hr, held))
			}
		})
	}
}

func TestBatchWaitsForAReadingMember(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	ids, release := readyBatch(t, r, "docs/one.md", "docs/two.md", "docs/three.md")
	middle := ids[1]
	gate := make(chan struct{})
	open := sync.OnceFunc(func() { close(gate) })

	t.Cleanup(open)

	r.laneReader = func(ctx context.Context, in *flow.Input) error {
		if in.Item.ID == middle {
			<-gate
		}

		return r.readLane(ctx, in)
	}

	r.dropLane(middle)
	release()
	r.Tick(hostCtx(t, r))

	if !r.readPending(middle) || r.land.Queued(0) || len(batchRuns(t, r, ids[0])) != 0 {
		t.Fatalf("#%d pending %t, ticket taken %t, batch runs %+v; want the lead waiting for the read",
			middle, r.readPending(middle), r.land.Queued(0), batchRuns(t, r, ids[0]))
	}

	for _, id := range []int64{ids[0], ids[2]} {
		d, _, err := r.t.Decision(t.Context(), id)
		noErr(t, err)

		if d.Reason != reasonBatchRead {
			t.Errorf("#%d waits for %q, want %q", id, d.Reason, reasonBatchRead)
		}
	}

	open()
	r.flights.Wait()

	for _, id := range ids {
		if runs := batchRuns(t, r, id); len(runs) != 1 || !slices.Equal(runs[0].Members, ids) {
			t.Fatalf("#%d batch runs %+v, want one batch of %v in queue order", id, runs, ids)
		}
	}
}

// oneSlot has one issue slot, an earlier take due its coder and an accepted later issue due its checks.
func oneSlot(t *testing.T) (r *Runner, f *fakeSessions, runs map[string]int, earlier, accepted int64) {
	t.Helper()

	r, f, _ = newRunner(t)

	declineChildren(f)

	runs = countChecks(r)
	r.Running().Slots[tracker.KindIssue] = 1

	f.live = true
	f.answers[tracker.RoleCoder] = ans(tracker.ResDone, &tracker.Output{Subject: "Fix"})
	stub(r).aliveFn = func(*session.Session) bool { return true }

	earlier = takenIssue(t, r)
	accepted = reviewedLane(t, r, 1)
	noErr(t, r.Accept(t.Context(), accepted, tracker.AuthorUser, "", 0))
	put(t, filepath.Join(r.Worktree(accepted), "docs", "a.md"), "c\n")

	return r, f, runs, earlier, accepted
}

func TestReadKeepsQueueOrder(t *testing.T) {
	t.Parallel()

	r, f, runs, earlier, accepted := oneSlot(t)
	gate := make(chan struct{})
	release := sync.OnceFunc(func() { close(gate) })

	t.Cleanup(release)

	r.laneReader = func(ctx context.Context, in *flow.Input) error {
		if in.Item.ID == earlier {
			<-gate
		}

		return r.readLane(ctx, in)
	}

	for range 2 {
		r.Tick(hostCtx(t, r))
		testkit.Eventually(t, "the later issue's read settles", func() bool { return !r.readPending(accepted) })
	}

	if !r.readPending(earlier) || runs[r.Worktree(accepted)] != 0 {
		t.Fatalf("#%d pending %t, %d checks of #%d; want the slot kept for the held read",
			earlier, r.readPending(earlier), runs[r.Worktree(accepted)], accepted)
	}

	release()
	r.flights.Wait()

	if got := launchedFor(f, earlier); !slices.Contains(got, tracker.RoleCoder) || runs[r.Worktree(accepted)] != 0 {
		t.Fatalf("launched %v for #%d, %d checks of #%d; want the slot to the earlier take",
			got, earlier, runs[r.Worktree(accepted)], accepted)
	}
}

func TestReadFailureFreesTheSlot(t *testing.T) {
	t.Parallel()

	r, _, runs, earlier, accepted := oneSlot(t)
	r.laneReader = func(ctx context.Context, in *flow.Input) error {
		if in.Item.ID == earlier {
			return errors.New("lane read broke")
		}

		return r.readLane(ctx, in)
	}

	ticks(t, r, 2)

	if runs[r.Worktree(accepted)] == 0 {
		t.Fatalf("no checks of #%d after #%d's read failed; want the slot to it", accepted, earlier)
	}
}

// holdRead holds the issue's lane reads until release.
func holdRead(t *testing.T, r *Runner, held int64) (release func()) {
	t.Helper()

	gate := make(chan struct{})
	release = sync.OnceFunc(func() { close(gate) })
	t.Cleanup(release)

	r.laneReader = func(ctx context.Context, in *flow.Input) error {
		if in.Item.ID == held {
			<-gate
		}

		return r.readLane(ctx, in)
	}

	return release
}

// awaitRead waits for the issue's lane read and the move after it.
func awaitRead(t *testing.T, r *Runner, id int64) {
	t.Helper()

	testkit.Eventually(t, "the lane read settles", func() bool {
		r.mu.Lock()
		defer r.mu.Unlock()

		return !r.readPending(id)
	})
}

// twoQueued is a runner without batches whose two issues wait with queued checks behind a held land ticket.
func twoQueued(t *testing.T) (r *Runner, root string, earlier, later int64, release func()) {
	t.Helper()

	r, _, root = newRunner(t)
	soloLands(r)

	ids, release := readyBatch(t, r, "docs/one.md", "docs/two.md")

	return r, root, ids[0], ids[1], release
}

func TestReadKeepsTicketOrder(t *testing.T) {
	t.Parallel()

	r, _, earlier, later, release := twoQueued(t)
	open := holdRead(t, r, earlier)

	r.dropLane(earlier)
	r.dropLane(later)
	release()

	for range 2 {
		r.Tick(t.Context())
		awaitRead(t, r, later)
	}

	if !r.readPending(earlier) || r.land.Queued(0) || len(checkResults(t, r, later)) != 0 {
		t.Fatalf("#%d pending %t, ticket taken %t, checks of #%d %q; want the ticket kept for the held read",
			earlier, r.readPending(earlier), r.land.Queued(0), later, checkResults(t, r, later))
	}

	open()
	r.flights.Wait()

	if len(checkResults(t, r, earlier)) == 0 || len(checkResults(t, r, later)) != 0 {
		t.Fatalf("checks of #%d %q, of #%d %q; want the ticket to the earlier",
			earlier, checkResults(t, r, earlier), later, checkResults(t, r, later))
	}
}

func TestLandRereadKeepsTicketOrder(t *testing.T) {
	t.Parallel()

	r, root, earlier, later, release := twoQueued(t)

	for _, id := range []int64{earlier, later} {
		_, tree, err := r.state(t.Context(), id)
		noErr(t, err)
		endRound(t, r, id, tracker.StepChecks, tracker.RolePatrol, tracker.ResPassed, tree, &tracker.Output{})
	}

	ticks(t, r, 2)

	gates := map[int64]chan struct{}{earlier: make(chan struct{}), later: make(chan struct{})}
	open := sync.OnceFunc(func() { close(gates[earlier]) })
	openLater := sync.OnceFunc(func() { close(gates[later]) })

	t.Cleanup(open)
	t.Cleanup(openLater)

	var reads atomic.Int32

	r.laneReader = func(ctx context.Context, in *flow.Input) error {
		if in.Item.ID == later {
			reads.Add(1)
		}

		if gate := gates[in.Item.ID]; gate != nil {
			<-gate
		}

		return r.readLane(ctx, in)
	}

	// The later's reread starts first: the earlier stands still for that tick.
	sketching := stub(r).sketching
	stub(r).sketching = func(ctx context.Context, id int64) bool { return id == earlier || sketching(ctx, id) }

	release()
	r.Tick(t.Context())

	stub(r).sketching = sketching

	r.Tick(t.Context())

	if !r.readPending(earlier) || !r.readPending(later) {
		t.Fatalf("rereads pending %t and %t, want both", r.readPending(earlier), r.readPending(later))
	}

	openLater()
	awaitRead(t, r, later)

	for range 3 {
		r.Tick(t.Context())
		awaitRead(t, r, later)
	}

	if n := reads.Load(); n != 1 || !r.readPending(earlier) || r.land.Queued(0) || stateOf(t, r, later) == tracker.StateDone {
		t.Fatalf("%d rereads of #%d, #%d pending %t, ticket taken %t; want one reread and the ticket kept for the held one",
			n, later, earlier, r.readPending(earlier), r.land.Queued(0))
	}

	open()
	r.flights.Wait()
	ticks(t, r, 6)

	first, err := r.t.Get(t.Context(), earlier)
	noErr(t, err)
	second, err := r.t.Get(t.Context(), later)
	noErr(t, err)

	if first.State != tracker.StateDone || second.State != tracker.StateDone ||
		git(t, root, "merge-base", first.SHA, second.SHA) != git(t, root, "rev-parse", first.SHA) {
		t.Fatalf("#%d %s %s, #%d %s %s; want both landed, the earlier first",
			earlier, first.State, first.SHA, later, second.State, second.SHA)
	}
}

func TestReadFailureFreesTheTicket(t *testing.T) {
	t.Parallel()

	r, _, earlier, later, release := twoQueued(t)
	r.laneReader = func(ctx context.Context, in *flow.Input) error {
		if in.Item.ID == earlier {
			return errors.New("lane read broke")
		}

		return r.readLane(ctx, in)
	}

	r.dropLane(earlier)
	r.dropLane(later)
	release()
	ticks(t, r, 2)

	if len(checkResults(t, r, later)) == 0 {
		t.Fatalf("no checks of #%d after #%d's read failed; want the ticket to it", later, earlier)
	}
}

func TestRefusedTicketKeepsItsPlace(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	soloLands(r)

	ids, release := readyBatch(t, r, "docs/one.md", "docs/two.md", "docs/three.md")
	first, middle, last := ids[0], ids[1], ids[2]
	gates := map[int64]chan struct{}{first: make(chan struct{}), last: make(chan struct{})}
	fail := sync.OnceFunc(func() { close(gates[first]) })
	open := sync.OnceFunc(func() { close(gates[last]) })

	t.Cleanup(fail)
	t.Cleanup(open)

	r.laneReader = func(ctx context.Context, in *flow.Input) error {
		if gate := gates[in.Item.ID]; gate != nil {
			<-gate
		}

		if in.Item.ID == first {
			return errors.New("lane read broke")
		}

		return r.readLane(ctx, in)
	}

	r.dropLane(first)
	r.dropLane(last)
	release()
	r.Tick(t.Context())
	fail()
	awaitRead(t, r, first)
	open()
	r.flights.Wait()

	if r.land.Queued(0) || len(checkResults(t, r, last)) != 0 {
		t.Fatalf("ticket taken %t, checks of #%d %q; want it kept for #%d", r.land.Queued(0), last,
			checkResults(t, r, last), middle)
	}

	ticks(t, r, 1)

	if len(checkResults(t, r, middle)) == 0 || len(checkResults(t, r, last)) != 0 {
		t.Fatalf("checks of #%d %q, of #%d %q; want the ticket to the middle", middle, checkResults(t, r, middle),
			last, checkResults(t, r, last))
	}
}

func TestBatchReadingMemberKeepsLeadOrder(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	ids, release := readyBatch(t, r, "docs/one.md", "docs/two.md", "docs/three.md")
	middle := ids[1]
	open := holdRead(t, r, middle)

	r.dropLane(middle)
	r.land.MarkSolo(middle)
	release()
	r.Tick(t.Context())
	open()
	r.flights.Wait()

	if r.land.Queued(0) || len(checkResults(t, r, middle)) != 0 {
		t.Fatalf("ticket taken %t, checks of #%d %q; want none past the waiting lead", r.land.Queued(0), middle,
			checkResults(t, r, middle))
	}

	ticks(t, r, 1)

	want := []int64{ids[0], ids[2]}
	if runs := batchRuns(t, r, ids[0]); len(runs) != 1 || !slices.Equal(runs[0].Members, want) {
		t.Fatalf("#%d batch runs %+v, want one batch of %v", ids[0], runs, want)
	}
}

func TestBatchWaitsForAnEarlierRead(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	ids, release := readyBatch(t, r, "docs/one.md", "docs/two.md", "docs/three.md")
	higher := ids[0]
	open := holdRead(t, r, higher)

	r.dropLane(higher)
	r.mu.Lock()
	r.DropMove(higher)
	r.mu.Unlock()
	release()
	r.Tick(t.Context())

	if !r.readPending(higher) || r.land.Queued(0) || len(batchRuns(t, r, ids[1])) != 0 {
		t.Fatalf("#%d pending %t, ticket taken %t, batch runs %+v; want no batch past the held read",
			higher, r.readPending(higher), r.land.Queued(0), batchRuns(t, r, ids[1]))
	}

	open()
	r.flights.Wait()

	if len(checkResults(t, r, higher)) == 0 {
		t.Fatalf("no checks of #%d after its read; want the ticket to it", higher)
	}
}

// codedLaneAt files an issue on r whose checks passed, its land the next move, or whose Land is asked; before, unless
// nil, edits it ahead of its review.
func codedLaneAt(t *testing.T, r *Runner, before func(t *testing.T, r *Runner, id int64)) int64 {
	t.Helper()

	id := takeLane(t, r)
	commitLane(t, r, id, "docs/held.md")

	if before != nil {
		before(t, r, id)
	}

	reviewClean(t, r, id)

	ran := func() bool { return len(checkResults(t, r, id)) > 0 || len(asksOf(t, r, id)) > 0 }

	for range 2 {
		if ran() {
			break
		}

		ticks(t, r, 1)
	}

	if !ran() || stateOf(t, r, id) == tracker.StateDone {
		t.Fatalf("#%d checks %v, %s; want them run or the Land asked", id, checkResults(t, r, id), stateOf(t, r, id))
	}

	return id
}

func TestResolutionGitCallsFlat(t *testing.T) {
	t.Parallel()

	calls := map[int]int{}

	for _, n := range []int{2, 40} {
		r, wt, id, sha := resolvedLane(t, n)
		h := proc.NewHost()
		ctx := proc.With(t.Context(), h)

		var count atomic.Int32

		stop := h.TraceGit(func(dir string, _ []string) {
			if dir == wt {
				count.Add(1)
			}
		})

		res, err := r.resolution(ctx, id, nil)
		noErr(t, err)

		files := slices.Concat(res.Files, []string{"docs/f0.md"})
		same := r.unchangedSince(ctx, id, conflictRef(id), 0, files)

		stop()

		calls[n] = int(count.Load())
		want, wantSame := filesByPatch(t, wt, sha, files)

		slices.Sort(res.Files)

		if !slices.Equal(res.Files, want) || same != wantSame {
			t.Errorf("%d files: resolved %q, unchanged %t; per file %q, %t", n, res.Files, same, want, wantSame)
		}
	}

	if calls[2] != calls[40] {
		t.Errorf("git calls %v, want as many for 40 files as for 2", calls)
	}
}

// resolvedLane sets aside a conflicting lane commit of n files, one binary, and resolves it with docs/a.md changed,
// docs/f1.md changed back, docs/link a symlink and docs/new.md added; it returns the set-aside commit.
func resolvedLane(t *testing.T, n int) (r *Runner, wt string, id int64, sha string) {
	t.Helper()

	r, _, root := newRunner(t)
	id = takeLane(t, r)
	wt = r.Worktree(id)

	files := make([]string, 0, 2+n)
	files = append(files, "docs/a.md", "docs/link")

	for k := range n {
		files = append(files, fmt.Sprintf("docs/f%d.md", k))
	}

	commitLane(t, r, id, files...)
	noErr(t, os.WriteFile(filepath.Join(wt, "docs", "bin.dat"), []byte{0, 1, 2, 0xff}, 0o600))
	git(t, wt, "add", "-A")
	git(t, wt, "commit", "-q", "-m", "lane binary")
	mainEdits(t, root)

	checkConflict(t, r, root, id, r.refresh(t.Context(), id))

	put(t, filepath.Join(wt, "docs", "a.md"), "both\n")
	put(t, filepath.Join(wt, "docs", "f1.md"), "edited\n")
	put(t, filepath.Join(wt, "docs", "f1.md"), "docs/f1.md\n")
	put(t, filepath.Join(wt, "docs", "new.md"), "new\n")
	noErr(t, os.Remove(filepath.Join(wt, "docs", "link")))
	noErr(t, os.Symlink("a.md", filepath.Join(wt, "docs", "link")))

	left, err := r.resolveConflict(t.Context(), id)
	if err != nil || len(left) != 0 {
		t.Fatalf("resolve %q %v", left, err)
	}

	git(t, wt, "add", "-A")

	return r, wt, id, git(t, wt, "rev-parse", conflictRef(id))
}

// filesByPatch compares each path's patch against main in the commit sha and in wt's index, one git diff per path.
func filesByPatch(t *testing.T, wt, sha string, guarded []string) (differ []string, guardedSame bool) {
	t.Helper()

	was, now := git(t, wt, "merge-base", mainBranch, sha), git(t, wt, "merge-base", mainBranch, "HEAD")
	paths := slices.Concat(strings.Fields(git(t, wt, "diff", noRenames, "--name-only", was, sha)),
		strings.Fields(git(t, wt, "diff", "--cached", noRenames, "--name-only", now)))
	slices.Sort(paths)

	samePath := func(p string) bool {
		before := git(t, wt, "diff", noRenames, "--binary", was, sha, "--", p)
		after := git(t, wt, "diff", "--cached", noRenames, "--binary", now, "--", p)

		return patchID(before) == patchID(after)
	}

	for _, p := range slices.Compact(paths) {
		if !samePath(p) {
			differ = append(differ, p)
		}
	}

	return differ, !slices.ContainsFunc(guarded, func(p string) bool { return !samePath(p) })
}
