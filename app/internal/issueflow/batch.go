package issueflow

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"

	"patrol/internal/flow"
	"patrol/internal/issueflow/land"
	"patrol/internal/proposal"
	"patrol/internal/queue"
	"patrol/internal/supervise"
	"patrol/internal/tracker"
)

const shortSHA = 10

// narrowToSplit keeps the candidates of the half of a failed batch that is being checked again, and the batch size at its
// length; false when in is outside the half or too few of it remain.
func (r *Runner) narrowToSplit(in *flow.Input, cands []land.Member, size int) ([]land.Member, int, bool) {
	group := r.land.SplitGroup()
	if group == nil {
		return cands, size, true
	}

	inGroup := func(c land.Member) bool { return slices.Contains(group, c.ID()) }

	switch {
	case !slices.ContainsFunc(cands, inGroup):
		// None of the half is a candidate: it takes no part, and the issues outside it go on.
		r.land.DropSplit()
	case !slices.Contains(group, in.Item.ID):
		return cands, size, false
	default:
		cands = slices.DeleteFunc(cands, func(c land.Member) bool { return !inGroup(c) })
		size = min(size, len(group))

		if len(cands) < land.MinBatch {
			r.land.DropSplit()

			return cands, size, false
		}
	}

	return cands, size, true
}

// formBatch starts the pick of a land batch of in and the next ready issues when the ticket is free, or waits for their
// lane reads; false leaves in to the single path.
func (r *Runner) formBatch(ctx context.Context, in *flow.Input, d *flow.Decision, free bool) bool {
	size := r.batchRoom(ctx, free)
	if size < land.MinBatch || r.limitAhead(ctx, in.Item.ID, tracker.StepChecks) || !r.batchable(ctx, in, d) {
		return false
	}

	cands, reading, err := r.batchCandidates(ctx, in, d, free)
	if err != nil {
		r.errorf(ctx, "runner-land", err, "steward: land batch: %v", err)

		return false
	}

	// A main move misses every member's snapshot at once: the batch forms once the last read moves its issue, in queue order.
	if reading {
		r.leadWaits[in.Item.ID] = true

		return true
	}

	cands, size, ok := r.narrowToSplit(in, cands, size)
	if !ok {
		return false
	}

	if len(cands) < land.MinBatch {
		return false
	}

	first := slices.MinFunc(cands, func(a, b land.Member) int { return cmp.Compare(r.placeOf(a.ID()), r.placeOf(b.ID())) })
	if r.ticketAhead(first.ID()) {
		return false
	}

	return r.pickAway(ctx, cands, size)
}

// pickAway holds the ticket and the candidates and picks their batch outside the tick; false while an update holds the
// flights. Under mu.
func (r *Runner) pickAway(ctx context.Context, cands []land.Member, size int) bool {
	if r.flightsHeld() {
		return false
	}

	p := r.land.HoldPick(cands)
	first := p.First()
	r.checksPrep[first] = true

	free := context.WithoutCancel(ctx)

	r.flights.Go("land batch pick "+strings.ReplaceAll(flow.IDList(p.IDs()), " ", ""), supervise.Drain, func() {
		defer r.Keeper.Hold()()

		pctx, cancel := r.bounded(free)

		// A batch takes the ticket without a land reread, which refreshes the claim.
		if holder := r.land.ClaimHolder(); holder != 0 {
			r.land.RefreshClaim(pctx, holder)
		}

		b, err := r.land.Pick(pctx, cands, size)

		cancel()

		r.mu.Lock()
		err = r.startPicked(free, b, err)
		delete(r.checksPrep, first)
		r.mu.Unlock()

		if err != nil || b == nil {
			r.land.DropPick(free, p, b, err)
		}

		r.wake()
	})

	return true
}

// startPicked starts the batch Pick returned with err, nil for none, unless pickRefusal refuses it. Under mu.
func (r *Runner) startPicked(ctx context.Context, b *land.Batch, err error) error {
	if err != nil || b == nil {
		return err
	}

	if rerr := r.pickRefusal(ctx, b); rerr != nil {
		return rerr
	}

	return r.land.StartBatch(ctx, b)
}

// pickRefusal is ErrBatchRefused when a member left work, was stopped, changed or lost its ride since the batch's
// forming, or main moved. Under mu.
func (r *Runner) pickRefusal(ctx context.Context, b *land.Batch) error {
	members := b.Members()

	for k := range members {
		id := members[k].ID()

		i, err := r.land.MemberItem(ctx, id)
		if err != nil {
			return err
		}

		in, pending, err := r.tickInput(ctx, &i, false)
		if err != nil {
			return err
		}

		if pending || in.Tree != members[k].Tree() {
			return fmt.Errorf("%w: #%d or main changed during the pick", land.ErrBatchRefused, id)
		}

		if rerr := r.stillRides(ctx, in); rerr != nil {
			return rerr
		}
	}

	return nil
}

// stillRides is ErrBatchRefused unless the issue, read afresh, would still take the ticket for its queued checks.
func (r *Runner) stillRides(ctx context.Context, in *flow.Input) error {
	next := flow.Next(in)
	if next.Kind != flow.Launch || !next.Queued || !r.isReady(tracker.KindIssue) || !r.batchable(ctx, in, &next) {
		return fmt.Errorf("%w: #%d would not land now (%s %s)", land.ErrBatchRefused, in.Item.ID, next.Kind,
			cmp.Or(next.Reason, next.Step))
	}

	return nil
}

