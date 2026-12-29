package issueflow

import (
	"cmp"
	"context"
	"slices"

	"patrol/internal/engine"
	"patrol/internal/flow"
	"patrol/internal/queue"
	"patrol/internal/tracker"
)

// resumedInTurn resumes the slot waiter id at its turn into a free slot; list and snapshot show it working, taken once.
func (r *Runner) resumedInTurn(
	ctx context.Context, list, snapshot []tracker.Item, id int64, issues *pool, leaderHold bool,
) bool {
	is := func(i tracker.Item) bool { return i.ID == id }

	i := &list[slices.IndexFunc(list, is)]
	if leaderHold || !slotWaiter(i) || !r.hasSlotFor(id, issues) || issues.free() <= len(issues.reserved) ||
		!r.startableWaiter(ctx, i) || !r.breakageAdmits(i) {
		return false
	}

	ictx, cancel := r.bounded(ctx)
	defer cancel()

	if !r.takeOne(ictx, i) {
		return false
	}

	r.seatTaken(issues, id)
	issues.started = slices.DeleteFunc(issues.started, func(s int64) bool { return s == id })
	r.tickHolds = nil

	for _, l := range [][]tracker.Item{list, snapshot} {
		if n := slices.IndexFunc(l, is); n >= 0 {
			l[n].State, l[n].Waiting = tracker.StateWorking, tracker.Waiting{}
		}
	}

	return true
}

// hasSlotFor says issues are ready and a slot is free that id may take.
func (r *Runner) hasSlotFor(id int64, issues *pool) bool {
	return r.isReady(tracker.KindIssue) && issues.free() > 0 && (!issues.firstWaits() || issues.goesFirst(id))
}

// seatBusy seats in p the issues in a step that takes a slot or in git work outside the tick, puts the other issues in
// work in p.out and returns the idle ones that keep their slot, the last tick's holders first, then in list's order.
func (r *Runner) seatBusy(p *pool, list []tracker.Item, open []tracker.Step) (idle []int64) {
	working := r.workingOf(list, open)

	for k := range list {
		i := &list[k]
		if i.Kind != tracker.KindIssue {
			continue
		}

		switch held, keeps := r.seatOf(i, slices.Contains(working, i.ID), p.stepping[i.ID]); {
		case held:
			p.ids = append(p.ids, i.ID)
		case keeps:
			idle = append(idle, i.ID)
		case i.State == tracker.StateWorking:
			p.out = append(p.out, i.ID)
		}
	}

	r.seatIntake(p, list, open)

	r.toldMu.Lock()
	incumbent := slices.Clone(r.Holders)
	r.toldMu.Unlock()

	slices.SortStableFunc(idle, func(a, b int64) int {
		return cmp.Compare(btoi(!slices.Contains(incumbent, a)), btoi(!slices.Contains(incumbent, b)))
	})

	return idle
}

// seatOf says the issue holds a slot as the tick begins, being taken, its open step taking one or its git work running, or, idle,
// keeps one between steps; working says workingOf names it. One whose checks run outside the shared slots does neither.
func (r *Runner) seatOf(i *tracker.Item, working bool, step string) (held, keeps bool) {
	if r.land.RunsChecks(i.ID) || r.land.Rider(i.ID) {
		return false, false
	}

	held = r.Taken(i.ID) || i.State == tracker.StateWorking && r.inflight[i.ID] && !r.landing[i.ID] ||
		working && step != "" && r.lvl().TakesSlot(step)

	return held, !held && working && step == ""
}

// seatIntake seats in p the new issues of list in a triage or groom that takes a slot.
func (r *Runner) seatIntake(p *pool, list []tracker.Item, open []tracker.Step) {
	for k := range open {
		s := &open[k]
		if intakeStep(s) && r.lvl().TakesSlot(s.Step) && !p.holds(s.Item) &&
			slices.ContainsFunc(list, func(i tracker.Item) bool { return i.ID == s.Item }) {
			p.ids = append(p.ids, s.Item)
		}
	}
}

