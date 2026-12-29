package flow

import (
	"strings"
	"testing"

	"patrol/internal/contract"
	"patrol/internal/tracker"
)

func TestReviewFindingsThenDesign(t *testing.T) {
	t.Parallel()

	designBlocker := func(h *hist) *hist {
		return h.step(tracker.StepDesign, tracker.ResFindings, &tracker.Output{Findings: capBlocker})
	}
	reviews := map[string]func(*hist) *hist{
		"blocker": func(h *hist) *hist { return h.blockers() },
		"should":  func(h *hist) *hist { return h.shoulds(tracker.StepReview) },
	}
	designs := map[string]func(*hist) *hist{
		"clean":   func(h *hist) *hist { return h.do(tracker.StepDesign, tracker.ResClean) },
		"nits":    func(h *hist) *hist { return h.nits(tracker.StepDesign) },
		"shoulds": func(h *hist) *hist { return h.shoulds(tracker.StepDesign) },
		"blocker": designBlocker,
	}

	for review, reviewed := range reviews {
		for design, designed := range designs {
			h := reviewed(capped(&capShape).passed())
			expect(t, h, "a review "+review+" goes to design", launchesStep(tracker.StepDesign))
			expect(t, designed(h), "then with design "+design+" to code", launchesStep(tracker.StepCode))
			expect(t, h.passed(), "then to a new review", launchesStep(tracker.StepReview))
		}
	}

	with := func(h *hist, change func(*Input)) *hist {
		change(&h.in)

		return h
	}
	blocked := func() *hist { return capped(&capShape).passed().blockers() }

	for name, c := range map[string]struct {
		h  *hist
		ok func(Decision) bool
	}{
		"a review at its dispute": {issue(&capShape1).changed("ui/src/a.tsx").passed().blockers(),
			func(d Decision) bool { return d.Reason == ReasonDispute }},
		"a review at the steward cap": {capped(&capShape).cycles(3), handsOver("review reached 3 rounds")},
		"a failed page":               {with(blocked(), func(in *Input) { in.PageFailed = true }), launchesStep(tracker.StepCode)},
		"a clean review with a failed page": {with(capped(&capShape).passed().do(tracker.StepReview, tracker.ResClean),
			func(in *Input) { in.PageFailed = true }), launchesStep(tracker.StepDesign)},
		"a retried code step": {blocked().retried(), launchesStep(tracker.StepCode)},
		"a card changed after the review": {with(blocked(), func(in *Input) { in.CardAt = lastEndedAt(&hist{in: *in}) }),
			launchesStep(tracker.StepCode)},
		"a skipped design": {with(blocked(), func(in *Input) {
			in.Item.Extra.Skips = map[string]string{tracker.StepDesign: "looked at it"}
		}), launchesStep(tracker.StepCode)},
		"no design needed": {capped(&capShape).changed("a.go").passed().blockers(), launchesStep(tracker.StepCode)},
		"a design at its cap": {designBlocker(designBlocker(designBlocker(capped(&capShape).passed()))).retried().passed().blockers(),
			launchesStep(tracker.StepCode)},
	} {
		if got := Next(&c.h.in); !c.ok(got) {
			t.Errorf("%s: %+v", name, got)
		}
	}
}

func TestIssueDesignShouldSendsBackOnce(t *testing.T) {
	t.Parallel()

	reviewed := func(h *hist) *hist { return h.passed().do(tracker.StepReview, tracker.ResClean) }
	start := func() *hist { return reviewed(issue(&uiM).changed("ui/src/a.tsx")) }

	h := start().shoulds(tracker.StepDesign)
	expect(t, h, "design shoulds go to code", launchesStep(tracker.StepCode))

	h.passed()

	if d := deltaOf(&h.in); d == nil || !strings.Contains(d.Back, contract.Lines(h.in.Steps[3].Output.Findings)[0]) {
		t.Errorf("delta %+v, want the design shoulds as the reason code ran again", d)
	}

	skipped := start().shoulds(tracker.StepDesign)
	skipped.in.Item.Extra.Skips = map[string]string{tracker.StepDesign: "looked at it"}

	for name, land := range map[string]*hist{
		"design shoulds the second time": reviewed(h).shoulds(tracker.StepDesign),
		"design nits":                    start().nits(tracker.StepDesign),
		"a skipped design's shoulds":     skipped,
	} {
		if !landsNext(land) {
			t.Errorf("%s: %+v, want the land", name, Next(&land.in))
		}
	}
}

// A stopped design that goes on after a retry or an answer keeps the count the review's shoulds ended with.
func TestReviewShouldsKeepCountPastDesign(t *testing.T) {
	t.Parallel()

	for name, resume := range map[string]func(*hist){
		"retry": func(h *hist) {
			h.do(tracker.StepDesign, tracker.ResBlocked)
			h.in.RetryStep, h.in.RetriedAfter = tracker.StepDesign, h.next
			h.in.RetrySeq++
		},
		"answer": func(h *hist) {
			h.do(tracker.StepDesign, tracker.ResQuestion).asked(QuestionOptions([]tracker.Option{{Key: "yes"}}), "yes")
		},
	} {
		within := capped(&capShape).passed().shoulds(tracker.StepReview)
		resume(within)
		expect(t, within.do(tracker.StepDesign, tracker.ResClean), name+" within should_rounds", launchesStep(tracker.StepCode))

		past := capped(&capShape).passed().shoulds(tracker.StepReview).passed().shoulds(tracker.StepReview)
		expect(t, past, name+": shoulds past should_rounds go to design", launchesStep(tracker.StepDesign))
		resume(past)
		past.do(tracker.StepDesign, tracker.ResClean)

		if !landsNext(past) {
			t.Errorf("%s past should_rounds: %+v, want the land", name, Next(&past.in))
		}
	}
}

// capShape1 is capShape with one review round before the dispute.
var capShape1 = tracker.Shape{Review: tracker.ReviewOpus, Rounds: 1, Design: tracker.DesignCheck, Land: tracker.LandAuto}

func landsNext(h *hist) bool {
	d := Next(&h.in)

	return d.Kind == Land || d.Kind == AskUser && d.Ask.Kind == AskFinal
}
