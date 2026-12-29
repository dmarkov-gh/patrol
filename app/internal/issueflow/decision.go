package issueflow

import (
	"cmp"
	"context"
	"slices"

	"patrol/internal/engine"
	"patrol/internal/flow"
	"patrol/internal/tracker"
)

// decide is the item's input and final decision, free saying a slot is free for its step; the move is waitRead while
// the issue's lane is read outside the tick.
func (r *Runner) decide(ctx context.Context, i *tracker.Item, free bool) (*flow.Input, flow.Final, error) {
	in, pending, err := r.tickInput(ctx, i, free)
	if err != nil {
		return nil, flow.Final{}, err
	}

	reading := flow.Final{Move: flow.Decision{Kind: waitRead}}
	if pending {
		return in, reading, nil
	}

	in.PageFailed = r.pageFailed(in)
	fresh := r.takeLandFresh(i.ID)
	d := flow.Next(in)
	f := r.final(ctx, in, &d, free)

	// A land about to take the ticket reads the lane anew: an edit outside a step leaves the laneKey as it was.
	if f.Move.Kind == flow.Land && f.Effects.Ticket == flow.TicketTake && !fresh {
		key, keyed := r.laneKeyOf(ctx, in)
		r.readAway(ctx, in, key, keyed, readFor{land: true, free: free})

		return in, reading, nil
	}

	return in, f, nil
}

// final is the decision for the move d of in: the slot and the land ticket are read only for a move no hold stops.
func (r *Runner) final(ctx context.Context, in *flow.Input, d *flow.Decision, free bool) flow.Final {
	in.Gates = r.gates(ctx, in, d)

	f := flow.DecideMove(in, d)
	if f.Move.Kind != flow.Launch && f.Move.Kind != flow.Land {
		return f
	}

	if f.Move.Kind == flow.Land || f.Move.Queued {
		in.Gates.Land = r.landGate(ctx, in)
	}

	if f.Move.Kind == flow.Launch {
		taking := f.Move.Queued && flow.DecideMove(in, d).Effects.Ticket == flow.TicketTake
		in.Gates.Slot = r.slotGate(ctx, in, &f.Move, free, taking)
	}

	return flow.DecideMove(in, d)
}

// gates reads the facts the holds of the move d meet.
func (r *Runner) gates(ctx context.Context, in *flow.Input, d *flow.Decision) flow.Gates {
	i := &in.Item
	work := flow.StartsWork(d)

	var g flow.Gates

	if work {
		r.toldMu.Lock()
		g.Exempt, g.BreakLand, g.BreakHeld, g.Breakage = r.exempt(i), r.breakLand, r.breakHeld[i.ID], slices.Clone(r.breakage)
		r.toldMu.Unlock()
	}

	r.StopGates(ctx, i, d, work, &g)
	g.Problem = r.flaggedProblem(i.ID)

	return g
}

// slotGate reads what lets the item's step start now; taking says its queued checks take the land ticket first.
func (r *Runner) slotGate(ctx context.Context, in *flow.Input, d *flow.Decision, free, taking bool) flow.SlotGate {
	i, step := &in.Item, d.Step
	slotless := r.booksNoSlot(i, step) || taking && r.land.ChecksOpen(step)

	if d.Quick {
		slotless = !r.lvl().TakesSlot(step)
	}

	s := flow.SlotGate{Free: free, Slotless: slotless, Mac: r.MacHolds(ctx, step), UpdateHolds: r.heldStep(step)}

	switch {
	case !free && !slotless:
	case d.Quick:
		if holds := r.quickHolders(ctx); len(holds) > 0 {
			s.LimitFull, s.LimitBusy, s.StepLimit, s.LimitHolders = true, len(holds), 1, HolderList(holds)
		}
	case r.stepFull(ctx, step) || r.limitAhead(ctx, i.ID, step):
		holds := r.holdersFor(ctx, i.ID, step)
		s.LimitFull, s.LimitBusy, s.StepLimit, s.LimitHolders = true, len(holds), r.lvl().StepLimit(step), HolderList(holds)
	}

	s.Busy, s.Limit, s.Holders = r.slotsNow(i.Kind)
	s.Kept = r.keptSlots(i)

	return s
}

// keptSlots names the issues the free slots are kept from the issue i for.
func (r *Runner) keptSlots(i *tracker.Item) []int64 {
	if r.tickPool != nil {
		return slices.Clone(r.tickPool.keptFor(i.ID))
	}

	return r.readKept
}

// slotsNow is the engine's SlotsNow, issues read from the pool of the advance in progress.
func (r *Runner) slotsNow(kind tracker.Kind) (busy, limit int, holders []int64) {
	if kind == tracker.KindIssue && r.tickPool != nil {
		return r.tickPool.used, r.limit(kind), slices.Sorted(slices.Values(r.tickPool.ids))
	}

	return r.SlotsNow(kind)
}

