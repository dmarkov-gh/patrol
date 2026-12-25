package flow

import (
	"slices"

	"patrol/internal/contract"
	"patrol/internal/tracker"
)

const (
	keyRefuse = "Refuse"

	reasonPullGone  = "its pull request has no record"
	reasonPullCheck = "waits for the pull request's check on GitHub"
)

// nextPull is the move of an issue that lands a pull request: a review of its diff, the user's decision, patrol's code
// step, checks and the land. A failure of any of them is the user's question.
func nextPull(in *Input) Decision {
	if in.Pull == nil {
		return Decision{Kind: Hold, Reason: reasonPullGone}
	}

	last := LastEnded(in.Steps, "")
	if last == nil {
		return pullReview(in)
	}

	retry := ""
	if retryDue(in) {
		retry = in.RetryStep
	}

	switch {
	case retry == tracker.StepReview:
		return pullReview(in)
	case retry == tracker.StepChecks && pullPlaced(in):
		return pullChecks(in)
	}

	a := askOf(in, last)
	if a != nil && a.AnswerKey == tracker.AnswerClosed {
		a = nil
	}

	// The mark of a land or a move onto main that failed stands over a Land already answered.
	if sentBack := retry == tracker.StepCode || len(in.Conflict) > 0; sentBack && (a == nil || answerAction(a) == tracker.ActLand) {
		return pullStuck(last)
	}

	if a != nil {
		return pullAfterAsk(in, last, a)
	}

	return pullAfterStep(in, last)
}

// pullPlaced says the user accepted the head the item holds and patrol put it into the worktree.
func pullPlaced(in *Input) bool {
	return in.Pull.Accepted != "" && in.Pull.Accepted == in.Pull.Head && in.Pull.Refused == "" && LastCode(in.Steps) != nil
}

func pullReview(in *Input) Decision {
	d := launch(in, tracker.StepReview)
	d.Refresh = true

	return d
}

func pullCode(in *Input) Decision {
	d := launch(in, tracker.StepCode)
	d.Role, d.Tier = tracker.RolePatrol, tracker.Tier{}

	return d
}

func pullChecks(in *Input) Decision {
	d := launch(in, tracker.StepChecks)
	d.Refresh, d.Queued = true, !ReplayPending(in) && !LandVoid(in) && !landUnapproved(in) && len(pullReasons(in)) == 0

	return d
}

// pullReasons is the gate replay's tap reason no answered Land covers: the accept covers the files.
func pullReasons(in *Input) []Reason {
	r, ok := gateReplayReason(in)
	if !ok {
		return nil
	}

	return uncovered([]Reason{r}, in.Approved)
}

func pullStuck(last *tracker.Step) Decision {
	return Decision{Kind: AskUser, Ask: &AskSpec{Kind: AskPullStuck, Step: last.ID, Options: pullStuckOptions(last.Step)}}
}

func pullAfterAsk(in *Input, last *tracker.Step, a *tracker.Ask) Decision {
	if a.Answered == 0 {
		return Decision{Kind: Hold, Reason: reasonWaiting}
	}

	switch answerAction(a) {
	case tracker.ActDrop:
		return Decision{Kind: Drop, Reason: reasonDropped}
	case tracker.ActApprove:
		return pullCode(in)
	case tracker.ActLand:
		if checksStale(in) || ReplayPending(in) || LandVoid(in) || !pullPlaced(in) {
			return pullFinish(in, last)
		}

		return Decision{Kind: Land, Notes: notesOf(in), Reload: a.AnswerKey == KeyLandReload}
	case tracker.ActContinue:
		if last.Step == tracker.StepReview {
			return pullReview(in)
		}

		return pullCode(in)
	}

	return pullStuck(last)
}

func pullAfterStep(in *Input, last *tracker.Step) Decision {
	if last.Step == tracker.StepReview && in.Item.Extra.Skips[tracker.StepReview] != "" {
		return pullReviewed(in, last)
	}

	if d, ok := afterFailure(in, last); ok {
		switch {
		case d.Kind != Launch:
			return pullStuck(last)
		case last.Step == tracker.StepReview:
			return pullReview(in)
		case last.Step == tracker.StepChecks:
			return pullChecks(in)
		}

		return pullCode(in)
	}

	switch {
	case last.Step == tracker.StepReview && verdict(last) && !contract.Blocking(last.Output.Findings):
		return pullReviewed(in, last)
	case last.Step == tracker.StepCode && last.Result == tracker.ResDone,
		last.Step == tracker.StepChecks && last.Result == tracker.ResPassed:
		return pullFinish(in, last)
	}

	return pullStuck(last)
}

// pullReviewed asks the user to take the reviewed head once its GitHub check has passed.
func pullReviewed(in *Input, last *tracker.Step) Decision {
	switch {
	case in.Pull.Refused != "" || in.Pull.Check == tracker.PullCheckFailed:
		return pullStuck(last)
	case in.Pull.Check != tracker.PullCheckPassed:
		return Decision{Kind: Hold, Reason: reasonPullCheck}
	}

	return Decision{Kind: AskUser, Notes: notesOf(in), Ask: &AskSpec{Kind: AskPull, Step: last.ID, Options: pullOptions()}}
}

// pullFinish is the checks the placed tree lacks, the gate replay of it, then the land.
func pullFinish(in *Input, last *tracker.Step) Decision {
	switch {
	case !pullPlaced(in):
		return pullStuck(last)
	case checksStale(in):
		return pullChecks(in)
	case ReplayPending(in):
		if in.Behind {
			return pullChecks(in)
		}

		return Decision{Kind: Hold, Reason: ReasonReplayRuns}
	}

	reasons := pullReasons(in)
	if len(reasons) == 0 && !LandVoid(in) {
		return Decision{Kind: Land, Notes: notesOf(in), Reload: autoReload(in)}
	}

	if in.Behind {
		return pullChecks(in)
	}

	options := slices.DeleteFunc(landOptions(in), func(o tracker.Option) bool { return o.Key == keyRework })

	return Decision{Kind: AskUser, Notes: notesOf(in), Ask: &AskSpec{Kind: AskFinal, Step: last.ID, Options: options, Reasons: reasons}}
}

func pullOptions() []tracker.Option {
	return []tracker.Option{
		{Key: "Accept", Label: "Run its checks and land it in the local main", Action: tracker.ActApprove},
		refuseOption(),
	}
}

func refuseOption() tracker.Option {
	return tracker.Option{Key: keyRefuse, Label: "Close the issue; the pull request stays open on GitHub", Action: tracker.ActDrop}
}

func pullStuckOptions(step string) []tracker.Option {
	retry := tracker.Option{Key: "Retry", Label: "Put its change on main again and run the checks", Action: tracker.ActContinue}

	switch step {
	case tracker.StepReview:
		retry.Key, retry.Label = "Review again", "Review the diff once more"
	case tracker.StepChecks:
		retry.Key = "Retry checks"
	}

	return []tracker.Option{retry, refuseOption()}
}

// pullRetryRefused refuses a rerun of a pull request's step but its review and checks.
func pullRetryRefused(step string) string {
	if step == tracker.StepReview || step == tracker.StepChecks {
		return ""
	}

	return "a pull request has no " + StepWords(step) + " step to rerun: only its review and checks"
}
