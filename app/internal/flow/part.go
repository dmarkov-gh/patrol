package flow

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"patrol/internal/contract"
	"patrol/internal/tracker"
)

// The endings of the leader notices that owe no reply.
const (
	NoticeNoRollout       = "so the part ends at merged with no rollout"
	NoticeNothingToDecide = "Nothing to decide."
)

func nextPart(in *Input) Decision {
	d := partMove(in)
	if in.Bare && bareLaunch(in, &d) {
		return Decision{Kind: Hold, Reason: reasonBare}
	}

	if in.Proposals > 0 && delivers(&d) {
		return Decision{Kind: Wait, Reason: ReasonProposals}
	}

	return d
}

// delivers says d pushes the branch or asks the user to.
func delivers(d *Decision) bool {
	if d.Kind == AskUser {
		return slices.ContainsFunc(d.Ask.Options, func(o tracker.Option) bool {
			return slices.Contains([]string{tracker.ActShip, tracker.ActPost, tracker.ActLand}, o.Action)
		})
	}

	return d.Kind == Ship || d.Kind == Post
}

// bareLaunch says d starts the plan, or the code before any plan or code ran: with no spec there is nothing to work from.
func bareLaunch(in *Input, d *Decision) bool {
	if d.Kind != Launch {
		return false
	}

	switch d.Step {
	case tracker.StepPlan:
		return true
	case tracker.StepCode:
		return !slices.ContainsFunc(in.Steps, func(s tracker.Step) bool {
			return s.Step == tracker.StepCode || s.Step == tracker.StepPlan && s.Result == tracker.ResPlan
		})
	}

	return false
}

func partMove(in *Input) Decision {
	if d, ok := partHold(in); ok {
		return d
	}

	last := LastEnded(in.Steps, "")
	if last == nil {
		return launch(in, startStep(in))
	}

	retry := retryDue(in)

	if d, ok := atConflict(in, last, retry); ok && len(in.Conflict) > 0 {
		return d
	}

	if retry {
		d := tested(in, new(partLaunch(in, in.RetryStep)))
		d.Refresh = d.Kind == Launch

		return d
	}

	if d, ok := afterFailure(in, last); ok {
		if d.Kind == Launch {
			return partLaunch(in, d.Step)
		}

		return d
	}

	if a := askOf(in, last); a != nil {
		return tested(in, new(partAfterAsk(in, a)))
	}

	return partAfterStep(in, last)
}

// startStep is code when a conflict stands before any step, else the shape's first step.
func startStep(in *Input) string {
	if len(in.Conflict) > 0 {
		return tracker.StepCode
	}

	return firstStep(&in.Item.Shape)
}

func firstStep(sh *tracker.Shape) string {
	if sh.Plan {
		return tracker.StepPlan
	}

	return tracker.StepCode
}

// partHold is the moves no step result decides: a step open, a part not in work, a comment for the leader.
func partHold(in *Input) (Decision, bool) {
	if i := openStep(in.Steps); i >= 0 {
		if awaited(in.Steps[i].Step) {
			return Decision{Kind: Hold, Reason: "waiting for " + in.Steps[i].Step}, true
		}

		return Decision{Kind: Hold, Reason: reasonRuns}, true
	}

	if len(in.Unanswered) > 0 {
		return Decision{Kind: Leader, Reason: reasonComment}, true
	}

	switch in.Item.State { //nolint:exhaustive // the rest are in work
	case tracker.StateNew:
		return Decision{Kind: Hold, Reason: reasonUntaken}, true
	case tracker.StateWaiting:
		return Decision{Kind: Hold, Reason: "waiting: " + in.Item.Waiting.Reason + " " + in.Item.Waiting.Ref}, true
	}

	return Decision{}, false
}

// awaited is a step an MR or rollout event ends.
func awaited(step string) bool {
	return slices.Contains([]string{tracker.StepCI, tracker.StepTeamReview, tracker.StepMerged, tracker.StepRollout}, step)
}

