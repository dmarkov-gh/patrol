package issueflow

import (
	"context"
	"os"
	"path/filepath"
	"slices"

	"patrol/internal/tracker"
)

// takeOrAway takes the item with its checkout created outside mu; fail handles an error.
func (r *Runner) takeOrAway(ctx context.Context, i *tracker.Item, fail func(context.Context, error)) {
	if i.Kind != tracker.KindIssue {
		r.TakeOrAway(ctx, i, fail)

		return
	}

	if r.FlightsHeld() || r.Taken(i.ID) {
		return
	}

	laneKept := r.laneKept(i.ID)
	r.unseat(i.ID)
	r.TakeAway(ctx, i, func(ctx context.Context, i *tracker.Item) error {
		ctx, cancel := r.bounded(ctx)
		defer cancel()

		return r.moveOut(ctx, i, laneKept)
	}, fail)
}

// laneKept says the issue's worktree is there before a take: create replaces a missing one with one that lacks the edits.
func (r *Runner) laneKept(id int64) bool {
	_, err := os.Stat(filepath.Join(r.Worktree(id), ".git"))

	return err == nil
}

// takeIssue takes the next issue: a started slot waiter, a started groomed one, a waiting taker, then as the intake
// goes, a groomed non-taker only while the pool is open. Each is taken only into a free slot, which it holds at once.
func (r *Runner) takeIssue(ctx context.Context, list []tracker.Item, issues *pool, leaderHold bool) int64 {
	free := issues.takes()
	room := func(id int64) bool { return r.hasSlotFor(id, issues) }

	var took int64

	started := r.startedGroomed(list, room)

	switch {
	case len(issues.started) > 0:
		took = r.takeStarted(ctx, list, issues, free && !leaderHold)
	case started != nil:
		took = r.takeStartedGroomed(ctx, started, !leaderHold)
	case r.Paused(ctx, tracker.KindIssue):
		took = r.takePaused(ctx, list, free, leaderHold)
	case !leaderHold:
		took = r.takeIssueNext(ctx, list, free, func(id int64) bool {
			return room(id) && (issues.open() || slices.Contains(issues.takers, id))
		}, issues.waitingTakers())
	}

	r.seatTaken(issues, took)

	return took
}

// seatTaken seats a taken issue in the free slot it was taken into.
func (r *Runner) seatTaken(issues *pool, id int64) {
	if id != 0 && issues.take(id) {
		r.seated(id)
	}
}

// takeStarted resumes the first slot waiter the user started, past the intake and the steward's pick, while may.
func (r *Runner) takeStarted(ctx context.Context, list []tracker.Item, issues *pool, may bool) int64 {
	if !may {
		return 0
	}

	return r.resumeSlotWaiter(ctx, list, func(i *tracker.Item) bool { return slices.Contains(issues.started, i.ID) })
}

// startedGroomed is the first groomed issue in level order the user started, the intake may take and room admits, nil
// for none.
func (r *Runner) startedGroomed(list []tracker.Item, room func(id int64) bool) *tracker.Item {
	sorted := slices.SortedStableFunc(slices.Values(list), r.levelOrder(list))
	for k := range sorted {
		if i := &sorted[k]; i.Kind == tracker.KindIssue && i.Run == tracker.RunStart && r.intakeMay(i) && room(i.ID) &&
			!r.takeDelayed(i) {
			return i
		}
	}

	return nil
}

// takeStartedGroomed takes the started groomed issue past the intake while may.
func (r *Runner) takeStartedGroomed(ctx context.Context, i *tracker.Item, may bool) int64 {
	if !may || !r.takeOne(ctx, i) {
		return 0
	}

	return i.ID
}

// takePaused resumes a startable slot waiter while the issue intake is paused.
func (r *Runner) takePaused(ctx context.Context, list []tracker.Item, free, leaderHold bool) int64 {
	if !free || leaderHold {
		return 0
	}

	return r.resumeSlotWaiter(ctx, list, func(i *tracker.Item) bool { return r.startableWaiter(ctx, i) })
}
