package flow

import (
	"fmt"
	"slices"
	"strings"

	"patrol/internal/contract"
	"patrol/internal/tracker"
)

func nextIssue(in *Input) Decision {
	if in.Item.State == tracker.StateLanded {
		return issueLanded(in)
	}

	if d, ok := issueStalled(in); ok {
		return d
	}

	if len(in.Unanswered) > 0 {
		return Decision{Kind: Leader, Reason: reasonComment}
	}

	if in.Item.Shape.Pull {
		d := nextPull(in)

		return stepAskHold(in, &d)
	}

	accepted := acceptStands(in)
	if !accepted {
		if d, ok := issueCard(in); ok {
			return d
		}
	}

	work := withoutCard(in)
	if a := in.Accepted; a != nil && a.Attempt == in.Item.Attempt && in.AcceptRetrySeq <= a.Seq {
		work.Steps = cutByAccept(work.Steps, a.After)
	}

	work.accepted = accepted
	d := issueWork(work)

	if !accepted {
		d = issueReread(in, &d)
		d = issueMoved(in, &d)
	}

	d = issueLaunchFlags(in, &d)

	return stepAskHold(in, &d)
}

// issueMoved sends a review launch back to code while a waiting proposal of a file outside git is stale: the coder
// proposes it again. One a code step already answered after its note goes to the leader, so code never loops.
func issueMoved(in *Input, d *Decision) Decision {
	if d.Kind != Launch || d.Step != tracker.StepReview || len(in.Moved) == 0 {
		return *d
	}

	var fresh, asked []MovedFile

	for _, m := range in.Moved {
		if movedAnswered(in, m) {
			asked = append(asked, m)
		} else {
			fresh = append(fresh, m)
		}
	}

	if len(asked) > 0 {
		names := make([]string, 0, len(asked))
		for _, m := range asked {
			names = append(names, fmt.Sprintf("%s (proposal %d)", m.Shown, m.Proposal))
		}

		return Decision{Kind: Leader, Reason: "a file outside git changed again after the coder was asked to propose it: " +
			strings.Join(names, ", ") + "; retry code (it proposes again or withdraws) or accept"}
	}

	code := launch(in, tracker.StepCode)
	code.Moved = fresh

	return code
}

// movedAnswered says a code step ended done after the patrol note about m.
func movedAnswered(in *Input, m MovedFile) bool {
	note := movedPrefix(m.Proposal)

	for _, c := range in.Comments {
		if c.Author != tracker.RolePatrol || !strings.HasPrefix(c.Body, note) {
			continue
		}

		if slices.ContainsFunc(in.Steps, func(s tracker.Step) bool {
			return s.Step == tracker.StepCode && s.Result == tracker.ResDone && s.Started >= c.At
		}) {
			return true
		}
	}

	return false
}

// issueStalled holds an issue while a step runs and hands one whose reload after the land failed to the steward.
func issueStalled(in *Input) (Decision, bool) {
	switch {
	case openStep(in.Steps) >= 0:
		return Decision{Kind: Hold, Reason: reasonRuns}, true
	case in.BuildFailed != "":
		return Decision{Kind: Leader, Reason: ReasonBuildFailed + in.BuildFailed}, true
	}

	return Decision{}, false
}

// issueLanded is the move of a landed issue: it waits for the checks and asks bound after the land, then closes done.
func issueLanded(in *Input) Decision {
	if k := slices.IndexFunc(in.StepAsks, func(a tracker.StepAsk) bool { return tracker.IsAfter(a.Bind) }); k >= 0 {
		return Decision{Kind: Hold, Reason: askReason(&in.StepAsks[k])}
	}

	if in.AwaitsBuild {
		return Decision{Kind: Hold, Reason: ReasonAwaitsBuild}
	}

	return Decision{Kind: Done}
}

// stepAskHold holds a launch of a step while an ask bound before it, or after the groom, is open; a quick checks round
// is not the checks step an ask bound before checks waits for.
func stepAskHold(in *Input, d *Decision) Decision {
	if d.Kind != Launch {
		return *d
	}

	var a *tracker.StepAsk
	if !d.Quick {
		a = askBound(in, tracker.BindBefore+d.Step)
	}

	if a == nil {
		a = askBound(in, tracker.BindAfterGroom)
	}

	if a != nil {
		return Decision{Kind: Hold, Reason: askReason(a), UserAsk: a.Agent == "", Bind: a.Bind}
	}

	return *d
}

