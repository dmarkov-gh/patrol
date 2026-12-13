package issueflow

import (
	"context"
	"errors"
	"maps"
	"slices"
	"time"

	"patrol/internal/engine"
	"patrol/internal/proposal"
	"patrol/internal/tracker"
)

// issueHooks is the issue flow's side of the engine's phases.
type issueHooks struct{ r *Runner }

func (h issueHooks) Apply(ctx context.Context, st *tracker.Step, end *tracker.End) error {
	return h.r.applyIssue(ctx, st, end)
}

// Close rejects the closed issue's proposals: its waiting ones, and its open ones unless it closed done.
func (h issueHooks) Close(ctx context.Context, i *tracker.Item, state tracker.State) error {
	h.r.land.ClearDelay(i.ID)

	if p, err := h.r.t.PullOf(ctx, i.ID); err != nil {
		return err
	} else if p != nil {
		if derr := h.r.pulls.Drop(ctx, p.Number); derr != nil {
			return derr
		}
	}

	states := []proposal.State{proposal.Waiting}
	if state != tracker.StateDone {
		states = append(states, proposal.Open)
	}

	return h.r.dropProposals(ctx, i.ID, "the issue closed as "+string(state), states...)
}

func (h issueHooks) StepRead(ctx context.Context, st *tracker.Step, i *tracker.Item, stop bool) endFound {
	return h.r.heldRead(ctx, st, i, stop)
}

func (h issueHooks) StepStart(ctx context.Context, st *tracker.Step) error {
	extra, err := h.r.rerunExtra(ctx, st)
	if err != nil {
		return err
	}

	return h.r.launch(ctx, st, extra)
}

// StepEnd applies the end unless one of its asks is refused, files its step asks, and re-reads the lane when the apply
// may have moved it; refused holds the texts to the user refused only for a command in them, kept as is.
func (h issueHooks) StepEnd(ctx context.Context, st *tracker.Step, end *tracker.End, f *endFound) (refused, err error) {
	r := h.r
	defer h.refreshTree(ctx, st, end, f)

	if st.Step == tracker.StepReview {
		p, perr := r.t.PullOf(ctx, st.Item)
		if perr != nil {
			return nil, perr
		}

		if p != nil {
			end.Output = pullOutput(&end.Output)
		}
	}

	waived, err := r.designWaived(ctx, st)
	if err == nil {
		err = engine.Normalize(st, tracker.KindIssue, end, waived)
	}

	if err == nil {
		refused, err = r.checkStepAsks(ctx, st, end)
	}

	if err != nil {
		return nil, err
	}

	refused = errors.Join(refused, engine.CheckQuestions(end))
	if err = r.Apply(ctx, st, tracker.KindIssue, end); err == nil {
		r.fileStepAsks(ctx, st, tracker.KindIssue, end)
	}

	return refused, err
}

func (h issueHooks) StepStop(ctx context.Context, st *tracker.Step) { h.r.stopPreview(ctx, st) }

func (h issueHooks) ClearBuilt(ctx context.Context) { h.r.clearBuilt(ctx) }

// TickStart restores the land marks and claims, retries a land batch and resumes the lands a restart cut, which skip
// this tick; used and holders are the issue pool's.
func (h issueHooks) TickStart(ctx context.Context, all []tracker.Item) (skip []int64, used int, holders []int64) {
	r := h.r
	timed := func(name string, run func()) {
		from := time.Now()

		run()
		r.TickPart(name, from)
	}

	timed("restoreLand", func() { r.land.Restore(ctx) })
	timed("retryBatch", func() { r.land.RetryBatch(ctx) })

	if r.isReady(tracker.KindIssue) {
		timed("resumeLandings", func() { skip = r.land.Resume(ctx) })
	}

	var p *pool

	timed("holdSlots", func() { p = r.slotHolders(ctx, all) })

	if !slices.ContainsFunc(runKinds(), r.isReady) {
		r.storeLandWaits(ctx, nil)
	} else if r.isReady(tracker.KindIssue) && !r.claimsRestored {
		r.claimsRestored = true

		ticked := slices.DeleteFunc(ofKind(all, tracker.KindIssue), func(i tracker.Item) bool { return slices.Contains(skip, i.ID) })

		timed("restoreClaims", func() { r.restoreClaims(ctx, ticked) })
	}

	return skip, p.used, p.ids
}

