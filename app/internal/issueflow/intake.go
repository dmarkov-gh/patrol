package issueflow

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"

	"patrol/internal/engine"
	"patrol/internal/flow"
	"patrol/internal/proc"
	"patrol/internal/tracker"
)

// intakeNext starts the new issues' groom in level order, each as intakeLaunch admits it, and hands their triage to the
// steward.
func (r *Runner) intakeNext(ctx context.Context, list []tracker.Item, p *pool) {
	list = slices.SortedStableFunc(slices.Values(list), r.levelOrder(list))

	for k := range list {
		i := &list[k]
		if i.State != tracker.StateNew {
			continue
		}

		d, derr := r.intakeMove(ctx, i)
		if derr != nil {
			r.errorf(ctx, "runner-intake", derr, "steward #%d intake: %v", i.ID, derr)

			continue
		}

		// Read after the steps: a triage closes the item before it ends its step.
		now, err := r.t.Get(ctx, i.ID)
		if err != nil {
			r.errorf(ctx, "runner-intake", err, "steward #%d intake: %v", i.ID, err)

			continue
		}

		if now.State == tracker.StateNew {
			r.intakeAct(ctx, &now, &d, p)
		}
	}
}

// intakeAct carries out the new issue's move; a triage is a message to the steward, which the intake switch does not hold.
func (r *Runner) intakeAct(ctx context.Context, i *tracker.Item, d *flow.Decision, p *pool) {
	switch {
	case d.Kind == flow.Leader:
		r.intakeHandOver(ctx, i, d.Reason)
	case d.Kind == flow.AskUser:
		r.askDeclined(ctx, i, d)
	case d.Kind == flow.Launch && d.Step == tracker.StepTriage:
		r.queueTriage(ctx, i)
	case d.Kind == flow.Launch:
		r.intakeLaunch(ctx, i, d, p)
	}
}

// intakeLaunch starts the step within its own limit and, for one that takes a slot, while the pool is open, no taker
// waits for it and the Mac holds none.
func (r *Runner) intakeLaunch(ctx context.Context, i *tracker.Item, d *flow.Decision, p *pool) {
	slot := r.lvl().TakesSlot(d.Step)
	if slot && (!p.open() || p.firstWaits()) || r.stepBarred(ctx, d.Step) {
		return
	}

	if r.intakeStart(ctx, i, d) && slot {
		p.take(i.ID)
	}
}

// intakeHandOver hands a new issue to the leader unless it awaits a dep or the user stopped it.
func (r *Runner) intakeHandOver(ctx context.Context, i *tracker.Item, reason string) {
	awaits, deps, err := r.t.AwaitsDep(ctx, i.ID)
	if err != nil {
		r.errorf(ctx, "runner-intake", err, "steward #%d intake: %v", i.ID, err)
	}

	if awaits {
		r.unstickAwaiting(ctx, i.ID)

		return
	}

	// Without a new text ProblemStands keeps the leader untold; a suffix would be lost to the text's length cut.
	if deps != "" {
		reason = "deps " + deps + ": " + reason
	}

	if r.userStopped(ctx, i) {
		return
	}

	r.handOver(ctx, i.ID, reason, fmt.Sprintf("; `scripts/patrol issue retry %d triage|groom` reruns it, "+
		"`issue close %d wontfix '…'` drops it", i.ID, i.ID))
}

// unstickAwaiting drops the hold of an issue awaiting a dep, but not one an unanswered comment keeps.
func (r *Runner) unstickAwaiting(ctx context.Context, id int64) {
	open, err := r.t.OpenUnanswered(ctx)
	if err != nil {
		r.errorf(ctx, "runner-intake", err, "steward #%d intake: %v", id, err)

		return
	}

	if !slices.Contains(open, id) {
		r.unstick(ctx, id)
	}
}