// askBound is the oldest open ask of the issue bound at bind; nil for none.
func askBound(in *Input, bind string) *tracker.StepAsk {
	k := slices.IndexFunc(in.StepAsks, func(a tracker.StepAsk) bool { return a.Bind == bind })
	if k < 0 {
		return nil
	}

	return &in.StepAsks[k]
}

func askReason(a *tracker.StepAsk) string {
	if a.Agent != "" {
		return "waits for " + a.Agent + "'s check: " + a.Text
	}

	return "waits for the user's ask: " + a.Text
}

// issueLaunchFlags refreshes plan, code, checks and review onto main unless a conflict is open, queues for the land checks
// with no tap reason or approval left open, and gives a review the earlier verdict round, narrowed to what a conflict resolution changed.
func issueLaunchFlags(in *Input, d *Decision) Decision {
	if d.Kind != Launch {
		return *d
	}

	switch d.Step {
	case tracker.StepChecks:
		d.Refresh, d.Queued = true, !d.Quick && !ReplayPending(in) && !in.ConfigPending && !LandVoid(in) && !landUnapproved(in) &&
			len(uncovered(TapReasons(in), in.Approved)) == 0
	case tracker.StepPlan, tracker.StepCode:
		d.Refresh = true
	case tracker.StepReview:
		d.Refresh, d.Delta = true, deltaOf(in)
		d.Narrow, d.Chain = narrowed(in)
	}

	if len(in.Conflict) > 0 {
		d.Refresh = false
	}

	return *d
}

// cutByAccept leaves out the steps an accept stopped, lost or answered (a code question or block).
func cutByAccept(steps []tracker.Step, after int64) []tracker.Step {
	return slices.DeleteFunc(steps, func(s tracker.Step) bool {
		if s.ID > after {
			return false
		}

		return s.Result == tracker.ResStopped || s.Result == tracker.ResLost ||
			s.Step == tracker.StepCode && (s.Result == tracker.ResQuestion || s.Result == tracker.ResBlocked)
	})
}

// issueWork is the move of the work steps, the lead's card steps left out. An accepted issue skips the cap: no review
// or design runs, and a step the accept cut off hands over to nobody.
func issueWork(in *Input) Decision {
	last := LastEnded(in.Steps, "")

	switch {
	case last == nil && in.accepted:
		return Decision{Kind: Leader, Reason: "accepted with no finished step"}
	case last == nil:
		return issueStart(in)
	}

	d := issueMove(in, last)
	if in.accepted {
		return d
	}

	return capGate(in, last, &d)
}

func issueMove(in *Input, last *tracker.Step) Decision {
	unaccepted := !in.accepted || in.RetrySeq > in.Accepted.Seq

	if len(in.Conflict) > 0 {
		if d, ok := atConflict(in, last, retryDue(in) && unaccepted); ok {
			return d
		}
	}

	// A due rerun starts before anything else.
	if rerunDue(in) && unaccepted {
		d := launch(in, in.RetryStep)
		d.Refresh = true

		return d
	}

	if d, ok := afterFailure(in, last); ok {
		return d
	}

	if a := askOf(in, last); a != nil && askStands(in, a) {
		return issueAfterAsk(in, a)
	}

	if acceptedDone(in, last) {
		return issueFinish(in)
	}

	return issueAfterStep(in, last)
}

// Resumes says a due retry of a stopped checks, review or design goes on in the attempt: nothing the card may lack was
// said since its done code step began at since.
func Resumes(in *Input) (since int64, ok bool) {
	work := withoutCard(in)
	last := LastEnded(work.Steps, "")

	if last == nil || !retryDue(work) || work.RetryStep != last.Step || !stoppedCheck(last) {
		return 0, false
	}

	for k := range slices.Backward(work.Steps) {
		if s := &work.Steps[k]; s.Step == tracker.StepCode && s.Result == tracker.ResDone {
			return s.Started, newsAt(in) <= s.Started
		}
	}

	return 0, false
}

func stoppedCheck(s *tracker.Step) bool {
	return (s.Result == tracker.ResBlocked || s.Result == tracker.ResQuestion) &&
		(s.Step == tracker.StepChecks || s.Step == tracker.StepReview || s.Step == tracker.StepDesign)
}

