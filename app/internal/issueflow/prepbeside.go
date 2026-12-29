package issueflow

import (
	"context"
	"fmt"
	"time"

	"patrol/internal/flow"
	"patrol/internal/supervise"
	"patrol/internal/tracker"
)

// preparePreview builds the lane's preview under its own timeout, then takes the dump, before a design step the sweep,
// and serves the pages, each under its own deadline; canceling prep cuts it. It stores the result for the step's launch.
func (r *Runner) preparePreview(run context.Context, id int64, prep *previewRun) (canceled bool, err error) {
	defer prep.cancel()
	defer r.Keeper.Hold()()

	bound := func(ctx context.Context) (context.Context, context.CancelFunc) {
		return context.WithTimeoutCause(ctx, r.tun.PreviewBuildTimeout,
			fmt.Errorf("preview build timed out after %s: %w", r.tun.PreviewBuildTimeout, context.DeadlineExceeded))
	}

	var took prepTimes

	start := time.Now()
	bctx, stopBuilding := bound(run)
	dump, swept, err := r.buildParts(bctx, run, id, prep.at, prep.step, &took)

	stopBuilding()

	var served servedPreview

	tried := err == nil && run.Err() == nil
	if tried {
		sctx, stop := bound(run)
		serving := time.Now()

		served, err = r.serveAway(sctx, id, prep.step, dump)
		took.serve = time.Since(serving)

		stop()
	}

	canceled = run.Err() != nil
	took.total = time.Since(start)
	r.sayPrep(run, id, prep.step, canceled, err, &took)

	r.dropLane(id) // the build may write files that leave the laneKey as it was

	r.toldMu.Lock()
	delete(r.building, id)

	if err == nil && !canceled {
		prep.ok = true
		r.prebuilt[id] = prep.at

		if served.page != "" {
			r.served[id] = served
		}

		if swept != nil {
			r.sweeps[id] = *swept
		}
	}

	ended := tried && !prep.ok
	if ended {
		delete(r.served, id)
	}
	r.toldMu.Unlock()

	if ended {
		r.endServed(context.WithoutCancel(run), id)
	}

	// stopBuild waits under r.mu, so done closes before anything that could take it.
	close(prep.done)

	return canceled, err
}

// buildBeside prepares the design step of an issue whose review just started. The issue is not marked as moving, so the
// review's verdict does not wait; a failure is only logged, and the design step builds again.
func (r *Runner) buildBeside(ctx context.Context, in *flow.Input) {
	i := &in.Item
	if i.Kind != tracker.KindIssue || i.Shape.Pull || len(in.Conflict) > 0 || !r.previews.Ahead() || !flow.DesignDue(in) ||
		r.flightsHeld() || r.MacHolds(ctx, tracker.StepDesign) != "" {
		return
	}

	id := i.ID
	run, cancel := context.WithCancel(context.WithoutCancel(ctx))
	prep := &previewRun{cancel: cancel, done: make(chan struct{}), step: tracker.StepDesign,
		at: builtAt{tree: in.Tree, base: in.Base}, beside: true}

	r.toldMu.Lock()

	busy := r.building[id] != nil
	if !busy {
		delete(r.prebuilt, id)
		delete(r.sweeps, id)
		r.building[id] = prep
	}
	r.toldMu.Unlock()

	if busy {
		cancel()

		return
	}

	r.flights.Go(fmt.Sprintf("preview #%d", id), supervise.Drain, func() {
		_, _ = r.preparePreview(run, id, prep) // sayPrep logged the failure
	})
}

// adoptBeside makes the design step wait for the preparation begun beside the review, as for its own.
func (r *Runner) adoptBeside(ctx context.Context, id int64, prep *previewRun) {
	r.toldMu.Lock()
	prep.beside = false
	r.toldMu.Unlock()

	r.beginWork(id, "preview build")
	r.prepAway(ctx, id, func(context.Context) bool {
		<-prep.done

		if prep.ok {
			r.Keeper.Linger()
		}

		return prep.ok
	})
}

// cutBeside cancels the preparation running beside the review unless the move d leaves its lane state in place.
func (r *Runner) cutBeside(ctx context.Context, in *flow.Input, d *flow.Decision) {
	if d.Kind == flow.Hold || d.Kind == flow.Accept {
		return
	}

	r.toldMu.Lock()
	prep := r.building[in.Item.ID]
	beside := prep != nil && prep.beside
	r.toldMu.Unlock()

	if !beside {
		return
	}

	if d.Kind == flow.Launch && (d.Step == tracker.StepReview || d.Step == tracker.StepDesign) &&
		!d.Refresh && len(in.Conflict) == 0 && prep.at == (builtAt{tree: in.Tree, base: in.Base}) {
		return
	}

	r.stopBuild(ctx, in.Item.ID)
}
