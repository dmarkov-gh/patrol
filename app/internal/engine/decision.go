package engine

import (
	"cmp"
	"context"
	"slices"
	"time"

	"patrol/internal/flow"
	"patrol/internal/tracker"
)

// UserComment is the reason the leader is told of a comment the item holds, as the flow words it.
const UserComment = "user comment"

// Now is the engine's clock.
func (r *Engine) Now() time.Time { return r.Clock() }

// RunOf is the run that governs the item: a part follows its task's.
func (r *Engine) RunOf(ctx context.Context, i *tracker.Item) tracker.Run {
	if i.Kind == tracker.KindPart {
		return r.gate.TaskRun(ctx, i.Task)
	}

	return i.Run
}

// Holds says the item starts no new step: its run is stop, or auto while its leader's intake is off.
func (r *Engine) Holds(ctx context.Context, i *tracker.Item) bool {
	if run := r.RunOf(ctx, i); run != tracker.RunAuto {
		return run == tracker.RunStop
	}

	return r.IntakeOff(ctx, i.Kind)
}

// IntakeOff says the kind's leader takes no work.
func (r *Engine) IntakeOff(ctx context.Context, kind tracker.Kind) bool {
	return r.gate.Frozen(ctx, kind)
}

// IsLive says the kind's feature is live; nothing of it starts otherwise.
func (r *Engine) IsLive(kind tracker.Kind) bool { return r.gate.Live(kind) }

// IsReady says the kind is live and ready: its items are taken and advanced.
func (r *Engine) IsReady(kind tracker.Kind) bool { return r.IsLive(kind) && r.gate.Ready(kind) }

// FlaggedProblem is the item's flagged problem, "" for none or for the leader told of a user comment.
func (r *Engine) FlaggedProblem(id int64) string {
	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	if p := r.flagged[id]; p != "needs you: "+UserComment {
		return p
	}

	return ""
}

// StoreDecision keeps the decision for the item as the tick read it; a failed write is only logged.
func (r *Engine) StoreDecision(ctx context.Context, i *tracker.Item, f *flow.Final) {
	if idleItem(i) {
		return
	}

	r.StoreReason(ctx, i.ID, f.Step, f.Reason)
}

// StoreSkipped keeps why the tick does not advance the open item.
func (r *Engine) StoreSkipped(ctx context.Context, i *tracker.Item, reason string) {
	if idleItem(i) {
		return
	}

	step := ""
	if d, ok, err := r.t.Decision(ctx, i.ID); err == nil && ok {
		step = d.Step
	}

	r.StoreReason(ctx, i.ID, step, reason)
}

// StoreReason keeps reason as the item's decision at step; a failed write is only logged.
func (r *Engine) StoreReason(ctx context.Context, id int64, step, reason string) {
	if err := r.t.SetDecision(context.WithoutCancel(ctx), id, step, reason, r.Now().Unix()); err != nil {
		r.Errorf(ctx, "runner-decision", err, "runner: #%d: %v", id, err)
	}
}

// idleItem says the item is a part or review out of work, which the tick advances only for a user comment.
func idleItem(i *tracker.Item) bool {
	return i.Kind != tracker.KindIssue && (i.State == tracker.StateNew || i.State == tracker.StateWaiting)
}

// Freeze records the step the item waits to start this tick. Under mu.
func (r *Engine) Freeze(id int64, step string) {
	if r.FrozenNow == nil {
		r.FrozenNow = map[int64]string{}
	}

	r.FrozenNow[id] = step
}

// StopEffects freezes the held step or reruns the step the user stopped; false when that rerun failed.
func (r *Engine) StopEffects(ctx context.Context, i *tracker.Item, e *flow.Effects) bool {
	if e.Freeze != "" {
		r.Freeze(i.ID, e.Freeze)
	}

	if e.Rerun == "" {
		return true
	}

	if err := r.t.Retry(ctx, i.ID, tracker.AuthorUser, e.Rerun, "", 0); err != nil {
		r.ErrorfFor(ctx, "runner-advance", i.ID, i.Task, err, "%s #%d: %v", tracker.LeaderOf(i.Kind), i.ID, err)

		return false
	}

	r.Wake()

	return true
}