// askStands says an accepted issue's ask came after the accept; any other issue's always stands.
func askStands(in *Input, a *tracker.Ask) bool { return !in.accepted || a.ID > in.Accepted.Ask }

// acceptedDone says an accepted issue goes to the Land question: its last step is no coder that did not finish and no
// checks that failed or could not run.
func acceptedDone(in *Input, last *tracker.Step) bool {
	rework := last.Step == tracker.StepCode && (last.Result == tracker.ResBlocked || last.Result == tracker.ResQuestion) ||
		last.Step == tracker.StepChecks && (last.Result == tracker.ResFailed || last.Result == tracker.ResBlocked)

	return in.accepted && !rework
}

// landable says why the worktree may not land as it stands, "" when it may.
func landable(in *Input) string {
	if checksStale(in) {
		return "checks have not passed on this tree"
	}

	return judged(in)
}

// judged says why the review, design, gate replay or config check of the tree is missing, "" for none.
func judged(in *Input) string {
	if in.shape().Review != tracker.ReviewNone && !reviewedOrCarried(in, tracker.StepReview) {
		return "no clean review of this tree"
	}

	if needsDesign(in) && !reviewedOrCarried(in, tracker.StepDesign) {
		return "no clean design check of this tree"
	}

	if ReplayPending(in) {
		return "no gate replay of this tree"
	}

	if in.ConfigPending {
		return "its build has not checked config.yml"
	}

	return ""
}

// Passed says the clean review and design it needs and the gate replay stand on the tree itself, none carried by a
// Land; the full checks are the land's own requirement.
func Passed(in *Input) bool {
	own := *in
	own.Carried = false

	return judged(&own) == ""
}

// groomAsks says g waits for the user: an issue the user approves after its groom and no groom ask was answered on,
// or a question no answered ask held; a reply to a Go ask is the lead's card amendment, not a reason to ask again.
func groomAsks(in *Input, g *tracker.Step) bool {
	answered, asked := answeredAsks(in, g)
	if a := in.Item.Approving(tracker.BindAfterGroom); a != nil && a.By == tracker.ApproveUser && !answered {
		return true
	}

	return g.Output.Groom != nil &&
		slices.ContainsFunc(g.Output.Groom.Asks, func(q string) bool { return !slices.Contains(asked, q) })
}

// answeredAsks says the user answered the ask of a groomed groom before g, and the questions those with an answer asked.
func answeredAsks(in *Input, g *tracker.Step) (answered bool, asked []string) {
	grooms := groomSteps(in)

	for k := range grooms {
		s := &grooms[k]
		if a := askOf(in, s); s.ID < g.ID && s.Result == tracker.ResGroomed && a != nil && a.Answered > 0 {
			answered = answered || a.By != tracker.AuthorDeputy

			if s.Output.Groom != nil {
				asked = append(asked, s.Output.Groom.Asks...)
			}
		}
	}

	return answered, asked
}

func issueStart(in *Input) Decision {
	if g := in.Groom; g != nil && groomAsks(in, g) {
		a := askOf(in, g)

		switch {
		case a == nil:
			return Decision{Kind: AskUser, Ask: &AskSpec{Kind: AskGroom, Step: g.ID, Options: groomOptions()}}
		case a.Answered == 0:
			return Decision{Kind: Hold, Reason: reasonWaiting}
		case answerAction(a) == tracker.ActDrop:
			return Decision{Kind: Drop, Reason: reasonDropped}
		}
	}

	switch {
	case in.Item.Shape.Design == tracker.DesignMockup:
		return launch(in, tracker.StepMockup)
	case in.Item.Shape.Plan:
		return launch(in, tracker.StepPlan)
	}

	return launch(in, tracker.StepCode)
}

// The leader reasons of a step that ended with a question: `STEP asks: …` and the plan's `the plan is open: …`.
const (
	reasonAsks     = " asks: "
	reasonPlanOpen = "the plan is open: "
)

// Questioned says a leader reason is a step's question.
func Questioned(reason string) bool {
	step, _, asks := strings.Cut(reason, reasonAsks)

	return strings.HasPrefix(reason, reasonPlanOpen) || asks && step != "" && !strings.ContainsAny(step, " :")
}

