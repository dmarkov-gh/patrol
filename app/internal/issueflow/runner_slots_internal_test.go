package issueflow

import (
	"context"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"patrol/internal/flow"
	"patrol/internal/queue"
	"patrol/internal/session"
	"patrol/internal/store/storetest"
	"patrol/internal/tracker"
)

func TestAnswersWaitForASlot(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	ids := answeredGrooms(t, r, f, "a", "b", "c")

	for _, id := range ids {
		wantSlotWaiting(t, r, id)
	}

	f.live = true
	stub(r).aliveFn = func(*session.Session) bool { return true }
	r.Running().Slots[tracker.KindIssue] = 2
	ticks(t, r, 1)

	if got := countWorking(t, r, ids...); got != 2 || stateOf(t, r, ids[2]) != tracker.StateWaiting {
		t.Fatalf("%d working after one tick, want the two earliest resumed into the two free slots", got)
	}

	ticks(t, r, 2)

	limit, busy, waiting := r.Slots(tracker.KindIssue)
	if n := strings.Count(strings.Join(f.ran, " "), "coder"); n != 2 || limit != 2 || busy != 2 ||
		!slices.Equal(waiting, ids[2:]) {
		t.Fatalf("coders %d, slots %d/%d, waiting %v; want 2 coders and #%d waiting", n, busy, limit, waiting, ids[2])
	}

	r.Running().Slots[tracker.KindIssue] = 3
	ticks(t, r, 2)

	if n := strings.Count(strings.Join(f.ran, " "), "coder"); n != 3 {
		t.Fatalf("coders %d after a slot freed, want 3: %v", n, f.ran)
	}
}

func wantSlotWaiting(t *testing.T, r *Runner, id int64) {
	t.Helper()

	if i, err := r.t.Get(t.Context(), id); err != nil || i.State != tracker.StateWaiting || i.Waiting.Reason != tracker.WaitSlot {
		t.Fatalf("#%d: %+v %v, want waiting slot", id, i, err)
	}
}

// liveRunner is a runner whose launched steps stay open, with n groomed issues and limit issue slots.
func liveRunner(t *testing.T, limit, n int) (r *Runner, f *fakeSessions, ids []int64) {
	t.Helper()

	r, f, _ = newRunner(t)
	f.live = true
	f.answers["coder"] = ans(tracker.ResDone, &tracker.Output{Subject: "Fix"})
	stub(r).aliveFn = func(*session.Session) bool { return true }
	r.Running().Slots[tracker.KindIssue] = limit

	for range n {
		ids = append(ids, groomedIssue(t, r))
	}

	return r, f, ids
}

func TestParallelOneKeepsOneIssueWorking(t *testing.T) {
	t.Parallel()

	r, _, ids := liveRunner(t, 1, 3)

	for tick := 1; tick <= 5; tick++ {
		ticks(t, r, 1)

		if got := workingIDs(t, r, ids); !slices.Equal(got, ids[:1]) {
			t.Fatalf("after tick %d: working %v, want only #%d", tick, got, ids[0])
		}
	}
}

// askedIssue asks the user about the first of two groomed issues while its coder runs; the second is then taken.
func askedIssue(t *testing.T, limit int) (r *Runner, f *fakeSessions, ids []int64, ask int64) {
	t.Helper()

	r, f, ids = liveRunner(t, limit, 2)
	ticks(t, r, 2)

	ask, err := r.t.AskUser(t.Context(), &tracker.Ask{Item: ids[0], Question: "which way?", Options: []tracker.Option{
		{Key: "Answer", Label: "reply", Action: tracker.ActReply},
	}})
	noErr(t, err)

	ticks(t, r, 1)

	if got := stateOf(t, r, ids[0]); got != tracker.StateAsking {
		t.Fatalf("#%d is %s, want asking", ids[0], got)
	}

	return r, f, ids, ask
}

