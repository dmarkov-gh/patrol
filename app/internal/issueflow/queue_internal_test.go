package issueflow

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"patrol/internal/engine"
	"patrol/internal/flow"
	"patrol/internal/queue"
	"patrol/internal/tracker"
)

// takenReversed fills two slots with the code steps of a medium and a high issue, the high one, of the higher id, taken first.
func takenReversed(t *testing.T) (r *Runner, f *fakeSessions, ids []int64) {
	t.Helper()

	r, f, ids = liveRunner(t, 2, 2)
	noErr(t, r.t.SetLevel(t.Context(), ids[0], tracker.AuthorUser, "medium", ""))
	noErr(t, r.t.SetLevel(t.Context(), ids[1], tracker.AuthorUser, "high", ""))
	ticks(t, r, 3)

	taken, err := r.t.FirstTakes(t.Context(), ids)
	noErr(t, err)

	if taken[ids[1]] == 0 || taken[ids[1]] >= taken[ids[0]] {
		t.Fatalf("first takes %v, want #%d taken before #%d", taken, ids[1], ids[0])
	}

	if open, err := r.t.OpenSteps(t.Context()); err != nil || len(open) != 2 {
		t.Fatalf("open steps %v (%v), want both slots running", open, err)
	}

	return r, f, ids
}

// standStill keeps the issues ids between steps: their advance makes no move.
func standStill(r *Runner, ids ...int64) {
	stub(r).sketching = func(_ context.Context, id int64) bool { return slices.Contains(ids, id) }
}

// holdersNow is the issue pool's holders and the issues in work holding none as the open items stand.
func holdersNow(t *testing.T, r *Runner) (ids, out []int64) {
	t.Helper()

	list, err := r.t.List(t.Context(), openItems())
	noErr(t, err)

	p := r.slotHolders(t.Context(), list)

	return p.ids, p.out
}

func TestIssueKeepsSlotBetweenSteps(t *testing.T) {
	t.Parallel()

	r, f, ids := takenReversed(t)
	ctx := t.Context()

	standStill(r, ids...)

	for _, id := range ids {
		endOpenSteps(t, r, id)
	}

	if held, out := holdersNow(t, r); !slices.Equal(slices.Sorted(slices.Values(held)), ids) || len(out) != 0 {
		t.Fatalf("holders %v, out %v between steps; want the medium #%d and the high #%d kept", held, out, ids[0], ids[1])
	}

	high := queuedIssue(t, r, "newer high")
	noErr(t, r.t.SetLevel(ctx, high, tracker.AuthorUser, "high", ""))
	ticks(t, r, 3)

	if got := stateOf(t, r, high); got != tracker.StateGroomed || len(launchedFor(f, high)) != 0 {
		t.Fatalf("new high #%d is %s, launched %v; want it left groomed while both keep their slots", high, got,
			launchedFor(f, high))
	}

	if got := r.SlotHolders(); !slices.Equal(slices.Sorted(slices.Values(got)), ids) {
		t.Errorf("holders %v after three ticks between steps, want #%d and #%d", got, ids[0], ids[1])
	}
}

func TestTakerTakesNewestYielder(t *testing.T) {
	t.Parallel()

	r, f, ids := takenReversed(t)
	ctx := t.Context()
	first, last := ids[1], ids[0]
	taker := queuedIssue(t, r, "next one")
	noErr(t, r.t.SetLevel(ctx, taker, tracker.AuthorUser, "next", ""))
	ticks(t, r, 2)

	if got := stateOf(t, r, taker); got != tracker.StateGroomed {
		t.Fatalf("next #%d is %s while both steps run, want groomed", taker, got)
	}

	standStill(r, ids...)
	endOpenSteps(t, r, first)
	endOpenSteps(t, r, last)
	ticks(t, r, 1)

	if got := stateOf(t, r, taker); got != tracker.StateWorking || slices.Contains(r.SlotHolders(), last) {
		t.Fatalf("next #%d is %s, holders %v once both steps ended; want it taken into the slot of #%d", taker, got,
			r.SlotHolders(), last)
	}

	ticks(t, r, 1)

	if len(launchedFor(f, taker)) == 0 {
		t.Fatalf("next #%d launched nothing once both steps ended, want the slot of #%d", taker, last)
	}

	if got := r.SlotHolders(); !slices.Contains(got, first) || !slices.Contains(got, taker) || slices.Contains(got, last) {
		t.Fatalf("holders %v, want #%d, taken first, kept beside the next #%d; #%d, taken last, out", got, first, taker, last)
	}

	noErr(t, r.t.SetLevel(ctx, first, tracker.AuthorUser, "next", ""))
	other := queuedIssue(t, r, "another next")
	noErr(t, r.t.SetLevel(ctx, other, tracker.AuthorUser, "next", ""))
	standStill(r, first, last, taker)
	endOpenSteps(t, r, taker)
	ticks(t, r, 3)

	if got := stateOf(t, r, other); got != tracker.StateGroomed || len(launchedFor(f, other)) != 0 {
		t.Errorf("next #%d is %s, launched %v; want it left groomed and no slot taken from the next holders #%d and #%d", other,
			got, launchedFor(f, other), first, taker)
	}
}

