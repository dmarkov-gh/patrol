package engine

import (
	"context"
	"errors"
	"fmt"
	"time"

	"patrol/internal/flow"
	"patrol/internal/supervise"
	"patrol/internal/tracker"
)

// FlightTimeout is the default of tasks.ship_timeout: it bounds a ship or post, which may wait for a signing prompt.
const FlightTimeout = 20 * time.Minute

// ErrInFlight refuses a flight on an item whose flight still runs.
var ErrInFlight = errors.New("a ship or post runs on it")

// Fly runs a step patrol works itself outside the tick, as a squash may wait on its signing prompt: work runs without
// the lock, then the step ends, after hears how and the item takes its next move.
func (r *Engine) Fly(ctx context.Context, i *tracker.Item, step string, work func(context.Context, int64) tracker.End,
	after func(context.Context, *tracker.End),
) error {
	return r.FlyFor(ctx, i, step, r.tun.ShipTimeout, work, after, nil)
}

// FlyFor is Fly bounded by timeout, zero leaving the bound to work; release, when set, frees what the caller holds for
// the step once it is refused, fails to start or its work returns.
func (r *Engine) FlyFor(ctx context.Context, i *tracker.Item, step string, timeout time.Duration,
	work func(context.Context, int64) tracker.End, after func(context.Context, *tracker.End), release func(),
) error {
	start := func() (tracker.Step, error) {
		return r.t.StartStep(ctx, i.ID, step, tracker.RolePatrol, tracker.Tier{})
	}

	return r.fly(ctx, i, step, start, timeout, work, after, release)
}

// FlyQuick is FlyFor of a quick checks round, its open step marked quick and work bounding itself.
func (r *Engine) FlyQuick(ctx context.Context, i *tracker.Item, work func(context.Context, int64) tracker.End,
	release func(),
) error {
	start := func() (tracker.Step, error) { return r.t.StartQuickChecks(ctx, i.ID) }

	return r.fly(ctx, i, tracker.StepChecks, start, 0, work, nil, release)
}

func (r *Engine) fly(ctx context.Context, i *tracker.Item, step string, open func() (tracker.Step, error),
	timeout time.Duration, work func(context.Context, int64) tracker.End, after func(context.Context, *tracker.End),
	release func(),
) error {
	if release == nil {
		release = func() {}
	}

	if r.inflight[i.ID] {
		return fmt.Errorf("#%d: %w", i.ID, ErrInFlight)
	}

	if r.HeldStep(step) {
		release()

		return ErrHeld
	}

	st, err := open()
	if err != nil {
		release()

		return err
	}

	r.inflight[i.ID] = true
	free := context.WithoutCancel(ctx)

	wctx, cancel := context.WithCancel(free)
	if timeout > 0 {
		wctx, cancel = context.WithTimeout(free, timeout)
	}

	// Kept before the flight starts, so a StopStep right after finds it.
	if step == tracker.StepChecks {
		r.checkCancels.Store(st.ID, cancel)
	}

	r.flights.Go(fmt.Sprintf("%s #%d", step, i.ID), supervise.Drain, func() {
		defer r.Keeper.Hold()()
		defer r.Keeper.Linger()

		cutCtx, cut := WithCut(wctx)
		start := time.Now()
		end := work(cutCtx, st.ID)

		r.checkCancels.Delete(st.ID)
		cancel()

		if end.Minutes == 0 {
			end.Minutes = Minutes(time.Since(start), 0)
		}

		r.mu.Lock()
		defer r.mu.Unlock()

		release()

		if r.KeepCut(free, cut, i.ID, st.ID, step, &end) {
			return
		}

		delete(r.inflight, i.ID)

		ended, eerr := r.t.EndStep(free, st.ID, &end)
		if eerr != nil {
			r.Problem(free, i.ID, step+": "+eerr.Error())
		}

		if !ended {
			return
		}

		r.Sayf("%s: #%d %s %s", tracker.LeaderOf(i.Kind), i.ID, step, end.Result)

		if after != nil {
			after(free, &end)
		}

		r.Again(free, i.ID)
		r.Wake()
	})

	return nil
}