// partLaunch is the move that runs a step of the part's route.
func partLaunch(in *Input, step string) Decision {
	switch {
	case step == tracker.StepShip:
		return Decision{Kind: Ship, Step: step, Role: tracker.RolePatrol}
	case step == tracker.StepPost:
		return Decision{Kind: Post, Step: step, Role: tracker.RolePatrol}
	case step == tracker.StepMake:
		return Decision{Kind: Make, Step: step, Role: tracker.RolePatrol}
	case awaited(step):
		return Decision{Kind: Await, Step: step, Role: tracker.RolePatrol}
	case step == tracker.StepReview:
		return Decision{Kind: Launch, Step: step, Role: tracker.RoleReviewer, Tier: tracker.PartReviewer(&in.Item.Shape, in.Changed),
			Delta: deltaOf(in)}
	}

	return launch(in, step)
}

// TestDue says the shape's test step has not passed on the tree as it stands; it runs before the ship or post.
func TestDue(in *Input) bool { return in.Item.Shape.Test && !testDone(in) }

// tested runs a due test step in place of a ship or post; open proposals keep d, which then waits for them.
func tested(in *Input, d *Decision) Decision {
	if (d.Kind == Ship || d.Kind == Post) && in.Proposals == 0 && TestDue(in) {
		return launch(in, tracker.StepTest)
	}

	return *d
}

// afterPassedTest resumes the Ship or Post answer the test step ran for, else finishes the round.
func afterPassedTest(in *Input) Decision {
	for k := range slices.Backward(in.Steps) {
		s := &in.Steps[k]
		if s.Ended == 0 || s.Step == tracker.StepTest {
			continue
		}

		if a := askOf(in, s); a != nil && slices.Contains([]string{tracker.ActShip, tracker.ActPost}, answerAction(a)) {
			return tested(in, new(partAfterAsk(in, a)))
		}

		break
	}

	return partFinish(in)
}

// partAfterSkip moves on from a step the user skipped as if it passed.
func partAfterSkip(in *Input, last *tracker.Step) Decision {
	switch last.Step {
	case tracker.StepTest:
		return afterPassedTest(in)
	case tracker.StepCI:
		return afterCI(in, &tracker.Step{Step: tracker.StepCI, Result: tracker.ResPassed})
	case tracker.StepTeamReview:
		return partLaunch(in, tracker.StepMerged)
	case tracker.StepRollout:
		return Decision{Kind: Done}
	}

	return partFinish(in)
}

// partResult is the move a step's result alone decides: a skip, a question, an open plan, nothing to do.
func partResult(in *Input, last *tracker.Step) (Decision, bool) {
	switch last.Result {
	case tracker.ResSkipped:
		return partAfterSkip(in, last), true
	case tracker.ResQuestion:
		return Decision{Kind: Leader, Reason: last.Step + " asks: " + questionOf(last.Output.Question, last.Output.Report)}, true
	case tracker.ResOpen:
		return Decision{Kind: Leader, Reason: "the plan is open: " + openText(last)}, true
	case tracker.ResWontfix:
		return Decision{Kind: Leader, Reason: "the plan finds nothing to do: " + last.Output.Report}, true
	}

	return Decision{}, false
}

func partAfterStep(in *Input, last *tracker.Step) Decision {
	if d, ok := partResult(in, last); ok {
		return d
	}

	switch last.Step {
	case tracker.StepPlan:
		return launch(in, tracker.StepCode)
	case tracker.StepCode:
		return afterPartCode(in, last)
	case tracker.StepChecks, tracker.StepMake:
		return afterPartChecks(in, last)
	case tracker.StepTest:
		return afterTest(in, last)
	case tracker.StepReview:
		if !contract.Blocking(last.Output.Findings) {
			return partFinish(in)
		}

		return ladder(in, last)
	case tracker.StepDraft:
		return partFinish(in)
	}

	return afterMR(in, last)
}

