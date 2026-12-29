package flow

import (
	"testing"

	"patrol/internal/contract"
	"patrol/internal/tracker"
)

func TestQuickChecksOnDocsUI(t *testing.T) {
	t.Parallel()

	h := issue(&small).changed("docs/ui/kit.md").do(tracker.StepCode, tracker.ResDone)
	expect(t, h, "a docs/ui change is checked quick", func(d Decision) bool {
		return d.Kind == Launch && d.Step == tracker.StepChecks && d.Quick
	})
}

func TestSkippedChecks(t *testing.T) {
	t.Parallel()

	in := &Input{Item: tracker.Item{Kind: tracker.KindIssue, Shape: tracker.Shape{Design: tracker.DesignCheck, Rounds: 3}}, Changed: []string{"ui/src/app.tsx"}}
	if !needsDesign(in) {
		t.Fatal("a ui/ change needs no design check")
	}

	in.Item.Extra.Skips = map[string]string{tracker.StepDesign: "looked at it", tracker.StepReview: "read it"}
	if needsDesign(in) {
		t.Error("a skipped design check is still needed")
	}

	blocked := &tracker.Step{Step: tracker.StepReview, Result: tracker.ResFindings,
		Output: tracker.Output{Findings: []contract.Finding{{Severity: contract.SeverityBlocker, Text: "x"}}}}
	if d := issueAfterCheck(in, blocked); d.Kind == Launch && d.Step == tracker.StepCode {
		t.Errorf("a skipped review's blockers sent the change back: %+v", d)
	}
}