// storedSlotWaits is the item_slot_wait rows as item to step.
func storedSlotWaits(t *testing.T, r *Runner) map[int64]string {
	t.Helper()

	db, err := storetest.Open(t, r.paths)
	noErr(t, err)

	rows, err := db.QueryContext(t.Context(), `SELECT item, step FROM item_slot_wait`)
	noErr(t, err)

	defer func() { _ = rows.Close() }()

	out := map[int64]string{}

	for rows.Next() {
		var (
			id   int64
			step string
		)

		noErr(t, rows.Scan(&id, &step))
		out[id] = step
	}

	noErr(t, rows.Err())

	return out
}

func TestTickStoresSlotWaits(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	f.live = true
	r.Running().Slots[tracker.KindIssue] = 2
	r.Levels().Steps[tracker.StepCode] = queue.Step{Parallel: 1}

	stale := groomedIssue(t, r)
	noErr(t, r.t.SetSlotWaits(t.Context(), map[int64]string{stale: tracker.StepChecks}))
	ticks(t, r, 1)

	if got := storedSlotWaits(t, r); got[stale] == tracker.StepChecks {
		t.Fatalf("stored %v after the first tick, want the stale row cleared", got)
	}

	noErr(t, r.t.SetState(t.Context(), stale, tracker.RolePatrol, tracker.StateWontfix, tracker.Waiting{}))
	limitIssue(t, r, tracker.StepCode)

	ids := []int64{groomedIssue(t, r), groomedIssue(t, r)}
	for _, id := range ids {
		noErr(t, r.t.SetState(t.Context(), id, tracker.RolePatrol, tracker.StateWorking, tracker.Waiting{}))
	}

	ticks(t, r, 1)

	got := storedSlotWaits(t, r)
	if !maps.Equal(got, r.NextSteps()) || got[ids[0]] != tracker.StepCode || got[ids[1]] != tracker.StepCode {
		t.Fatalf("stored %v, next steps %v; want #%d and #%d waiting for code", got, r.NextSteps(), ids[0], ids[1])
	}

	if _, heavy := r.LimitHolds(); len(heavy) == 0 || len(r.SlotHolders()) != 2 {
		t.Fatalf("heavy waits %v, holders %v; want a step limit wait and a full pool", heavy, r.SlotHolders())
	}

	r.Running().Slots[tracker.KindIssue] = 4
	r.Levels().Steps[tracker.StepCode] = queue.Step{Parallel: 4}

	ticks(t, r, 2)

	if got = storedSlotWaits(t, r); len(got) != 0 {
		t.Fatalf("stored %v once the waits ended, want none", got)
	}
}

// storedLandWaits is the item_land_wait rows as item to the wait's end.
func storedLandWaits(t *testing.T, r *Runner) map[int64]int64 {
	t.Helper()

	db, err := storetest.Open(t, r.paths)
	noErr(t, err)

	rows, err := db.QueryContext(t.Context(), `SELECT item, ended FROM item_land_wait`)
	noErr(t, err)

	defer func() { _ = rows.Close() }()

	out := map[int64]int64{}

	for rows.Next() {
		var id, ended int64

		noErr(t, rows.Scan(&id, &ended))
		out[id] = ended
	}

	noErr(t, rows.Err())

	return out
}