// afterPartChecks follows the checks or the make targets: a failure goes back to the coder, the third in a row to the
// leader; blocked checks (a repo listing none, a stale make target) go to the leader, as no coder round fixes the config.
func afterPartChecks(in *Input, last *tracker.Step) Decision {
	switch last.Result {
	case tracker.ResPassed:
		return partFinish(in)
	case tracker.ResBlocked:
		return Decision{Kind: Leader, Reason: "checks blocked: " + last.Output.Report}
	}

	if n := in.limits().CheckFails; failsInRow(sinceAnswer(in), tracker.StepMake) >= n {
		return Decision{Kind: Leader, Reason: fmt.Sprintf("the make targets after review failed %d times in a row", n)}
	}

	if d, ok := tooManyFails(in); ok {
		return d
	}

	return launch(in, tracker.StepCode)
}

// afterTest follows the test step: an environment fault goes to the leader, a failure back to the coder, the third
// in a row to the leader.
func afterTest(in *Input, last *tracker.Step) Decision {
	switch last.Result {
	case tracker.ResPassed:
		return afterPassedTest(in)
	case tracker.ResBlocked:
		return Decision{Kind: Leader, Reason: "the test step is blocked: " + last.Output.Report}
	}

	if n := in.limits().CheckFails; failsInRow(sinceRework(in), tracker.StepTest) >= n {
		return Decision{Kind: Leader, Reason: fmt.Sprintf("the test step failed %d times in a row", n)}
	}

	return launch(in, tracker.StepCode)
}

// sinceRework is sinceAnswer where a Ship or Post answer, which each test step follows, starts no count anew.
func sinceRework(in *Input) []tracker.Step {
	c := *in
	c.Asks = slices.DeleteFunc(slices.Clone(in.Asks), func(a tracker.Ask) bool {
		return slices.Contains([]string{tracker.ActShip, tracker.ActPost}, answerAction(&a))
	})

	return sinceAnswer(&c)
}

func afterPartCode(in *Input, last *tracker.Step) Decision {
	if last.Result == tracker.ResBlocked {
		return Decision{Kind: Leader, Reason: "coder blocked: " + last.Output.Report}
	}

	// A coder that resolved a squash conflict hands back to the ship that hit it, unless the user was asked about it since.
	if s := beforeCode(in.Steps); s != nil && s.Step == tracker.StepShip && s.Result == tracker.ResFailed && askOf(in, s) == nil {
		return partLaunch(in, tracker.StepShip)
	}

	if d, ok := afterProposals(in, last); ok {
		return d
	}

	return codeBounce(in, last)
}

// afterProposals is the move a code round's proposals decide: wait while one is open, code again on a moved tree that no
// commit of an applied one explains or beside a rejection, and the leader when an idle round's proposals were rejected.
func afterProposals(in *Input, last *tracker.Step) (Decision, bool) {
	moved := in.Tree != "" && last.Tree != "" && in.Tree != last.Tree

	switch {
	case in.Proposals > 0:
		return Decision{Kind: Wait, Reason: ReasonProposals}, true
	case moved && (in.AppliedAt < last.Started || in.RejectedAt >= last.Started):
		return launch(in, tracker.StepCode), true
	case idleRound(in.Steps, last) && in.Tree == last.Tree && in.RejectedAt >= last.Started:
		return Decision{Kind: Leader, Reason: "the code round changed nothing and the user rejected its proposals"}, true
	}

	return Decision{}, false
}

// idleRound says the code step last left the tree as the step before it saw it, empty before any.
func idleRound(steps []tracker.Step, last *tracker.Step) bool {
	if last.Tree == "" {
		return false
	}

	k := slices.IndexFunc(steps, func(s tracker.Step) bool { return s.ID == last.ID })
	for j := k - 1; j >= 0; j-- {
		if steps[j].Tree != "" {
			return steps[j].Tree == last.Tree
		}
	}

	return last.Tree == tracker.TreeEmpty
}

// beforeCode is the newest step before the trailing code rounds.
func beforeCode(steps []tracker.Step) *tracker.Step {
	for k := range slices.Backward(steps) {
		if steps[k].Step != tracker.StepCode {
			return &steps[k]
		}
	}

	return nil
}

