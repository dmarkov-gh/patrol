package issueflow

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"time"

	"patrol/internal/tracker"
)

// idleAfter is the default of issues.idle_after: how long an issue stands with no step before the journal says why.
const idleAfter = 5 * time.Minute

// quickLate is how long a quick checks round may wait before the journal says why.
const quickLate = time.Minute

// logIdle says why each issue in work, waiting for a slot or groomed under an open approval has stood with no step for
// idleAfter, a waiting quick round for quickLate at most, once per last step and reason.
func (r *Runner) logIdle(ctx context.Context, all []tracker.Item) {
	open, err := r.t.OpenSteps(ctx)
	if err != nil {
		r.errorf(ctx, "runner-tick", err, "runner: %v", err)

		return
	}

	idle := map[int64]bool{}

	for k := range all {
		i := &all[k]
		if !stepless(i, open) {
			continue
		}

		since, last, serr := r.lastStepEnd(ctx, i)
		if serr != nil {
			r.errorf(ctx, "runner-tick", serr, "runner: %v", serr)

			continue
		}

		after := r.tun.IdleAfter
		if r.quickWait(i.ID) {
			after = min(after, quickLate)
		}

		stood := r.now().Sub(time.Unix(since, 0))
		if stood <= after {
			continue
		}

		idle[i.ID] = true
		why := r.idleReason(ctx, i)

		if mark := last + "\n" + why; r.idleSaid[i.ID] != mark {
			r.idleSaid[i.ID] = mark
			r.board.SayItemf(i.ID, "steward: #%d idle %d min after %s: %s", i.ID, int(stood.Minutes()), last, why)
		}
	}

	maps.DeleteFunc(r.idleSaid, func(id int64, _ string) bool { return !idle[id] })
}

// sayQuickWait says what a quick round starting over quickLate after the last step waited for.
func (r *Runner) sayQuickWait(ctx context.Context, i *tracker.Item) {
	since, last, err := r.lastStepEnd(ctx, i)
	if err != nil {
		r.errorf(ctx, "runner-tick", err, "runner: %v", err)

		return
	}

	if waited := r.now().Sub(time.Unix(since, 0)); waited > quickLate {
		r.board.SayItemf(i.ID, "steward: #%d quick checks start %d s after %s, last wait: %s",
			i.ID, int(waited.Seconds()), last, r.idleReason(ctx, i))
	}
}

// stepless says i is an issue in work, waiting for a slot or groomed under an open approval, with none of the open steps.
func stepless(i *tracker.Item, open []tracker.Step) bool {
	return i.Kind == tracker.KindIssue && (i.State == tracker.StateWorking || slotWaiter(i) || i.GroomHold() != nil) &&
		!slices.ContainsFunc(open, func(s tracker.Step) bool { return s.Item == i.ID })
}

// lastStepEnd is when the newest step of the issue's attempt ended and its name and result; with none, the item's update.
func (r *Runner) lastStepEnd(ctx context.Context, i *tracker.Item) (at int64, last string, err error) {
	steps, err := r.t.Steps(ctx, i.ID, i.Attempt)
	if err != nil || len(steps) == 0 {
		return i.Updated, "none", err
	}

	s := slices.MaxFunc(steps, func(a, b tracker.Step) int {
		return cmp.Or(cmp.Compare(a.Ended, b.Ended), cmp.Compare(a.ID, b.ID))
	})

	return s.Ended, s.Step + " " + s.Result, nil
}

// idleReason is the item's tracker.WaitReason, else its last move.
func (r *Runner) idleReason(ctx context.Context, i *tracker.Item) string {
	d, _, err := r.t.Decision(ctx, i.ID)
	if err != nil {
		r.errorf(ctx, "runner-tick", err, "runner: %v", err)
	}

	m, _ := r.Move(i.ID)

	return cmp.Or(tracker.WaitReason(i, d), "no reason known, last move "+cmp.Or(m.Kind, "none"))
}