// QuestionOptions are the answers to a step's question the leader puts to the user: its picks, each a reply that
// reruns the step, then Drop.
func QuestionOptions(picks []tracker.Option) []tracker.Option {
	out := make([]tracker.Option, 0, len(picks)+1)

	for _, o := range picks {
		if o.Key != keyDrop {
			out = append(out, tracker.Option{Key: o.Key, Label: o.Label, Action: tracker.ActReply})
		}
	}

	return append(out, tracker.Option{Key: keyDrop, Label: labelDrop, Action: tracker.ActDrop})
}

// afterQuestion asks the leader reason, or reruns the asking or blocked step a groom answered; code missing its plan
// plans first.
func afterQuestion(in *Input, last *tracker.Step, reason string) Decision {
	switch {
	case !groomedAfter(in, last):
		return Decision{Kind: Leader, Reason: reason}
	case last.Step == tracker.StepCode && in.Item.Shape.Plan && LastEnded(in.Steps, tracker.StepPlan) == nil:
		return launch(in, tracker.StepPlan)
	}

	return launch(in, last.Step)
}

func issueAfterStep(in *Input, last *tracker.Step) Decision {
	switch last.Result {
	case tracker.ResQuestion:
		if last.Step == tracker.StepMockup && unreadNotes(in, last) {
			return amend()
		}

		return afterQuestion(in, last, last.Step+reasonAsks+questionOf(last.Output.Question, last.Output.Report))
	case tracker.ResOpen:
		return afterQuestion(in, last, reasonPlanOpen+openText(last))
	}

	switch last.Step {
	case tracker.StepPlan:
		return issueAfterPlan(in, last)
	case tracker.StepMockup:
		opts := mockupOptions()
		if in.Item.Shape.MockupOnly {
			opts = mockupOnlyOptions()
		}

		return Decision{Kind: AskUser, Ask: &AskSpec{Kind: AskMockup, Step: last.ID, Shots: true, Options: opts}}
	case tracker.StepCode:
		if last.Result == tracker.ResBlocked {
			return afterQuestion(in, last, "coder blocked: "+last.Output.Report)
		}

		return codeBounce(in, last)
	case tracker.StepChecks:
		return issueAfterChecks(in, last)
	case tracker.StepReview, tracker.StepDesign:
		return issueAfterCheck(in, last)
	}

	return Decision{Kind: Leader, Reason: "no move follows a " + last.Step + " step"}
}

// codeBounce is the move after a done code step: files outside the plan send it back to the coder, the same files
// twice in a row to the leader, planned tests left unwritten to the coder, else an issue goes on to its review and a
// part to its checks. A file named since that step no longer counts.
func codeBounce(in *Input, last *tracker.Step) Decision {
	paths := tracker.StillOutside(contract.PlanOnly(last.Output.Findings), slices.Concat(in.Steps, in.grooms),
		in.Item.Files, last.ID)
	if len(paths) == 0 {
		if len(last.Output.MissingTests) > 0 {
			return launch(in, tracker.StepCode)
		}

		if in.Item.Kind == tracker.KindIssue {
			if quickDue(in, last) {
				return quick(in)
			}

			return issueReviewNext(in)
		}

		return launch(in, tracker.StepChecks)
	}

	again := outsideAgain(in.Steps, last, paths)
	if len(again) == 0 {
		return launch(in, tracker.StepCode)
	}

	reason := "code left files outside the plan again: " + strings.Join(again, ", ") +
		"; retry plan with these paths, or retry code to revert them"
	if in.Item.Kind == tracker.KindIssue {
		reason += ", or accept"
	}

	return Decision{Kind: Leader, Reason: reason}
}

// outsideAgain are the paths the done code step right before last also left outside the plan.
func outsideAgain(steps []tracker.Step, last *tracker.Step, paths []string) []string {
	k := slices.IndexFunc(steps, func(s tracker.Step) bool { return s.ID == last.ID })
	if k < 1 {
		return nil
	}

	prev := &steps[k-1]
	if prev.Step != tracker.StepCode || prev.Result != tracker.ResDone {
		return nil
	}

	return slices.DeleteFunc(slices.Clone(paths), func(p string) bool {
		return !slices.Contains(contract.PlanOnly(prev.Output.Findings), p)
	})
}