// afterMR follows the steps patrol runs on the MR.
func afterMR(in *Input, last *tracker.Step) Decision {
	switch r := last.Result; last.Step {
	case tracker.StepMerged, tracker.StepRollout:
		return afterMerge(in, last)
	case tracker.StepShip:
		if r == tracker.ResPushed && last.Output.Foreign {
			return Decision{Kind: AskUser, Notes: notesOf(in), Ask: &AskSpec{Kind: AskDone, Step: last.ID, Options: doneOptions()}}
		}

		if r == tracker.ResPushed {
			return partLaunch(in, tracker.StepCI)
		}

		return Decision{Kind: AskUser, Notes: shipNotes(in), Ask: &AskSpec{Kind: AskShip, Step: last.ID, Options: shipOptions(in.Pick)}}
	case tracker.StepCI:
		return afterCI(in, last)
	case tracker.StepTeamReview:
		if r == tracker.ResApproved {
			return partLaunch(in, tracker.StepMerged)
		}

		return afterThreads(in, last)
	case tracker.StepPost:
		return afterPost(in, last)
	}

	return Decision{Kind: Leader, Reason: "no move follows a " + last.Step + " step"}
}

// afterPost awaits the team review again once the replies are posted, or the merge when it was skipped; question
// threads the user has not answered ask first.
func afterPost(in *Input, last *tracker.Step) Decision {
	switch {
	case last.Result != tracker.ResPosted:
		return Decision{Kind: Leader, Reason: "posting the replies failed: " + last.Output.Report}
	case questionsLeft(in):
		return questionsAsk(in)
	case in.Item.Shape.TeamReview:
		return partLaunch(in, tracker.StepTeamReview)
	}

	return partLaunch(in, tracker.StepMerged)
}

// afterMerge rolls a merged part out where its repo deploys, and settles it done once that passed.
func afterMerge(in *Input, last *tracker.Step) Decision {
	switch {
	case last.Step == tracker.StepRollout && last.Result == tracker.ResPassed:
		return Decision{Kind: Done}
	case last.Step == tracker.StepRollout:
		return Decision{Kind: Leader, Reason: "the rollout failed: " + last.Output.Report}
	case last.Result == tracker.ResClosed:
		return Decision{Kind: Drop, Reason: "the MR was closed"}
	case in.Item.Shape.Rollout:
		return partLaunch(in, tracker.StepRollout)
	}

	return Decision{Kind: Done}
}

// afterCI marks the MR ready on a pass; a job token refusal asks the user, another failure goes back to the coder with
// its log, the second to the leader.
func afterCI(in *Input, last *tracker.Step) Decision {
	if last.Result == tracker.ResPassed {
		if in.Item.Shape.TeamReview {
			return partLaunch(in, tracker.StepTeamReview)
		}

		return partLaunch(in, tracker.StepMerged)
	}

	if last.Output.Access != "" {
		return Decision{Kind: AskUser, Notes: notesOf(in), Ask: &AskSpec{Kind: AskCI, Step: last.ID, Options: ciOptions()}}
	}

	if n := in.limits().CIFails; failsInRow(sinceAnswer(in), tracker.StepCI) >= n {
		return Decision{Kind: Leader, Reason: fmt.Sprintf("CI failed %d times", n)}
	}

	return launch(in, tracker.StepCode)
}

// afterThreads waits for the leader to sort the team review's threads, then fixes them or drafts the replies.
func afterThreads(in *Input, last *tracker.Step) Decision {
	if in.Threads == nil || in.ThreadsAt < last.Ended {
		return errUnsorted()
	}

	if in.Threads.Fixes() {
		return launch(in, tracker.StepCode)
	}

	return launch(in, tracker.StepDraft)
}

// ThreadRound is the newest ended team review a retry of code did not stop.
func ThreadRound(steps []tracker.Step) *tracker.Step {
	for k := range slices.Backward(steps) {
		if s := &steps[k]; s.Step == tracker.StepTeamReview && s.Ended != 0 && s.Result != tracker.ResStopped {
			return s
		}
	}

	return nil
}

