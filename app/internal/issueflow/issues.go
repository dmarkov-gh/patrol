package issueflow

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"time"

	"patrol/internal/contract"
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

// StepEnd applies the end and files its step asks unless a done_when line, page result or ask is refused or the end
// flight failed to settle the lane; refused holds the texts to the user refused only for a command in them, kept as is.
func (h issueHooks) StepEnd(ctx context.Context, st *tracker.Step, end *tracker.End, f *endFound) (refused, err error) {
	r := h.r

	if st.Step == tracker.StepReview {
		p, perr := r.t.PullOf(ctx, st.Item)
		if perr != nil {
			return nil, perr
		}

		if p != nil {
			end.Output = pullOutput(&end.Output)
		}
	}

	end.Output.MissingTests = nil

	waived, err := r.designWaived(ctx, st)
	if err == nil {
		err = engine.Normalize(st, tracker.KindIssue, end, waived)
	}

	if err == nil && st.Step == tracker.StepDesign && !contract.Blocking(end.Output.Findings) &&
		len(end.Output.Shots) == 0 && f.Log.BrowserError != "" {
		err = fmt.Errorf("design found no blocker with no shots and no browser call succeeded: %s", f.Log.BrowserError)
	}

	if err == nil && st.Step == tracker.StepDesign {
		err = r.addLayout(ctx, st, end, f.Tree)
	}

	if err == nil {
		err = r.checkDoneLines(ctx, st, end)
	}

	if err == nil {
		err = r.checkStepAsks(ctx, st, end)
	}

	if err != nil {
		return nil, err
	}

	refused = engine.CheckQuestions(end)
	if serr := takeSettled(f, end); serr != nil {
		return refused, serr
	}

	if st.Step == tracker.StepCode && end.Result == tracker.ResDone && len(end.Output.Conflict) == 0 {
		r.checkPlannedTests(ctx, st, end)
	}

	r.addPairs(ctx, st, end, f.Tree)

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
		delete(r.parked, i.ID) // the stored reason is no longer the parked Hold

		return "", true
	}

	own, free := r.seatFree(i, issues)
	kind = r.advanceUnlessRead(ctx, i, free)
	r.seatMove(i, kind, own, issues)

	return kind, false
}

// AdvanceEnd stores the land marks and the steps' limit holders and keeps the live pages; used and holders are the issue
// pool's, waiting the slot waiters of list.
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
	r.keepLivePages(ctx, list)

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