// seatMove books the issue's move on the pool, own: it held its slot as the tick began. A launch off the pool takes a
// slot; a checks-limit wait alone takes a working issue one; an idle land-path holder's other move frees its own.
func (r *Runner) seatMove(i *tracker.Item, kind string, own bool, issues *pool) {
	switch {
	case kind == flow.Launch && r.Slotless[i.ID]:
	case kind == flow.Launch && !own:
		issues.take(i.ID)
		r.seated(i.ID)
	case kind == engine.WaitSlot && r.waitsForChecksLimitOnly(i.ID):
		r.seatChecksWait(i, own, issues)
	case kind == engine.WaitSlot, kind == waitRead && !own: // a read off the pool may end in a wait: no take passes it
		issues.waits++

		if !own && r.reservesSlot(i.ID) {
			issues.reserved = append(issues.reserved, i.ID)
		}
	case kind == waitRead:
	case own && kind != flow.Launch && issues.stepping[i.ID] == "" && r.land.OnPath(i.ID):
		issues.release(i.ID)
		r.unseat(i.ID)
	}
}

// seatChecksWait is seatMove for an issue that waits for the checks limit alone.
func (r *Runner) seatChecksWait(i *tracker.Item, own bool, issues *pool) {
	switch {
	case r.land.OnPath(i.ID) && r.lvl().StepLimit(queue.StepLand) > 0:
		if own && issues.stepping[i.ID] == "" {
			issues.release(i.ID)
			r.unseat(i.ID)
		}
	case !own && i.State == tracker.StateWorking && len(issues.keptFor(i.ID)) == 0 && issues.take(i.ID):
		r.seated(i.ID)
	}
}

// issuePool is the tick's issue pool; while issues are not ready, the busy count and holders hold kept.
func (r *Runner) issuePool(ctx context.Context, list []tracker.Item, hold map[tracker.Kind]int, held []int64) *pool {
	if busy, kept := hold[tracker.KindIssue]; kept {
		return &pool{limit: r.limit(tracker.KindIssue), used: busy, ids: slices.Clone(held)}
	}

	p := r.slotHolders(ctx, list)

	for _, id := range p.out {
		r.unseat(id)
	}

	return p
}

// seatFree says whether the issue held its slot as the tick began and whether its step may start: in that slot or a
// free one of the pool.
func (r *Runner) seatFree(i *tracker.Item, issues *pool) (own, free bool) {
	own = issues.holds(i.ID)

	return own, own || issues.free() > 0 && len(issues.keptFor(i.ID)) == 0
}

// slotHolders is the issue pool: running steps that take a slot and git work outside the tick first, then the idle
// issues in work, the last tick's holders first, while slots last; out holds the rest of the issues in work.
func (r *Runner) slotHolders(ctx context.Context, list []tracker.Item) *pool {
	p := &pool{limit: r.limit(tracker.KindIssue), stepping: map[int64]string{}}

	open, err := r.t.OpenSteps(ctx)
	if err != nil {
		r.errorf(ctx, "runner-tick", err, "runner: %v", err)

		p.used = p.limit

		return p
	}

	for k := range open {
		p.stepping[open[k].Item] = open[k].Step
	}

	idle := r.seatBusy(p, list, open)
	p.used = len(p.ids)

	for _, id := range idle {
		if !p.take(id) {
			p.out = append(p.out, id)
		}
	}

	return p
}

// issuesInWork counts the busy slots of the issue pool.
func (r *Runner) issuesInWork(ctx context.Context, list []tracker.Item) int {
	return r.slotHolders(ctx, list).used
}

// unseat marks an issue in work that holds no slot, so its next step takes one from the pool.
func (r *Runner) unseat(id int64) {
	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	r.unseated[id] = true
}

func (r *Runner) seated(id int64) {
	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	delete(r.unseated, id)
	r.seatedRun[id] = true
}
