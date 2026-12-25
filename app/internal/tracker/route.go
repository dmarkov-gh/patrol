package tracker

import (
	"cmp"
	"slices"
)

// Route step statuses.
const (
	RouteDone    = "done"
	RouteCurrent = "current"
	RouteSkipped = "skipped"
	RouteTodo    = "todo"
)

// Board columns of parts and reviews.
const (
	ColTodo      = "todo"
	ColWork      = "work"
	ColYours     = "yours"
	ColMR        = "mr"
	ColRollout   = "rollout"
	ColDone      = "done"
	ColNew       = "new"
	ColReviewing = "reviewing"
	ColPick      = "pick"
	ColCommented = "commented"
	ColAuthor    = "author"
	ColVerdict   = "verdict"
)

// RouteInfo is every step a kind's route may run, in order.
type RouteInfo struct {
	Kind  Kind     `json:"kind"`
	Steps []string `json:"steps"`
}

// RouteStep is one step of an item's route and how far the item got.
type RouteStep struct {
	Step   string `json:"step"`
	Status string `json:"status"`
}

func routes() []RouteInfo {
	return []RouteInfo{
		{Kind: KindIssue, Steps: []string{StepTriage, StepGroom, StepPlan, StepMockup, StepCode, StepReview, StepDesign, StepChecks}},
		{Kind: KindPart, Steps: []string{StepPlan, StepCode, StepChecks, StepReview, StepMake, StepDraft, StepTest, StepShip,
			StepCI, StepTeamReview, StepMerged, StepRollout}},
		{Kind: KindReview, Steps: []string{StepReview, StepRefute, StepEdit, StepPost}},
	}
}

func fullRoute(kind Kind) []string {
	for _, r := range routes() {
		if r.Kind == kind {
			return r.Steps
		}
	}

	return nil
}

// shapeRoute is the kind's route in the order the shape runs it.
func shapeRoute(kind Kind, sh *Shape) []string {
	if kind == KindIssue && sh.Pull {
		return []string{StepReview, StepCode, StepChecks}
	}

	return fullRoute(kind)
}

// Route is the steps the shape runs of the kind's route, in order.
func Route(kind Kind, sh *Shape) []string {
	return slices.DeleteFunc(slices.Clone(shapeRoute(kind, sh)), func(step string) bool { return skipped(kind, sh, step) })
}

func skipped(kind Kind, sh *Shape, step string) bool {
	return map[string]bool{
		StepPlan:       !sh.Plan,
		StepMockup:     sh.Design != DesignMockup,
		StepDesign:     sh.MockupOnly || cmp.Or(sh.Design, DesignNone) == DesignNone,
		StepCode:       sh.MockupOnly,
		StepChecks:     sh.MockupOnly,
		StepReview:     kind != KindReview && cmp.Or(sh.Review, ReviewNone) == ReviewNone,
		StepTeamReview: !sh.TeamReview,
		StepRollout:    !sh.Rollout,
		StepMake:       !sh.Make,
		StepTest:       !sh.Test,
		StepRefute:     cmp.Or(sh.Level, LevelReview) == LevelReview,
	}[step]
}

// PartSkippable says the user may skip a part's step; the others, draft included, are mandatory.
func PartSkippable(step string) bool {
	return slices.Contains(PartSkipSteps(), step)
}

// PartSkipSteps lists the steps PartSkippable accepts.
func PartSkipSteps() []string {
	return []string{StepReview, StepTest, StepMake, StepCI, StepTeamReview, StepRollout}
}

// SkipShape turns off the shape flag that runs a skippable step; ci has none.
func SkipShape(sh *Shape, step string) {
	switch step {
	case StepReview:
		sh.Review = ReviewNone
	case StepDesign:
		sh.Design = DesignNone
	case StepMake:
		sh.Make = false
	case StepTest:
		sh.Test = false
	case StepTeamReview:
		sh.TeamReview = false
	case StepRollout:
		sh.Rollout = false
	}
}

// Answering says a step is a reviewer's answer to a comment or the editor's pass over it.
func Answering(step string) bool { return step == StepAnswer || step == StepAnswerEdit }

// WithoutAnswers is the steps but the answers to comments, which are no move of the route.
func WithoutAnswers(steps []Step) []Step {
	return slices.DeleteFunc(slices.Clone(steps), func(s Step) bool { return Answering(s.Step) })
}

// RouteOf is the kind's route with how far the item got: steps before the current one done, the rest to do; a done item
// has run every step. Current is the newest step, an asking part's open ask step instead.
func RouteOf(kind Kind, sh *Shape, state State, steps []Step, asks []Ask) []RouteStep {
	full := shapeRoute(kind, sh)
	steps = WithoutAnswers(steps)
	asked := askedStepOf(kind, state, asks)
	at := currentAt(full, steps, asked)

	out := make([]RouteStep, 0, len(full))

	for k, step := range full {
		rs := RouteStep{Step: step, Status: RouteTodo}

		switch {
		case routeSkipped(kind, sh, step, steps):
			rs.Status = RouteSkipped
		case step == StepTest && asked != "" && testAhead(steps):
		case state == StateDone || state == StateLanded || k < at:
			rs.Status = RouteDone
		case k == at && settled(state):
			rs.Status = RouteDone
		case k == at:
			rs.Status = RouteCurrent
		}

		out = append(out, rs)
	}

	return out
}