// seatNow is the pool a tick would begin with as the open items stand, its takers named.
func seatNow(t *testing.T, r *Runner) *pool {
	t.Helper()

	list, err := r.t.List(t.Context(), openItems())
	noErr(t, err)

	p := r.slotHolders(t.Context(), list)
	r.seatTakers(t.Context(), list, p, false)

	return p
}

// A taker moved before and taken again waits for a slot on the tick after its take.
func TestRetakenTakerWaits(t *testing.T) {
	t.Parallel()

	r, _, _ := takenReversed(t)
	taker := queuedIssue(t, r, "regroomed next")
	noErr(t, r.t.SetLevel(t.Context(), taker, tracker.AuthorUser, "next", ""))
	r.SetMove(taker, engine.LastMove{Kind: flow.Launch, Step: tracker.StepCode})

	i, err := r.t.Get(t.Context(), taker)
	noErr(t, err)
	noErr(t, r.Take(t.Context(), &i))

	if p := seatNow(t, r); !slices.Contains(p.takers, taker) || !p.takerWaits() {
		t.Errorf("takers %v, want the just taken #%d waiting for a slot", p.takers, taker)
	}
}

func TestEachGroomedTakerReleasesYielder(t *testing.T) {
	t.Parallel()

	for name, startFirst := range map[string]bool{"two next": false, "a started one and a next": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			r, _, ids := takenReversed(t)
			ctx := t.Context()

			standStill(r, ids...)

			for _, id := range ids {
				endOpenSteps(t, r, id)
			}

			first := queuedIssue(t, r, "first")
			if startFirst {
				noErr(t, r.SetRun(ctx, first, tracker.RunStart))
			} else {
				noErr(t, r.t.SetLevel(ctx, first, tracker.AuthorUser, "next", ""))
			}

			noErr(t, r.t.SetLevel(ctx, queuedIssue(t, r, "next"), tracker.AuthorUser, "next", ""))

			if p := seatNow(t, r); len(p.takers) != 2 || p.used != 0 {
				t.Errorf("takers %v, holders %v; want two takers and both yielders released", p.takers, p.ids)
			}
		})
	}
}

// A taker that would not start a step releases no one and blocks no free slot.
func TestBlockedTakerTakesNoSlot(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	ctx := t.Context()
	r.Running().Slots[tracker.KindIssue] = 2
	r.Levels().Steps[tracker.StepCode] = queue.Step{Parallel: 1}

	limitIssue(t, r, tracker.StepCode)

	holder := groomedIssue(t, r)
	taker := groomedIssue(t, r)
	noErr(t, r.t.SetLevel(ctx, taker, tracker.AuthorUser, "next", ""))

	for _, id := range []int64{holder, taker} {
		noErr(t, r.t.SetState(ctx, id, tracker.RolePatrol, tracker.StateWorking, tracker.Waiting{}))
	}

	r.SetMove(taker, engine.LastMove{Kind: flow.Launch, Step: tracker.StepCode})
	r.unseat(taker)

	seat := func(next string) *pool {
		t.Helper()

		r.toldMu.Lock()
		r.NextStep = map[int64]string{taker: next}
		r.toldMu.Unlock()

		list, err := r.t.List(ctx, openItems())
		noErr(t, err)

		p := r.slotHolders(ctx, list)
		r.seatTakers(ctx, list, p, false)

		return p
	}

	for name, next := range map[string]string{"at its step's limit": tracker.StepCode, "frozen": ""} {
		if p := seat(next); !p.holds(holder) || p.firstWaits() || len(p.takers) != 0 {
			t.Errorf("taker %s: holders %v, takers %v; want #%d kept and no taker", name, p.ids, p.takers, holder)
		}
	}

	r.Levels().Steps[tracker.StepCode] = queue.Step{}

	if p := seat(tracker.StepCode); p.holds(holder) || !slices.Equal(p.takers, []int64{taker}) {
		t.Errorf("taker free to step: holders %v, takers %v; want #%d's slot given to #%d", p.ids, p.takers, holder, taker)
	}
}

