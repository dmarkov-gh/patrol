package flow

import (
	"fmt"
	"slices"
	"strings"

	"patrol/internal/tracker"
)

// checksStale says no checks round of this attempt passed on this tree and base.
func checksStale(in *Input) bool { return PassedChecks(in) == nil }

// PassedChecks is the newest checks step passed on this tree and base with no leader retry text after it; nil for none.
func PassedChecks(in *Input) *tracker.Step {
	for k := len(in.Steps) - 1; k >= 0; k-- {
		c := &in.Steps[k]
		if c.Step == tracker.StepChecks && c.Result == tracker.ResPassed && !c.Output.Quick && c.Tree == in.Tree &&
			c.Base == in.Base && c.ID > in.ChecksRetriedAfter {
			return c
		}
	}

	return nil
}

// quick is a checks launch for the quick set.
func quick(in *Input) Decision {
	d := launch(in, tracker.StepChecks)
	d.Quick = true

	return d
}

// quickDue says the done code step last still owes its quick checks: it changed app/ (docs aside), .claude/, page or
// docs/ui/ files, no full pass stands on this tree and no quick round ran since.
func quickDue(in *Input, last *tracker.Step) bool {
	if in.Carried || PassedChecks(in) != nil {
		return false
	}

	if !slices.ContainsFunc(in.Changed, func(p string) bool {
		return strings.HasPrefix(p, "app/") && !strings.HasSuffix(p, ".md") ||
			strings.HasPrefix(p, ".claude/") || strings.HasPrefix(p, "ui/") || strings.HasPrefix(p, "docs/ui/")
	}) {
		return false
	}

	return !slices.ContainsFunc(in.Steps, func(s tracker.Step) bool {
		return s.Step == tracker.StepChecks && s.Output.Quick && s.ID > last.ID
	})
}

func issueAfterChecks(in *Input, last *tracker.Step) Decision {
	if last.Result == tracker.ResPassed {
		return issueReviewNext(in)
	}

	if last.Result == tracker.ResBlocked {
		return checksBlocked(in, last)
	}

	if d, ok := mainRed(in, last); ok {
		return d
	}

	if d, ok := tooManyFails(in); ok {
		return d
	}

	if n := in.limits().CheckFails; fullFailsInRow(in) >= n {
		return Decision{Kind: Leader, Reason: fmt.Sprintf("full checks failed %d times in a row", n)}
	}

	return launch(in, tracker.StepCode)
}

// checksBlocked reruns checks that could not run, a timeout among them, once; the second in a row goes to the leader.
// The coder never hears of them: the change did not fail.
func checksBlocked(in *Input, last *tracker.Step) Decision {
	if most := in.limits().ChecksBlocked; blockedInRow(sinceAnswer(in), tracker.StepChecks) >= most {
		times := "twice"
		if most != DefaultLimits().ChecksBlocked {
			times = fmt.Sprintf("%d times", most)
		}

		return Decision{Kind: Leader, Reason: "checks could not run " + times + " in a row: " + last.Output.Report}
	}

	if last.Output.Quick {
		return quick(in)
	}

	return launch(in, tracker.StepChecks)
}

// blockedInRow is how many of the newest rounds of a step ended blocked, counting back to one that did not.
func blockedInRow(steps []tracker.Step, step string) int {
	n := 0

	for k := range slices.Backward(steps) {
		if steps[k].Step != step {
			continue
		}

		if steps[k].Result != tracker.ResBlocked {
			break
		}

		n++
	}

	return n
}

// mainRed is the move after checks that failed as main does: the issue holds only while its worktree sits on the red
// commit, else they rerun.
func mainRed(in *Input, last *tracker.Step) (Decision, bool) {
	switch {
	case last.Output.MainRed == "":
		return Decision{}, false
	case in.Behind || in.Base != last.Output.MainRed:
		return launch(in, tracker.StepChecks), true
	}

	return Decision{Kind: Hold, Reason: ReasonMainRed}, true
}
