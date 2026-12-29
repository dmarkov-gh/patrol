package issueflow

import (
	"cmp"
	"context"
	"errors"

	"patrol/internal/engine"
	"patrol/internal/flow"
	"patrol/internal/proc"
	"patrol/internal/tracker"
)

// failure is a rerun or land whose rebase conflicted, with the state it met; the same state is not tried again.
type failure struct {
	kind       string
	main, tree string
	retryStep  string
	retryAfter int64
	retrySeq   int64
}

const (
	kindRerun = "rerun"
	kindLand  = "land"
)

// keepFailure drops the issue's failure unless the move retries the attempt that made it.
func (r *Runner) keepFailure(ctx context.Context, id int64, d *flow.Decision) {
	if d.Kind != flow.Land && !d.Queued {
		r.land.ClearDelay(id)
	}

	if d.Kind == flow.Land || d.Kind == flow.Launch && d.Refresh {
		return
	}

	r.dropFailure(ctx, id)
}

// refreshDue moves the lane onto main outside the tick unless it last moved onto main's head; ok false: the steward waits.
func (r *Runner) refreshDue(ctx context.Context, in *flow.Input) (due, ok bool) {
	id := in.Item.ID

	f, err := r.failureOf(ctx, kindRerun, in)
	if err != nil {
		r.failed(ctx, id, kindRerun, &f, err)

		return false, false
	}

	if r.stuck(ctx, id, &f) {
		return false, false
	}

	r.toldMu.Lock()
	done := r.refreshed[id] == f.main
	delete(r.refreshed, id)
	r.toldMu.Unlock()

	if done {
		return false, true
	}

	r.moving[id] = true
	r.holdFlight(ctx, id, flightMove)
	r.previewMoved(id, f.main)

	var keep string
	if landAnsweredLast(in) && in.Carried {
		keep = answeredRef(id)
	}

	r.beginWork(id, "move onto main")
	r.prepAway(ctx, id, func(pctx context.Context) bool {
		main, rerr := r.refreshKeeping(pctx, id, keep)
		if _, conflict := errors.AsType[*ConflictError](rerr); conflict {
			return true
		}

		if rerr != nil {
			f.main = cmp.Or(main, f.main)

			bctx, cancel := engine.BoundedCtx(pctx)
			defer cancel()

			r.failed(bctx, id, kindRerun, &f, rerr)

			// A stop's cut keeps the ticket for the reload.
			if !errors.Is(rerr, proc.ErrStopped) {
				r.yieldFailedTicket(id)
			}

			return false
		}

		r.toldMu.Lock()
		r.refreshed[id] = main
		r.toldMu.Unlock()

		return true
	})

	return true, true
}

// yieldFailedTicket releases the ticket the issue holds and delays its next attempt: no failedAt stops a retry at once.
func (r *Runner) yieldFailedTicket(id int64) {
	if !r.land.HoldsTicket(id) {
		return
	}

	r.land.Release(id)
	r.land.DelayLand(id)
}

// failureOf is the state an attempt of kind meets now.
func (r *Runner) failureOf(ctx context.Context, kind string, in *flow.Input) (failure, error) {
	head, err := r.mainHead(ctx)
	if err != nil {
		return failure{}, err
	}

	return failure{kind: kind, main: head, tree: in.Tree, retryStep: in.RetryStep, retryAfter: in.RetriedAfter,
		retrySeq: in.RetrySeq}, nil
}

// stuck is true in the state the issue already failed in; any other drops the old failure and its notices.
func (r *Runner) stuck(ctx context.Context, id int64, f *failure) bool {
	r.restoreNotices(ctx)

	old, ok := r.savedFailure(ctx, id)
	if ok && old == *f {
		return true
	}

	if ok {
		r.dropFailure(ctx, id)

		r.toldMu.Lock()
		delete(r.told, id)
		delete(r.flagged, id)
		r.toldMu.Unlock()
	}

	if ok {
		r.dropNotices(ctx, id, tracker.NoticeTold, tracker.NoticeFlagged)
	}

	return false
}

// failed tells the steward of a failed attempt and remembers a rebase conflict at f.
func (r *Runner) failed(ctx context.Context, id int64, kind string, f *failure, err error) {
	if errors.Is(err, ErrConflict) {
		r.storeFailure(ctx, id, f)
	}

	r.problem(ctx, id, kind+": "+err.Error())
	r.Notify(ctx, id, kind+": "+err.Error(), "")
}

const keyBuildFailed = "runner-build-failed"

// ReloadFailed sends each landed breakage the running patrol lacks back to work with reason; the flow then hands it to
// the steward.
func (r *Runner) ReloadFailed(ctx context.Context, reason string) {
	if r.t == nil {
		return
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	landed, err := r.t.List(ctx, tracker.Filter{Kinds: []tracker.Kind{tracker.KindIssue}, States: []tracker.State{tracker.StateLanded}})
	if err != nil {
		r.errorf(ctx, keyBuildFailed, err, "steward: failed reload: %v", err)

		return
	}

	moved := false

	for k := range landed {
		moved = r.failBuild(ctx, &landed[k], reason) || moved
	}

	if moved {
		r.wake()
	}
}
