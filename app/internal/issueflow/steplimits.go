package issueflow

import (
	"cmp"
	"context"
	"slices"
	"strconv"
	"strings"

	"patrol/internal/engine"
	"patrol/internal/flow"
	"patrol/internal/tracker"
)

// stepBarred says step cannot start now, whatever the slots: its own limit is reached or the Mac holds it.
func (r *Runner) stepBarred(ctx context.Context, step string) bool {
	return r.stepFull(ctx, step) || r.MacHolds(ctx, step) != ""
}

// LimitHold takes one of a step's own limit: an open issue step, or with Item 0 main's warm run.
type LimitHold struct {
	Item int64
	Step string
}

// HolderList names what holds a limit, Item 0 being main's warm run; "none" for nothing.
func HolderList(holds []LimitHold) string {
	names := make([]string, len(holds))

	for k, h := range holds {
		names[k] = "main's warm run"
		if h.Item != 0 {
			names[k] = "#" + strconv.FormatInt(h.Item, 10)
		}
	}

	return cmp.Or(strings.Join(names, ", "), "none")
}

// limitHolders are the open issue steps of the steps with their own limit, quick checks aside, in step order, a land
// batch's once, then the land ticket holder whose lane moves onto main before its checks or is read after that move.
func (r *Runner) limitHolders(ctx context.Context) []LimitHold {
	var out []LimitHold

	for _, s := range r.openIssueSteps(ctx) {
		if !s.Quick && r.lvl().StepLimit(s.Step) > 0 && (s.Step != tracker.StepChecks || !r.land.Rider(s.Item)) {
			out = append(out, LimitHold{Item: s.Item, Step: s.Step})
		}
	}

	r.toldMu.Lock()
	marked := r.land.MarkedLocked(r.readPendingLocked)
	r.toldMu.Unlock()

	for _, id := range marked {
		if h := (LimitHold{Item: id, Step: tracker.StepChecks}); id != 0 && r.lvl().StepLimit(h.Step) > 0 && !slices.Contains(out, h) {
			out = append(out, h)
		}
	}

	return out
}

// openIssueSteps are the open steps of issues, oldest first; the advance in progress reads them once until a move of
// it may start a step.
func (r *Runner) openIssueSteps(ctx context.Context) []tracker.OpenStep {
	cached := r.tickPool != nil
	if cached && r.tickHolds != nil {
		return r.tickHolds
	}

	open, err := r.OpenStepsOf(ctx, tracker.KindIssue)
	if err != nil {
		r.errorf(ctx, "runner-tick", err, "runner: %v", err)

		return nil
	}

	if open == nil {
		open = []tracker.OpenStep{}
	}

	if cached {
		r.tickHolds = open
	}

	return open
}

// quickHolders are the open quick checks rounds, which have one place of their own.
func (r *Runner) quickHolders(ctx context.Context) []LimitHold {
	var out []LimitHold

	for _, s := range r.openIssueSteps(ctx) {
		if s.Quick {
			out = append(out, LimitHold{Item: s.Item, Step: s.Step})
		}
	}

	return out
}

// stillIdle says the move kind of an advance starts no step, so the advance's open steps stay as read.
func stillIdle(kind string) bool {
	return kind == "" || kind == engine.WaitSlot || kind == waitRead || kind == flow.Hold
}

// limitAhead says the issues ahead of id in r.order leave it no checks place: one, its last lane read not failed, waits
// for the checks limit, or holdersFor fill it; false for other steps; under mu.
func (r *Runner) limitAhead(ctx context.Context, id int64, step string) bool {
	if step != tracker.StepChecks {
		return false
	}

	if limit := r.lvl().StepLimit(step); limit > 0 && len(r.holdersFor(ctx, id, step)) >= limit {
		return true
	}

	return slices.ContainsFunc(r.order[:r.placeOf(id)], func(n int64) bool {
		return r.LimitWait[n] && r.Waiting[n] == tracker.StepChecks && !r.quickWait(n) && !r.readFailed(n)
	})
}

// holdersFor are what takes step's limit as id meets it: stepHolders and, for checks, one place for each issue ahead
// of id preparing its own; under mu.
func (r *Runner) holdersFor(ctx context.Context, id int64, step string) []LimitHold {
	out := slices.DeleteFunc(r.stepHolders(ctx), func(h LimitHold) bool { return h.Step != step })
	if step != tracker.StepChecks {
		return out
	}

	for _, n := range r.order[:r.placeOf(id)] {
		h := LimitHold{Item: n, Step: step}
		if r.checksPrep[n] && (r.inflight[n] || r.readPending(n)) && !slices.Contains(out, h) {
			out = append(out, h)
		}
	}

	return out
}

// waitsForChecksLimitOnly says the issue's move waits for the checks limit, not the Mac; under mu.
func (r *Runner) waitsForChecksLimitOnly(id int64) bool {
	_, mac := r.MacWait[id]

	return r.LimitWait[id] && r.Waiting[id] == tracker.StepChecks && !mac
}

func checksHolds(holds []LimitHold) []LimitHold {
	return slices.DeleteFunc(slices.Clone(holds), func(h LimitHold) bool { return h.Step != tracker.StepChecks })
}

// stepHolders are limitHolders and main's warm run while it takes one of the checks limit: it runs, or is due with one
// free.
func (r *Runner) stepHolders(ctx context.Context) []LimitHold {
	out := r.limitHolders(ctx)

	limit := r.lvl().StepLimit(tracker.StepChecks)
	if limit > 0 && r.checks.TakesCheck() && (r.checks.Warming() || len(checksHolds(out)) < limit) {
		out = append(out, LimitHold{Step: tracker.StepChecks})
	}

	return out
}

// worktreeStep is an issue step that builds or serves the lane, so it waits for the lane's node modules.
func worktreeStep(step string) bool {
	switch step {
	case tracker.StepCode, tracker.StepChecks, tracker.StepReview, tracker.StepDesign, tracker.StepMockup:
		return true
	}

	return false
}

// stepFull says step has its own limit and that is all taken.
func (r *Runner) stepFull(ctx context.Context, step string) bool {
	limit := r.lvl().StepLimit(step)

	return limit > 0 && len(slices.DeleteFunc(r.stepHolders(ctx), func(h LimitHold) bool { return h.Step != step })) >= limit
}

// waitForSlot parks the step d names until a slot is free; an issue that had one, waiting for its step's limit, keeps it
// unless seatIssueMove releases a land-path holder's waiting for checks alone.
func (r *Runner) waitForSlot(ctx context.Context, in *flow.Input, d *flow.Decision, free bool) string {
	if !r.failedHold(ctx, in) {
		r.unflag(ctx, in.Item.ID)
	}

	if !free && in.Item.State == tracker.StateWorking {
		r.unseat(in.Item.ID)
	}

	return r.WaitForSlot(in.Item.ID, d.Step)
}