// An issue Take just put to work holds no slot, so a slot that frees goes to the issue that waited for one first.
func TestTakenGroomedTakesNoIdleSlot(t *testing.T) {
	t.Parallel()

	r, f, ids := liveRunner(t, 1, 1)
	busy := ids[0]

	ticks(t, r, 3)

	waited := takenIssue(t, r)
	ticks(t, r, 1)

	fresh := takenIssue(t, r)

	if len(launchedFor(f, waited)) != 0 {
		t.Fatalf("launched %v for #%d while #%d holds the one slot, want it waiting", launchedFor(f, waited), waited, busy)
	}

	endOpenSteps(t, r, busy)
	noErr(t, r.t.SetState(t.Context(), busy, tracker.RolePatrol, tracker.StateWontfix, tracker.Waiting{}))

	if held, _ := holdersNow(t, r); len(held) != 0 {
		t.Fatalf("holders %v once #%d closed, want none: #%d waits, #%d was just taken", held, busy, waited, fresh)
	}

	ticks(t, r, 1)

	if len(launchedFor(f, waited)) == 0 || len(launchedFor(f, fresh)) != 0 {
		t.Errorf("launched %v for #%d, %v for #%d; want the freed slot to the one that waited", launchedFor(f, waited),
			waited, launchedFor(f, fresh), fresh)
	}
}

func TestUserAskFreesSlot(t *testing.T) {
	t.Parallel()

	r, _, ids := liveRunner(t, 2, 1)
	id := ids[0]

	ticks(t, r, 3)
	endOpenSteps(t, r, id)

	if held, _ := holdersNow(t, r); !slices.Equal(held, ids) {
		t.Fatalf("holders %v between steps, want #%d", held, id)
	}

	r.toldMu.Lock()
	r.askWait[id] = "before:land"
	r.toldMu.Unlock()

	if held, out := holdersNow(t, r); len(held) != 0 || !slices.Equal(out, ids) {
		t.Errorf("holders %v, out %v; want #%d held on the user's ask to hold no slot", held, out, id)
	}
}

// takenIssue takes a groomed issue, which holds no slot until a step.
func takenIssue(t *testing.T, r *Runner) int64 {
	t.Helper()

	id := groomedIssue(t, r)
	i, err := r.t.Get(t.Context(), id)
	noErr(t, err)
	noErr(t, r.Take(t.Context(), &i))

	return id
}

// park makes the issue wait for why.
func park(t *testing.T, r *Runner, id int64, why tracker.Waiting) {
	t.Helper()

	noErr(t, r.t.SetState(t.Context(), id, tracker.RolePatrol, tracker.StateWaiting, why))
}

func queueNow(t *testing.T, r *Runner) []int64 {
	t.Helper()

	list, err := r.t.List(t.Context(), openItems())
	noErr(t, err)

	return r.QueueOrder(t.Context(), r.t, list)
}

func TestAnsweredGoesBeforeNewHigh(t *testing.T) {
	t.Parallel()

	r, f, _ := liveRunner(t, 1, 0)

	answered := takenIssue(t, r)
	park(t, r, answered, tracker.Waiting{Reason: tracker.WaitSlot})

	high := groomedIssue(t, r)
	noErr(t, r.t.SetLevel(t.Context(), high, tracker.AuthorUser, "high", ""))
	ticks(t, r, 3)

	if len(launchedFor(f, answered)) == 0 || len(launchedFor(f, high)) != 0 {
		t.Fatalf("launched %v for the answered #%d, %v for the new high #%d; want the slot to the answered one",
			launchedFor(f, answered), answered, launchedFor(f, high), high)
	}
}

func TestReturningGroomedGoesBeforeNew(t *testing.T) {
	t.Parallel()

	for _, why := range []tracker.Waiting{{Reason: tracker.WaitDep, Ref: "#99"}, {Reason: tracker.WaitUserAction, Ref: "x"}} {
		t.Run(why.Reason, func(t *testing.T) {
			t.Parallel()

			r, _, _ := liveRunner(t, 1, 0)

			back := takenIssue(t, r)
			park(t, r, back, why)

			high := groomedIssue(t, r)
			noErr(t, r.t.SetLevel(t.Context(), high, tracker.AuthorUser, "high", ""))
			noErr(t, r.t.SetState(t.Context(), back, tracker.RolePatrol, tracker.StateGroomed, tracker.Waiting{}))
			ticks(t, r, 1)

			wantState(t, r, back, tracker.StateWorking)
			wantState(t, r, high, tracker.StateGroomed)
		})
	}
}

func TestEarlierTakeReturnsFirst(t *testing.T) {
	t.Parallel()

	r, _, _ := liveRunner(t, 1, 0)
	ctx := t.Context()

	later, earlier := groomedIssue(t, r), groomedIssue(t, r)
	noErr(t, r.t.SetLevel(ctx, later, tracker.AuthorUser, "high", ""))

	for _, id := range []int64{earlier, later} {
		i, err := r.t.Get(ctx, id)
		noErr(t, err)
		noErr(t, r.Take(ctx, &i))
	}

	for _, id := range []int64{earlier, later} {
		park(t, r, id, tracker.Waiting{Reason: tracker.WaitSlot})
	}

	fresh := groomedIssue(t, r)
	noErr(t, r.t.SetLevel(ctx, fresh, tracker.AuthorUser, "high", ""))

	if got, want := queueNow(t, r), []int64{earlier, later, fresh}; !slices.Equal(got, want) {
		t.Errorf("queue %v, want %v", got, want)
	}

	ticks(t, r, 1)

	wantState(t, r, earlier, tracker.StateWorking)
	wantState(t, r, later, tracker.StateWaiting)
}

