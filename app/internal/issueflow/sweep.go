package issueflow

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"patrol/internal/contract"
	"patrol/internal/engine"
	"patrol/internal/flow"
	"patrol/internal/tracker"
)

// sweepResult is a sweep run outside the tick and its failure.
type sweepResult struct {
	sweep Sweep
	err   error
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

// sweptClean says the design step has nothing to look at: an empty sweep, no mockup, no design lines on the last code,
// no blocker of the last design round and no changed stylesheet.
func sweptClean(in *flow.Input, sw *Sweep) bool {
	if sw == nil || !sw.Empty || in.Item.Shape.Design == tracker.DesignMockup {
		return false
	}

	if c := flow.LastEnded(in.Steps, tracker.StepCode); c != nil && len(c.Output.DesignLines) > 0 {
		return false
	}

	if c := flow.LastEnded(in.Steps, tracker.StepDesign); c != nil && contract.Blocking(c.Output.Findings) {
		return false
	}

	return !slices.ContainsFunc(in.Changed, func(p string) bool { return strings.HasSuffix(p, ".css") })
}

// closeSwept ends the design step clean without a designer session, notes it on the issue and ends the preview.
func (r *Runner) closeSwept(ctx context.Context, in *flow.Input, d *flow.Decision, sw *Sweep) error {
	i := &in.Item
	r.tickHolds = nil

	r.toldMu.Lock()
	delete(r.served, i.ID)
	delete(r.sweeps, i.ID)
	r.toldMu.Unlock()

	return r.StartStep(ctx, i, d, "", &engine.Start{
		Launch: func(ctx context.Context, st *tracker.Step, _ string) error {
			end := tracker.End{Result: tracker.ResClean, Output: tracker.Output{Report: "preview diff and preview shift found no " +
				"change on any route; patrol closed the design step without the designer.\n" + sw.Report}}
			end.Tree, end.Base, _ = r.treeAndBase(ctx, i)

			if _, err := r.t.EndStep(ctx, st.ID, &end); err != nil {
				return fmt.Errorf("close the swept design step: %w", err)
			}

			r.note(ctx, i.ID, fmt.Sprintf("Design round %d closed without the designer: preview diff and preview shift "+
				"found every route the same, nothing shifted, and the issue has no design lines, mockup or open design blocker.",
				st.Round))
			r.stopPreview(ctx, st)
			r.wake()

			return nil
		},
		Failed: r.stopPreview,
	})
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