// threadsUnposted says the newest thread round left threads and no post followed it, sorted or not.
func threadsUnposted(in *Input) bool {
	tr := ThreadRound(in.Steps)
	if !in.Item.Shape.TeamReview || tr == nil || tr.Result != tracker.ResThreads {
		return false
	}

	p := LastEnded(in.Steps, tracker.StepPost)

	return p == nil || p.ID < tr.ID
}

// threadsOpen says the sorted threads of the newest thread round wait for their replies to be posted.
func threadsOpen(in *Input) bool {
	tr := ThreadRound(in.Steps)

	return threadsUnposted(in) && in.Threads != nil && in.ThreadsAt >= tr.Ended
}

// questionsLeft says the newest post posted over question threads of the newest thread round and the newest answered
// Post ask held no answer text, so none reached the foreman.
func questionsLeft(in *Input) bool {
	tr, p := ThreadRound(in.Steps), LastEnded(in.Steps, tracker.StepPost)

	if !in.Item.Shape.TeamReview || tr == nil || tr.Result != tracker.ResThreads || p == nil || p.ID < tr.ID ||
		p.Result != tracker.ResPosted || in.Threads == nil || in.ThreadsAt < tr.Ended || !in.Threads.Questions() {
		return false
	}

	posted := Posted(in.Steps)
	if !slices.ContainsFunc(in.Threads.Threads, func(t tracker.Thread) bool {
		return t.Question && !slices.Contains(in.ResolvedThreads, t.ID) && !posted[t.ID]
	}) {
		return false
	}

	for k := range slices.Backward(in.Asks) {
		a := &in.Asks[k]
		if a.Answered != 0 && answerAction(a) == tracker.ActPost {
			return strings.TrimSpace(a.AnswerText) == ""
		}
	}

	return true
}

// Posted is the threads a post step of the newest thread round sent a reply to.
func Posted(steps []tracker.Step) map[string]bool {
	out := map[string]bool{}

	tr := ThreadRound(steps)
	if tr == nil {
		return out
	}

	for k := range steps {
		if s := &steps[k]; s.Step == tracker.StepPost && s.ID > tr.ID {
			for _, rep := range s.Output.Replies {
				if !rep.Skip {
					out[rep.Thread] = true
				}
			}
		}
	}

	return out
}

// unsentReply says the newest draft, not stale, holds a reply turned on that no post sent.
func unsentReply(in *Input) bool {
	draft := LastEnded(in.Steps, tracker.StepDraft)
	if RepliesStale(in, draft) {
		return false
	}

	posted := Posted(in.Steps)

	return slices.ContainsFunc(draft.Output.Replies, func(r tracker.Reply) bool { return !r.Skip && !posted[r.Thread] })
}

// questionsAsk asks the user for the question threads a Post left open, and holds while the MR's are unread.
func questionsAsk(in *Input) Decision {
	if in.ThreadsUnread {
		return Decision{Kind: Hold, Reason: "reading the MR's threads"}
	}

	last := LastEnded(in.Steps, "")

	return Decision{Kind: AskUser, Notes: notesOf(in), Ask: &AskSpec{Kind: AskThreads, Step: last.ID, Options: threadsOptions()}}
}

// RepliesStale says no draft follows the newest thread round and code round, so it holds no replies to post.
func RepliesStale(in *Input, draft *tracker.Step) bool {
	tr, c := ThreadRound(in.Steps), LastEnded(in.Steps, tracker.StepCode)

	return draft == nil || tr != nil && draft.ID < tr.ID || c != nil && draft.ID < c.ID
}

// errUnsorted sends unsorted threads to the foreman under the reason its prompt knows.
func errUnsorted() Decision { return Decision{Kind: Leader, Reason: "the team review left threads"} }

// ready says checks passed on the tree as it stands and its review is clean, or the user took its blockers.
func ready(in *Input) bool {
	if c := LastEnded(in.Steps, tracker.StepChecks); c == nil || c.Result != tracker.ResPassed || c.Tree != in.Tree {
		return false
	}

	return in.Item.Shape.Review == tracker.ReviewNone || cleanFor(in, tracker.StepReview) || accepted(in)
}

