package issueflow

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"patrol/internal/contract"
	"patrol/internal/flow"
	"patrol/internal/tracker"
)

// sweepResult is a sweep run outside the tick and its failure.
type sweepResult struct {
	sweep Sweep
	err   error
}

// sweepFor is the sweep the database keeps for the issue's lane state, else one it runs and keeps.
func (r *Runner) sweepFor(ctx context.Context, id int64, at builtAt, took *prepTimes) *sweepResult {
	key := r.previews.SweepKey()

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

	sw, err := r.previews.Sweep(ctx, Lane(id))
	took.sweep = sw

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

// sweptClean says the design step has nothing to look at: an empty sweep, no mockup, no blocker of the last design
// round, no design lines since the last clean one and no changed file the sweep cannot judge.
func sweptClean(in *flow.Input, sw *Sweep, worktree string) bool {
	if sw == nil || !sw.Empty || in.Item.Shape.Design == tracker.DesignMockup {
		return false
	}

	if c := flow.LastEnded(in.Steps, tracker.StepDesign); c != nil && contract.Blocking(c.Output.Findings) {
		return false
	}

	return !designLinesOpen(in.Steps) && !slices.ContainsFunc(in.Changed, func(p string) bool { return unswept(worktree, p) })
}

// designLinesOpen says a code step ended after the last clean design step left design lines.
func designLinesOpen(steps []tracker.Step) bool {
	for k := range slices.Backward(steps) {
		s := &steps[k]

		switch {
		case s.Ended == 0:
		case s.Step == tracker.StepDesign && s.Result == tracker.ResClean:
			return false
		case s.Step == tracker.StepCode && len(s.Output.DesignLines) > 0:
			return true
		}
	}

	return false
}

// unswept says a sweep misses a change of path: a stylesheet, the scene, a kit page or a .tsx with a style attribute.
func unswept(worktree, path string) bool {
	if strings.HasSuffix(path, ".css") || strings.HasPrefix(path, "ui/src/scene/") ||
		strings.HasPrefix(path, "ui/src/pages/kit/") {
		return true
	}

	if !strings.HasSuffix(path, ".tsx") {
		return false
	}

	src, err := os.ReadFile(filepath.Join(worktree, path))
	if errors.Is(err, fs.ErrNotExist) {
		return false
	}

	return err != nil || bytes.Contains(src, []byte("style={"))
}

// noteSwept notes on the issue that its running design step is one the sweep alone would have closed.
func (r *Runner) noteSwept(ctx context.Context, id int64) {
	steps, err := r.t.Steps(ctx, id, 0)
	if err != nil {
		r.sayf("note the swept design step of #%d: %v", id, err)

		return
	}

	for k := range slices.Backward(steps) {
		if st := &steps[k]; st.Step == tracker.StepDesign {
			if st.Ended == 0 {
				r.note(ctx, id, fmt.Sprintf("Design round %d: the sweep found no change and every guard held, so patrol would "+
					"have closed it without the designer. The designer runs.", st.Round))
			}

			return
		}
	}
}

// sweepPrompt hands the designer the sweep's report, or says none exists so the designer runs both commands.
func sweepPrompt(sw *Sweep, err error) string {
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