func issueAfterPlan(in *Input, last *tracker.Step) Decision {
	if last.Result == tracker.ResWontfix {
		return Decision{Kind: AskUser, Ask: &AskSpec{Kind: AskWontfix, Step: last.ID, Options: wontfixOptions()}}
	}

	if in.Item.Shape.Design == tracker.DesignMockup && mockupDue(in) {
		return launch(in, tracker.StepMockup)
	}

	return launch(in, tracker.StepCode)
}

// groomSteps are the lead's steps, wherever withoutCard left them.
func groomSteps(in *Input) []tracker.Step {
	out := slices.Clone(in.grooms)

	for k := range in.Steps {
		if in.Steps[k].Step == tracker.StepGroom {
			out = append(out, in.Steps[k])
		}
	}

	return out
}

// redrawDue says the newest mockup was approved and a groomed step after it changed what it shows.
func redrawDue(in *Input) bool {
	m := LastEnded(in.Steps, tracker.StepMockup)
	if m == nil {
		return false
	}

	a := askOf(in, m)
	if a == nil || a.Answered == 0 || answerAction(a) != tracker.ActApprove {
		return false
	}

	return slices.ContainsFunc(groomSteps(in), func(s tracker.Step) bool {
		return s.ID > m.ID && s.Result == tracker.ResGroomed && s.Output.Groom != nil && s.Output.Groom.Redraw
	})
}

// mockupDue says no approved mockup stands: none was drawn, the newest awaits its answer, or a redraw is due.
func mockupDue(in *Input) bool {
	m := LastEnded(in.Steps, tracker.StepMockup)
	if m == nil {
		return true
	}

	a := askOf(in, m)
	if a == nil || a.Answered == 0 || answerAction(a) != tracker.ActApprove {
		return true
	}

	return redrawDue(in)
}

// issueReviewNext is the move after an issue's code is ready for review.
func issueReviewNext(in *Input) Decision {
	if in.Carried {
		return issueFinish(in)
	}

	if in.shape().Review == tracker.ReviewNone || reviewHolds(in) {
		return issueDesignOrFinish(in)
	}

	return launch(in, tracker.StepReview)
}

// reviewHolds says a round of the review judged this tree clean and no code step came after it.
func reviewHolds(in *Input) bool {
	r := LastEnded(in.Steps, tracker.StepReview)
	if r == nil || r.Result != tracker.ResClean && r.Result != tracker.ResFindings || !cleanFor(in, tracker.StepReview) {
		return false
	}

	return !slices.ContainsFunc(in.Steps, func(s tracker.Step) bool { return s.Step == tracker.StepCode && s.ID > r.ID })
}

// issueAfterCheck follows a review or design round: blockers send the change back, and so do shoulds alone up to
// should_rounds; a review's findings wait for the design round the change still needs.
func issueAfterCheck(in *Input, last *tracker.Step) Decision {
	review := reviewReturns(in)

	if last.Step == tracker.StepReview {
		if review == nil {
			return issueDesignOrFinish(in)
		}

		d := returnMove(in, review)

		return designFirst(in, review, &d)
	}

	skipped := in.Item.Extra.Skips[tracker.StepDesign] != ""

	switch {
	case !skipped && blocking(last):
		return disputeLadder(in, last)
	case review != nil:
		return returnMove(in, review)
	case !skipped && shouldsReturn(in, last):
		return launch(in, tracker.StepCode)
	}

	return issueFinish(in)
}

func issueDesignOrFinish(in *Input) Decision {
	if DesignDue(in) {
		return launch(in, tracker.StepDesign)
	}

	return issueFinish(in)
}

