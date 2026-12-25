package issueflow

import (
	"context"
	"time"

	"patrol/internal/tracker"
)

// prepTimes is how long each part of a preparation took; a part that did not run is 0.
type prepTimes struct {
	build, dump, serve, total time.Duration
	sweep                     Sweep
	stored                    bool // the sweep is the database's, none ran
}

// buildParts builds the lane's preview under bctx, then under run takes the dump and, for a design step, the sweep; it
// returns the build's failure.
func (r *Runner) buildParts(bctx, run context.Context, id int64, at builtAt, step string, took *prepTimes) (DumpStart,
	*sweepResult, error,
) {
	start := time.Now()
	err := r.previews.Build(bctx, Lane(id))
	took.build = time.Since(start)

	if err != nil || run.Err() != nil {
		return nil, nil, err
	}

	start = time.Now()
	dump := r.previews.Dump(run)
	took.dump = time.Since(start)

	var swept *sweepResult

	if run.Err() == nil && step == tracker.StepDesign {
		swept = r.sweepFor(run, id, at, took)
	}

	return dump, swept, nil
}

// sayPrep logs one line for an ended preparation of the issue's step and journals it, a cut one too.
func (r *Runner) sayPrep(ctx context.Context, id int64, step string, canceled bool, err error, took *prepTimes) {
	outcome := "ready"

	switch {
	case canceled:
		outcome = "cut"
	case err != nil:
		outcome = "failed"
	}

	sec := func(d time.Duration) time.Duration { return d.Round(time.Second) }

	stored := ""
	if took.stored {
		stored = ", stored sweep"
	}

	r.sayf("preview prep #%d %s %s: build %s, dump %s, pages %s, diff %s, shift %s, serve %s, total %s%s",
		id, step, outcome, sec(took.build), sec(took.dump), sec(took.sweep.Pages), sec(took.sweep.Diff),
		sec(took.sweep.Shift), sec(took.serve), sec(took.total), stored)

	if rerr := r.t.Prepared(context.WithoutCancel(ctx), id, step, outcome); rerr != nil {
		r.sayf("preview prep #%d: %v", id, rerr)
	}
}
