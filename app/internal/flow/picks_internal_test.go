package flow

import (
	"fmt"
	"testing"

	"patrol/internal/tracker"
)

func TestPicksOnlyRework(t *testing.T) {
	t.Parallel()

	for picksOnly, want := range map[bool]string{true: tracker.StepCode, false: tracker.StepGroom} {
		h := issue(&medium).do(tracker.StepPlan, tracker.ResPlan)
		h.in.Base = "b1"
		h.passed().do(tracker.StepReview, tracker.ResClean).asked(finalOptions(false, false, false), keyRework)

		a := &h.in.Asks[len(h.in.Asks)-1]
		a.AnswerText, a.PicksOnly = "Fix these findings:\n- rename", picksOnly

		expect(t, h, fmt.Sprintf("picks only %t", picksOnly), launchesStep(want))

		if picksOnly {
			expect(t, h.passed(), "the review after a picks-only Rework", func(d Decision) bool {
				return d.Step == tracker.StepReview && d.Delta != nil && d.Delta.Whole == ""
			})
		}
	}
}
