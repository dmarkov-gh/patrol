package issueflow

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"patrol/internal/flow"
	"patrol/internal/tracker"
)

// idleAfter is the default of issues.idle_after: how long an issue stands with no step before the journal says why.
const idleAfter = 5 * time.Minute

// quickLate is how long a quick checks round may wait before the journal says why.
const quickLate = time.Minute

// laneWork is the named work an issue's lane does outside the tick.
type laneWork struct {
	what  string
	since time.Time
}

// pause is one cause an issue paused for; took is set for a lane work.
type pause struct {
	what string
	took time.Duration
}

// pauses are the causes since the step end that step names.
type pauses struct {
	step string
	list []pause
}

// beginWork names the work starting on the issue's lane. Under mu.
func (r *Runner) beginWork(id int64, what string) {
	r.works[id] = laneWork{what: what, since: r.now()}
}

// endWork keeps the issue's named lane work, if any, as a pause cause. Under mu.
func (r *Runner) endWork(ctx context.Context, id int64) {
	w, ok := r.works[id]
	if !ok {
		return
	}

	delete(r.works, id)

	i, err := r.t.Get(ctx, id)
	if errors.Is(err, tracker.ErrNoItem) {
		return
	}

	if err != nil {
		r.errorf(ctx, "runner-tick", err, "runner: %v", err)

		return
	}

	r.notePause(ctx, &i, w.what, r.now().Sub(w.since))
}

// notePause adds a cause to the issue's pauses since its last step end, in place of the one differing by holders. Under mu.
func (r *Runner) notePause(ctx context.Context, i *tracker.Item, what string, took time.Duration) {
	since, last, err := r.lastStepEnd(ctx, i)
	if err != nil {
		r.errorf(ctx, "runner-tick", err, "runner: %v", err)

		return
	}

	p := r.paused[i.ID]
	if step := fmt.Sprintf("%s@%d", last, since); p.step != step {
		p = pauses{step: step}
	}

	head := func(s string) string {
		s, _, _ = strings.Cut(s, ", held by ")

		return s
	}

	if k := slices.IndexFunc(p.list, func(e pause) bool { return head(e.what) == head(what) }); k >= 0 {
		p.list[k] = pause{what: what, took: p.list[k].took + took}
	} else {
		p.list = append(p.list, pause{what: what, took: took})
	}

	r.paused[i.ID] = p
}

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

			if why := r.idleReason(ctx, i); why != flow.ReasonOutsideTick {
				r.notePause(ctx, i, why, 0)
			}
		}

		stood := r.now().Sub(time.Unix(since, 0))
		if stood <= after {
			continue
		}

		idle[i.ID] = true
		r.tellStall(ctx, i)

		why, ran := r.idleReason(ctx, i), ""

		if w, ok := r.works[i.ID]; ok && why == flow.ReasonOutsideTick {
			why += ": " + w.what
			ran = " for " + r.now().Sub(w.since).Round(time.Second).String()
		}

		if mark := last + "\n" + why; r.idleSaid[i.ID] != mark {
			r.idleSaid[i.ID] = mark
			r.board.SayItemf(i.ID, "steward: #%d idle %d min after %s: %s%s", i.ID, int(stood.Minutes()), last, why, ran)
		}
	}

	maps.DeleteFunc(r.idleSaid, func(id int64, _ string) bool { return !idle[id] })
}

// tellStall tells the steward of the issue's stall once.
func (r *Runner) tellStall(ctx context.Context, i *tracker.Item) {
	if r.holds(ctx, i) {
		return
	}

	err := func() error {
		steps, err := r.t.Steps(ctx, i.ID, 0)
		if err != nil {
			return err
		}

		now := r.now()

		s, err := r.t.Stalled(ctx, i, steps, now)
		if err != nil || s == nil {
			return err
		}

		since := strconv.FormatInt(s.Since, 10)

		if told, terr := r.t.Noticed(ctx, tracker.NoticeStalled, i.ID, since); terr != nil || told {
			return terr
		}

		// Sent before it is noted: a kill between repeats the message rather than loses it.
		r.Tell(ctx, i, fmt.Sprintf("#%d stalled %d min with no step: %s",
			i.ID, int(now.Sub(time.Unix(s.Since, 0)).Minutes()), s.Reason))

		return r.t.SetNotice(ctx, tracker.NoticeStalled, i.ID, since)
	}()
	if err != nil {
		r.errorf(ctx, "runner-tick", err, "runner: stall of #%d: %v", i.ID, err)
	}
}

// sayQuickWait says what a quick round starting over quickLate after the last step waited for.
func (r *Runner) sayQuickWait(ctx context.Context, i *tracker.Item) {
	since, last, err := r.lastStepEnd(ctx, i)
	if err != nil {
		r.errorf(ctx, "runner-tick", err, "runner: %v", err)

		return
	}

	defer delete(r.paused, i.ID)

	waited := r.now().Sub(time.Unix(since, 0))
	if waited <= quickLate {
		return
	}

	why := r.idleReason(ctx, i)
	if why != flow.ReasonOutsideTick {
		r.notePause(ctx, i, why, 0)
	}

	var causes []string

	if p := r.paused[i.ID]; p.step == fmt.Sprintf("%s@%d", last, since) {
		for _, c := range p.list {
			if c.took > 0 {
				c.what += " for " + c.took.Round(time.Second).String()
			}

			causes = append(causes, c.what)
		}
	}

	r.board.SayItemf(i.ID, "steward: #%d quick checks start %d s after %s, waited for: %s",
		i.ID, int(waited.Seconds()), last, cmp.Or(strings.Join(causes, "; "), why))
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