func TestWaiterBeatsLaterTakenWorking(t *testing.T) {
	t.Parallel()

	for name, stepWaits := range map[string]bool{"a free slot": false, "a step already waiting": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			r, f, _ := liveRunner(t, 1, 0)

			if stepWaits {
				r.Running().Slots[tracker.KindIssue] = 2
				r.Levels().Steps[tracker.StepCode] = queue.Step{Parallel: 1}
				takenIssue(t, r) // its code waits for the step's limit
			}

			waiter, later := takenIssue(t, r), takenIssue(t, r)
			park(t, r, waiter, tracker.Waiting{Reason: tracker.WaitSlot})

			if stepWaits {
				limitIssue(t, r, tracker.StepCode)
			}

			var failed []string

			stub(r).errSink = func(_ context.Context, key string, _ int64, _, format string, args ...any) {
				failed = append(failed, key+": "+fmt.Sprintf(format, args...))
			}

			ticks(t, r, 2) // a pending read ahead keeps the free slot for its tick

			wantState(t, r, waiter, tracker.StateWorking)

			if len(failed) != 0 {
				t.Errorf("errors %q, want #%d taken once", failed, waiter)
			}

			_, _, waiting := r.Slots(tracker.KindIssue)
			if held := r.SlotHolders(); !slices.Contains(held, waiter) || slices.Contains(held, later) ||
				slices.Contains(waiting, waiter) || len(launchedFor(f, later)) != 0 {
				t.Errorf("holders %v, waiting %v, launched %v for #%d; want the slot to the earlier #%d", held, waiting,
					launchedFor(f, later), later, waiter)
			}
		})
	}
}

func TestTakersGoBeforeReturning(t *testing.T) {
	t.Parallel()

	for name, started := range map[string]bool{"a next one": false, "a user-started one": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			r, f, _ := liveRunner(t, 1, 0)

			back := takenIssue(t, r)
			park(t, r, back, tracker.Waiting{Reason: tracker.WaitSlot})

			taker := groomedIssue(t, r)
			if started {
				setRun(t, r, taker, tracker.RunStart)
			} else {
				noErr(t, r.t.SetLevel(t.Context(), taker, tracker.AuthorUser, "next", ""))
			}

			ticks(t, r, 3)

			if len(launchedFor(f, taker)) == 0 || len(launchedFor(f, back)) != 0 {
				t.Errorf("launched %v for the taker #%d, %v for the returning #%d; want the slot to the taker",
					launchedFor(f, taker), taker, launchedFor(f, back), back)
			}

			wantState(t, r, back, tracker.StateWaiting)
		})
	}
}

// A freed slot goes to the earlier take's step, not the later-taken higher level's.
func TestFreedSlotGoesToEarlierTake(t *testing.T) {
	t.Parallel()

	r, f, ids := liveRunner(t, 1, 1)
	ctx := t.Context()
	busy := ids[0]

	ticks(t, r, 3)

	older, high := takenIssue(t, r), takenIssue(t, r)
	ticks(t, r, 1)

	if got := launchedFor(f, busy); len(got) == 0 || len(launchedFor(f, older)) != 0 {
		t.Fatalf("launched %v for #%d, %v for #%d; want the first in the one slot", got, busy, launchedFor(f, older), older)
	}

	noErr(t, r.t.SetLevel(ctx, high, tracker.AuthorUser, "high", ""))
	noErr(t, r.t.SetState(ctx, busy, tracker.RolePatrol, tracker.StateWontfix, tracker.Waiting{}))
	ticks(t, r, 1)

	if len(launchedFor(f, older)) == 0 || len(launchedFor(f, high)) != 0 {
		t.Fatalf("launched %v for the older #%d, %v for the high #%d; want the slot to the earlier take",
			launchedFor(f, older), older, launchedFor(f, high), high)
	}
}

func TestSlotsBoundTakes(t *testing.T) {
	t.Parallel()

	r, _, ids := liveRunner(t, 1, 3)
	ticks(t, r, 4)

	if got := workingIDs(t, r, ids); !slices.Equal(got, ids[:1]) {
		t.Fatalf("working %v at one slot, want #%d", got, ids[0])
	}

	endOpenSteps(t, r, ids[0])
	park(t, r, ids[0], tracker.Waiting{Reason: tracker.WaitUserAction, Ref: "x"})
	ticks(t, r, 3)

	if got := workingIDs(t, r, ids); !slices.Equal(got, ids[1:2]) {
		t.Fatalf("working %v with #%d waiting outside, want #%d", got, ids[0], ids[1])
	}

	b := breakageIssue(t, r)
	ticks(t, r, 2)

	if got := stateOf(t, r, b); got != tracker.StateGroomed {
		t.Fatalf("breakage #%d is %s while the one slot's step runs, want groomed", b, got)
	}

	endOpenSteps(t, r, ids[1])
	ticks(t, r, 1)

	wantState(t, r, b, tracker.StateWorking)
	wantState(t, r, ids[2], tracker.StateGroomed)
}

