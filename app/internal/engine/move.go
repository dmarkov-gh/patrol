package engine

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"patrol/internal/flow"
	"patrol/internal/proc"
	"patrol/internal/supervise"
	"patrol/internal/tracker"
)

// ReasonOutsideTick is the decision of an item whose worktree patrol works on outside the tick.
const ReasonOutsideTick = "patrol works on its worktree outside the tick"

// UserActionHint hands the leader the user's action of a blocked code step, the newest ended one; "" without one.
func UserActionHint(in *flow.Input) string {
	for k := len(in.Steps) - 1; k >= 0; k-- {
		s := &in.Steps[k]
		if s.Ended == 0 {
			continue
		}

		a := s.Output.UserAction
		if s.Step != tracker.StepCode || s.Result != tracker.ResBlocked || a == nil {
			return ""
		}

		hint := "; the user has to act: " + a.Text
		if a.Command != "" {
			hint += "\ncommand: " + a.Command
		}

		if a.Dir != "" {
			hint += "\ndir: " + a.Dir
		}

		return hint + fmt.Sprintf("\nFile it as one `asks` entry naming #%d, and `retry` `code` only after the user's answer",
			in.Item.ID)
	}

	return ""
}

// SettleMove closes the item done, or wontfix with the reason.
func (r *Engine) SettleMove(ctx context.Context, i *tracker.Item, d *flow.Decision) error {
	if d.Kind == flow.Done {
		return r.CloseItem(ctx, i, tracker.StateDone, "")
	}

	return r.CloseItem(ctx, i, tracker.StateWontfix, d.Reason)
}

// Advance takes the part's or review's next move and returns its kind; with no free slot a step waits.
func (r *Engine) Advance(ctx context.Context, i *tracker.Item, free bool) (string, error) {
	from := time.Now()
	held, err := r.workHeld(ctx, i)

	r.TickStage("hold", from)

	if err != nil || held {
		if held {
			why := "held until its shape or rollout check lets it go on"
			if p := r.FlaggedProblem(i.ID); p != "" {
				why = "problem: " + p
			}

			r.StoreSkipped(ctx, i, why)
		}

		return "", err
	}

	if i.Kind == tracker.KindPart {
		from = time.Now()

		r.Parts().Describe(ctx, i)
		r.TickStage("describe", from)
	}

	return r.advanceOnce(ctx, i, free)
}

// workHeld is the flow's hold of an item in work; a new or waiting one is never held.
func (r *Engine) workHeld(ctx context.Context, i *tracker.Item) (bool, error) {
	if i.State != tracker.StateWorking && i.State != tracker.StateAsking {
		return false, nil
	}

	return r.Handler(i.Kind).Held(ctx, i)
}

// advanceOnce is Advance without the hold.
func (r *Engine) advanceOnce(ctx context.Context, i *tracker.Item, free bool) (string, error) {
	from := time.Now()
	in, f, err := r.decide(ctx, i, free)

	r.TickStage("input", from)

	if err != nil {
		return "", err
	}

	from = time.Now()
	aerr := r.applyDecision(ctx, in, &f)

	r.TickStage("apply", from)

	if aerr != nil {
		return "", aerr
	}

	from = time.Now()
	kind, err := r.moveItem(ctx, in, &f, free)

	r.TickStage("move", from)

	if err == nil {
		r.StoreDecision(ctx, i, &f)
	}

	return kind, err
}

// decide is the item's input and final decision, free saying a slot is free for its step.
func (r *Engine) decide(ctx context.Context, i *tracker.Item, free bool) (*flow.Input, flow.Final, error) {
	in, err := r.ItemInput(ctx, i)
	if err != nil {
		return nil, flow.Final{}, err
	}

	d := flow.Next(in)

	return in, r.Final(ctx, in, &d, free), nil
}

// Final is the decision for the move d of in: the slot is read only for a launch no hold stops.
func (r *Engine) Final(ctx context.Context, in *flow.Input, d *flow.Decision, free bool) flow.Final {
	in.Gates = r.gates(ctx, in, d)

	f := flow.DecideMove(in, d)
	if f.Move.Kind != flow.Launch {
		return f
	}

	in.Gates.Slot = r.SlotGate(ctx, in, f.Move.Step, free)

	return flow.DecideMove(in, d)
}

// gates reads the facts the holds of the move d meet.
func (r *Engine) gates(ctx context.Context, in *flow.Input, d *flow.Decision) flow.Gates {
	i := &in.Item
	work := flow.StartsWork(d)

	var g flow.Gates

	if work && i.Kind == tracker.KindReview {
		g.ChatOpen = r.Reviews().ChatOpen(ctx, i.ID)
	}

	r.StopGates(ctx, i, d, work, &g)
	g.Feature, g.Problem = r.HoldForFeature(i, d), r.FlaggedProblem(i.ID)

	return g
}