// batchRoom is the size a land batch may take now, 0 while batches are off or delayed, the ticket is taken, an update
// holds the checks, the checks limit is full or, with land.parallel 0, no slot is free.
func (r *Runner) batchRoom(ctx context.Context, free bool) int {
	lv := r.lvl()
	if lv.LandBatch() < land.MinBatch || r.land.BatchDelayed() || r.heldStep(tracker.StepChecks) {
		return 0
	}

	taken, size := r.land.Room()

	if taken || lv.StepLimit(queue.StepLand) == 0 && !free || r.stepFull(ctx, tracker.StepChecks) {
		return 0
	}

	return size
}

// batchCandidates are in and the other issues in work whose next move is queued checks and that may ride, in queue order;
// reading says one's lane is read outside the tick. The claim bars them by its files as last read.
func (r *Runner) batchCandidates(
	ctx context.Context, lead *flow.Input, d *flow.Decision, free bool,
) (out []land.Member, reading bool, err error) {
	list, err := r.t.List(ctx, tracker.Filter{Kinds: []tracker.Kind{tracker.KindIssue}, States: []tracker.State{tracker.StateWorking}})
	if err != nil {
		return nil, false, err
	}

	slices.SortStableFunc(list, func(a, b tracker.Item) int { return r.lvl().Compare(&a, &b) })

	for k := range list {
		i := &list[k]
		if i.ID == lead.Item.ID {
			out = append(out, land.NewMember(lead, d))

			continue
		}

		if m, _ := r.Move(i.ID); r.inflight[i.ID] || !m.Queued || r.readFailed(i.ID) {
			continue
		}

		in, pending, ierr := r.tickInput(ctx, i, free)
		reading = reading || pending

		if ierr != nil || pending {
			continue
		}

		next := flow.Next(in)
		if next.Kind == flow.Launch && next.Queued && r.batchable(ctx, in, &next) {
			out = append(out, land.NewMember(in, &next))
		}
	}

	slices.SortStableFunc(out, func(a, b land.Member) int { return cmp.Compare(r.placeOf(a.ID()), r.placeOf(b.ID())) })

	return out, reading, nil
}

// batchable says the issue may ride in a land batch: none of what lands alone, and nothing keeping it from the ticket.
func (r *Runner) batchable(ctx context.Context, in *flow.Input, d *flow.Decision) bool {
	return !r.landsAlone(in, d) && !r.redBarred(&in.Item) && !r.keptFromTicket(ctx, in)
}

// redBarred says another issue waits while main is red and this one is no fix of it.
func (r *Runner) redBarred(i *tracker.Item) bool {
	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	if len(i.MainRed) > 0 {
		return false
	}

	for id := range r.mainHeld {
		if id != i.ID {
			return true
		}
	}

	return false
}

// landsAlone says the issue's land is one a batch never carries: a conflict, a reload at once, a new migration, a
// phone's or the deputy's Land or a before:land approval, which hold for one change.
func (r *Runner) landsAlone(in *flow.Input, d *flow.Decision) bool {
	i := &in.Item

	return i.Kind != tracker.KindIssue || i.State != tracker.StateWorking || i.Run == tracker.RunStop ||
		len(in.Conflict) > 0 || in.Tree == treeConflict || d.Reload || in.LandReload || r.lvl().Of(i.Level).Reload ||
		flow.BoundTree(in) != "" || i.Approving(tracker.BindBeforeLand) != nil ||
		slices.ContainsFunc(in.Changed, func(p string) bool { return strings.HasPrefix(p, migrationsDir) })
}

// keptFromTicket says the issue lands alone now or would not take the ticket: a solo mark, a hold, a delay, a waiting
// proposal, live local/ edits, a claim.
func (r *Runner) keptFromTicket(ctx context.Context, in *flow.Input) bool {
	i := &in.Item
	id := i.ID

	if r.soloBarred(i) || r.holds(ctx, i) || r.land.Delayed(id) || r.waitingProposals(ctx, id) {
		return true
	}

	if edits, err := r.localEdits(ctx, id); err != nil || len(edits) > 0 {
		return true
	}

	return r.land.StillDirty(ctx, id) || r.land.ClaimBars(ctx, id, in.Changed)
}

// soloBarred says the issue lands alone by its mark, or main's red, the user's ask or a breakage holds it.
func (r *Runner) soloBarred(i *tracker.Item) bool {
	if r.land.Solo(i.ID) {
		return true
	}

	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	return r.mainHeld[i.ID] || r.askWait[i.ID] != "" || !r.exempt(i) && (r.breakLand || r.breakHeld[i.ID])
}

// waitingProposals says the issue has a proposal waiting for its land, or they cannot be read.
func (r *Runner) waitingProposals(ctx context.Context, id int64) bool {
	if r.proposals == nil {
		return false
	}

	list, err := r.proposals.List(ctx, proposal.Filter{Issue: id, States: []proposal.State{proposal.Waiting}})

	return err != nil || len(list) > 0
}

// withoutBatch drops the checks steps of land batch runs, which never send a member to code nor count as its own
// checks; a blamed member's failed step names no batch run, so it stays.
func withoutBatch(steps []tracker.Step) []tracker.Step {
	return slices.DeleteFunc(steps, func(s tracker.Step) bool { return s.Output.Batch != nil })
}
