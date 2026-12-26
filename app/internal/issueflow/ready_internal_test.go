package issueflow

import (
	"context"
	"slices"
	"strconv"
	"testing"

	"patrol/internal/queue"
	"patrol/internal/tracker"
)

// passChecks ends a passed checks run of each issue's tree.
func passChecks(t *testing.T, r *Runner, ids ...int64) {
	t.Helper()

	for _, id := range ids {
		_, tree, err := r.state(t.Context(), id)
		noErr(t, err)
		endRound(t, r, id, tracker.StepChecks, tracker.RolePatrol, tracker.ResPassed, tree, &tracker.Output{})
	}
}

// passChecksStep ends a passed checks run of an issue without a lane.
func passChecksStep(t *testing.T, r *Runner, id int64) {
	t.Helper()

	st := openStepOf(t, r, id, tracker.StepChecks, tracker.RolePatrol)
	_, err := r.t.EndStep(t.Context(), st.ID, &tracker.End{Result: tracker.ResPassed})
	noErr(t, err)
}

func raise(t *testing.T, r *Runner, ids ...int64) {
	t.Helper()

	for _, id := range ids {
		noErr(t, r.t.SetLevel(t.Context(), id, tracker.AuthorUser, "high", ""))
	}
}

// landsPausing records each land and hands the ticket to busy right after it.
func landsPausing(r *Runner, busy int64) (landed *[]int64) {
	landed = &[]int64{}
	stub(r).mainChanged = func(_ context.Context, id int64, _ []string, _ bool) {
		*landed = append(*landed, id)

		r.land.Hold(busy)
	}

	return landed
}

// heldQueue is readyBatch without batches, also returning the issue holding the ticket.
func heldQueue(t *testing.T, r *Runner, files ...string) (ids []int64, busy int64, release func()) {
	t.Helper()
	soloLands(r)

	ids, release = readyBatch(t, r, files...)

	r.toldMu.Lock()
	busy = *r.land.Seam().Ticket
	r.toldMu.Unlock()

	return ids, busy, release
}

func TestReadyLandTakesTicketFirst(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	ids, busy, release := heldQueue(t, r, "docs/one.md", "docs/two.md")
	high, ready := ids[0], ids[1]

	raise(t, r, high)
	passChecks(t, r, ready)
	ticks(t, r, 2)

	i, err := r.t.Get(t.Context(), ready)
	noErr(t, err)

	r.mu.Lock()
	why := r.idleReason(t.Context(), &i)
	r.mu.Unlock()

	mustContain(t, "idle reason", why, "the land waits for the land ticket of #"+strconv.FormatInt(busy, 10))

	landed := landsPausing(r, busy)

	release()
	ticks(t, r, 3)

	if !slices.Equal(*landed, []int64{ready}) || len(checkResults(t, r, high)) != 0 {
		t.Fatalf("landed %v, checks of #%d %q; want the ticket to the ready #%d", *landed, high, checkResults(t, r, high), ready)
	}
}

func TestReadyLandWaitsAtMostNHolders(t *testing.T) {
	t.Parallel()

	const n = 2 // holders ahead of the second ready issue: the current one and the one ready earlier

	r, _, _ := newRunner(t)
	ids, busy, release := heldQueue(t, r, "docs/one.md", "docs/two.md", "docs/three.md", "docs/four.md")
	high, first, second, lateHigh := ids[0], ids[1], ids[2], ids[3]

	raise(t, r, high, lateHigh)
	passChecks(t, r, first, second, lateHigh)
	ticks(t, r, 2)

	landed := landsPausing(r, busy)

	for k := range n {
		arrived := queuedLane(t, r, "docs/arrived"+strconv.Itoa(k)+".md")
		raise(t, r, arrived)
		ticks(t, r, 2)
		release()
		ticks(t, r, 4)

		if want := []int64{first, second}[:k+1]; !slices.Equal(*landed, want) {
			t.Fatalf("landed %v after release %d, want %v ahead of every high issue", *landed, k+1, want)
		}
	}
}