// WaitOn sets the item waiting for the feature or the user's action the decision names.
func (r *Engine) WaitOn(ctx context.Context, in *flow.Input, f *flow.Final) error {
	w := f.Effects.Wait
	if w == nil {
		return nil
	}

	if w.Reason == tracker.WaitUserAction {
		return r.t.SetState(ctx, in.Item.ID, tracker.RolePatrol, tracker.StateWaiting,
			tracker.Waiting{Reason: tracker.WaitUserAction, Ref: w.Ref})
	}

	return r.t.SetState(ctx, in.Item.ID, tracker.RolePatrol, tracker.StateWaiting, *w)
}

// MarkSlotWait marks the item's launch as waiting for the Mac or its step's own limit, as f says. Under mu.
func (r *Engine) MarkSlotWait(id int64, f *flow.Final, mac string) {
	if mac != "" {
		if r.MacWait == nil {
			r.MacWait = map[int64]string{}
		}

		r.MacWait[id] = mac
	}

	if f.Effects.LimitMark {
		if r.LimitWait == nil {
			r.LimitWait = map[int64]bool{}
		}

		r.LimitWait[id] = true
	}
}

// WaitSlot is the advance kind of a step that waits for a free slot.
const WaitSlot = "slot"

// StepWaits carries out the slot outcome of f: a waiting step is marked with what it waits for, a slotless one as such.
// Under mu.
func (r *Engine) StepWaits(in *flow.Input, f *flow.Final) bool {
	if f.Effects.Slot != "" {
		r.MarkSlotWait(in.Item.ID, f, in.Gates.Slot.Mac)

		return true
	}

	if f.Effects.Slotless && r.Slotless != nil {
		r.Slotless[in.Item.ID] = true
	}

	return false
}

// WaitForSlot parks the item's step until a slot is free. Under mu.
func (r *Engine) WaitForSlot(id int64, step string) string {
	if r.Waiting == nil {
		r.Waiting = map[int64]string{}
	}

	r.Waiting[id] = step

	return WaitSlot
}

// SlotsNow are the busy slots of the kind, its limit and, for issues, their holders, as the advance in progress has
// them; an issue advance in progress keeps its pool to itself.
func (r *Engine) SlotsNow(kind tracker.Kind) (busy, limit int, holders []int64) {
	limit = r.Limit(kind)

	if kind != tracker.KindIssue && r.TickSeats != nil {
		return r.TickSeats[kind], limit, nil
	}

	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	if kind != tracker.KindIssue {
		return r.Busy[kind], limit, nil
	}

	return r.Busy[kind], limit, slices.Sorted(slices.Values(r.Holders))
}

// OpenStepsOf are the open steps of the kind's items, oldest first.
func (r *Engine) OpenStepsOf(ctx context.Context, kind tracker.Kind) ([]tracker.OpenStep, error) {
	open, err := r.t.OpenStepKinds(ctx)
	if err != nil {
		return nil, err
	}

	return slices.DeleteFunc(open, func(s tracker.OpenStep) bool { return s.Kind != kind }), nil
}

// stepLimit fills the limit of a part's or review's step from the kind's open ones; unread ones count as full.
func (r *Engine) stepLimit(ctx context.Context, kind tracker.Kind, step string, s *flow.SlotGate) {
	limit := r.Running().StepLimits[kind][step]
	if limit <= 0 {
		return
	}

	open, err := r.OpenStepsOf(ctx, kind)
	if err != nil {
		r.Errorf(ctx, "runner-tick", err, "runner: %v", err)
	}

	var holders []int64

	for _, o := range open {
		if o.Step == step {
			holders = append(holders, o.Item)
		}
	}

	s.LimitFull = err != nil || len(holders) >= limit
	s.LimitBusy, s.StepLimit, s.LimitHolders = len(holders), limit, flow.IDList(holders)
}