func TestTickStoresLandWaits(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)

	stale := groomedIssue(t, r)
	noErr(t, r.t.SetState(t.Context(), stale, tracker.RolePatrol, tracker.StateWontfix, tracker.Waiting{}))
	noErr(t, r.t.SetLandWaits(t.Context(), []int64{stale}, 1))
	ticks(t, r, 1)

	if got := storedLandWaits(t, r); len(got) != 1 || got[stale] == 0 {
		t.Fatalf("stored %v after the first tick, want the leftover wait of #%d ended", got, stale)
	}

	held := func(id int64, changed ...string) {
		t.Helper()

		i, err := r.t.Get(t.Context(), id)
		noErr(t, err)

		in := &flow.Input{Item: i, Changed: changed}
		if kind := landAwayOf(t.Context(), r, in, &flow.Decision{Kind: flow.Land}); kind != flow.Hold {
			t.Fatalf("land of #%d answered %q, want it held", id, kind)
		}
	}

	queued, delayed, barred := groomedIssue(t, r), groomedIssue(t, r), groomedIssue(t, r)
	holder := takeLane(t, r)

	r.land.DelayLand(delayed)
	held(delayed)
	r.land.Hold(stale)
	held(queued)
	r.land.Release(stale)
	r.land.Yield(holder, 1)
	r.land.Yield(holder, 2)
	held(barred, "go.mod")
	r.storeLandWaits(t.Context(), r.landWait)

	got := storedLandWaits(t, r)
	if !maps.Equal(got, map[int64]int64{stale: got[stale], queued: 0, barred: 0}) {
		t.Fatalf("stored %v, want #%d and #%d waiting beside #%d and no row for #%d", got, queued, barred, stale, delayed)
	}

	for _, id := range []int64{holder, queued, delayed, barred} {
		noErr(t, r.t.SetState(t.Context(), id, tracker.RolePatrol, tracker.StateWontfix, tracker.Waiting{}))
	}

	ticks(t, r, 1)

	if got = storedLandWaits(t, r); got[queued] == 0 || got[barred] == 0 {
		t.Fatalf("stored %v once the waits ended, want #%d and #%d ended", got, queued, barred)
	}

	db, err := storetest.Open(t, r.paths)
	noErr(t, err)

	_, err = db.ExecContext(t.Context(), `UPDATE item_land_wait SET ended = 1 WHERE item = ?`, queued)
	noErr(t, err)
	ticks(t, r, 2)

	if got = storedLandWaits(t, r); got[queued] != 1 {
		t.Fatalf("stored %v after later ticks, want the end of #%d kept", got, queued)
	}
}

func TestAskingIssueFreesItsSlot(t *testing.T) {
	t.Parallel()

	r, _, ids, _ := askedIssue(t, 1)

	if got := workingIDs(t, r, ids); !slices.Equal(got, ids[1:]) {
		t.Fatalf("working %v, want #%d taken once #%d asks", got, ids[1], ids[0])
	}
}

func TestAnsweredIssueWaitsForASlot(t *testing.T) {
	t.Parallel()

	r, f, ids, ask := askedIssue(t, 1)
	ctx := t.Context()

	f.live = true

	ticks(t, r, 1)

	extra := groomedIssue(t, r)
	before, err := r.t.Get(ctx, ids[0])
	noErr(t, err)

	marker := filepath.Join(r.Worktree(ids[0]), "docs", "marker.md")
	put(t, marker, "kept\n")

	_, err = r.t.Answer(ctx, ask, "Answer", "go on")
	noErr(t, err)

	ticks(t, r, 3)

	i, err := r.t.Get(ctx, ids[0])
	noErr(t, err)

	_, _, waiting := r.Slots(tracker.KindIssue)
	if i.State != tracker.StateWaiting || i.Waiting.Reason != tracker.WaitSlot || !slices.Contains(waiting, ids[0]) {
		t.Fatalf("#%d: %s %+v, waiting %v; want waiting slot while #%d works", ids[0], i.State, i.Waiting, waiting, ids[1])
	}

	noErr(t, r.t.SetState(ctx, ids[1], tracker.RolePatrol, tracker.StateWontfix, tracker.Waiting{}))
	ticks(t, r, 1)

	i, err = r.t.Get(ctx, ids[0])
	noErr(t, err)

	if i.State != tracker.StateWorking || i.Attempt != before.Attempt || stateOf(t, r, extra) != tracker.StateGroomed {
		t.Fatalf("#%d: %s attempt %d (was %d), #%d %s; want the answered issue back first, same attempt",
			ids[0], i.State, i.Attempt, before.Attempt, extra, stateOf(t, r, extra))
	}

	if _, err = os.Stat(marker); err != nil {
		t.Fatalf("the worktree was recreated: %v", err)
	}
}

// slotWaiting files an issue that was answered out of asking and waits for a slot.
func slotWaiting(t *testing.T, r *Runner) int64 {
	t.Helper()

	id := groomedIssue(t, r)
	noErr(t, r.t.SetState(t.Context(), id, tracker.RolePatrol, tracker.StateWorking, tracker.Waiting{}))
	noErr(t, r.t.SetState(t.Context(), id, tracker.RolePatrol, tracker.StateAsking, tracker.Waiting{}))
	noErr(t, r.t.SetState(t.Context(), id, tracker.RolePatrol, tracker.StateWaiting, tracker.Waiting{Reason: tracker.WaitSlot}))

	return id
}