func TestFullChecksLimitLeavesTake(t *testing.T) {
	t.Parallel()

	r, f, _ := liveRunner(t, 4, 0)
	r.Levels().Steps[tracker.StepChecks] = queue.Step{Parallel: 2}

	waiter := groomedIssue(t, r)
	ticks(t, r, 3)

	a, _ := limitIssue(t, r, tracker.StepChecks)
	b, _ := limitIssue(t, r, tracker.StepChecks)
	endOpenSteps(t, r, waiter)
	unqueue(t, r, waiter)
	ticks(t, r, 1)

	fresh := groomedIssue(t, r)
	ticks(t, r, 1)

	_, heavy := r.LimitHolds()
	if held := r.SlotHolders(); !slices.Contains(held, waiter) || !slices.Contains(held, a) || !slices.Contains(held, b) ||
		!slices.Contains(heavy, waiter) {
		t.Fatalf("holders %v, waiting for a step limit %v, launched %v; want #%d waiting in its slot", held, heavy,
			launchedFor(f, waiter), waiter)
	}

	wantState(t, r, fresh, tracker.StateWorking)
}

func TestChecksWaiterTakesFreedSlot(t *testing.T) {
	t.Parallel()

	r, _, ids := liveRunner(t, 2, 1)
	busy := ids[0]
	r.Levels().Steps[tracker.StepChecks] = queue.Step{Parallel: 1}

	ticks(t, r, 3)

	waiter := codedIssue(t, r)
	unqueue(t, r, waiter)
	holder, _ := limitIssue(t, r, tracker.StepChecks)
	ticks(t, r, 1)

	fresh := groomedIssue(t, r)
	ticks(t, r, 1)

	if held := r.SlotHolders(); slices.Contains(held, waiter) || !slices.Contains(held, busy) || !slices.Contains(held, holder) {
		t.Fatalf("holders %v, want #%d and #%d filling both slots", held, busy, holder)
	}

	endOpenSteps(t, r, busy)
	noErr(t, r.t.SetState(t.Context(), busy, tracker.RolePatrol, tracker.StateWontfix, tracker.Waiting{}))
	ticks(t, r, 2)

	if held := r.SlotHolders(); !slices.Contains(held, waiter) {
		t.Fatalf("holders %v once #%d closed, want the checks waiter #%d", held, busy, waiter)
	}

	wantState(t, r, fresh, tracker.StateGroomed)

	d, _, err := r.t.Decision(t.Context(), waiter)
	noErr(t, err)
	mustContain(t, "waiter's idle reason", d.Reason, "its own limit", fmt.Sprintf("held by #%d", holder))

	noErr(t, r.Close(t.Context(), holder, "frees the checks place"))
	ticks(t, r, 3)

	if !slices.ContainsFunc(allSteps(t, r, waiter), func(s tracker.Step) bool { return s.Step == tracker.StepChecks }) {
		t.Errorf("steps %v of #%d, want its checks started once the place freed", allSteps(t, r, waiter), waiter)
	}
}

func TestFirstStepLimitKeepsTakenSlot(t *testing.T) {
	t.Parallel()

	r, f, _ := liveRunner(t, 2, 0)
	r.Levels().Steps[tracker.StepCode] = queue.Step{Parallel: 1}

	limitIssue(t, r, tracker.StepCode)

	first, second := groomedIssue(t, r), groomedIssue(t, r)
	ticks(t, r, 4)

	if held := r.SlotHolders(); !slices.Contains(held, first) || len(launchedFor(f, first)) != 0 {
		t.Fatalf("holders %v, launched %v; want #%d holding its slot while its first step waits", held,
			launchedFor(f, first), first)
	}

	wantState(t, r, first, tracker.StateWorking)
	wantState(t, r, second, tracker.StateGroomed)
}

// A dep takes the highest level of the issues waiting on it.
func TestDepInheritsLevel(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	list := []tracker.Item{
		{ID: 1, Kind: tracker.KindIssue, State: tracker.StateGroomed},
		{ID: 2, Kind: tracker.KindIssue, State: tracker.StateGroomed},
		{ID: 3, Kind: tracker.KindIssue, State: tracker.StateWaiting, Level: "high", Waiting: tracker.Waiting{Reason: tracker.WaitDep, Ref: "#2"}},
		{ID: 4, Kind: tracker.KindIssue, State: tracker.StateWaiting, Level: "medium", Waiting: tracker.Waiting{Reason: tracker.WaitDep, Ref: "#2"}},
	}

	if got := r.inherited(list); got[2] != "high" || got[1] != "" {
		t.Errorf("levels %v, want the dep #2 high and #1 its own", got)
	}

	order := slices.SortedStableFunc(slices.Values(list[:2]), r.levelOrder(list))
	if order[0].ID != 2 {
		t.Errorf("queue %d, %d; want the dep #2 first", order[0].ID, order[1].ID)
	}
}