// StoreUnticked keeps why the tick advances none of the open items in work of a kind that is not ready, or, with
// reason set, of any kind. A part or review not ready is logged when its reason changes.
func (r *Engine) StoreUnticked(ctx context.Context, all []tracker.Item, reason string) {
	for k := range all {
		i := &all[k]
		if !InWork(i) || reason == "" && r.IsReady(i.Kind) {
			continue
		}

		why := cmp.Or(reason, r.notReadyReason(i.Kind))
		if reason == "" && i.Kind != tracker.KindIssue {
			r.sayHeld(ctx, i, why)
		}

		r.StoreSkipped(ctx, i, why)
	}
}

// sayHeld logs why the item is held, unless its stored decision says so already.
func (r *Engine) sayHeld(ctx context.Context, i *tracker.Item, why string) {
	if d, ok, err := r.t.Decision(ctx, i.ID); err == nil && ok && d.Reason == why {
		return
	}

	r.board.SayItemf(i.ID, "%s: #%d %s", tracker.LeaderOf(i.Kind), i.ID, why)
}

func (r *Engine) notReadyReason(kind tracker.Kind) string {
	return string(kind) + flow.NotReady + cmp.Or(r.board.NotReady(kind), "no reason given")
}

// StopGates reads the step the user stopped and what holds the item from work.
func (r *Engine) StopGates(ctx context.Context, i *tracker.Item, d *flow.Decision, work bool, g *flow.Gates) {
	if d.Kind == flow.Leader {
		if step, err := r.StoppedStep(ctx, i.ID); err == nil {
			g.Stopped = step
		}
	}

	if (!work && g.Stopped == "") || !r.Holds(ctx, i) {
		return
	}

	g.Held = flow.HeldIntake
	if r.RunOf(ctx, i) == tracker.RunStop {
		g.Held = flow.HeldStop
	}

	if d.Kind == flow.Launch {
		ok, err := r.t.RetryPending(ctx, i.ID, d.Step)
		g.Retried = err == nil && ok
	}
}

// StoppedStep is the newest step of the item's attempt when the user stopped it, else "".
func (r *Engine) StoppedStep(ctx context.Context, id int64) (string, error) {
	steps, err := r.t.Steps(ctx, id, 0)
	if err != nil || len(steps) == 0 {
		return "", err
	}

	last := steps[len(steps)-1]
	if last.Result != tracker.ResStopped || last.Output.Report != ReportStopped {
		return "", nil
	}

	return last.Step, nil
}

// MacHolds is the check that holds step, "" for none: the step takes a slot, the Mac is overloaded and a gated step
// runs. With none running one may start, so load from other processes never stops all work.
func (r *Engine) MacHolds(ctx context.Context, step string) string {
	if !r.Levels().TakesSlot(step) {
		return ""
	}

	if check := r.gate.Overload(); check != "" && r.gatedRuns(ctx) {
		return check
	}

	return ""
}

// gatedRuns says an agent or checks step that takes a slot runs; unread open steps count as one.
func (r *Engine) gatedRuns(ctx context.Context) bool {
	t, ss := r.t, r.sessions

	open, err := t.OpenSteps(ctx)
	if err != nil {
		r.Errorf(ctx, "runner-tick", err, "runner: %v", err)

		return true
	}

	return slices.ContainsFunc(open, func(s tracker.Step) bool {
		if s.Role == tracker.RolePatrol && s.Step != tracker.StepChecks || !r.Levels().TakesSlot(s.Step) {
			return false
		}

		_, limited := r.LimitHeldKind(ctx, &s, t, ss)

		return !limited
	})
}

// InWork says the item is in work or an issue waiting for a slot.
func InWork(i *tracker.Item) bool {
	return i.State == tracker.StateWorking || i.State == tracker.StateAsking || SlotWaiter(i)
}

// SlotWaiter says the issue was answered out of asking and waits for a free slot.
func SlotWaiter(i *tracker.Item) bool {
	return i.Kind == tracker.KindIssue && i.State == tracker.StateWaiting && i.Waiting.Reason == tracker.WaitSlot
}
