package flow

import (
	"testing"

	"patrol/internal/tracker"
)

// pull is an issue of a pull request with a passed GitHub check, taken and not yet reviewed.
func pull() *hist {
	h := issue(&tracker.Shape{Pull: true, Review: tracker.ReviewOpus, Design: tracker.DesignNone, Land: tracker.LandAuto})
	h.in.Pull = &tracker.Pull{Item: 1, Number: 7, Head: "h1", Base: "b1", Check: tracker.PullCheckPassed}

	return h
}

func (h *hist) clean() *hist { return h.do(tracker.StepReview, tracker.ResClean) }

// placed is the reviewed pull request after the user's Accept and patrol's code step.
func placed() *hist {
	return pull().clean().asked(pullOptions(), "Accept").with(func(in *Input) { in.Pull.Accepted = in.Pull.Head }).
		do(tracker.StepCode, tracker.ResDone)
}

func TestNextPull(t *testing.T) {
	t.Parallel()

	const conflict = "docs/a.md"

	stuck := Decision{Kind: AskUser, Ask: &AskSpec{Kind: AskPullStuck}}
	conflicts := func(in *Input) { in.Conflict = []string{conflict} }
	sentBack := func(in *Input) { in.RetryStep, in.RetriedAfter = tracker.StepCode, int64(len(in.Steps)) }

	for _, c := range []struct {
		name string
		h    *hist
		want Decision
	}{
		{"starts with the review", pull(), launches(tracker.StepReview)},
		{"a clean review asks", pull().clean(), Decision{Kind: AskUser, Ask: &AskSpec{Kind: AskPull}}},
		{"nits ask", pull().nits(tracker.StepReview), Decision{Kind: AskUser, Ask: &AskSpec{Kind: AskPull}}},
		{"a check not finished waits", pull().with(func(in *Input) { in.Pull.Check = "running" }).clean(), Decision{Kind: Hold}},
		{"an open question waits", pull().clean().asked(pullOptions(), ""), Decision{Kind: Hold}},
		{"Accept is patrol's code", pull().clean().asked(pullOptions(), "Accept"), launches(tracker.StepCode)},
		{"Refuse closes", pull().clean().asked(pullOptions(), keyRefuse), Decision{Kind: Drop}},
		{"the placed change is checked", placed(), launches(tracker.StepChecks)},
		{"passed checks land", placed().do(tracker.StepChecks, tracker.ResPassed), Decision{Kind: Land}},

		{"blockers", pull().blockers(), stuck},
		{"a lost review reruns once", pull().do(tracker.StepReview, tracker.ResLost), launches(tracker.StepReview)},
		{"a review lost twice", pull().do(tracker.StepReview, tracker.ResLost).do(tracker.StepReview, tracker.ResLost), stuck},
		{"a stopped review", pull().do(tracker.StepReview, tracker.ResStopped), stuck},
		{"a failed GitHub check", pull().with(func(in *Input) { in.Pull.Check = tracker.PullCheckFailed }).clean(), stuck},
		{"a refused file", pull().with(func(in *Input) { in.Pull.Refused = "is a symlink" }).clean(), stuck},
		{"a blocked code step", pull().clean().asked(pullOptions(), "Accept").do(tracker.StepCode, tracker.ResBlocked), stuck},
		{"failed checks", placed().do(tracker.StepChecks, tracker.ResFailed), stuck},
		{"a conflict", placed().do(tracker.StepChecks, tracker.ResPassed).with(conflicts), stuck},
		{"a land sent back", placed().do(tracker.StepChecks, tracker.ResPassed).with(sentBack), stuck},
		{"passed checks of an old accept", placed().do(tracker.StepChecks, tracker.ResPassed).with(func(in *Input) { in.Pull.Head = "h2" }), stuck},

		{"Review again reviews", pull().blockers().asked(pullStuckOptions(tracker.StepReview), "Review again"), launches(tracker.StepReview)},
		{"Retry after the code step places it again", pull().clean().do(tracker.StepCode, tracker.ResBlocked).
			asked(pullStuckOptions(tracker.StepCode), "Retry"), launches(tracker.StepCode)},
		{"Retry checks places it again", placed().do(tracker.StepChecks, tracker.ResFailed).
			asked(pullStuckOptions(tracker.StepChecks), "Retry checks"), launches(tracker.StepCode)},
		{"Retry past a conflict places it again", placed().do(tracker.StepChecks, tracker.ResPassed).with(conflicts).
			asked(pullStuckOptions(tracker.StepChecks), "Retry checks"), launches(tracker.StepCode)},
		{"Refuse of a stuck one closes", placed().do(tracker.StepChecks, tracker.ResFailed).
			asked(pullStuckOptions(tracker.StepChecks), keyRefuse), Decision{Kind: Drop}},
		{"Refuse past a conflict closes", placed().do(tracker.StepChecks, tracker.ResPassed).with(conflicts).
			asked(pullStuckOptions(tracker.StepChecks), keyRefuse), Decision{Kind: Drop}},
		{"Refuse of a land sent back closes", placed().do(tracker.StepChecks, tracker.ResPassed).with(sentBack).
			asked(pullStuckOptions(tracker.StepChecks), keyRefuse), Decision{Kind: Drop}},
		{"a land sent back after its Land answer", placed().do(tracker.StepChecks, tracker.ResPassed).with(sentBack).
			asked(landOptions(&placed().in), keyLand), stuck},
	} {
		got := Next(&c.h.in)
		if got.Kind != c.want.Kind || got.Step != c.want.Step || c.want.Ask != nil && got.Ask.Kind != c.want.Ask.Kind {
			t.Errorf("%s: %+v, want %+v", c.name, got, c.want)
		}

		if got.Step == tracker.StepCode && got.Role != tracker.RolePatrol {
			t.Errorf("%s: code runs as %s", c.name, got.Role)
		}
	}
}