// landGate reads what keeps a land or queued checks from the land ticket, in the order takeTicket meets it.
func (r *Runner) landGate(ctx context.Context, in *flow.Input) flow.LandGate {
	id := in.Item.ID

	var l flow.LandGate

	switch {
	case r.land.ClaimBars(ctx, id, in.Changed):
		l.ClaimBars = r.land.ClaimWait(id)
	case r.land.Queued(id):
		l.Queued = r.land.TicketHolder()
	case r.land.Delayed(id):
		l.Delayed = true
	case r.land.StillDirty(ctx, id):
		r.toldMu.Lock()
		l.Dirty = cmp.Or(r.dirtyTold[id], "local/")
		r.toldMu.Unlock()
	case r.ticketBarred(id):
		l.Ahead = true
	}

	return l
}

// applyDecision carries out what the decision f does beside its move; an error leaves the move undone.
// A failed rerun of the step the user stopped leaves Next's move to go on.
func (r *Runner) applyDecision(ctx context.Context, in *flow.Input, f *flow.Final) error {
	if !r.stopEffects(ctx, &in.Item, &f.Effects) {
		in.Gates.Stopped = ""
		*f = flow.DecideMove(in, &f.Next)
	}

	i, e := &in.Item, &f.Effects

	r.keepFailure(ctx, i.ID, &f.Next)

	if e.BreakHeld {
		r.toldMu.Lock()
		r.breakHeld[i.ID] = true
		r.toldMu.Unlock()
	}

	if err := r.waitOn(ctx, in, f); err != nil {
		return err
	}

	if a := e.Approval; a != nil {
		if cover := coverOf(in, a.Cover); cover != nil {
			r.askApproval(ctx, i, i.Approving(a.Bind), cover, a.Tree)
		}
	}

	if e.Release {
		r.unflag(ctx, i.ID)
	}

	r.holdForMain(i.ID, e.MainHeld)
	r.holdForAsk(i.ID, e.AskWait)
	r.armHeld(ctx, i.ID, e.Arm)
	r.land.Keep(in, &f.Move)
	r.land.ReadClaim(ctx, i.ID)
	r.markLandPath(i.ID, in, &f.Move)
	r.keepMove(i.ID, &f.Move)

	return nil
}

// userStopped says the item's last step ended with the user's stop, as a hand-over to its leader meets it: a held item
// waits at it, else it reruns.
func (r *Runner) userStopped(ctx context.Context, i *tracker.Item) bool {
	in, d := &flow.Input{Item: *i}, flow.Decision{Kind: flow.Leader}

	in.Gates = r.gates(ctx, in, &d)

	f := flow.DecideMove(in, &d)
	if f.Effects.Freeze == "" && f.Effects.Rerun == "" {
		return false
	}

	return r.stopEffects(ctx, i, &f.Effects)
}

// coverOf is the step of in with id: one of its attempt's, else its groom.
func coverOf(in *flow.Input, id int64) *tracker.Step {
	if k := slices.IndexFunc(in.Steps, func(s tracker.Step) bool { return s.ID == id }); k >= 0 {
		return &in.Steps[k]
	}

	return in.Groom
}

const (
	reasonOutsideTick = engine.ReasonOutsideTick
	reasonBatchRead   = "the land waits while patrol reads the worktrees of its batch"
	reasonBatchPick   = "the land waits while patrol picks its batch"
)

// skippedReason is the issue's own reason the engine's PassedOver stores, "" for the engine's.
func (r *Runner) skippedReason(ctx context.Context, i *tracker.Item) string {
	switch {
	case r.inflight[i.ID] && slices.Contains(r.land.BatchIDs(), i.ID):
		return r.batchReason()
	case r.inflight[i.ID], r.endPending(i.ID):
	case slotWaiter(i):
		return r.waiterReason(ctx, i)
	}

	return ""
}

// batchReason is why a member of the land batch waits: its lanes are read, it is picked or its checks run.
func (r *Runner) batchReason() string {
	if r.land.Picking() {
		return reasonBatchPick
	}

	if ids := r.land.BatchIDs(); len(ids) > 0 {
		return batchRunReason(ids)
	}

	return reasonBatchRead
}

func batchRunReason(ids []int64) string {
	return "the land waits for the batch run of " + flow.IDList(ids)
}

// waiterReason is why a slot waiter, which no tick advances, is not taken.
func (r *Runner) waiterReason(ctx context.Context, i *tracker.Item) string {
	switch {
	case r.holds(ctx, i):
		return r.stopReason(ctx, i) + " holds it"
	case !r.breakageAdmits(i):
		return "held for the breakage " + flow.IDList(r.Breakage())
	case r.LeaderHold():
		return "no issue is taken while a resumed one waits for the steward"
	}

	busy, limit, holders := r.slotsNow(tracker.KindIssue)
	why := flow.SlotWait + flow.SlotsText(busy, limit, holders, r.keptSlots(i))

	if i.Run == tracker.RunStart {
		return flow.StartedNext + why
	}

	return why
}

// stopReason names what holds a held item: the user's Stop, else its leader.
func (r *Runner) stopReason(ctx context.Context, i *tracker.Item) string {
	if r.runOf(ctx, i) == tracker.RunStop {
		return flow.HeldByStop
	}

	return flow.HeldByIntake
}
