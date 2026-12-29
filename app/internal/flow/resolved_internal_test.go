package flow

import (
	"slices"
	"testing"

	"patrol/internal/tracker"
)

// resolved is a done code step that resolved a conflict from the current tree into to, with passed checks.
func (h *hist) resolved(to string, files ...string) *hist {
	from := h.in.Tree
	h.in.Tree = to
	h.in.Resolved = &Resolution{Tree: from, Files: files}

	return h.step(tracker.StepCode, tracker.ResDone,
		&tracker.Output{Conflict: []string{"a.go"}, SetAside: from, Repatched: files}).do(tracker.StepChecks, tracker.ResPassed)
}

// designedUI is a change whose review and design rounds are clean.
func designedUI() *hist {
	return issue(&uiM).changed("ui/src/a.tsx", "a.go", "b.go").passed().do(tracker.StepReview, tracker.ResClean).
		do(tracker.StepDesign, tracker.ResClean)
}

// codeRetried is a code retry asked for on the newest step.
func (h *hist) codeRetried() *hist {
	h.in.RetryStep, h.in.RetriedAfter = tracker.StepCode, h.next

	return h
}

func TestResolvedChainNarrowsTheReview(t *testing.T) {
	t.Parallel()

	h := designedUI().resolved("t2", "a.go").resolved("t3", "b.go", "a.go")

	expect(t, h, "the review reads the files of both resolutions", func(d Decision) bool {
		return d.Step == tracker.StepReview && slices.Equal(d.Narrow, []string{"b.go", "a.go"}) && d.Chain == 2
	})

	broken := designedUI().resolved("t2", "a.go")
	broken.in.Steps[len(broken.in.Steps)-2].Output.SetAside = ""
	broken.resolved("t3", "b.go")

	expect(t, broken, "a link without a set-aside lane reviews whole", func(d Decision) bool {
		return d.Step == tracker.StepReview && len(d.Narrow) == 0
	})
}

func TestStewardConflictRetryKeepsTheCarry(t *testing.T) {
	t.Parallel()

	h := designedUI().codeRetried().resolved("t2", "a.go")

	expect(t, h, "the review stays narrowed", func(d Decision) bool {
		return d.Step == tracker.StepReview && slices.Equal(d.Narrow, []string{"a.go"})
	})

	if !resolvedCarry(&h.in, tracker.StepDesign) {
		t.Error("design not carried")
	}
}

func TestResolvedCarryBreaks(t *testing.T) {
	t.Parallel()

	user := designedUI().codeRetried()
	user.in.UserRetriedAfter = user.next
	user.resolved("t2", "a.go")

	steward := designedUI().codeRetried()
	steward.in.UserRetriedAfter = steward.next
	steward.codeRetried().resolved("t2", "a.go")

	comment := designedUI().codeRetried().resolved("t2", "a.go")
	comment.in.Comments = []tracker.Comment{{ID: 1, Author: tracker.AuthorUser, At: 1000}}

	between := designedUI().resolved("t2", "a.go")
	between.in.Tree = "fixed"
	between.do(tracker.StepCode, tracker.ResDone).resolved("t3", "a.go")

	for name, h := range map[string]*hist{
		"user retry":                    user,
		"user retry, then steward":      steward,
		"user comment":                  comment,
		"retry served by a plain round": designedUI().codeRetried().do(tracker.StepCode, tracker.ResDone).resolved("t2", "a.go"),
		"plain code step in the chain":  between,
	} {
		if got, _ := narrowed(&h.in); len(got) > 0 {
			t.Errorf("%s: review narrowed to %v", name, got)
		}

		if resolvedCarry(&h.in, tracker.StepDesign) {
			t.Errorf("%s: design carried", name)
		}
	}
}
