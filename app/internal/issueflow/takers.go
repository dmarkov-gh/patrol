package issueflow

import (
	"context"
	"slices"

	"patrol/internal/tracker"
)

// takeNow is what a tick's takes allow: the issue intake paused, the steward's pick awaited.
type takeNow struct{ paused, leaderHold bool }

// seatTakers names the takers and, for each one waiting beyond the free slots, frees the slot of the most recently
// taken yielder between its steps; a waiting breakage that holds takes holds that yielder too.
func (r *Runner) seatTakers(ctx context.Context, list []tracker.Item, issues *pool, paused bool) {
	issues.takers, issues.started = nil, nil

	if issues.stepping == nil {
		return
	}

	waiting, forBreakage := r.nameTakers(ctx, list, issues, paused)
	if len(waiting) <= issues.free() {
		return
	}

	taken, err := r.t.FirstTakes(ctx, issues.ids)
	if err != nil {
		r.errorf(ctx, "runner-tick", err, "runner: first takes: %v", err)

		return
	}

	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	for range len(waiting) - issues.free() {
		victim := r.newestYielder(list, issues, taken)
		if victim == 0 {
			return
		}

		issues.release(victim)
		r.unseated[victim] = true

		if forBreakage && r.breakTake {
			r.breakHeld[victim] = true
		}
	}
}

// nameTakers sets the pool's takers and started waiters and returns the takers waiting for a slot, saying whether a
// breakage is one of them.
func (r *Runner) nameTakers(ctx context.Context, list []tracker.Item, issues *pool, paused bool) (waiting []int64, breakage bool) {
	now := &takeNow{paused: paused, leaderHold: r.LeaderHold()}
	open := r.Breakage()

	for k := range list {
		i := &list[k]

		taker, waits := r.takerOf(ctx, i, issues, now)
		switch {
		case !taker:
			continue
		case startedWaiter(i):
			issues.started = append(issues.started, i.ID)
		}

		issues.takers = append(issues.takers, i.ID)

		if waits {
			waiting = append(waiting, i.ID)
			breakage = breakage || slices.Contains(open, i.ID)
		}
	}

	return waiting, breakage
}

// takerOf says a mayTake issue takes a slot ahead of the queue now and, holding none, waits for one: a slot waiter or
// groomed issue the take would take, or one in work; a started slot waiter takes too.
func (r *Runner) takerOf(ctx context.Context, i *tracker.Item, issues *pool, now *takeNow) (taker, waits bool) {
	takes := r.mayTake(i)

	switch {
	case slotWaiter(i):
		ok := (takes || startedWaiter(i)) && r.waiterTakes(ctx, i, now)

		return ok, ok
	case !takes:
		return false, false
	case i.State == tracker.StateGroomed:
		ok := r.groomedTakes(i, now)

		return ok, ok
	case i.State != tracker.StateWorking:
		return false, false
	case issues.holds(i.ID):
		r.seated(i.ID)

		return true, false
	}

	ok := r.stepsNext(ctx, i.ID)

	return ok, ok
}

// waiterTakes says the slot waiter resumes once a slot is free: the pick or the resume would start it.
func (r *Runner) waiterTakes(ctx context.Context, i *tracker.Item, now *takeNow) bool {
	return !now.leaderHold && r.startableWaiter(ctx, i) && r.breakageAdmits(i)
}

// groomedTakes says the take would take the groomed issue.
func (r *Runner) groomedTakes(i *tracker.Item, now *takeNow) bool {
	return !now.leaderHold && (!now.paused || i.Run == tracker.RunStart) && r.intakeMay(i)
}

// barredTaker says the issue cannot use a slot now: stopped, handed to the steward, on the land path with neither the
// land ticket nor a conflict with main, as the claim holder has, held while main is red or on the user's before:* ask,
// or pausing after a failed take.
func (r *Runner) barredTaker(i *tracker.Item) bool {
	if r.takeDelayed(i) || r.land.PathBarred(i.ID) {
		return true
	}

	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	_, told := r.told[i.ID]

	return i.Run == tracker.RunStop || told || r.mainHeld[i.ID] || r.askWait[i.ID] != ""
}

// mayTake says the issue, of a takes level, started by the user and not seated since, holding the land ticket or the
// claim, or on the land path after a conflict, may take a slot now.
func (r *Runner) mayTake(i *tracker.Item) bool {
	return i.Kind == tracker.KindIssue &&
		(r.lvl().Takes(i.Level) || r.startPending(i) || r.land.HoldsLand(i.ID) || r.land.YieldedOnPath(i.ID)) &&
		!r.barredTaker(i)
}

// startPending says the user started the issue and it has held no slot since its run last changed.
func (r *Runner) startPending(i *tracker.Item) bool {
	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	return i.Run == tracker.RunStart && !r.seatedRun[i.ID]
}

// stepsNext says an issue in work with no slot would start a step in one: it has not moved yet, or the last tick left
// its next step waiting for a slot alone, not for the step's own limit or the Mac, nor free to run outside the shared slots.
func (r *Runner) stepsNext(ctx context.Context, id int64) bool {
	if _, moved := r.Move(id); !moved {
		return true
	}

	r.toldMu.Lock()
	next := r.NextStep[id]
	r.toldMu.Unlock()

	if next == tracker.StepChecks && r.quickWait(id) {
		return r.MacHolds(ctx, next) == "" && len(r.quickHolders(ctx)) == 0
	}

	return next != "" && !r.land.ChecksFree(id, next) && !r.stepBarred(ctx, next)
}

// newestYielder is the yieldsNow issue taken says was taken last, 0 for none; under toldMu.
func (r *Runner) newestYielder(list []tracker.Item, issues *pool, taken map[int64]int64) int64 {
	var newest, at int64

	for k := range list {
		if i := &list[k]; r.yieldsNow(i, issues) && (newest == 0 || taken[i.ID] > at) {
			newest, at = i.ID, taken[i.ID]
		}
	}

	return newest
}

// yieldsNow says the issue of a yielding level holds a slot between steps, no git work, off the land path, not urgent; under toldMu.
func (r *Runner) yieldsNow(i *tracker.Item, issues *pool) bool {
	return i.Kind == tracker.KindIssue && i.State == tracker.StateWorking && issues.holds(i.ID) && r.lvl().Yields(i.Level) &&
		issues.stepping[i.ID] == "" && !r.inflight[i.ID] && !r.land.OnPathLocked(i.ID) && !r.urgent(i)
}