// AdvanceStart orders list, land-path issues first, and seats the tick's issue pool and its takers.
func (h issueHooks) AdvanceStart(
	ctx context.Context, list []tracker.Item, hold map[tracker.Kind]int, held []int64,
) (ordered []tracker.Item, resumed map[int64]bool) {
	r := h.r
	r.landWait, r.leadWaits = map[int64]bool{}, map[int64]bool{}
	r.readBreakage(ctx, list)

	ordered, resumed = r.aheadFirst(ctx, list)
	r.order = idsOf(ordered)
	r.ticketLeft = r.ticketLeavers(ctx, ordered, r.rankedBlockers(ordered))
	issues := r.issuePool(ctx, ordered, hold, held)
	r.seatTakers(ctx, ordered, issues, r.Paused(ctx, tracker.KindIssue))

	r.tickPool, r.turnPool, r.tickHolds = issues, issues, nil

	return ordered, resumed
}

// Advance moves the issue unless it is resumed into a slot or passed over, booking its move on the pool.
func (h issueHooks) Advance(
	ctx context.Context, i *tracker.Item, list, snapshot []tracker.Item, leaderHold bool,
) (kind string, skipped bool) {
	r, issues := h.r, h.r.tickPool
	if r.resumedInTurn(ctx, list, snapshot, i.ID, issues, leaderHold) || r.PassedOver(ctx, i, nil, r.skippedReason) {
		return "", true
	}

	own, free := r.seatFree(i, issues)
	kind = r.advanceUnlessRead(ctx, i, free)
	r.seatMove(i, kind, own, issues)

	return kind, false
}

// AdvanceEnd stores the land marks and the steps' limit holders; used and holders are the issue pool's, waiting the
// slot waiters of list.
func (h issueHooks) AdvanceEnd(ctx context.Context, list []tracker.Item, leaderHold bool) (used int, holders, waiting []int64) {
	r, issues := h.r, h.r.tickPool

	if r.isReady(tracker.KindIssue) {
		r.pruneMainHeld(list)
	}

	r.land.Store(ctx)

	holds := r.stepHolders(ctx)

	r.toldMu.Lock()
	r.limitHolds, r.limitWaits = holds, slices.Sorted(maps.Keys(r.LimitWait))
	r.leaderHeld = leaderHold
	r.toldMu.Unlock()
	r.storeLandWaits(ctx, r.landWait)

	r.tickPool, r.tickHolds = nil, nil

	return issues.used, slices.Clone(issues.ids), slotWaiterIDs(list)
}

func (h issueHooks) Intake(ctx context.Context, list []tracker.Item) {
	h.r.intakeNext(ctx, ofKind(list, tracker.KindIssue), h.r.turnPool)
	h.r.askGroomed(ctx, list)
}

// Take takes the next issue into the tick's pool and publishes the pool's slots.
func (h issueHooks) Take(ctx context.Context, list []tracker.Item, leaderHold bool) {
	r, issues := h.r, h.r.turnPool
	r.takeIssue(ctx, list, issues, leaderHold)

	r.toldMu.Lock()
	r.Busy[tracker.KindIssue], r.Holders = issues.used, slices.Clone(issues.ids)
	r.toldMu.Unlock()
}

func (h issueHooks) Warm(ctx context.Context) { h.r.checks.Next(ctx) }

// Idle logs why each issue of all stood idle; nil reads the open items, leaving out those a lane read has not moved.
func (h issueHooks) Idle(ctx context.Context, all []tracker.Item) {
	if all == nil {
		h.r.logIdleBesideReads(ctx)

		return
	}

	h.r.logIdle(ctx, all)
}

// refreshTree re-reads f's tree and base when the step's apply may have moved the lane after the end flight read it.
func (h issueHooks) refreshTree(ctx context.Context, st *tracker.Step, end *tracker.End, f *endFound) {
	if !engine.TreeStep(st.Step) {
		return
	}

	i, err := h.r.t.Get(ctx, st.Item)
	if err != nil {
		return
	}

	if f.Read && len(end.Output.Conflict) == 0 && !h.r.codeMoved(ctx, st, &i, f) {
		return
	}

	f.Tree, f.Base, _ = h.r.treeAndBase(ctx, &i)
}