// made says the make targets after review passed on the tree as it stands.
func made(in *Input) bool {
	m := LastEnded(in.Steps, tracker.StepMake)

	return m != nil && m.Result == tracker.ResPassed && m.Tree == in.Tree
}

// testDone says the test step passed on the tree as it stands, or was skipped.
func testDone(in *Input) bool {
	d := LastEnded(in.Steps, tracker.StepTest)

	return d != nil && (d.Result == tracker.ResSkipped || d.Result == tracker.ResPassed && d.Tree == in.Tree)
}

// accepted says the user answered the ladder's ask on a review of this tree with Ship as it is.
func accepted(in *Input) bool {
	return slices.ContainsFunc(in.Asks, func(a tracker.Ask) bool {
		return answerAction(&a) == tracker.ActLand && slices.ContainsFunc(in.Steps, func(s tracker.Step) bool {
			return s.ID == a.Step && s.Step == tracker.StepReview && s.Tree == in.Tree
		})
	})
}

// partFinish ends clean rounds: stale checks, review or make targets rerun, threads get their replies drafted and asked, a first
// ship its MR texts drafted and, unless the shape ships alone and the draft names no open gap, the user's tap, which a
// change to an automation file always takes.
func partFinish(in *Input) Decision {
	if d, ok := staleRound(in); ok {
		return d
	}

	draft := LastEnded(in.Steps, tracker.StepDraft)
	last := LastEnded(in.Steps, "")

	if threadsOpen(in) {
		return repliesFinish(in, draft, last)
	}

	if threadsUnposted(in) {
		return errUnsorted()
	}

	if questionsLeft(in) {
		return questionsAsk(in)
	}

	switch {
	case draft == nil || staleTexts(in):
		return launch(in, tracker.StepDraft)
	case (in.Item.Shape.Ship == tracker.ShipAuto && len(in.Pick) == 0 && len(openGaps(in)) == 0 || ciFixed(in)) &&
		!deferredShip(in) && !slices.ContainsFunc(in.Changed, tracker.Automation):
		return tested(in, new(partLaunch(in, tracker.StepShip)))
	}

	return Decision{Kind: AskUser, Notes: shipNotes(in), Ask: &AskSpec{Kind: AskShip, Step: last.ID, Options: shipOptions(in.Pick)}}
}

// MRDraft is the newest draft that wrote the MR texts, not thread replies.
func MRDraft(steps []tracker.Step) *tracker.Step {
	for k := range slices.Backward(steps) {
		s := &steps[k]
		if s.Step == tracker.StepDraft && s.Result == tracker.ResDone && len(s.Output.Replies) == 0 && s.Output.Subject != "" {
			return s
		}
	}

	return nil
}

// shipNotes is notesOf plus the MR draft's open gaps.
func shipNotes(in *Input) []contract.Finding { return append(notesOf(in), openGaps(in)...) }

// openGaps is the MR draft's gaps the user has not accepted at Ship.
func openGaps(in *Input) []contract.Finding {
	d := MRDraft(in.Steps)
	if d == nil {
		return nil
	}

	var out []contract.Finding

	for _, g := range d.Output.Gaps {
		f := contract.Finding{Severity: contract.SeverityShould, Text: strings.TrimSpace(g)}
		if f.Text != "" && !acceptedAtShip(in, &f) {
			out = append(out, f)
		}
	}

	return out
}

// deferredShip says the newest answered Ship ask was answered Later and no ship ran since.
func deferredShip(in *Input) bool {
	for k := range slices.Backward(in.Asks) {
		a := &in.Asks[k]
		if a.Answered == 0 || !slices.ContainsFunc(a.Options, func(o tracker.Option) bool { return o.Action == tracker.ActShip }) {
			continue
		}

		return answerAction(a) == tracker.ActDefer && !slices.ContainsFunc(in.Steps, func(s tracker.Step) bool {
			return s.Step == tracker.StepShip && s.ID > a.Step
		})
	}

	return false
}