// issueFinish ends clean rounds: missing review, design, done-when, gate replay, config check, then a tap-worthy or void
// Land's ask (a quick round first behind main or on an unseen tree), then missing checks, else land.
func issueFinish(in *Input) Decision {
	switch {
	case in.shape().Review != tracker.ReviewNone && !reviewedOrCarried(in, tracker.StepReview):
		return launch(in, tracker.StepReview)
	case needsDesign(in) && !reviewedOrCarried(in, tracker.StepDesign):
		return launch(in, tracker.StepDesign)
	}

	if unmet := unmetOf(in); len(unmet) > 0 && !acceptStands(in) {
		return afterUnmet(in, unmet)
	}

	switch replay := ReplayPending(in); {
	case (replay || in.ConfigPending) && in.Behind:
		return quick(in)
	case replay:
		return Decision{Kind: Hold, Reason: ReasonReplayRuns}
	case in.ConfigPending:
		return Decision{Kind: Hold, Reason: ReasonConfigRuns}
	}

	notes := notesOf(in)

	if reasons := uncovered(TapReasons(in), in.Approved); len(reasons) > 0 || LandVoid(in) {
		// An ask on a step of another tree never counts as answered on this one.
		last := LastEnded(in.Steps, "")
		if in.Behind || last.Tree != in.Tree {
			return quick(in)
		}

		return Decision{Kind: AskUser, Notes: notes, Ask: &AskSpec{Kind: AskFinal, Step: last.ID, Shots: needsDesign(in),
			Options: landOptions(in), Reasons: reasons}}
	}

	if checksStale(in) {
		return launch(in, tracker.StepChecks)
	}

	return Decision{Kind: Land, Notes: notes, Reload: autoReload(in)}
}

// afterUnmet reruns code that started before the card was stored, else hands its unmet lines to the leader.
func afterUnmet(in *Input, unmet []string) Decision {
	if LastEnded(in.Steps, tracker.StepCode).Started < in.CardAt {
		return launch(in, tracker.StepCode)
	}

	return Decision{Kind: Leader, Reason: "code left done-when lines unmet: " + strings.Join(unmet, "; ")}
}

// landOptions are the final ask's answers: the reload toggle shows when the change needs a reload, on and required
// when the lead said so or it adds a migration.
func landOptions(in *Input) []tracker.Option {
	required := in.Item.Shape.Reload || addsMigration(in)

	return finalOptions(required || slices.ContainsFunc(in.Changed, tracker.NeedsReload), required, required)
}

// addsMigration says the change touches the migrations: until patrol reloads, the CLI finds the database behind its build.
func addsMigration(in *Input) bool {
	return slices.ContainsFunc(in.Changed, func(p string) bool { return strings.HasPrefix(p, "app/internal/store/migrations/") })
}

// autoReload says a land without an ask reloads patrol.
func autoReload(in *Input) bool {
	return carriesReload(in) || addsMigration(in)
}

// carriesReload says the Land the land goes on from had the reload toggle on, so a land after new rounds reloads too.
func carriesReload(in *Input) bool {
	return in.LandReload && in.LandStands
}

// capGate stops a move going on with a check at RoundsSteward counted rounds (the steward hears once, until a newer retry)
// or RoundsUser (the user is asked); clean rounds don't count, a clean newest one passes, as does an asked rerun or dispute.
func capGate(in *Input, last *tracker.Step, d *Decision) Decision {
	check := cappedCheck(last, d)
	if check == "" {
		return *d
	}

	rounds := roundsOf(in, check)
	caps := in.roundsFor(check)
	n := len(rounds)

	switch {
	case n < caps.steward || rerunAsked(in, last, d):
		return *d
	case n >= caps.user:
		return Decision{Kind: AskUser, Reason: capRounds(check, n), Ask: &AskSpec{Kind: AskCap, Step: last.ID, Options: capOptions()},
			Dispute: contract.Only(rounds[n-1].Output.Findings, contract.SeverityBlocker)}
	case d.Reason == ReasonDispute:
		return *d
	case in.RetryStep != "" && in.RetriedAfter >= rounds[caps.steward-1].ID:
		return *d
	}

	return Decision{Kind: Leader, Reason: capReason(check, n)}
}

// rerunAsked says d launches a rerun that was asked for: the due retry, or the round that gave no result.
func rerunAsked(in *Input, last *tracker.Step, d *Decision) bool {
	return d.Kind == Launch && (rerunDue(in) && d.Step == in.RetryStep || last.Result == tracker.ResLost && d.Step == last.Step)
}

// cappedCheck is the check a move goes on with: the one d launches, or the one whose blocked round came last; "" for none.
func cappedCheck(last *tracker.Step, d *Decision) string {
	if d.Kind == Launch && (d.Step == tracker.StepReview || d.Step == tracker.StepDesign) {
		return d.Step
	}

	if (last.Step == tracker.StepReview || last.Step == tracker.StepDesign) && last.Result == tracker.ResFindings &&
		contract.Blocking(last.Output.Findings) && (d.Kind == Launch || d.Kind == Leader) {
		return last.Step
	}

	return ""
}