// refusingAsks has the runner's move on every issue fail with a state refusal.
func refusingAsks(r *Runner) {
	stub(r).stepAsks = func(context.Context, int64) ([]tracker.StepAsk, error) {
		return nil, fmt.Errorf("%w: item is waiting", tracker.ErrState)
	}
}

func TestAdvanceOneStateMovedUnderTick(t *testing.T) {
	t.Parallel()

	r, _, ids, ask := askedIssue(t, 1)
	ctx := t.Context()
	keys, _ := sinkKeys(r)

	snapshot, err := r.t.Get(ctx, ids[0])
	noErr(t, err)

	_, err = r.t.Answer(ctx, ask, "Answer", "go on")
	noErr(t, err)

	if got := stateOf(t, r, ids[0]); got != tracker.StateWaiting {
		t.Fatalf("#%d is %s, want waiting", ids[0], got)
	}

	before := problems(t, r, ids[0])

	refusingAsks(r)
	r.advanceOne(hostCtx(t, r), &snapshot, true)

	if got := problems(t, r, ids[0]); len(*keys) != 0 || !slices.Equal(got, before) {
		t.Fatalf("errors %v, problems %q (were %q): want none new for an item that moved under the tick", *keys, got, before)
	}
}

func TestAdvanceOneStateRefusalReported(t *testing.T) {
	t.Parallel()

	r, _, ids, _ := askedIssue(t, 2)
	ctx := t.Context()
	keys, _ := sinkKeys(r)

	snapshot, err := r.t.Get(ctx, ids[0])
	noErr(t, err)

	before := problems(t, r, ids[0])

	refusingAsks(r)
	r.advanceOne(hostCtx(t, r), &snapshot, true)

	if got := problems(t, r, ids[0]); !slices.Equal(*keys, []string{"runner-advance"}) || len(got) != len(before)+1 {
		t.Fatalf("errors %v, problems %q (were %q): want one runner-advance and one new problem", *keys, got, before)
	}
}

// wantStepsKept wants id's coder the one open step and none stopped.
func wantStepsKept(t *testing.T, r *Runner, f *fakeSessions, id int64) {
	t.Helper()

	open, err := r.t.OpenSteps(t.Context())
	if err != nil || len(open) != 1 || open[0].Item != id || len(f.stops) != 0 {
		t.Fatalf("open steps %+v %v, stops %v: want #%d's step running and none stopped", open, err, f.stops, id)
	}
}

func TestWaiterTakenAfterFinish(t *testing.T) {
	t.Parallel()

	for _, paused := range []bool{false, true} {
		t.Run(fmt.Sprintf("intake off %v", paused), func(t *testing.T) {
			t.Parallel()

			r, f, ids := groomedRunner(t, 2)
			f.live = true
			f.answers["coder"] = ans(tracker.ResDone, &tracker.Output{Subject: "Fix"})
			stub(r).aliveFn = func(*session.Session) bool { return true }
			r.Running().Slots[tracker.KindIssue] = 1

			ticks(t, r, 3)

			if got := workingIDs(t, r, ids); !slices.Equal(got, ids[:1]) {
				t.Fatalf("working %v; want #%d", got, ids[0])
			}

			waiter := slotWaiting(t, r)

			if paused {
				stub(r).paused = func(context.Context, tracker.Kind) bool { return true }
			}

			ticks(t, r, 3)
			wantStepsKept(t, r, f, ids[0])

			noErr(t, r.t.SetState(t.Context(), ids[0], tracker.RolePatrol, tracker.StateWontfix, tracker.Waiting{}))
			ticks(t, r, 2)

			// The slot waiter fills the one slot: the groomed one is not taken.
			if got := workingIDs(t, r, append(ids, waiter)); !slices.Equal(got, []int64{waiter}) || stateOf(t, r, ids[1]) != tracker.StateGroomed {
				t.Fatalf("working %v, #%d %s; want the waiter #%d resumed first", got, ids[1], stateOf(t, r, ids[1]), waiter)
			}
		})
	}
}