// wantTriaged wants each issue's newest triage result and level.
func wantTriaged(t *testing.T, r *Runner, results, levels map[int64]string) {
	t.Helper()

	for id, want := range results {
		if got := triageOf(t, r, id); got != want {
			t.Errorf("#%d triage %q, want %q", id, got, want)
		}
	}

	for id, want := range levels {
		if i, err := r.t.Get(t.Context(), id); err != nil || i.Level != want {
			t.Errorf("#%d level %q (%v), want %q", id, i.Level, err, want)
		}
	}
}

// triageOf is the result of the issue's newest triage step, "" for none.
func triageOf(t *testing.T, r *Runner, id int64) string {
	t.Helper()

	all, err := r.t.AllSteps(t.Context(), id)
	noErr(t, err)

	for k := range slices.Backward(all) {
		if all[k].Step == tracker.StepTriage {
			return all[k].Result
		}
	}

	return ""
}

// triaging collects the triage messages the runner sends the steward, in the order sent.
func triaging(r *Runner) *[]int64 {
	var ids []int64

	stub(r).steward = func(_ context.Context, id int64) []int64 {
		ids = append(ids, id)

		return nil
	}

	return &ids
}

// A new issue goes to the steward as a triage message while the intake is off; the one the user stopped does not.
func TestTriageMessageBypassesIntakeOff(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	stub(r).paused = func(context.Context, tracker.Kind) bool { return true }
	stub(r).frozenFn = func(context.Context, tracker.Kind) bool { return true }
	sent := triaging(r)

	stopped := fileIssue(t, r)
	setRun(t, r, stopped, tracker.RunStop)
	a, b := fileIssue(t, r), fileIssue(t, r)
	ticks(t, r, 1)

	if !slices.Equal(slices.Sorted(slices.Values(*sent)), []int64{a, b}) {
		t.Fatalf("triage messages for %v, want #%d and #%d and none for the stopped #%d", *sent, a, b, stopped)
	}
}

// A run's decisions on several new issues are each their issue's triage step, an issue it leaves out gets a lost triage
// that a second one hands to the steward, and a groomed issue's level is set.
func TestApplyTriageDecidesBatch(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	tells := told(r)
	ctx := t.Context()

	f.answers[tracker.RoleLead] = ans(tracker.ResGroomed, groomed("docs/a.md"))
	stub(r).steward = func(context.Context, int64) []int64 { return nil }

	groom, a, b, left := queuedIssue(t, r, "groomed"), fileIssue(t, r), fileIssue(t, r), fileIssue(t, r)

	done, err := r.ApplyTriage(ctx, &TriageAnswer{Delivered: []int64{a, b, left},
		Decisions: []tracker.Triaged{{Issue: a, Result: tracker.ResAccept, Report: "a", Level: "high"},
			{Issue: b, Result: tracker.ResWontfix, Report: "dup"},
			{Issue: groom, Result: tracker.ResAccept, Report: "not handed over"}},
		Levels: []tracker.Leveled{{Issue: groom, Level: "medium", Why: "small"}}})
	noErr(t, err)

	if len(done) != 3 {
		t.Errorf("done %q, want a line per delivered issue", done)
	}

	wantTriaged(t, r, map[int64]string{a: tracker.ResAccept, b: tracker.ResWontfix, left: tracker.ResLost, groom: ""},
		map[int64]string{a: "high", groom: "medium"})

	if got := stateOf(t, r, left); got != tracker.StateNew {
		t.Errorf("the left out #%d is %s, want new", left, got)
	}

	_, err = r.ApplyTriage(ctx, &TriageAnswer{Delivered: []int64{left}})
	noErr(t, err)

	ticks(t, r, 1)

	if toldCount(tells, fmt.Sprintf("#%d needs you: triage gave no result twice", left)) == 0 {
		t.Errorf("told %q, want #%d handed to the leader", *tells, left)
	}
}

// The user's Start takes a groomed issue past an off intake into a free slot.
func TestStartTakesGroomedPastIntake(t *testing.T) {
	t.Parallel()

	r, _, ids := liveRunner(t, 2, 2)
	stub(r).paused = func(context.Context, tracker.Kind) bool { return true }
	ticks(t, r, 3)

	if got := workingIDs(t, r, ids); len(got) != 0 {
		t.Fatalf("working %v with the intake off, want none", got)
	}

	setRun(t, r, ids[1], tracker.RunStart)
	ticks(t, r, 2)

	wantState(t, r, ids[0], tracker.StateGroomed)
	wantState(t, r, ids[1], tracker.StateWorking)
}