// intakeStart starts the new issue's triage or groom step; a held issue only records the step.
func (r *Runner) intakeStart(ctx context.Context, i *tracker.Item, d *flow.Decision) bool {
	if r.holds(ctx, i) {
		r.freeze(i.ID, d.Step)

		return false
	}

	r.unstick(ctx, i.ID)

	if err := r.start(ctx, i, d); err != nil {
		r.errorf(ctx, "runner-intake", err, "steward #%d %s: %v", i.ID, d.Step, err)
		r.problem(ctx, i.ID, d.Step+": "+err.Error())
	}

	return true
}

func (r *Runner) intakeMove(ctx context.Context, i *tracker.Item) (flow.Decision, error) {
	steps, err := r.t.Steps(ctx, i.ID, 0)
	if err != nil {
		return flow.Decision{}, err
	}

	retry, after, _, err := r.t.Retried(ctx, i.ID)
	if err != nil {
		return flow.Decision{}, err
	}

	return flow.Intake(steps, retry, after, r.sentBack()), nil
}

// askDeclined puts the steward's reason for declining a user's child issue to the user.
func (r *Runner) askDeclined(ctx context.Context, i *tracker.Item, d *flow.Decision) {
	ask := &tracker.Ask{Item: i.ID, Step: d.Ask.Step, Question: cmp.Or(d.Reason, "triage: wontfix"), Options: d.Ask.Options}

	if _, err := r.t.AskUser(ctx, ask); err != nil {
		r.errorf(ctx, "runner-intake", err, "steward #%d intake: %v", i.ID, err)
		r.problem(ctx, i.ID, "ask: "+err.Error())
	}
}

func intakeStep(s *tracker.Step) bool {
	return s.Attempt == 0 && (s.Step == tracker.StepTriage || s.Step == tracker.StepGroom)
}

// takeIssueNext takes the first issue of pickQueue; it returns the issue.
func (r *Runner) takeIssueNext(
	ctx context.Context, list []tracker.Item, free bool, room func(id int64) bool, first []int64,
) int64 {
	if q := r.pickQueue(ctx, list, free, room, first); len(q) > 0 && r.takeOne(ctx, &q[0]) {
		return q[0].ID
	}

	return 0
}

// pickQueue is what the intake takes from, in aheadFirst's order: slot waiters while free, and the groomed that room
// admits; first's takers go alone.
func (r *Runner) pickQueue(
	ctx context.Context, list []tracker.Item, free bool, room func(id int64) bool, first []int64,
) []tracker.Item {
	list, _ = r.aheadFirst(ctx, list)

	queue := slices.DeleteFunc(ofKind(list, tracker.KindIssue), func(i tracker.Item) bool {
		if slotWaiter(&i) {
			return !free || !r.startableWaiter(ctx, &i) || !r.breakageAdmits(&i)
		}

		return !r.intakeMay(&i) || !room(i.ID) || r.takeDelayed(&i)
	})

	takers := slices.DeleteFunc(slices.Clone(queue), func(i tracker.Item) bool { return !slices.Contains(first, i.ID) })
	if len(takers) > 0 {
		return takers
	}

	return queue
}

// MainRed says an issue is held while main fails its checks: only the issue that fixes main is taken then.
func (r *Runner) MainRed() bool { return r.mainRed() }

func (r *Runner) mainRed() bool {
	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	return len(r.mainHeld) > 0
}

// pruneMainHeld drops the holds, land paths, land ticket, claim and unseated marks of issues out of work and not being
// taken, seatedRun, landYield, solo marks and land delays of closed ones.
func (r *Runner) pruneMainHeld(list []tracker.Item) {
	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	working := func(id int64) bool {
		return slices.ContainsFunc(list, func(i tracker.Item) bool { return i.ID == id && i.State == tracker.StateWorking })
	}

	for _, marks := range []map[int64]bool{r.mainHeld, r.breakHeld} {
		maps.DeleteFunc(marks, func(id int64, _ bool) bool { return !working(id) })
	}

	maps.DeleteFunc(r.unseated, func(id int64, _ bool) bool { return !working(id) && !r.Taken(id) })

	closed := func(id int64) bool {
		return !slices.ContainsFunc(list, func(i tracker.Item) bool { return i.ID == id })
	}

	maps.DeleteFunc(r.seatedRun, func(id int64, _ bool) bool { return closed(id) })
	r.land.PruneLocked(working, closed)
}

