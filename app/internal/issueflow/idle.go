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

// logIdle says why each issue in work, waiting for a slot or groomed under an open approval has stood with no step for
// idleAfter, once per last step and reason.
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

		stood := r.now().Sub(time.Unix(since, 0))
		if stood <= r.tun.IdleAfter {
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

// stepless says i is an issue in work, waiting for a slot or groomed under an open approval, with none of the open steps.
func stepless(i *tracker.Item, open []tracker.Step) bool {
	return i.Kind == tracker.KindIssue && (i.State == tracker.StateWorking || slotWaiter(i) || groomHold(i) != nil) &&
		!slices.ContainsFunc(open, func(s tracker.Step) bool { return s.Item == i.ID })
}

// groomHold is the open after:groom approval that keeps the groomed issue untaken, nil for none.
func groomHold(i *tracker.Item) *tracker.Approval {
	if a := i.Approving(tracker.BindAfterGroom); i.State == tracker.StateGroomed && a != nil && a.Open {
		return a
	}

	return nil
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

// idleReason is the approval holding a groomed issue, else the stored decision's reason, the first thing that keeps the
// issue from its next step.
func (r *Runner) idleReason(ctx context.Context, i *tracker.Item) string {
	if a := groomHold(i); a != nil {
		if a.Handed {
			return "waits for the user's approval after groom, handed over by " + a.By
		}

		return a.Wait()
	}

	d, _, err := r.t.Decision(ctx, i.ID)
	if err != nil {
		r.errorf(ctx, "runner-tick", err, "runner: %v", err)
	}

	m, _ := r.Move(i.ID)

	return cmp.Or(d.Reason, "no reason known, last move "+cmp.Or(m.Kind, "none"))
}