// A triage again of a groomed issue runs its triage in the next run and then its groom.
func TestRetryTriageRegrooms(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	stub(r).paused = func(context.Context, tracker.Kind) bool { return true }
	f.answers[tracker.RoleLead] = ans(tracker.ResGroomed, groomed("docs/a.md"))
	id := queuedIssue(t, r, "old")

	noErr(t, r.RetryIssue(t.Context(), id, tracker.StepTriage, "relevel it"))
	ticks(t, r, 3)

	if got := triageOf(t, r, id); got != tracker.ResAccept || stateOf(t, r, id) != tracker.StateGroomed || len(f.prompts[tracker.RoleLead]) != 1 {
		t.Fatalf("#%d triage %q, %s, %d grooms; want triaged and groomed again", id, got, stateOf(t, r, id), len(f.prompts[tracker.RoleLead]))
	}
}

// An unsure wontfix goes to the user instead of closing the issue.
func TestUnsureWontfixAsksTheUser(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	f.answers[tracker.RoleSteward] = ans(tracker.ResWontfix, &tracker.Output{Report: "looks done already?", Unsure: true})
	id := fileIssue(t, r)
	ticks(t, r, 3)

	asks, err := r.t.Asks(t.Context(), id)
	noErr(t, err)

	if got := stateOf(t, r, id); got == tracker.StateWontfix || len(asks) != 1 || !strings.Contains(asks[0].Question, "looks done") {
		t.Fatalf("#%d %s with asks %+v, want it open with the report asked", id, got, asks)
	}
}

// The steward's dep makes a blocked issue wait for the dep and reruns the blocked step once it lands.
func TestAddDepWaitsAndReruns(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	ctx := t.Context()

	id, dep := queuedIssue(t, r, "needs a part"), queuedIssue(t, r, "the part")
	noErr(t, r.t.SetState(ctx, id, tracker.RolePatrol, tracker.StateWorking, tracker.Waiting{}))
	st := openStepOf(t, r, id, tracker.StepCode, tracker.RoleCoder)
	_, err := r.t.EndStep(ctx, st.ID, &tracker.End{Result: tracker.ResBlocked})
	noErr(t, err)

	if err = r.AddDep(ctx, id, id, tracker.RoleSteward, "self"); !errors.Is(err, tracker.ErrState) {
		t.Fatalf("a dep on itself: %v, want refused", err)
	}

	back := fileBug(t, r, "waits for it")
	_, err = r.t.WaitBack(ctx, back, tracker.RoleLead, []int64{id})
	noErr(t, err)

	before := len(retriedOf(t, r, id))

	if err = r.AddDep(ctx, id, back, tracker.RoleSteward, "a cycle"); !errors.Is(err, tracker.ErrDepCycle) {
		t.Fatalf("a cyclic dep: %v, want refused", err)
	}

	if got := len(retriedOf(t, r, id)); got != before {
		t.Fatalf("the refused dep reran a step: %d retries, was %d", got, before)
	}

	noErr(t, r.AddDep(ctx, id, dep, tracker.RoleSteward, "the part lands the helper"))

	i, err := r.t.Get(ctx, id)
	noErr(t, err)

	if i.State != tracker.StateWaiting || i.Waiting.Reason != tracker.WaitDep {
		t.Fatalf("#%d %s %+v, want waiting for #%d", id, i.State, i.Waiting, dep)
	}

	if got := retriedOf(t, r, id); len(got) == 0 || !strings.Contains(got[len(got)-1], `"step":"code"`) {
		t.Fatalf("retried %q, want the blocked code rerun", got)
	}

	talk, err := r.t.Comments(ctx, id)
	noErr(t, err)

	if !slices.ContainsFunc(talk, func(c tracker.Comment) bool { return c.Kind == tracker.CmtDep && slices.Equal(c.Refs, []int64{dep}) }) {
		t.Fatalf("comments %+v, want a dep comment naming #%d", talk, dep)
	}
}

func TestAddDepWithoutGroom(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	ctx := t.Context()

	id, first, second := fileBug(t, r, "waits"), queuedIssue(t, r, "first"), queuedIssue(t, r, "second")

	waiting, err := r.t.WaitBack(ctx, id, tracker.RoleLead, []int64{first})
	noErr(t, err)

	if !waiting {
		t.Fatal("not waiting")
	}

	noErr(t, r.AddDep(ctx, id, second, tracker.RoleSteward, "needs the second too"))

	i, err := r.t.Get(ctx, id)
	noErr(t, err)

	if i.State != tracker.StateWaiting || i.Waiting.Ref != fmt.Sprintf("#%d #%d", first, second) {
		t.Fatalf("issue %s %+v, want waiting for both", i.State, i.Waiting)
	}

	filed, err := r.t.Filed(ctx, id)
	noErr(t, err)

	if !slices.Contains(filed.Deps, second) {
		t.Fatalf("filed deps %v, want %d", filed, second)
	}

	for k, dep := range []int64{first, second} {
		settleIssue(t, r, dep)

		_, err = r.t.ReleaseDeps(ctx)
		noErr(t, err)

		i, err = r.t.Get(ctx, id)
		noErr(t, err)

		if want := tracker.StateWaiting; k == 0 && i.State != want {
			t.Fatalf("after #%d: %s, want %s", dep, i.State, want)
		}
	}

	if i.State != tracker.StateNew {
		t.Fatalf("after both: %s, want new for a groom", i.State)
	}
}

