package engine

import (
	"context"
	"fmt"
	"slices"

	"patrol/internal/contract"
	"patrol/internal/flow"
	"patrol/internal/tracker"
)

// requestTarget is the instruction target a routed finding is filed into.
const requestTarget = "tasks.request"

// RouteAll files one request per finding a part review routed to a repo and sets its id on the finding; one an earlier
// round routed keeps that round's id and is not filed again.
func (r *Engine) RouteAll(ctx context.Context, st *tracker.Step, kind tracker.Kind, out *tracker.Output) {
	if kind != tracker.KindPart || st.Step != tracker.StepReview ||
		!slices.ContainsFunc(out.Findings, func(f contract.Finding) bool { return f.Routed != "" }) {
		return
	}

	steps, err := r.t.AllSteps(ctx, st.Item)
	if err != nil {
		r.Errorf(ctx, "runner-step", err, "#%d %s: routed findings: %v", st.Item, st.Step, err)

		return
	}

	var earlier []contract.Finding

	for i := range steps {
		if s := &steps[i]; s.Step == tracker.StepReview && s.ID != st.ID {
			earlier = append(earlier, s.Output.Findings...)
		}
	}

	for k := range out.Findings {
		f := &out.Findings[k]
		// A `#ID` route is a part's, which needs no request.
		if f.Routed == "" || f.Routed[0] == '#' || f.Instruction != 0 {
			continue
		}

		seen := false

		known := slices.Concat(earlier, out.Findings[:k])
		for n := range known {
			if g := &known[n]; g.Routed != "" && flow.SameRoute(f, g) {
				seen = true

				if g.Instruction != 0 {
					f.Instruction = g.Instruction

					break
				}
			}
		}

		if !seen {
			f.Instruction = r.route(ctx, st, f)
		}
	}
}

// route files the finding as a request of its repo; a refused one goes to the leader.
func (r *Engine) route(ctx context.Context, st *tracker.Step, f *contract.Finding) int64 {
	text := []rune(contract.Lines([]contract.Finding{*f})[0])
	text = text[:min(len(text), contract.MaxInstructionText)]

	id, err := r.asks.Route(ctx, BriefRole(st), tracker.LeaderOf(tracker.KindPart), f.Routed, string(text),
		fmt.Sprintf("From #%d %s, step %s.", st.Item, BriefRole(st), st.Step))
	if err != nil {
		r.instructRefused(ctx, st, requestTarget, string(text), "routed to "+f.Routed, err)
	}

	return id
}
