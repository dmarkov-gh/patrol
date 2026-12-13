package flow

import (
	"cmp"
	"slices"
	"strings"

	"patrol/internal/contract"
	"patrol/internal/forge"
	"patrol/internal/tracker"
)

// Review decisions beyond the shared ones.
const (
	Approve    = "approve" // approve the reviewed head, marked auto
	WaitAuthor = "author"  // wait for the author's push or reply
)

const (
	// AskPick asks the user which findings of a review at level review to post.
	AskPick = "pick"
	// AskApproved asks the user whether to post findings beside their own approval of the head.
	AskApproved = "approved"
)

func nextReview(in *Input) Decision {
	if d, ok := reviewHold(in); ok {
		return d
	}

	rest := *in
	rest.Steps = tracker.WithoutAnswers(in.Steps)

	return reviewMove(&rest)
}

// reviewMove is the review's next move as if no answer had run.
func reviewMove(in *Input) Decision {
	last := LastEnded(in.Steps, "")
	if last == nil {
		return launch(in, tracker.StepReview)
	}

	if retryDue(in) {
		if in.RetryStep == tracker.StepPost {
			return Decision{Kind: Post, Step: tracker.StepPost, Role: tracker.RolePatrol}
		}

		return launch(in, cmp.Or(reviewStep(in.RetryStep), tracker.StepReview))
	}

	if d, ok := afterFailure(in, last); ok {
		return d
	}

	if a := pickAskOf(in, last); a != nil {
		return reviewAfterAsk(in, a)
	}

	return reviewAfterStep(in, last)
}

// pickAskOf is the ask on the last step; after an edit, the one on the review the edit rewrote.
func pickAskOf(in *Input, last *tracker.Step) *tracker.Ask {
	if a := askOf(in, last); a != nil || last.Step != tracker.StepEdit {
		return a
	}

	if rv := LastEnded(in.Steps, tracker.StepReview); rv != nil {
		return askOf(in, rv)
	}

	return nil
}

func reviewAfterStep(in *Input, last *tracker.Step) Decision {
	switch last.Step {
	case tracker.StepReview:
		return afterReview(in, last)
	case tracker.StepRefute:
		if len(postable(last.Output.Findings)) == 0 {
			return reviewEnd(in, false)
		}

		return launch(in, tracker.StepEdit)
	case tracker.StepEdit:
		if Level(&in.Item) == tracker.LevelReview {
			if rv := LastEnded(in.Steps, tracker.StepReview); rv != nil {
				return pickAsk(rv.ID)
			}
		}

		return Decision{Kind: Post, Step: tracker.StepPost, Role: tracker.RolePatrol}
	case tracker.StepPost:
		switch last.Result {
		case tracker.ResApproved:
			return Decision{Kind: AskUser, Ask: &AskSpec{Kind: AskApproved, Step: last.ID, Options: approvedOptions()}}
		case tracker.ResPosted:
			return reviewEnd(in, len(last.Output.Findings) > 0)
		}

		return Decision{Kind: Leader, Reason: "posting the findings failed: " + last.Output.Report}
	}

	return Decision{Kind: Leader, Reason: "no move follows a " + last.Step + " step"}
}

// reviewStep is a step a review reruns, "" for any other.
func reviewStep(step string) string {
	if step == tracker.StepReview || step == tracker.StepRefute {
		return step
	}

	return ""
}

func reviewHold(in *Input) (Decision, bool) {
	if openStep(in.Steps) >= 0 {
		return Decision{Kind: Hold, Reason: reasonRuns}, true
	}

	if len(in.Unanswered) > 0 {
		return reviewComment(in), true
	}

	switch in.Item.State { //nolint:exhaustive // the rest are in work
	case tracker.StateNew:
		return Decision{Kind: Hold, Reason: reasonUntaken}, true
	case tracker.StateWaiting:
		if in.Item.Waiting.Reason == tracker.WaitMR {
			if !in.Item.Extra.Draft && in.Item.Extra.Pipeline == forge.StatusFailed {
				return Decision{Kind: Hold, Reason: "waiting for a green pipeline: the MR's pipeline failed"}, true
			}

			return Decision{Kind: Hold, Reason: "waiting for the MR's draft or pipeline"}, true
		}

		return Decision{Kind: Hold, Reason: "waiting for the author"}, true
	}

	return Decision{}, false
}

// reviewComment gives a user comment to the reviewer once a review step ended, else to the leader.
func reviewComment(in *Input) Decision {
	rv := cmp.Or(LastEnded(in.Steps, tracker.StepReview), LastEnded(in.Past, tracker.StepReview))
	if rv == nil {
		return Decision{Kind: Leader, Reason: reasonComment}
	}

	d := launch(in, tracker.StepAnswer)
	d.Tier = tracker.Tier{Model: rv.Model, Effort: rv.Effort}

	answers := slices.DeleteFunc(slices.Clone(in.Steps), func(s tracker.Step) bool { return s.Step != tracker.StepAnswer })
	if len(answers) == 0 {
		return d
	}

	last := &answers[len(answers)-1]

	newer := slices.ContainsFunc(in.Unanswered, func(c tracker.Comment) bool {
		return c.At > last.Started || last.Result == tracker.ResDone && !slices.Contains(last.Output.Answers, c.ID)
	})

	switch {
	case newer || last.Result == tracker.ResLost && lostInARow(answers) < answerLosses:
		return d
	case last.Result == tracker.ResDone:
		return answerEdit(in, last)
	}

	return Decision{Kind: Leader, Reason: reasonComment}
}

