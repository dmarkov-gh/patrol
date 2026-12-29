package issueflow

import (
	"context"
	"fmt"
	"os"
	"time"

	"patrol/internal/flow"
	"patrol/internal/tracker"
)

// previewBuildTimeout is the default of issues.preview_build_timeout: it bounds a preview's UI and Go build outside the tick.
const previewBuildTimeout = 5 * time.Minute

// builtAt is the lane state a preview was built at.
type builtAt struct{ tree, base string }

// previewRun is a running preview build of an issue's lane; done closes when it stops writing there.
type previewRun struct {
	cancel context.CancelFunc
	done   chan struct{}
	// step is the one it builds for: a design step's sweep reads main's page like an open design step.
	step string
	at   builtAt
	// beside, under toldMu, says it runs during the review and no step waits for it; ok, read after done, says its
	// result is stored.
	beside, ok bool
}

// DumpStart writes a taken dump into dir and serves the lane's page on it; it returns the lines naming it, or the failure.
type DumpStart func(ctx context.Context, lane, dir string) string

// servedPreview is what the prompt of step says about the pages served for it outside the tick.
type servedPreview struct{ step, page, dump string }

// previewDue builds an issue's preview and takes its dump outside the tick before its design or mockup step; the next
// such step of the same lane state uses them up. A conflicted lane does not build, so its mockup step takes none.
func (r *Runner) previewDue(ctx context.Context, in *flow.Input, step string) bool {
	i := &in.Item
	if !r.previews.Ahead() || i.Kind != tracker.KindIssue ||
		step != tracker.StepDesign && step != tracker.StepMockup ||
		step == tracker.StepMockup && len(in.Conflict) > 0 {
		return false
	}

	id, key := i.ID, previewKey(in, step)
	at := key.at

	r.toldMu.Lock()
	prep := r.building[id]
	beside := prep != nil && prep.beside && prep.step == step && prep.at == at

	was, ok := r.prebuilt[id]
	if !beside {
		delete(r.prebuilt, id)
	}
	r.toldMu.Unlock()

	if beside {
		if !r.flightsHeld() {
			r.adoptBeside(ctx, id, prep)
		}

		return true
	}

	if ok && was == at {
		return false
	}

	// The served entry stays: stopBuild ends its pages when this build serves none.
	r.toldMu.Lock()
	delete(r.sweeps, id)
	r.toldMu.Unlock()

	// The hold skips the item; the tick after Release builds it.
	if !r.flightsHeld() {
		r.buildAway(ctx, i, step, key)
	}

	return true
}

// buildAway runs preparePreview outside the tick, which skips the issue meanwhile; stopBuild cancels it.
func (r *Runner) buildAway(ctx context.Context, i *tracker.Item, step string, key *previewDelay) {
	id, task, kind := i.ID, i.Task, i.Kind
	free := context.WithoutCancel(ctx)
	run, cancel := context.WithCancel(free)
	prep := &previewRun{cancel: cancel, done: make(chan struct{}), step: step, at: key.at}

	r.toldMu.Lock()
	r.building[id] = prep
	r.toldMu.Unlock()

	r.beginWork(id, "preview build")
	r.prepAwayWithin(ctx, id, context.WithCancel, func(context.Context) bool {
		canceled, err := r.preparePreview(run, id, prep)
		if canceled {
			return false
		}

		if err != nil {
			r.delayPreview(id, key)

			err = fmt.Errorf("%w: %w", errPreviewFailed, err)
			r.errorfFor(free, "runner-advance", id, task, err, "%s #%d: %v", tracker.LeaderOf(kind), id, err)
			r.problem(free, id, err.Error())
		} else {
			r.Keeper.Linger()
		}

		return err == nil
	})
}

// serveAway serves the pages of step and, on them, the dump page.
func (r *Runner) serveAway(ctx context.Context, id int64, step string, dump DumpStart) (servedPreview, error) {
	page, err := r.servePreview(ctx, id, step)
	served := servedPreview{step: step, page: page}

	if err == nil && page != "" && dump != nil {
		served.dump = dump(ctx, Lane(id), r.dumpDir(id))
	}

	return served, err
}

// dumpDir holds the dump the lane's page is served on before its step has a run dir.
func (r *Runner) dumpDir(id int64) string {
	return DumpDir(r.paths.Work, Lane(id))
}

// endServed ends the lane's pages and removes its dump.
func (r *Runner) endServed(ctx context.Context, id int64) {
	r.previews.End(ctx, Lane(id), r.lastDesign(ctx, 0))

	_ = os.RemoveAll(r.dumpDir(id))
}

// dropServed ends the pages served for a step of the issue that has not started.
func (r *Runner) dropServed(ctx context.Context, id int64) {
	r.toldMu.Lock()
	_, ok := r.served[id]
	delete(r.served, id)
	r.toldMu.Unlock()

	if ok {
		r.endServed(ctx, id)
	}
}

// stopBuild cancels the issue's preview build or dump, if any, waits for it to end, ends the pages it served and forgets
// what it stored.
func (r *Runner) stopBuild(ctx context.Context, id int64) {
	r.toldMu.Lock()
	prep := r.building[id]
	r.toldMu.Unlock()

	if prep != nil {
		prep.cancel()
		<-prep.done
	}

	r.dropServed(ctx, id)

	r.toldMu.Lock()
	delete(r.prebuilt, id)
	delete(r.sweeps, id)
	delete(r.previewDelays, id)
	r.toldMu.Unlock()
}

// prepAway runs work on an issue's lane outside the tick, which skips it meanwhile; work true moves it once more as the
// tick would.
func (r *Runner) prepAway(ctx context.Context, id int64, work func(context.Context) bool) {
	r.prepAwayWithin(ctx, id, r.bounded, work)
}

// prepAwayWithin is prepAway with work under bound's context in place of the item budget.
func (r *Runner) prepAwayWithin(
	ctx context.Context, id int64,
	bound func(context.Context) (context.Context, context.CancelFunc), work func(context.Context) bool,
) {
	if !r.PrepAwayWithin(ctx, id, bound, work, func(free context.Context, again bool) { r.prepDone(free, id, again) }) {
		delete(r.moving, id)
		delete(r.works, id)
		r.dropFlight(ctx, id)
	}
}

// prepDone ends an issue's lane work outside the tick and, again, moves it once more. Under mu.
func (r *Runner) prepDone(free context.Context, id int64, again bool) {
	delete(r.moving, id)
	r.dropFlight(free, id)
	r.endWork(free, id)

	seated := !r.land.RunsChecks(id) // work outside the shared slots leaves no slot to the next step
	r.land.DropChecks(id, tracker.StepChecks)

	if i, err := r.t.Get(free, id); again && err == nil && r.advances(&i, nil) {
		if r.advanceOne(free, &i, seated) == waitRead && !seated {
			r.land.KeepRead(id)
		}

		r.land.Store(free)
	}
}
