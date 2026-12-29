package flow

import (
	"fmt"
	"slices"
	"strings"

	"patrol/internal/contract"
	"patrol/internal/tracker"
)

// AskSage ends the leader's reason when the ladder wants the sage's view before the user's.
const AskSage = "ask the sage"

const (
	rungLeader = 1
	rungSage   = 2
)

// retryDue says a leader's retry waits that no step has started since.
func retryDue(in *Input) bool {
	return in.RetryStep != "" && !slices.ContainsFunc(in.Steps, func(s tracker.Step) bool { return s.ID > in.RetriedAfter })
}

// rerunDue is retryDue, or a retry of plan that only conflict code steps ran past.
func rerunDue(in *Input) bool {
	if retryDue(in) {
		return true
	}

	k := slices.IndexFunc(in.Steps, func(s tracker.Step) bool { return s.ID > in.RetriedAfter })

	// k 0 is a retry an earlier attempt's card was given.
	return in.RetryStep == tracker.StepPlan && len(in.Conflict) == 0 && k > 0 &&
		!slices.ContainsFunc(in.Steps[k:], func(s tracker.Step) bool { return s.Step != tracker.StepCode })
}

// openStep is the index of a step still running, -1 for none.
func openStep(steps []tracker.Step) int {
	return slices.IndexFunc(steps, func(s tracker.Step) bool { return s.Ended == 0 })
}

// atConflict sends an unresolved conflict to the coder, again after a groom answered its block; else a coder that left
// it, or a step that died, goes to the steward. A mockup is put to the user first.
func atConflict(in *Input, last *tracker.Step, retry bool) (Decision, bool) {
	if retry {
		return launch(in, tracker.StepCode), true
	}

	if d, ok := afterFailure(in, last); ok && d.Kind == Leader {
		return d, true
	}

	if d, ok := conflictCapped(in, last); ok {
		return d, true
	}

	switch {
	case last.Step == tracker.StepMockup:
		return Decision{}, false
	case last.Step != tracker.StepCode:
		return launch(in, tracker.StepCode), true
	case last.Result == tracker.ResBlocked:
		return conflictBlocked(in, last), true
	case last.Result == tracker.ResDone || last.Result == tracker.ResLost:
		return launch(in, tracker.StepCode), true
	}

	return Decision{}, false
}

func conflictBlocked(in *Input, last *tracker.Step) Decision {
	if groomedAfter(in, last) {
		return launch(in, tracker.StepCode)
	}

	reason := "conflict left unresolved in " + strings.Join(in.Conflict, ", ")
	if last.Output.Report != "" {
		reason += "; coder blocked: " + last.Output.Report
	}

	return Decision{Kind: Leader, Reason: reason}
}

// conflictCodeRounds is how many unaccepted code rounds a conflict with main gets since the last answer or retry.
const conflictCodeRounds = 2

// unacceptedResolutions counts conflict code steps that neither a non-blocking review nor passed checks followed
// before the next code step.
func unacceptedResolutions(steps []tracker.Step) int {
	n, open := 0, false

	for k := range steps {
		switch s := &steps[k]; {
		case s.Step == tracker.StepCode:
			open = len(s.Output.Conflict) > 0
			if open {
				n++
			}
		case open && (s.Step == tracker.StepReview && verdict(s) && !blocking(s) ||
			s.Step == tracker.StepChecks && s.Result == tracker.ResPassed):
			n, open = n-1, false
		}
	}

	return n
}

// conflictCapped hands a conflict to the leader after conflictCodeRounds resolved ones; left markers keep their reason.
func conflictCapped(in *Input, last *tracker.Step) (Decision, bool) {
	if last.Step == tracker.StepCode && last.Result == tracker.ResBlocked {
		return Decision{}, false
	}

	n := unacceptedResolutions(sinceAnswer(in))
	if n < conflictCodeRounds {
		return Decision{}, false
	}

	return Decision{Kind: Leader, Reason: fmt.Sprintf("main conflicted again after %d resolved rounds, now in %s; "+
		"`retry code` resolves it once more", n, strings.Join(in.Conflict, ", "))}, true
}

// afterFailure handles a step patrol stopped or found dead.
func afterFailure(in *Input, last *tracker.Step) (Decision, bool) {
	switch last.Result {
	case tracker.ResStopped:
		return Decision{Kind: Leader, Reason: last.Step + " stopped"}, true
	case tracker.ResLost:
		if n := len(in.Steps); n >= 2 && in.Steps[n-2].Step == last.Step && in.Steps[n-2].Result == tracker.ResLost {
			return Decision{Kind: Leader, Reason: last.Step + " gave no result twice"}, true
		}

		return launch(in, last.Step), true
	}

	return Decision{}, false
}

// tooManyFails hands checks that failed CheckFails times in a row since the last answer or retry to the leader.
func tooManyFails(in *Input) (Decision, bool) {
	if n := in.limits().CheckFails; failsInRow(sinceAnswer(in), tracker.StepChecks) >= n {
		return Decision{Kind: Leader, Reason: fmt.Sprintf("checks failed %d times in a row", n)}, true
	}

	return Decision{}, false
}

