package flow

import (
	"testing"

	"patrol/internal/tracker"
)

func TestMockupFirst(t *testing.T) {
	t.Parallel()

	h := issue(&major).changed("ui/src/hero.tsx")
	expect(t, h, "the mockup comes before the plan", steps(tracker.StepMockup))
	expect(t, h.do(tracker.StepMockup, tracker.ResDone), "after the mockup", asks(AskMockup))
	expect(t, h.asked(mockupOptions(), keyRework), "a rework of the mockup redraws it", steps(tracker.StepMockup))
	expect(t, h.asked(legacyOptions(mockupOptions()), "Change"), "an old Change on the mockup redraws it", steps(tracker.StepMockup))
	expect(t, h.do(tracker.StepMockup, tracker.ResDone).asked(mockupOptions(), "Approve"), "an approved mockup plans", steps(tracker.StepPlan))
	expect(t, h.replanned(), "the plan then codes", steps(tracker.StepCode))
	expect(t, h.passed().do(tracker.StepReview, tracker.ResClean), "a clean review checks the design", steps(tracker.StepDesign))
	expect(t, h.do(tracker.StepDesign, tracker.ResClean), "the result is shown before landing", asks(AskFinal))
}

// noted answers the mockup ask on the last step with a redraw note of by.
func (h *hist) noted(by string) *hist {
	h.asked(mockupOptions(), keyRework)
	a := &h.in.Asks[len(h.in.Asks)-1]
	a.AnswerText, a.By = "smaller title", by

	return h
}

func TestMockupNotesGoToDesigner(t *testing.T) {
	t.Parallel()

	h := issue(&major).changed("ui/src/hero.tsx").groomed(false)
	for _, by := range []string{tracker.AuthorUser, tracker.AuthorDeputy} {
		expect(t, h.do(tracker.StepMockup, tracker.ResDone).noted(by), by+"'s note redraws with no groom or plan", steps(tracker.StepMockup))
	}

	expect(t, h.do(tracker.StepMockup, tracker.ResDone).asked(mockupOptions(), "Approve"), "the approval grooms the notes",
		steps(tracker.StepGroom))
	expect(t, h.groomed(false), "one plan follows", steps(tracker.StepPlan))
	expect(t, h.replanned(), "then code", steps(tracker.StepCode))

	q := issue(&major).do(tracker.StepMockup, tracker.ResDone).noted(tracker.AuthorUser).do(tracker.StepMockup, tracker.ResQuestion)
	expect(t, q, "a question after a note grooms", steps(tracker.StepGroom))
	expect(t, q.groomed(false), "and the designer draws again", steps(tracker.StepMockup))
	expect(t, q.do(tracker.StepMockup, tracker.ResDone).asked(mockupOptions(), "Approve"), "the read notes groom no more",
		steps(tracker.StepPlan))

	expect(t, issue(&major).do(tracker.StepMockup, tracker.ResQuestion), "a question with no notes goes to the leader",
		func(d Decision) bool { return d.Kind == Leader })
}

func TestSketchMockupAsksApproval(t *testing.T) {
	t.Parallel()

	expect(t, issue(&major).do(tracker.StepMockup, tracker.ResDone), "a recorded sketch mockup is put to the user", asks(AskMockup))
}

func TestSketchMockupApprovedPlans(t *testing.T) {
	t.Parallel()

	approved := func(sh *tracker.Shape) *hist {
		return issue(sh).do(tracker.StepMockup, tracker.ResDone).asked(mockupOptions(), "Approve")
	}

	expect(t, approved(&major), "an approved sketch mockup plans first", steps(tracker.StepPlan))
	expect(t, approved(&major).do(tracker.StepPlan, tracker.ResPlan), "the plan then codes without a new mockup", steps(tracker.StepCode))

	noPlan := tracker.Shape{Review: tracker.ReviewOpus, Rounds: 2, Design: tracker.DesignMockup, Land: tracker.LandAuto}
	expect(t, approved(&noPlan), "a shape with no plan codes", steps(tracker.StepCode))
}

var mockupOnly = tracker.Shape{MockupOnly: true, Review: tracker.ReviewNone, Design: tracker.DesignMockup, Land: tracker.LandAuto}

func closes() func(Decision) bool {
	return func(d Decision) bool { return d.Kind == Done && d.Step == "" }
}

func TestMockupOnlyApprovalSettlesDone(t *testing.T) {
	t.Parallel()

	h := issue(&mockupOnly)
	expect(t, h, "a mockup-only issue draws first", steps(tracker.StepMockup))
	expect(t, h.do(tracker.StepMockup, tracker.ResDone), "the mockup is put to the user", asks(AskMockup))
	expect(t, h.asked(mockupOnlyOptions(), "Approve"), "the approval settles the issue", closes())
}

func TestMockupOnlyReworkRedraws(t *testing.T) {
	t.Parallel()

	h := issue(&mockupOnly).do(tracker.StepMockup, tracker.ResDone).asked(mockupOnlyOptions(), keyRework)
	expect(t, h, "a rework redraws the mockup", steps(tracker.StepMockup))
}

func TestMockupOnlyRedrawAfterApproval(t *testing.T) {
	t.Parallel()

	h := issue(&mockupOnly).do(tracker.StepMockup, tracker.ResDone).asked(mockupOnlyOptions(), "Approve")
	expect(t, h.groomed(false), "an amend without redraw still closes", closes())
	expect(t, h.groomed(true), "an amend with redraw draws again", steps(tracker.StepMockup))
}

func TestMockupOnlyAskSaysItCloses(t *testing.T) {
	t.Parallel()

	label := func(h *hist) string {
		d := Next(&h.in)
		if d.Ask == nil {
			t.Fatalf("no ask: %+v", d)
		}

		return d.Ask.Options[0].Label
	}

	only := issue(&mockupOnly).do(tracker.StepMockup, tracker.ResDone)
	if got := label(only); got != "Approve the mockup and close the issue" {
		t.Errorf("mockup-only label %q", got)
	}

	plain := issue(&major).changed("ui/src/hero.tsx").do(tracker.StepPlan, tracker.ResPlan).do(tracker.StepMockup, tracker.ResDone)
	if got := label(plain); got != "Approve the mockup and write the code" {
		t.Errorf("plain label %q", got)
	}
}