func TestStartAndBreakageStayAheadOfReady(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	ids := make([]int64, 6)

	for k := range ids {
		ids[k] = groomedIssue(t, r)
		noErr(t, r.t.SetState(t.Context(), ids[k], tracker.RolePatrol, tracker.StateWorking, tracker.Waiting{}))
	}

	other, ready, started, broken := ids[0], ids[1], ids[2], ids[3]

	raise(t, r, other)
	noErr(t, r.t.SetRun(t.Context(), started, tracker.AuthorUser, tracker.RunStart))

	passChecksStep(t, r, ready)

	r.toldMu.Lock()
	r.land.Seam().Path[other], r.land.Seam().Path[ready] = true, true
	r.breakage = []int64{broken}
	r.toldMu.Unlock()

	list := make([]tracker.Item, 0, len(ids))

	for _, id := range ids {
		i, err := r.t.Get(t.Context(), id)
		noErr(t, err)

		list = append(list, i)
	}

	fix, dep := ids[4], ids[5]
	list[4].MainRed = []string{"TestRed"}

	wantOrder := func(when string, want ...int64) {
		t.Helper()

		ordered, _ := r.aheadFirst(t.Context(), list)
		if got := idsOf(ordered); !slices.Equal(got, want) {
			t.Fatalf("%s: order %v, want %v", when, got, want)
		}
	}

	wantOrder("main green", broken, started, ready, other, fix, dep)

	r.toldMu.Lock()
	r.mainHeld[other], r.mainDeps = true, []int64{dep}
	r.toldMu.Unlock()

	wantOrder("main red", broken, started, fix, dep, ready, other)
}

func TestBlockerRanksBelowStartAndMainFix(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	ctx := t.Context()
	ids := make([]int64, 7)

	for k := range ids {
		ids[k] = groomedIssue(t, r)
		noErr(t, r.t.SetState(ctx, ids[k], tracker.RolePatrol, tracker.StateWorking, tracker.Waiting{}))
	}

	broken, started, fix, blocker, ready, land, landBlocker := ids[0], ids[1], ids[2], ids[3], ids[4], ids[5], ids[6]

	for _, id := range []int64{blocker, landBlocker} {
		noErr(t, r.t.SetLevel(ctx, id, tracker.AuthorUser, "next", ""))
		waitsOn(t, r, id)
	}

	noErr(t, r.t.SetRun(ctx, started, tracker.AuthorUser, tracker.RunStart))
	passChecksStep(t, r, ready)

	r.toldMu.Lock()
	r.land.Seam().Path[ready], r.land.Seam().Path[land], r.land.Seam().Path[landBlocker] = true, true, true
	r.breakage, r.mainHeld[land] = []int64{broken}, true
	r.toldMu.Unlock()

	list, err := r.t.List(ctx, openItems())
	noErr(t, err)

	for k := range list {
		if list[k].ID == fix {
			list[k].MainRed = []string{"TestRed"}
		}
	}

	slices.Reverse(list)

	ordered, _ := r.aheadFirst(ctx, list)
	want := []int64{broken, started, fix, blocker, ready, landBlocker, land}

	if got := idsOf(ordered)[:len(want)]; !slices.Equal(got, want) {
		t.Fatalf("order %v, want %v", got, want)
	}
}

func TestBlockerLeavesTicketToReadyLand(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	ids, busy, release := heldQueue(t, r, "docs/one.md", "docs/two.md")
	ready, blocker := ids[0], ids[1]

	noErr(t, r.t.SetLevel(t.Context(), blocker, tracker.AuthorUser, "next", ""))
	waitsOn(t, r, blocker)
	passChecks(t, r, ready)
	ticks(t, r, 2)

	r.land.LeavePath(blocker) // its queued checks are next decided off the path

	landed := landsPausing(r, busy)

	release()
	ticks(t, r, 3)

	if !slices.Equal(*landed, []int64{ready}) || len(checkResults(t, r, blocker)) != 0 || !r.land.OnPath(blocker) {
		t.Fatalf("landed %v, checks of the blocker %q, on the path %t; want the ticket to the ready #%d",
			*landed, checkResults(t, r, blocker), r.land.OnPath(blocker), ready)
	}
}

func TestReadyLandRidesBatchFirst(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	r.Levels().Steps[queue.StepLand] = queue.Step{Parallel: 1, Batch: 2}

	ids, release := readyBatch(t, r, "docs/one.md", "docs/two.md", "docs/three.md")
	ready := ids[2]

	raise(t, r, ids[0], ids[1])
	// A pass on another tree: the ready issue's checks queue again.
	endRound(t, r, ready, tracker.StepChecks, tracker.RolePatrol, tracker.ResPassed, "0000000", &tracker.Output{})
	ticks(t, r, 2)
	release()
	ticks(t, r, 1)

	runs := batchRuns(t, r, ready)
	if len(runs) != 1 || !slices.Equal(runs[0].Members, []int64{ready, ids[0]}) {
		t.Fatalf("batch runs of the ready #%d %+v, want one of %v", ready, runs, []int64{ready, ids[0]})
	}
}