// staleTexts says a done code step is newer than the newest draft, so the MR texts lag the branch.
func staleTexts(in *Input) bool {
	c, d := LastCode(in.Steps), LastEnded(in.Steps, tracker.StepDraft)

	return c != nil && d != nil && c.ID > d.ID
}

// staleRound reruns the checks, review or make targets the tree as it stands has not passed.
func staleRound(in *Input) (Decision, bool) {
	switch c := LastEnded(in.Steps, tracker.StepChecks); {
	case c == nil || c.Result != tracker.ResPassed || c.Tree != in.Tree:
		return launch(in, tracker.StepChecks), true
	case !ready(in):
		return partLaunch(in, tracker.StepReview), true
	case in.Item.Shape.Make && !made(in):
		return partLaunch(in, tracker.StepMake), true
	}

	return Decision{}, false
}

func Delivered(s *tracker.Step) bool {
	return s.Step == tracker.StepShip && s.Result == tracker.ResPushed ||
		s.Step == tracker.StepPost && s.Result == tracker.ResPosted
}

// Unpushed says the tree of the newest code step, ended after the newest successful ship and post, or of a later step,
// differs from the one they saw.
func Unpushed(steps []tracker.Step) bool {
	c := LastEnded(steps, tracker.StepCode)
	if c == nil {
		return false
	}

	var pushed int64

	for k := range steps {
		if Delivered(&steps[k]) {
			pushed = max(pushed, steps[k].ID)
		}
	}

	switch {
	case c.ID <= pushed:
		return false
	case pushed == 0:
		return true
	}

	var now string // the newest tree recorded since c

	// ship and post record no tree
	for k := range slices.Backward(steps) {
		switch s := &steps[k]; {
		case s.Tree == "":
		case now == "" && s.ID >= c.ID:
			now = s.Tree
		case s.ID < pushed:
			return cmp.Or(now, c.Tree) != s.Tree
		}
	}

	return true
}

// repliesFinish drafts the replies to the sorted threads, again after a code round, then asks the user once for the batch.
func repliesFinish(in *Input, draft, last *tracker.Step) Decision {
	if RepliesStale(in, draft) {
		return launch(in, tracker.StepDraft)
	}

	return Decision{Kind: AskUser, Notes: notesOf(in), Ask: &AskSpec{Kind: AskThreads, Step: last.ID, Options: threadsOptions()}}
}

// ciFixed says the newest MR step is a failed CI, whose fix reships without asking; any other code round after a push
// asks again, as the MR may be under team review.
func ciFixed(in *Input) bool {
	for k := range slices.Backward(in.Steps) {
		switch s := &in.Steps[k]; s.Step {
		case tracker.StepCI:
			return s.Result == tracker.ResFailed
		case tracker.StepShip, tracker.StepTeamReview, tracker.StepPost, tracker.StepMerged, tracker.StepRollout:
			return false
		}
	}

	return false
}

func partAfterAsk(in *Input, a *tracker.Ask) Decision {
	if a.Answered == 0 {
		return Decision{Kind: Hold, Reason: reasonWaiting}
	}

	switch act := answerAction(a); {
	case act == tracker.ActDrop:
		return Decision{Kind: Drop, Reason: reasonDropped}
	case act == tracker.ActDone:
		return Decision{Kind: Done}
	case act == tracker.ActDefer:
		return partFinish(in)
	case act == tracker.ActContinue:
		return partLaunch(in, tracker.StepCI)
	case !slices.Contains([]string{tracker.ActShip, tracker.ActPost, tracker.ActLand}, act):
		return rework(in, a)
	case act == tracker.ActLand || !ready(in):
		return partFinish(in)
	case act == tracker.ActShip && questionsLeft(in):
		return questionsAsk(in)
	case act == tracker.ActShip && !threadsUnposted(in):
		return partLaunch(in, tracker.StepShip)
	}

	return postReplies(in, a)
}