// afterApproval is the move after an approved mockup: a mockup-only issue is done unless a redraw is due, else plan, then code.
func afterApproval(in *Input) Decision {
	switch {
	case !in.Item.Shape.MockupOnly:
		if in.Item.Shape.Plan && LastEnded(in.Steps, tracker.StepPlan) == nil {
			return launch(in, tracker.StepPlan)
		}

		return launch(in, tracker.StepCode)
	case redrawDue(in):
		return launch(in, tracker.StepMockup)
	}

	return Decision{Kind: Done}
}

func issueAfterAsk(in *Input, a *tracker.Ask) Decision {
	if a.Answered == 0 {
		return Decision{Kind: Hold, Reason: reasonWaiting}
	}

	switch answerAction(a) {
	case tracker.ActDrop:
		return Decision{Kind: Drop, Reason: reasonDropped}
	case tracker.ActLand:
		// The approval was of another tree: the stale check reruns and the user is asked again.
		if landable(in) != "" || LandVoid(in) {
			return issueFinish(in)
		}

		return Decision{Kind: Land, Notes: notesOf(in), Reload: a.AnswerKey == KeyLandReload}
	case tracker.ActApprove:
		return afterApproval(in)
	case tracker.ActContinue:
		return issueAfterStep(in, LastEnded(in.Steps, ""))
	case tracker.ActAccept:
		return Decision{Kind: Accept}
	}

	// A reply or rework goes back to the step the ask followed; the answer is in the next brief.
	switch kindOf(in, a) {
	case AskMockup:
		return launch(in, tracker.StepMockup)
	case AskWontfix:
		return launch(in, tracker.StepPlan)
	}

	return launch(in, tracker.StepCode)
}

// groomedAfter says a groom ended groomed after the step last.
func groomedAfter(in *Input, last *tracker.Step) bool {
	return slices.ContainsFunc(in.grooms, func(s tracker.Step) bool { return s.ID > last.ID && s.Result == tracker.ResGroomed })
}

// amend has the lead rewrite the card of a taken issue from what was said since.
func amend() Decision { return Decision{Kind: Launch, Step: tracker.StepGroom, Role: tracker.RoleLead} }

// issueCard is the lead's own move: a regroom asked for, the questions its new card raised, or an amend that failed.
func issueCard(in *Input) (Decision, bool) {
	if regroom(in) {
		return amend(), true
	}

	a := LastEnded(in.Steps, tracker.StepGroom)
	if a == nil || a.ID <= in.RetriedAfter {
		return Decision{}, false
	}

	if a.Result != tracker.ResGroomed {
		switch q := askOf(in, a); {
		case q == nil:
		case q.Answered == 0:
			return Decision{Kind: Hold, Reason: reasonWaiting}, true
		case answerAction(q) == tracker.ActDrop:
			return Decision{Kind: Drop, Reason: reasonDropped}, true
		}

		if a.Ended < newsAt(in) {
			return Decision{}, false
		}

		return Decision{Kind: Leader, Reason: "the card update ended " + a.Result + ": " + a.Output.Report}, true
	}

	return issueCardAsk(in, a)
}

func regroom(in *Input) bool {
	// A new attempt has no steps, so retryDue alone repeats a retry an earlier attempt's card served.
	return in.RetryStep == tracker.StepGroom && retryDue(in) && (in.Groom == nil || in.Groom.ID <= in.RetriedAfter)
}

// issueCardAsk puts the questions of the amend a to the user and follows the answer.
func issueCardAsk(in *Input, a *tracker.Step) (Decision, bool) {
	if a.Output.Groom == nil || len(a.Output.Groom.Asks) == 0 || askOf(in, a) == nil && !groomAsks(in, a) {
		return Decision{}, false
	}

	switch q := askOf(in, a); {
	case q == nil:
		return Decision{Kind: AskUser, Ask: &AskSpec{Kind: AskGroom, Step: a.ID, Options: groomOptions()}}, true
	case q.Answered == 0:
		return Decision{Kind: Hold, Reason: reasonWaiting}, true
	case answerAction(q) == tracker.ActDrop:
		return Decision{Kind: Drop, Reason: reasonDropped}, true
	}

	return Decision{}, false
}