// answerEdit has the editor write the reply a done answer drafted; a lost edit reruns below answerLosses in a row.
func answerEdit(in *Input, answer *tracker.Step) Decision {
	edits := slices.DeleteFunc(slices.Clone(in.Steps), func(s tracker.Step) bool {
		return s.Step != tracker.StepAnswerEdit || s.ID < answer.ID
	})

	if len(edits) == 0 || edits[len(edits)-1].Result == tracker.ResLost && lostInARow(edits) < answerLosses {
		return launch(in, tracker.StepAnswerEdit)
	}

	return Decision{Kind: Leader, Reason: reasonComment}
}

// answerLosses is how many answers lost in a row hand the comment to the leader.
const answerLosses = 2

// lostInARow is how many of the newest steps ended lost.
func lostInARow(steps []tracker.Step) int {
	n := 0

	for k := range slices.Backward(steps) {
		if steps[k].Result != tracker.ResLost {
			break
		}

		n++
	}

	return n
}

// Level is the review's level; review when the rule set none.
func Level(i *tracker.Item) string { return cmp.Or(i.Shape.Level, tracker.LevelReview) }

func afterReview(in *Input, last *tracker.Step) Decision {
	if Level(&in.Item) == tracker.LevelReview {
		if len(last.Output.Findings) > 0 {
			return launch(in, tracker.StepEdit)
		}

		return pickAsk(last.ID)
	}

	if len(postable(last.Output.Findings)) == 0 {
		return reviewEnd(in, false)
	}

	return launch(in, tracker.StepRefute)
}

func pickAsk(step int64) Decision {
	return Decision{Kind: AskUser, Ask: &AskSpec{Kind: AskPick, Step: step, Options: pickOptions()}}
}

// reviewEnd waits for the author after a post, else approves a review the shape lets patrol approve, else is done.
func reviewEnd(in *Input, posted bool) Decision {
	switch {
	case posted:
		return Decision{Kind: WaitAuthor}
	case Approvable(in):
		return Decision{Kind: Approve}
	}

	return Decision{Kind: Done}
}

// approvableMR says the MR lets patrol approve it: level approve, out of draft, its pipeline neither failed nor canceled.
func approvableMR(i *tracker.Item) bool {
	x := &i.Extra

	return Level(i) == tracker.LevelApprove && !x.Draft && x.Pipeline != forge.StatusFailed && x.Pipeline != forge.StatusCanceled
}

// Reapprovable says patrol may approve again the head it approved before a rebase dropped the approval: its own auto
// approval the user has not rejected, the head the review read, and the MR gate as for an approval.
func Reapprovable(i *tracker.Item) bool {
	return approvableMR(i) && i.Extra.Auto && i.Extra.Verdict != contract.VerdictNeedWork && i.SHA != "" && i.SHA == i.Extra.Head
}

// Approvable says patrol may approve the review on its own: the MR gate, an opus reviewer covered every check of the
// head as it stands, and no blocker, should or question stands; nits alone do not hold it.
func Approvable(in *Input) bool {
	rv := LastEnded(in.Steps, tracker.StepReview)
	if !approvableMR(&in.Item) || rv == nil || !strings.Contains(rv.Model, tracker.ReviewOpus) {
		return false
	}

	all := slices.Concat(rv.Output.Findings, rv.Output.Dropped)
	if contract.Covered(contract.ModeMR, all, rv.Output.OK) != nil || rv.Tree == "" || rv.Tree != in.Item.Extra.Head {
		return false
	}

	return contract.Verdict(Standing(in.Steps)) == contract.VerdictApprove
}

// Standing is the findings of the newest review its refute left standing; with no refute since, all it kept.
func Standing(steps []tracker.Step) []contract.Finding {
	rv := LastEnded(steps, tracker.StepReview)
	if rv == nil {
		return nil
	}

	if rf := LastEnded(steps, tracker.StepRefute); rf != nil && rf.ID > rv.ID && rf.Result != tracker.ResLost &&
		rf.Result != tracker.ResStopped {
		return rf.Output.Findings
	}

	return rv.Output.Findings
}

// postable is what a comment or approve level posts: blockers, shoulds and questions, never nits.
func postable(fs []contract.Finding) []contract.Finding {
	return contract.Only(fs, contract.SeverityBlocker, contract.SeverityShould, contract.SeverityQuestion)
}

func reviewAfterAsk(in *Input, a *tracker.Ask) Decision {
	if a.Answered == 0 {
		return Decision{Kind: Hold, Reason: reasonWaiting}
	}

	onPost := slices.ContainsFunc(in.Steps, func(s tracker.Step) bool { return s.ID == a.Step && s.Step == tracker.StepPost })

	switch answerAction(a) {
	case tracker.ActPost:
		return Decision{Kind: Post, Step: tracker.StepPost, Role: tracker.RolePatrol, PastApproval: onPost}
	case tracker.ActDrop:
		if onPost {
			return Decision{Kind: Done}
		}

		return Decision{Kind: WaitAuthor}
	}

	return launch(in, tracker.StepReview)
}

// approvedOptions are the answers of an ask about posting beside the user's approval of the head.
func approvedOptions() []tracker.Option {
	return []tracker.Option{
		{Key: keyPost, Label: "Post the findings beside your approval", Action: tracker.ActPost},
		{Key: keyDone, Label: "Post nothing; your approval stands", Action: tracker.ActDrop},
	}
}

func pickOptions() []tracker.Option {
	return []tracker.Option{
		{Key: keyPost, Label: "Post the picked findings as comments on the MR", Action: tracker.ActPost},
		{Key: "Again", Label: "Review it again: the reply box says what to look at", Action: tracker.ActReply},
		{Key: "Done", Label: "Post nothing; go to the verdict", Action: tracker.ActDrop},
	}
}