// resumeSlotWaiter takes the first slot waiter that may resume, a breakage alone while one is open; 0 for none.
func (r *Runner) resumeSlotWaiter(ctx context.Context, list []tracker.Item, may func(*tracker.Item) bool) int64 {
	list, _ = r.aheadFirst(ctx, list)

	for k := range list {
		if i := &list[k]; slotWaiter(i) && may(i) && r.breakageAdmits(i) {
			if r.takeOne(ctx, i) {
				return i.ID
			}

			return 0
		}
	}

	return 0
}

// startableWaiter says a slot waiter the pick or the resume would start: one the user's run, a paused intake or the
// pause after a failed take holds does not count.
func (r *Runner) startableWaiter(ctx context.Context, i *tracker.Item) bool {
	return slotWaiter(i) && !r.holds(ctx, i) && !r.takeDelayed(i)
}

func slotWaiter(i *tracker.Item) bool { return engine.SlotWaiter(i) }

// startedWaiter says the slot waiter is the user's Start: it takes the next slot ahead of the queue.
func startedWaiter(i *tracker.Item) bool {
	return slotWaiter(i) && i.Run == tracker.RunStart
}

func slotWaiterIDs(list []tracker.Item) []int64 {
	var ids []int64

	for k := range list {
		if slotWaiter(&list[k]) {
			ids = append(ids, list[k].ID)
		}
	}

	return ids
}

// workingOf are the issues in work that hold a slot, as issuesInWork counts them, on the open steps: held, unseated,
// idleOut ones and one whose land checks hold no shared slot hold none.
func (r *Runner) workingOf(list []tracker.Item, open []tracker.Step) []int64 {
	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	var ids []int64

	for k := range list {
		i := &list[k]
		if i.Kind != tracker.KindIssue || i.State != tracker.StateWorking {
			continue
		}

		_, told := r.told[i.ID]
		idle := !slices.ContainsFunc(open, func(s tracker.Step) bool { return s.Item == i.ID })

		switch {
		case told, r.mainHeld[i.ID], r.unseated[i.ID], r.land.RunsChecksLocked(i.ID):
		case idle && r.idleOut(i):
		default:
			ids = append(ids, i.ID)
		}
	}

	return ids
}

// idleOut says the issue between steps gives up its slot: on the land path, stopped, breakage-held or on the user's
// before:* ask; under toldMu.
func (r *Runner) idleOut(i *tracker.Item) bool {
	return r.land.OnPathLocked(i.ID) || i.Run == tracker.RunStop || r.breakHeld[i.ID] || r.askWait[i.ID] != ""
}

// takeOne takes the item and says whether it went to work, for an issue whether its checkout is being created.
func (r *Runner) takeOne(ctx context.Context, i *tracker.Item) bool {
	if i.Kind != tracker.KindIssue {
		return r.TakeOne(ctx, i)
	}

	r.takeOrAway(ctx, i, r.takeFail(i))

	return r.Taken(i.ID)
}

// takeFail handles the failed take of i as it is now.
func (r *Runner) takeFail(i *tracker.Item) func(context.Context, error) {
	item := *i

	return func(ctx context.Context, err error) {
		r.takeFailedf(ctx, &item, err, "%s #%d take: %v", tracker.LeaderOf(item.Kind), item.ID, err)
	}
}

// takeFailedf is the engine's TakeFailedf that first delays an issue's next take.
func (r *Runner) takeFailedf(ctx context.Context, i *tracker.Item, err error, format string, args ...any) {
	if i.Kind == tracker.KindIssue && !errors.Is(err, proc.ErrStopped) {
		r.delayTake(i.ID)
	}

	r.TakeFailedf(ctx, i, err, format, args...)
}

// groomStep is the issue's newest groom that groomed it, nil for none.
func (r *Runner) groomStep(ctx context.Context, id int64) (*tracker.Step, error) {
	all, err := r.t.AllSteps(ctx, id)
	if err != nil {
		return nil, err
	}

	return engine.GroomOf(all), nil
}