// testAhead says no test step follows the newest code step.
func testAhead(steps []Step) bool {
	for k := range slices.Backward(steps) {
		switch steps[k].Step {
		case StepTest:
			return false
		case StepCode:
			return true
		}
	}

	return true
}

// currentAt is the index in full of the asked step, else of the newest step; -1 for none.
func currentAt(full []string, steps []Step, asked string) int {
	if at := slices.Index(full, asked); at >= 0 {
		return at
	}

	if len(steps) == 0 {
		return -1
	}

	return slices.Index(full, steps[len(steps)-1].Step)
}

func askedStepOf(kind Kind, state State, asks []Ask) string {
	if kind != KindPart || state != StateAsking {
		return ""
	}

	return askedStep(asks)
}

// askedStep is the route step the newest open ask waits on: ship for an ActShip option, team-review for ActPost; else "".
func askedStep(asks []Ask) string {
	for k := range slices.Backward(asks) {
		if asks[k].Answered != 0 {
			continue
		}

		for _, o := range asks[k].Options {
			switch o.Action {
			case ActShip:
				return StepShip
			case ActPost:
				return StepTeamReview
			}
		}
	}

	return ""
}

// routeSkipped keeps an issue's step the shape leaves out but that ran, as a raised review does.
func routeSkipped(kind Kind, sh *Shape, step string, steps []Step) bool {
	if kind == KindIssue && slices.ContainsFunc(steps, func(s Step) bool { return s.Step == step }) {
		return false
	}

	return skipped(kind, sh, step) || foreignSkipped(kind, step, steps)
}

// foreignSkipped says the newest ship pushed off GitLab, leaving the steps GitLab events end to the user.
func foreignSkipped(kind Kind, step string, steps []Step) bool {
	if kind != KindPart || !slices.Contains([]string{StepCI, StepTeamReview, StepMerged, StepRollout}, step) {
		return false
	}

	for k := range slices.Backward(steps) {
		if s := &steps[k]; s.Step == StepShip {
			return s.Result == ResPushed && s.Output.Foreign
		}
	}

	return false
}

// ColumnOf is the board column of a part or a review; "" for an issue, whose columns the page sorts.
func ColumnOf(c *ItemView) string {
	switch c.Kind {
	case KindPart:
		return partColumn(c)
	case KindReview:
		return reviewColumn(c)
	case KindIssue:
	}

	return ""
}

func newest(steps []Step) *Step {
	if len(steps) == 0 {
		return nil
	}

	return &steps[len(steps)-1]
}

func partColumn(c *ItemView) string {
	switch c.State { //nolint:exhaustive // the other states are work
	case StateDone, StateWontfix:
		return ColDone
	case StateNew, StateWaiting:
		if c.State == StateNew || c.Waiting.Reason == WaitDep {
			return ColTodo
		}

		if c.Waiting.Reason == WaitFeature || c.Waiting.Reason == WaitDevkube || c.Waiting.Reason == WaitDeferred {
			return stepColumn(newest(c.Steps))
		}

		return ColYours
	case StateAsking:
		return ColYours
	}

	return stepColumn(newest(c.Steps))
}

// stepColumn is the column of a part in work by its newest step.
func stepColumn(s *Step) string {
	switch {
	case s == nil:
		return ColWork
	case s.Step == StepRollout || s.Step == StepMerged && s.Ended != 0:
		return ColRollout
	case slices.Contains([]string{StepCI, StepTeamReview, StepMerged, StepPost}, s.Step),
		s.Step == StepShip && s.Result == ResPushed:
		return ColMR
	}

	return ColWork
}

// waitingReviewColumn is the column of a review waiting for the reason.
func waitingReviewColumn(reason string) string {
	switch reason {
	case WaitAuthor:
		return ColAuthor
	case WaitMR:
		return ColNew
	case WaitUserAction:
		return ColPick
	}

	return ColCommented
}

func reviewColumn(c *ItemView) string {
	switch c.State { //nolint:exhaustive // the other states are work
	case StateNew:
		return ColNew
	case StateAsking:
		return ColPick
	case StateWaiting:
		return waitingReviewColumn(c.Waiting.Reason)
	case StateDone, StateWontfix:
		return ColVerdict
	}

	if s := newest(WithoutAnswers(c.Steps)); s != nil && s.Step == StepPost && s.Ended != 0 {
		return ColCommented
	}

	return ColReviewing
}