// SlotGate reads what lets the item's step start now.
func (r *Engine) SlotGate(ctx context.Context, in *flow.Input, step string, free bool) flow.SlotGate {
	s := flow.SlotGate{Free: free, Mac: r.MacHolds(ctx, step), UpdateHolds: r.HeldStep(step)}
	s.Busy, s.Limit, s.Holders = r.SlotsNow(in.Item.Kind)

	return s
}

// applyDecision carries out what the decision f does beside its move; an error leaves the move undone.
// A failed rerun of the step the user stopped leaves Next's move to go on.
func (r *Engine) applyDecision(ctx context.Context, in *flow.Input, f *flow.Final) error {
	if !r.StopEffects(ctx, &in.Item, &f.Effects) {
		in.Gates.Stopped = ""
		*f = flow.DecideMove(in, &f.Next)
	}

	id := in.Item.ID

	r.DropFailure(ctx, id)

	if err := r.WaitOn(ctx, in, f); err != nil {
		return err
	}

	if f.Effects.Release {
		r.Unflag(ctx, id)
	}

	r.KeepMove(id, &f.Move)

	return nil
}

// moveItem carries out the move of the decision f of the item in.
func (r *Engine) moveItem(ctx context.Context, in *flow.Input, f *flow.Final, free bool) (string, error) {
	i, d := &in.Item, &f.Move

	switch d.Kind {
	case flow.Launch:
		return r.LaunchMove(ctx, in, f, free)
	case flow.AskUser:
		return d.Kind, r.Ask(ctx, in, d, func() string { return "" })
	case flow.Drop, flow.Done:
		defer r.TickStage("settle "+d.Kind, time.Now())

		return d.Kind, r.SettleMove(ctx, i, d)
	case flow.Ship, flow.Post, flow.Make, flow.Await, flow.Approve, flow.WaitAuthor:
		defer r.TickStage("mr "+d.Kind, time.Now())

		return d.Kind, r.MRMove(ctx, in, d, r.MakeAfterReview, r.StepTimeout)
	case flow.Leader:
		r.LeaderMove(ctx, in, d)
	}

	return d.Kind, nil
}

// LaunchMove starts the step of f's move as StepWaits admits it, the branch synced or the reviewed snapshot moved
// outside the tick first. A wait found here sets f's reason.
func (r *Engine) LaunchMove(ctx context.Context, in *flow.Input, f *flow.Final, _ bool) (string, error) {
	i, d := &in.Item, &f.Move

	if r.StepWaits(in, f) {
		r.Unflag(ctx, i.ID)

		return r.WaitForSlot(i.ID, d.Step), nil
	}

	from := time.Now()
	away := i.Kind == tracker.KindPart && r.partSyncDue(ctx, i, d.Step) || r.SnapshotDue(ctx, i, d, r.partBase, r.prepAway)

	r.TickStage("sync", from)

	if away {
		f.Reason = ReasonOutsideTick

		return flow.Launch, nil
	}

	from = time.Now()
	away = i.Kind == tracker.KindReview && !r.Reviews().Ready(ctx, i, d.Step) && r.warmAway(ctx, i, d.Step)

	r.TickStage("ready", from)

	if away {
		f.Reason = ReasonOutsideTick

		return flow.Launch, nil
	}

	if i.Kind == tracker.KindPart && d.Step == tracker.StepDraft {
		wait, err := r.parts.DraftWaits(ctx, i)
		if err != nil {
			return flow.Hold, err
		}

		if wait {
			f.Reason = ReasonOutsideTick

			return flow.Launch, nil
		}
	}

	from = time.Now()
	held, err := r.ClaimFor(ctx, i, d.Step)

	r.TickStage("claim", from)

	if err != nil || held {
		f.Reason = "the " + d.Step + " step waits for what it needs: the worktree's node modules or the devkube lease"

		return flow.Hold, err
	}

	r.Unstick(ctx, i.ID)

	from = time.Now()

	if i.Kind == tracker.KindPart && d.Step == tracker.StepChecks {
		err = r.CheckPart(ctx, in)
	} else {
		err = r.start(ctx, i, d)
	}

	r.TickStage("start", from)

	return d.Kind, err
}

// warmAway makes the MR checkout of the review's step outside the tick, then moves the item once more while it is in
// work; a failed checkout is the item's failed move, retried with the next tick. False when an update holds the flights
// and nothing ran.
func (r *Engine) warmAway(ctx context.Context, i *tracker.Item, step string) bool {
	item := *i

	var werr error

	return r.prepFlight(ctx, item.ID, r.Bounded, func(wctx context.Context) bool {
		werr = r.Reviews().Warm(wctx, &item, step)

		return werr == nil
	}, func(ctx context.Context, _ bool) {
		cur, err := r.t.Get(ctx, item.ID)

		switch {
		case err != nil || !InWork(&cur):
		case errors.Is(werr, proc.ErrStopped):
		case werr != nil:
			r.AdvanceFailed(ctx, &cur, werr)
		default:
			r.AdvanceOne(ctx, &cur, true)
		}
	}, false)
}