// issueReread puts the lead before a move the card has not caught up with, code before a move past work the card added,
// and the architect after a card the plan predates.
func issueReread(in *Input, d *Decision) Decision {
	if d.Kind != Launch && d.Kind != Land && d.Kind != AskUser && d.Kind != Done || d.Step == tracker.StepGroom {
		return *d
	}

	if newsAt(in) > readAt(in) && !askedRerun(in, d) {
		return amend()
	}

	*d = reworked(in, d)

	if redraw(in, d) {
		return launch(in, tracker.StepMockup)
	}

	if replan(in, d) {
		return launch(in, tracker.StepPlan)
	}

	return *d
}

// askedRerun is the due rerun of d's step: the leader that asked read the comments it answered, an unread merge aside.
func askedRerun(in *Input, d *Decision) bool {
	read := readAt(in)

	return d.Kind == Launch && d.Step == in.RetryStep && rerunDue(in) &&
		!slices.ContainsFunc(in.Comments, func(c tracker.Comment) bool { return c.Kind == tracker.CmtMerged && c.At > read })
}

// redraw is a plan or code launch of a mockup shape that must wait for an approved mockup.
func redraw(in *Input, d *Decision) bool {
	return d.Kind == Launch && (d.Step == tracker.StepPlan || d.Step == tracker.StepCode) &&
		in.Item.Shape.Design == tracker.DesignMockup && mockupDue(in)
}

// replan is a move to build on a plan older than the card.
func replan(in *Input, d *Decision) bool {
	return d.Kind == Launch && d.Step == tracker.StepCode && in.Item.Shape.Plan && in.PlanAt > 0 && in.CardAt > in.PlanAt
}

// worded says the answer a holds text the card may lack, its fix picks alone aside.
func worded(a *tracker.Ask) bool {
	return a.AnswerKey != tracker.AnswerClosed && !a.PicksOnly && strings.TrimSpace(a.AnswerText) != ""
}

// mockupNote says a sends the mockup back to the designer with text.
func mockupNote(in *Input, a *tracker.Ask) bool {
	return worded(a) && kindOf(in, a) == AskMockup && answerAction(a) == tracker.ActReply
}

// unreadNotes says mockup notes the card may lack stand and no groom came since the step last.
func unreadNotes(in *Input, last *tracker.Step) bool {
	read := readAt(in)

	return !slices.ContainsFunc(in.grooms, func(s tracker.Step) bool { return s.ID > last.ID }) &&
		slices.ContainsFunc(in.Asks, func(a tracker.Ask) bool { return a.Answered > read && mockupNote(in, &a) })
}

// newsAt is when the newest thing the card may not hold was said: a worded answer, a user's comment or a merge.
// Mockup notes are the designer's until the mockup is approved.
func newsAt(in *Input) int64 {
	var at int64

	drawing := in.Item.Shape.Design == tracker.DesignMockup && mockupDue(in)

	for k := range in.Asks {
		if a := &in.Asks[k]; a.Answered > at && worded(a) && (!drawing || !mockupNote(in, a)) {
			at = a.Answered
		}
	}

	for _, c := range in.Comments {
		if (c.Author == tracker.AuthorUser || c.Kind == tracker.CmtMerged) && c.At > at {
			at = c.At
		}
	}

	return at
}

// readAt is when the newest groomed or sent-back groom step began: what was said after it may be missing from the card.
func readAt(in *Input) int64 {
	var at int64

	if in.Groom != nil {
		at = in.Groom.Started
	} else {
		at = in.CardAt
	}

	grooms := groomSteps(in)
	for k := range grooms {
		if s := &grooms[k]; s.Result == tracker.ResBack && s.Started > at {
			at = s.Started
		}
	}

	return at
}

func withoutCard(in *Input) *Input {
	work := *in
	work.Steps = slices.DeleteFunc(slices.Clone(in.Steps), func(s tracker.Step) bool { return s.Step == tracker.StepGroom })
	work.grooms = slices.DeleteFunc(slices.Clone(in.Steps), func(s tracker.Step) bool { return s.Step != tracker.StepGroom })

	if work.RetryStep == tracker.StepGroom {
		work.RetryStep = ""
	}

	return &work
}