// fullFailsInRow is failsInRow for full checks, counted across quick rounds, answered Lands and patrol's own retries.
func fullFailsInRow(in *Input) int {
	across := *in
	across.RetriedAfter = in.OthersRetriedAfter
	across.Asks = slices.DeleteFunc(slices.Clone(in.Asks), func(a tracker.Ask) bool { return answerAction(&a) == tracker.ActLand })

	full := slices.DeleteFunc(slices.Clone(sinceAnswer(&across)), func(s tracker.Step) bool { return s.Output.Quick })

	return failsInRow(full, tracker.StepChecks)
}

// failsInRow is how many of the newest rounds of a step failed, counting back to one that did not; a round that failed
// as main did or could not run counts for neither.
func failsInRow(steps []tracker.Step, step string) int {
	fails := 0

	for k := range slices.Backward(steps) {
		if steps[k].Step == step && steps[k].Output.MainRed == "" && steps[k].Result != tracker.ResBlocked {
			if steps[k].Result != tracker.ResFailed {
				break
			}

			fails++
		}
	}

	return fails
}

// blockerCaps is how often a check's blocker rounds reached limit since the user last answered; atCap says the newest
// round reached it.
func blockerCaps(in *Input, step string, limit int) (caps int, atCap bool) {
	run := 0

	rounds := checkRounds(since(in, false), step, 0, func(*tracker.Step) bool { return true })
	for k := range rounds {
		atCap = false

		if !blocking(&rounds[k]) {
			run = 0

			continue
		}

		run++
		if run >= limit {
			caps, run, atCap = caps+1, 0, true
		}
	}

	return caps, atCap
}

// ladder climbs from blocked rounds: the coder until the rounds run out, then the leader, then the leader with the
// sage, then the user.
func ladder(in *Input, last *tracker.Step) Decision {
	limit := in.roundsFor(last.Step).blocked

	caps, atCap := blockerCaps(in, last.Step, limit)
	if !atCap {
		return launch(in, tracker.StepCode)
	}

	reason := stillBlocked(last.Step, limit, last.Output.Findings)

	switch caps {
	case rungLeader:
		return Decision{Kind: Leader, Reason: reason}
	case rungSage:
		return Decision{Kind: Leader, Reason: reason + "; " + AskSage}
	}

	return Decision{Kind: AskUser, Ask: &AskSpec{Kind: AskBlocked, Step: last.ID, Options: blockedOptions()},
		Dispute: contract.Only(last.Output.Findings, contract.SeverityBlocker)}
}

// disputeLadder climbs from an issue's blocked rounds: the coder until the rounds run out, then the lead's dispute
// amend, then the leader.
func disputeLadder(in *Input, last *tracker.Step) Decision {
	n := blockerRounds(in, last.Step)
	if n < in.roundsFor(last.Step).blocked {
		return launch(in, tracker.StepCode)
	}

	if !groomedAfter(in, last) {
		d := amend()
		d.Reason, d.Dispute = ReasonDispute, contract.Only(last.Output.Findings, contract.SeverityBlocker)

		return d
	}

	return Decision{Kind: Leader, Reason: stillBlocked(last.Step, n, last.Output.Findings) + "; " + KeptCard}
}

// stillBlocked names the paths when plan-check blockers are all that holds the step: a retry of code cannot clear them.
func stillBlocked(step string, rounds int, findings []contract.Finding) string {
	reason := fmt.Sprintf("%s still blocked after %d rounds", step, rounds)

	if paths := contract.PlanOnly(findings); len(paths) > 0 {
		reason += fmt.Sprintf("; only plan-check blockers (%s): retry plan with these paths in text, or retry code to revert them",
			strings.Join(paths, ", "))
	}

	return reason
}

// capReason is the steward's hand-over at the first cap: what continues the rounds and what takes the change as it is.
func capReason(check string, rounds int) string {
	return capRounds(check, rounds) + "; `retry` continues them, `accept` takes the change as it stands"
}

func capRounds(check string, rounds int) string {
	return fmt.Sprintf("%s reached %d rounds", check, rounds)
}

// RetryRefused says why a retry of step is refused, "" when it is allowed: at RoundsUser rounds only the user
// continues or accepts, so the check and the steps that answer its blockers stay as they are.
func RetryRefused(in *Input, step string) string {
	if in.Item.Kind != tracker.KindIssue {
		return ""
	}

	if in.Item.Shape.Pull {
		return pullRetryRefused(step)
	}

	for _, check := range []string{tracker.StepReview, tracker.StepDesign} {
		rounds := roundsOf(in, check)
		if len(rounds) < in.roundsFor(check).user {
			continue
		}

		answers := step == tracker.StepCode || step == tracker.StepPlan || step == tracker.StepGroom

		if step == check || answers && contract.Blocking(rounds[len(rounds)-1].Output.Findings) {
			return fmt.Sprintf("%s reached %d rounds: only the user continues or accepts", check, len(rounds))
		}
	}

	return ""
}