// partBase is the base commit of a part's worktree wt.
func (r *Engine) partBase(ctx context.Context, wt string) (string, error) {
	return r.Parts().Base(ctx, wt)
}

// start starts the step d names on the part or review, with the delta of its earlier review round.
func (r *Engine) start(ctx context.Context, i *tracker.Item, d *flow.Decision) error {
	delta, isolated := r.DeltaPrompt(ctx, d, i, r.partBase)

	if i.Kind == tracker.KindPart && d.Step == tracker.StepReview {
		r.MarkResumable(i.ID, isolated, d.Delta)
	}

	return r.StartStep(ctx, i, d, delta, &Start{Launch: r.launchItem})
}

// MarkResumable records for the item's starting review round whether it may resume the previous one.
func (r *Engine) MarkResumable(item int64, isolated bool, d *flow.Delta) {
	why := ""

	switch {
	case !isolated || d == nil:
		why = freshNotIsolated
	case d.Last:
		why = freshLastRound
	}

	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	r.Resumable[item] = why
}

// AdvanceOne moves the part or review within its budget, records a failure on its feed and returns the kind of the move.
func (r *Engine) AdvanceOne(ctx context.Context, i *tracker.Item, free bool) string {
	r.tickStaged()

	defer r.TickMove("advance", i.Kind, i.ID, time.Now())

	ictx, cancel := r.Bounded(ctx)
	defer cancel()

	kind, err := r.Advance(ictx, i, free)
	if err != nil {
		r.AdvanceFailed(ctx, i, err)
	}

	return kind
}

// AdvanceFailed records the item's failed move on its feed and as its problem.
func (r *Engine) AdvanceFailed(ctx context.Context, i *tracker.Item, err error) {
	if r.movedUnderTick(ctx, i, err) {
		return
	}

	r.ErrorfFor(ctx, "runner-advance", i.ID, i.Task, err, "%s #%d: %v", tracker.LeaderOf(i.Kind), i.ID, err)
	r.Problem(context.WithoutCancel(ctx), i.ID, err.Error())
	r.StoreSkipped(ctx, i, "problem: "+err.Error())
}

// movedUnderTick says a state refusal came from an item that left its snapshot state during the tick; the next tick moves it.
func (r *Engine) movedUnderTick(ctx context.Context, i *tracker.Item, err error) bool {
	if !errors.Is(err, tracker.ErrState) {
		return false
	}

	now, gerr := r.t.Get(ctx, i.ID)

	return gerr == nil && (now.State != i.State || now.Waiting != i.Waiting)
}

// prepAway runs work outside the tick, which skips the item meanwhile; work true moves it once more while it is in work.
func (r *Engine) prepAway(ctx context.Context, id int64, work func(context.Context) bool) {
	r.PrepAwayWithin(ctx, id, r.Bounded, work, func(ctx context.Context, again bool) {
		if i, err := r.t.Get(ctx, id); again && err == nil && InWork(&i) {
			r.AdvanceOne(ctx, &i, true)
		}
	})
}

// PrepAwayWithin runs work outside the tick under bound's context, then done under mu; false when an update holds the
// flights and nothing ran.
func (r *Engine) PrepAwayWithin(ctx context.Context, id int64,
	bound func(context.Context) (context.Context, context.CancelFunc), work func(context.Context) bool,
	done func(ctx context.Context, again bool),
) bool {
	return r.prepFlight(ctx, id, bound, work, done, true)
}

// prepFlight is PrepAwayWithin; wakeFailed false wakes no tick after a work that answered false, so a failing work
// retries with the next tick and not at once.
func (r *Engine) prepFlight(ctx context.Context, id int64,
	bound func(context.Context) (context.Context, context.CancelFunc), work func(context.Context) bool,
	done func(ctx context.Context, again bool), wakeFailed bool,
) bool {
	if r.FlightsHeld() {
		return false
	}

	r.inflight[id] = true
	free := context.WithoutCancel(ctx)

	r.flights.Go(fmt.Sprintf("prep #%d", id), supervise.Drain, func() {
		wctx, cancel := bound(free)
		again := work(wctx)

		cancel()

		func() {
			r.mu.Lock()
			defer r.mu.Unlock()

			delete(r.inflight, id)
			done(free, again)
		}()

		if again || wakeFailed {
			r.Wake()
		}
	})

	return true
}

// LeaderMove hands the item of in to its leader for the move d, with the retry command or the user's action as a hint.
func (r *Engine) LeaderMove(ctx context.Context, in *flow.Input, d *flow.Decision) {
	i := &in.Item

	hint := fmt.Sprintf("; once the cause is fixed, `scripts/patrol %s retry %d [STEP]` reruns it in its worktree", i.Kind, i.ID)
	if strings.Contains(d.Reason, "coder blocked") {
		hint = cmp.Or(UserActionHint(in), hint)
	}

	r.HandOver(ctx, i.ID, d.Reason, hint, len(in.Unanswered) > 0)
}