// postReplies posts the sorted threads' replies; before they are sorted it asks the leader.
func postReplies(in *Input, a *tracker.Ask) Decision {
	if answerAction(a) != tracker.ActPost {
		if !threadsOpen(in) {
			return errUnsorted()
		}

		if draft := LastEnded(in.Steps, tracker.StepDraft); RepliesStale(in, draft) {
			return repliesFinish(in, draft, LastEnded(in.Steps, ""))
		}
	} else if strings.TrimSpace(a.AnswerText) == "" {
		last, p := LastEnded(in.Steps, ""), LastEnded(in.Steps, tracker.StepPost)

		if draft := LastEnded(in.Steps, tracker.StepDraft); threadsOpen(in) && RepliesStale(in, draft) {
			return repliesFinish(in, draft, last)
		}

		switch {
		case threadsUnposted(in) || p == nil || Unpushed(in.Steps) || unsentReply(in):
		case !questionsLeft(in):
			return afterPost(in, p)
		case a.Step == last.ID && !in.ThreadsUnread:
			return Decision{Kind: Hold, Reason: reasonWaiting}
		default:
			return questionsAsk(in)
		}
	}

	d := partLaunch(in, tracker.StepPost)
	if in.Threads != nil && in.Threads.Questions() {
		d.Reason = a.AnswerText
	}

	return d
}

// rework sends the user's Rework to the coder; of the Post ask it goes to the leader's new sort of the threads first.
func rework(in *Input, a *tracker.Ask) Decision {
	if !slices.ContainsFunc(a.Options, func(o tracker.Option) bool { return o.Action == tracker.ActPost }) {
		return launch(in, tracker.StepCode)
	}

	if in.Threads == nil || in.ThreadsAt <= a.Answered {
		return Decision{Kind: Leader, Reason: ReasonSortReworked + a.AnswerText}
	}

	if in.Threads.Fixes() {
		return launch(in, tracker.StepCode)
	}

	return launch(in, tracker.StepDraft)
}

const (
	keyShip       = "Ship"
	keyPost       = "Post"
	keyDone       = "Done"
	keyRetry      = "Retry"
	reasonUntaken = "not taken"
	reasonBare    = "no spec: waits for the planner's design"
	labelDropPart = "Close the part without a change"
)

func shipOptions(pick []string) []tracker.Option {
	return []tracker.Option{
		{Key: keyShip, Label: "Squash, push and open the MR with the drafted texts", Action: tracker.ActShip, Pick: pick},
		{Key: keyRework, Label: labelRecode, Action: tracker.ActReply},
		{Key: "Later", Label: "Wait: the reply box takes #N or a task key, or nothing to wait for Resume", Action: tracker.ActDefer},
		{Key: keyDrop, Label: labelDropPart, Action: tracker.ActDrop},
	}
}

func ciOptions() []tracker.Option {
	return []tracker.Option{
		{Key: keyRetry, Label: "The access is granted: rerun the failed jobs", Action: tracker.ActContinue},
		{Key: keyRework, Label: labelRecode, Action: tracker.ActReply},
		{Key: keyDrop, Label: labelDropPart, Action: tracker.ActDrop},
	}
}

func doneOptions() []tracker.Option {
	return []tracker.Option{
		{Key: keyDone, Label: "It is merged: settle the part", Action: tracker.ActDone},
		{Key: keyRework, Label: labelRecode, Action: tracker.ActReply},
		{Key: keyDrop, Label: labelDropPart, Action: tracker.ActDrop},
	}
}

func threadsOptions() []tracker.Option {
	return []tracker.Option{
		{Key: keyPost, Label: "Push the fixes and post the drafted replies; the reply box answers the questions", Action: tracker.ActPost},
		{Key: keyRework, Label: "Sort the threads again: the reply box goes to the foreman", Action: tracker.ActReply},
	}
}

func blockedOptions() []tracker.Option {
	return []tracker.Option{
		{Key: keyShip, Label: "Ship it with the blockers", Action: tracker.ActLand},
		{Key: keyRework, Label: labelRecode, Action: tracker.ActReply},
		{Key: keyDrop, Label: labelDropPart, Action: tracker.ActDrop},
	}
}
