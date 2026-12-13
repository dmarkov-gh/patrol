package flow

import (
	"slices"

	"patrol/internal/tracker"
)

// reworked sends a move past code older than the card's work back to code, and that or a code launch through a due plan.
func reworked(in *Input, d *Decision) Decision {
	switch {
	case d.Kind == Launch && (d.Step == tracker.StepCode || d.Step == tracker.StepChecks ||
		d.Step == tracker.StepReview || d.Step == tracker.StepDesign):
	case d.Kind == Land:
	case d.Kind == AskUser && d.Ask.Kind == AskFinal:
	default:
		return *d
	}

	for k := range slices.Backward(in.Steps) {
		s := &in.Steps[k]
		if s.Step != tracker.StepCode || s.Result != tracker.ResDone {
			continue
		}

		switch {
		case s.Started >= in.WorkAt:
			return *d
		case in.Item.Shape.Plan && in.PlanAt < in.WorkAt:
			return launch(in, tracker.StepPlan)
		case d.Kind == Launch && d.Step == tracker.StepCode:
			return *d
		default:
			return launch(in, tracker.StepCode)
		}
	}

	return *d
}
