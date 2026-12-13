package flow

import (
	"fmt"
	"slices"

	"patrol/internal/tracker"
)

// Intake is a new issue's next move from its first attempt's triage and groom steps, oldest first, and a rerun asked
// after step id after: the steward triages, the lead grooms what it accepted, and what the lead sends back returns to it.
func Intake(steps []tracker.Step, retry string, after int64, sentBack int) Decision {
	own := intakeSteps(steps)

	if openStep(own) >= 0 {
		return Decision{Kind: Hold, Reason: reasonRuns}
	}

	rerun := (retry == tracker.StepTriage || retry == tracker.StepGroom) &&
		!slices.ContainsFunc(own, func(s tracker.Step) bool { return s.ID > after })

	switch {
	case rerun:
		return intakeLaunch(retry)
	case len(own) == 0:
		return intakeLaunch(tracker.StepTriage)
	}

	return afterIntake(own, sentBack)
}

func intakeSteps(steps []tracker.Step) []tracker.Step {
	var own []tracker.Step

	for k := range steps {
		if s := &steps[k]; s.Attempt == 0 && (s.Step == tracker.StepTriage || s.Step == tracker.StepGroom) {
			own = append(own, *s)
		}
	}

	return own
}

func afterIntake(own []tracker.Step, sentBack int) Decision {
	last := &own[len(own)-1]

	switch last.Result {
	case tracker.ResStopped:
		return Decision{Kind: Leader, Reason: last.Step + " stopped"}
	case tracker.ResLost:
		if n := len(own); n >= 2 && own[n-2].Step == last.Step && own[n-2].Result == tracker.ResLost {
			return Decision{Kind: Leader, Reason: last.Step + " gave no result twice"}
		}

		return intakeLaunch(last.Step)
	case tracker.ResAccept:
		return intakeLaunch(tracker.StepGroom)
	case tracker.ResBack:
		return afterBack(own, last, sentBack)
	case tracker.ResWontfix:
		return Decision{Kind: AskUser, Ask: &AskSpec{Kind: AskTriage, Step: last.ID, Options: TriageOptions(last.Step)},
			Reason: last.Output.Report}
	}

	return Decision{Kind: Hold, Reason: "settled by " + last.Step}
}

// afterBack is the move after a groom's back: one that waited on deps regrooms, a bare one of older grooms goes to
// triage until sentBack of them hand it to the steward.
func afterBack(own []tracker.Step, last *tracker.Step, sentBack int) Decision {
	switch {
	case len(last.Output.Deps) > 0:
		return intakeLaunch(tracker.StepGroom)
	case plainBacks(own) >= sentBack:
		return Decision{Kind: Leader, Reason: fmt.Sprintf("the lead sent it back %d times: %s", sentBack, last.Output.Report)}
	}

	return intakeLaunch(tracker.StepTriage)
}

// plainBacks counts the send-backs that named no issue to wait for.
func plainBacks(own []tracker.Step) int {
	n := 0

	for k := range own {
		if own[k].Result == tracker.ResBack && len(own[k].Output.Deps) == 0 {
			n++
		}
	}

	return n
}

func intakeLaunch(step string) Decision {
	return Decision{Kind: Launch, Step: step, Role: roleOf(step)}
}