// Again takes a part's or review's next move when it opens a wait or settles it, so no event falls between two ticks;
// an issue's comes through the tick.
func (r *Engine) Again(ctx context.Context, id int64) {
	i, err := r.t.Get(ctx, id)
	if err != nil || i.State != tracker.StateWorking || i.Kind == tracker.KindIssue {
		return
	}

	held, herr := r.Handler(i.Kind).Held(ctx, &i)
	if herr != nil {
		r.Problem(ctx, id, herr.Error())

		return
	}

	if held {
		return
	}

	in, err := r.ItemInput(ctx, &i)
	if err != nil {
		r.Problem(ctx, id, err.Error())

		return
	}

	switch d := flow.Next(in); d.Kind {
	case flow.Await:
		err = r.parts.Await(ctx, &i, d.Step)
	case flow.Done:
		err = r.CloseItem(ctx, &i, tracker.StateDone, "")
	case flow.Drop:
		err = r.CloseItem(ctx, &i, tracker.StateWontfix, d.Reason)
	}

	if err != nil {
		r.Problem(ctx, id, err.Error())
	}
}

// Minutes is d in whole minutes, at least one; d of zero or less counts from started.
func Minutes(d time.Duration, started int64) int {
	if d <= 0 {
		d = time.Since(time.Unix(started, 0))
	}

	return max(1, int(d.Round(time.Minute)/time.Minute))
}

// DescribeFailure remembers the failure last reported of the part's describe, "" for none; true when text is a new one.
func (r *Engine) DescribeFailure(ctx context.Context, id int64, text string) bool {
	return r.lastFailure(ctx, tracker.NoticeDescribed, r.described, id, text)
}

// ReadyFailure is DescribeFailure for taking the part's MR out of draft.
func (r *Engine) ReadyFailure(ctx context.Context, id int64, text string) bool {
	return r.lastFailure(ctx, tracker.NoticeUnready, r.unready, id, text)
}

// lastFailure keeps text as the item's last failure in told, a notice map of kind.
func (r *Engine) lastFailure(ctx context.Context, kind tracker.NoticeKind, told map[int64]string, id int64, text string) bool {
	r.RestoreNotices(ctx)

	r.toldMu.Lock()

	if text == "" {
		delete(told, id)
		r.toldMu.Unlock()
		r.DropNotices(ctx, id, kind)

		return false
	}

	same := told[id] == text
	told[id] = text
	r.toldMu.Unlock()

	if !same {
		r.StoreNotice(ctx, kind, id, text)
	}

	return !same
}

// EndCut ends the steps a patrol restart cut off in patrol: a ship or post failed, keeping what it recorded as done,
// as nothing reruns them; a make or a checks step patrol ran itself lost, so it reruns.
func (r *Engine) EndCut(ctx context.Context) {
	open, err := r.t.OpenSteps(ctx)
	if err != nil {
		return
	}

	stored := r.takeCutEnds(ctx)

	for k := range open {
		s := &open[k]

		own := OwnStep(s)
		if s.Step != tracker.StepShip && s.Step != tracker.StepPost && !own {
			continue
		}

		end := tracker.End{Result: tracker.ResFailed, Output: s.Output}
		if own {
			end.Result = tracker.ResLost
		}

		end.Output.Report = "patrol restarted during the " + s.Step

		if e, ok := stored[s.ID]; ok && own {
			end = e
		}

		_, _ = r.t.EndStep(ctx, s.ID, &end)
	}
}

// takeCutEnds takes the stored cut steps, each with the lost end a resume gives it.
func (r *Engine) takeCutEnds(ctx context.Context) map[int64]tracker.End {
	cut, err := r.t.TakeCutSteps(ctx)
	if err != nil {
		r.Errorf(ctx, "runner-tick", err, "steward: cut steps: %v", err)
	}

	ends := map[int64]tracker.End{}
	for _, c := range cut {
		ends[c.Step] = cutEnd(c.Name, c.Minutes)
	}

	return ends
}
