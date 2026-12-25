package flow

import (
	"slices"

	"patrol/internal/tracker"
)

// replanStep is the step that names a code ask's files: the plan, else the groom.
func replanStep(in *Input) string {
	if in.Item.Shape.Plan {
		return tracker.StepPlan
	}

	return tracker.StepGroom
}

// autoReplan returns the files of a code question's needs when patrol replans them itself: all in scope
// (tracker.Extendable, outside the plan), at most tracker.MaxExtraFiles, and not the set an earlier replan already got.
func autoReplan(in *Input, last *tracker.Step) ([]string, bool) {
	needs := last.Output.Needs
	if last.Step != tracker.StepCode || last.Result != tracker.ResQuestion || len(needs) == 0 || len(needs) > tracker.MaxExtraFiles {
		return nil, false
	}

	planned := tracker.PlannedPaths(in.Steps, in.Item.Files)

	for k, p := range needs {
		if !tracker.Extendable(p) || slices.Contains(needs[:k], p) || slices.Contains(planned, p) {
			return nil, false
		}
	}

	if RetryRefused(in, replanStep(in)) != "" || replannedBefore(in, last, needs) {
		return nil, false
	}

	return slices.Clone(needs), true
}

// replannedBefore says an earlier code question with the same needs already had a plan or groom step ended after it
// and before last.
func replannedBefore(in *Input, last *tracker.Step, needs []string) bool {
	for k := range in.Steps {
		q := &in.Steps[k]
		if q.ID >= last.ID || q.Step != tracker.StepCode || q.Result != tracker.ResQuestion || !sameSet(q.Output.Needs, needs) {
			continue
		}

		between := func(s tracker.Step) bool {
			return s.ID > q.ID && s.ID < last.ID && (s.Step == tracker.StepPlan || s.Step == tracker.StepGroom)
		}
		if slices.ContainsFunc(in.Steps, between) || slices.ContainsFunc(groomSteps(in), between) {
			return true
		}
	}

	return false
}

func sameSet(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}

	for _, p := range a {
		if !slices.Contains(b, p) {
			return false
		}
	}

	return true
}