// A triage split files its parts accepted, so they go to groom; a groom split's part with its card is filed groomed,
// and the groom's issues for other work go to triage.
func TestSplitsSkipTheirOwnSteps(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	ctx := t.Context()

	id := fileIssue(t, r)
	st, err := r.t.StartStep(ctx, id, tracker.StepTriage, tracker.RoleSteward, tracker.Tier{})
	noErr(t, err)

	out := &tracker.Output{Report: "two changes", Parts: []tracker.Split{{Title: "часть а", Body: "a", Level: "high"},
		{Title: "часть б", Body: "b"}}}
	noErr(t, r.split(ctx, &st, out))

	parts := childrenOf(t, r, id)
	if len(parts) != 2 || triageOf(t, r, parts[0].ID) != tracker.ResAccept || parts[0].Level != "high" {
		t.Fatalf("parts %v: want two accepted, the first high", parts)
	}

	if parts[0].FiledBy != id || parts[0].FiledStep != tracker.StepTriage || parts[0].Parent != id {
		t.Fatalf("part %+v: want filed by the triage of #%d", parts[0], id)
	}
}

// A groom split's part with its card is filed groomed, the other new, and an aside is filed new and says who filed it.
func TestGroomSplitsAndAsidesSkipTheirOwnSteps(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	ctx := t.Context()

	g := groomed("docs/a.md").Groom
	gid := fileIssue(t, r)
	gst := tracker.Step{Item: gid, Step: tracker.StepGroom}
	gout := &tracker.Output{Report: "two", Parts: []tracker.Split{{Title: "часть в", Body: "c", Groom: g}, {Title: "часть г", Body: "d"}}}
	noErr(t, r.split(ctx, &gst, gout))

	if halves := childrenOf(t, r, gid); len(halves) != 2 || halves[0].State != tracker.StateGroomed || halves[1].State != tracker.StateNew {
		t.Fatalf("groom halves %v: want the carded one groomed, the other new", halves)
	}

	r.fileAsides(ctx, &gst, []tracker.Aside{{Kind: "bug", Title: "почистить хелпер", Body: "x"}})

	list, err := r.t.List(ctx, openItems())
	noErr(t, err)

	k := slices.IndexFunc(list, func(i tracker.Item) bool {
		return i.Title == "почистить хелпер" && i.State == tracker.StateNew
	})
	if k < 0 {
		t.Fatal("the aside was not filed new")
	}

	if a := list[k]; a.FiledBy != gid || a.FiledStep != tracker.StepGroom || a.Parent != 0 || strings.Contains(a.Body, "Filed by") {
		t.Fatalf("aside %+v: want filed by the groom of #%d, no parent, no Filed by line", a, gid)
	}
}

// A groom closes, merges or waits itself; a back with no deps is refused.
func TestGroomDecidesItself(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	ctx := t.Context()

	into, merged, closed, bare := fileIssue(t, r), fileIssue(t, r), fileIssue(t, r), fileIssue(t, r)
	groom := func(id int64, result string, out tracker.Output) error {
		return r.applyGroom(ctx, &tracker.Step{Item: id, Step: tracker.StepGroom}, &tracker.End{Result: result, Output: out})
	}

	noErr(t, groom(merged, tracker.ResMerge, tracker.Output{Report: "same cause", Into: into}))
	noErr(t, groom(closed, tracker.ResWontfix, tracker.Output{Report: "already done"}))

	if err := groom(bare, tracker.ResBack, tracker.Output{Report: "unclear"}); !errors.Is(err, errNoResult) {
		t.Errorf("a bare back: %v, want refused", err)
	}

	if stateOf(t, r, merged) != tracker.StateMerged || stateOf(t, r, closed) != tracker.StateWontfix {
		t.Fatalf("merged %s, closed %s", stateOf(t, r, merged), stateOf(t, r, closed))
	}
}

// workingIDs are the issues in work that hold a slot, as issuesInWork counts them.
func (r *Runner) workingIDs(ctx context.Context, list []tracker.Item) []int64 {
	open, err := r.t.OpenSteps(ctx)
	if err != nil {
		open = nil
	}

	return r.workingOf(list, open)
}
