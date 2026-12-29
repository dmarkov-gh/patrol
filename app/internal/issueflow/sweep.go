package issueflow

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"

	"patrol/internal/tracker"
)

// sweepResult is a sweep run outside the tick and its failure.
type sweepResult struct {
	sweep Sweep
	err   error
}

// sweepFor is the sweep the database keeps for the issue's lane state, else one it runs and keeps.
func (r *Runner) sweepFor(ctx context.Context, id int64, at builtAt, took *prepTimes) *sweepResult {
	lines := r.pairLines(ctx, id)
	key := r.previews.SweepKey() + pairKey(lines)

	kept, ok, err := r.t.StoredSweep(ctx, id)
	if err != nil {
		r.sayf("read the stored sweep of #%d: %v", id, err)
	}

	if ok && at.tree != "" && at.base != "" && kept.Tree == at.tree && kept.Base == at.base && kept.ScriptKey == key {
		if _, serr := os.Stat(kept.File); serr == nil {
			took.stored = true

			return &sweepResult{sweep: Sweep{Report: kept.Report, File: kept.File, Empty: kept.Empty}}
		}
	}

	// A new run rewrites the report file the row names.
	if derr := r.t.DropSweep(ctx, id); derr != nil {
		r.sayf("drop the stored sweep of #%d: %v", id, derr)
	}

	sw, err := r.previews.Sweep(ctx, Lane(id), lines)
	took.sweep = sw

	if errors.Is(err, ErrSweepUnread) {
		r.note(context.WithoutCancel(ctx), id, err.Error()+".")
	}

	if sw.Unread != "" {
		r.note(context.WithoutCancel(ctx), id, sw.Unread+".")
	}

	if err == nil && sw.File != "" {
		kept = tracker.StoredSweep{Tree: at.tree, Base: at.base, ScriptKey: key, Report: sw.Report, File: sw.File, Empty: sw.Empty}
		if serr := r.t.SaveSweep(context.WithoutCancel(ctx), id, &kept); serr != nil {
			r.sayf("keep the sweep of #%d: %v", id, serr)
		}
	}

	return &sweepResult{sweep: sw, err: err}
}

// takeSweep is the issue's stored sweep for a design step, nil for any other step or none stored.
func (r *Runner) takeSweep(id int64, step string) *sweepResult {
	r.toldMu.Lock()
	res, ok := r.sweeps[id]
	delete(r.sweeps, id)
	r.toldMu.Unlock()

	if !ok || step != tracker.StepDesign {
		return nil
	}

	return &res
}

// peekSweep is the issue's stored sweep that ran for a design step, left stored; nil when none or it failed.
func (r *Runner) peekSweep(id int64, step string) *Sweep {
	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	res, ok := r.sweeps[id]
	if !ok || res.err != nil || step != tracker.StepDesign {
		return nil
	}

	return &res.sweep
}

// designRound is the round of the issue's running design step, false when none runs.
func (r *Runner) designRound(ctx context.Context, id int64) (int, bool) {
	steps, err := r.t.Steps(ctx, id, 0)
	if err != nil {
		r.sayf("read the design round of #%d: %v", id, err)

		return 0, false
	}

	for k := range slices.Backward(steps) {
		if st := &steps[k]; st.Step == tracker.StepDesign {
			return st.Round, st.Ended == 0
		}
	}

	return 0, false
}

// sweepPrompt hands the designer the sweep's report, or says none exists so the designer runs both commands.
func sweepPrompt(sw *Sweep, err error) string {
	if errors.Is(err, ErrSweepUnread) {
		return "The sweep did not read the routes and is not a check: " + err.Error() + ". Run preview diff and preview shift " +
			"yourself as your brief says. Unless your run reads the routes, your report must say the comparison with main " +
			"did not run.\n"
	}

	if err != nil || sw == nil || sw.File == "" {
		why := "none ran"
		if err != nil {
			why = err.Error()
		}

		return "No sweep report: " + why + ". Run preview diff and preview shift yourself as your brief says.\n"
	}

	return "Patrol ran preview diff and preview shift (the built-in routes) on main's page and the change's; read their " +
		"report below and the sections of " + sw.File + " at the lines it gives, check each failed route and the states " +
		"only a click opens, and run neither command again; only a changed view whose route the report lacks gets " +
		"`preview diff --only` with that route:\n```\n" + strings.TrimSpace(sw.Report) + "\n```\n"
}
