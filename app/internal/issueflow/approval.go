package issueflow

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode"

	"patrol/internal/area"
	"patrol/internal/contract"
	"patrol/internal/engine"
	"patrol/internal/flow"
	"patrol/internal/proc"
	"patrol/internal/tracker"
)

// The answers to an approval; approvalMoved closes one given on a change the lane no longer holds, to be asked again.
const (
	Approve = tracker.ApprovalGiven
	Rework  = "rework"
	Wontfix = "wontfix"

	approvalMoved = "moved"
)

// askGroomed asks each groomed issue's after:groom agent approval its newest groom lacks and arms the open one's check;
// the intake takes none while it is open, so no held step would arm it.
func (r *Runner) askGroomed(ctx context.Context, list []tracker.Item) {
	for k := range list {
		i := &list[k]

		a := i.Approving(tracker.BindAfterGroom)
		if i.Kind != tracker.KindIssue || i.State != tracker.StateGroomed || a == nil || groomAsk(a) {
			continue
		}

		if !a.Open {
			r.askNewGroom(ctx, i, a)
		}

		if a.Open {
			r.armHeld(ctx, i.ID, a.Bind)
		}
	}
}

// askNewGroom asks the approval when the issue's newest groom is later than the one it covered.
func (r *Runner) askNewGroom(ctx context.Context, i *tracker.Item, a *tracker.Approval) {
	steps, err := r.t.AllSteps(ctx, i.ID)
	if err != nil {
		r.errorf(ctx, "runner-approval", err, "#%d approval: %v", i.ID, err)

		return
	}

	if g := newestGroomed(steps); g != nil && g.ID > a.Asked {
		r.askApproval(ctx, i, a, g, "")
	}
}

// groomAsk says the approval is the user's after the groom, which the flow asks as its groom ask.
func groomAsk(a *tracker.Approval) bool {
	return a.Bind == tracker.BindAfterGroom && a.By == tracker.ApproveUser
}

func newestGroomed(steps []tracker.Step) *tracker.Step {
	for k := len(steps) - 1; k >= 0; k-- {
		if s := &steps[k]; s.Step == tracker.StepGroom && s.Result == tracker.ResGroomed {
			return s
		}
	}

	return nil
}

// askApproval files the approval's ask for the work of cover, a before:land one's on the change hash tree, to the user or
// as its agent's check, and records it open.
func (r *Runner) askApproval(ctx context.Context, i *tracker.Item, a *tracker.Approval, cover *tracker.Step, tree string) {
	ask := tracker.StepAsk{Text: approvalText(i, a, cover, r.t.UserLanguage()), Bind: a.Bind, Approval: true}
	if a.By != tracker.ApproveUser {
		ask.Agent = a.By
	}

	id, err := r.asks.FileStepAsk(ctx, i.ID, 0, &ask)
	if err == nil && id == 0 {
		// Another open check holds the bind: a later tick files it.
		return
	}

	if err == nil {
		err = r.t.OpenApproval(ctx, i.ID, a.Bind, cover.ID, cover.Step, id, tree)
	}

	if err != nil {
		r.errorf(ctx, "runner-approval", err, "#%d approval %s: %v", i.ID, a.String(), err)

		return
	}

	a.Asked, a.Step, a.Ask, a.Tree, a.Open = cover.ID, cover.Step, id, tree, true
}

// approvalText is what the approval asks of the work of cover: the user answers approve, rework or wontfix, an agent's
// check passed or failed.
func approvalText(i *tracker.Item, a *tracker.Approval, cover *tracker.Step, language string) string {
	if a.By == tracker.ApproveUser {
		return userApprovalText(i, a, cover, strings.EqualFold(strings.TrimSpace(language), "russian"))
	}

	what, when := approvalSubject(a, cover)

	return fmt.Sprintf("Approve %s of #%d %q %s (read it with `scripts/patrol issue show %d`): passed approves, "+
		"failed with what to change sends it back to %s.", what, i.ID, i.Title, when, i.ID, cover.Step)
}

// userApprovalText is the user's question, which says it is a repeat when the approval was asked before.
func userApprovalText(i *tracker.Item, a *tracker.Approval, cover *tracker.Step, russian bool) string {
	what, when := approvalSubject(a, cover)
	q := fmt.Sprintf("Approve %s of #%d %q %s: approve, rework with what to change, or wontfix with why.",
		what, i.ID, i.Title, when)
	again := "Asked again: a new " + strings.TrimPrefix(what, "the ") + " appeared since the last question."
	changed := "What changed:"

	if russian {
		what, news := "изменения", "появились новые изменения"

		switch cover.Step {
		case tracker.StepGroom:
			what, news = "groom", "появился новый groom"
		case tracker.StepPlan:
			what, news = "план", "появился новый план"
		}

		when := "чтобы начать работу"
		if a.Bind != tracker.BindAfterGroom {
			when = "перед " + a.Bind[len(tracker.BindBefore):]
		}

		q = fmt.Sprintf("Одобри %s #%d «%s», %s. Ответь approve, rework (и что изменить) или wontfix (и почему).",
			what, i.ID, i.Title, when)
		again = "Это повторный вопрос: после прошлого " + news + "."
		changed = "Что изменилось:"
	}

	if a.Asked == 0 {
		return q
	}

	if report := strings.TrimSpace(cover.Output.Report); report != "" {
		again += "\n\n" + changed + "\n" + report
	}

	return again + "\n\n" + q
}

// approvalSubject names the covered work and when the approval holds it.
func approvalSubject(a *tracker.Approval, cover *tracker.Step) (what, when string) {
	what = "the change"

	switch cover.Step {
	case tracker.StepGroom:
		what = "the groom"
	case tracker.StepPlan:
		what = "the plan"
	}

	when = "to start its work"
	if a.Bind != tracker.BindAfterGroom {
		when = "before its " + a.Bind[len(tracker.BindBefore):]
	}

	return what, when
}

// ErrNoApproval refuses an answer to an approval the issue has not open.
var ErrNoApproval = errors.New("no open approval")

// answerApproval settles the issue's open approval at bind by actor: approve lets it go on, rework reruns the covered
// step with text, wontfix closes the issue; an approve before the land of a change that moved is asked again. The caller
// holds mu.
func (r *Runner) answerApproval(ctx context.Context, id int64, bind, actor, answer, text string) error {
	i, err := r.issueOf(ctx, id)
	if err != nil {
		return err
	}

	a := i.Approving(bind)
	if a == nil || !a.Open {
		return fmt.Errorf("%w %s on #%d", ErrNoApproval, bind, id)
	}

	if answer == Approve && bind == tracker.BindBeforeLand && !r.holdsTree(ctx, &i, a.Tree) {
		answer = approvalMoved
	}

	if cerr := r.t.CloseApproval(ctx, id, bind, answer); cerr != nil {
		return cerr
	}

	defer r.wake()

	switch answer {
	case Rework:
		return r.t.Retry(ctx, id, actor, a.Step, text, 0)
	case Wontfix:
		if serr := r.stopSteps(ctx, id); serr != nil {
			return serr
		}

		return r.CloseItem(ctx, &i, tracker.StateWontfix, text)
	}

	return nil
}

// holdsTree says the issue's lane holds the change hash tree now, with no conflict; an unread lane does not.
func (r *Runner) holdsTree(ctx context.Context, i *tracker.Item, tree string) bool {
	r.dropLane(i.ID)

	in, err := r.Input(ctx, i)
	if err != nil {
		r.errorf(ctx, "runner-approval", err, "#%d approval: %v", i.ID, err)

		return false
	}

	return tree != "" && len(in.Conflict) == 0 && in.Tree == tree
}

// approvalAnswer is the approval answer a user's verdict on its ask gives: done approves, a reply reworks, a refusal
// closes it wontfix.
func approvalAnswer(verdict string) string {
	switch verdict {
	case area.VerdictReply:
		return Rework
	case area.VerdictRefused:
		return Wontfix
	}

	return Approve
}

// HandApproval moves the open approval at bind off its check, which went to the user, onto their ask; 0 asks anew.
func (r *Runner) HandApproval(ctx context.Context, id int64, bind string, check, ask int64) {
	r.mu.Lock()
	defer r.mu.Unlock()

	i, err := r.t.Get(ctx, id)
	if a := i.Approving(bind); err != nil || a == nil || !a.Open || a.Ask != check {
		return
	}

	if err = r.t.MoveApproval(ctx, id, bind, ask); err != nil {
		r.errorf(ctx, "runner-approval", err, "#%d approval %s: %v", id, bind, err)
	}

	r.wake()
}

// CheckApproval settles the approval an agent's check at bind answered: passed approves, failed reworks with text; a
// later result leaves it open. False: the issue has no open approval there.
func (r *Runner) CheckApproval(ctx context.Context, id int64, bind, agent, result, text string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()

	i, err := r.t.Get(ctx, id)
	if a := i.Approving(bind); err != nil || a == nil || !a.Open {
		return false
	}

	answer := map[string]string{area.CheckPassed: Approve, area.CheckFailed: Rework}[result]
	if answer == "" {
		return true
	}

	if err = r.answerApproval(ctx, id, bind, tracker.RolePatrol, answer, agent+": "+text); err != nil {
		r.errorf(ctx, "runner-approval", err, "#%d approval %s: %v", id, bind, err)
	}

	return true
}

// AnswerItemAsk answers the issue's ask through answer: an approval's goes on, reworks or closes the issue; another
// refused or replied before: ask becomes the user's comment.
func (r *Runner) AnswerItemAsk(
	ctx context.Context, item, ask int64, bind, verdict, text string, answer func(context.Context) error,
) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if verdict == area.VerdictReply && bareApprove(text) {
		i, err := r.t.Get(ctx, item)
		if err != nil {
			return err
		}

		if i.ApprovalAsking(ask) != nil {
			return fmt.Errorf("%w: a reply of %q sends the work back: press Approve or run `scripts/patrol area answer %d approve`",
				area.ErrAreas, text, ask)
		}
	}

	if err := answer(ctx); err != nil {
		return err
	}

	defer r.wake()

	i, err := r.t.Get(ctx, item)
	if err != nil {
		return err
	}

	if a := i.Approving(bind); a != nil && a.Open && a.Ask == ask {
		return r.answerApproval(ctx, item, bind, tracker.AuthorUser, approvalAnswer(verdict), text)
	}

	open := i.State == tracker.StateWorking || i.State == tracker.StateAsking
	if !open || verdict == area.VerdictDone || !strings.HasPrefix(bind, tracker.BindBefore) {
		return nil
	}

	_, err = r.t.AddComment(ctx, item, tracker.AuthorUser, cmp.Or(text, "Refused the ask bound "+bind+"."), 0)

	return err
}

// bareApprove says the text is only the word approve.
func bareApprove(text string) bool {
	word := strings.TrimFunc(text, func(c rune) bool { return unicode.IsSpace(c) || unicode.IsPunct(c) })

	return strings.EqualFold(word, Approve)
}

// readApproved fills what the newest answered Land covers of the lane, and whether the deputy's may no longer stand.
func (r *Runner) readApproved(ctx context.Context, in *flow.Input) {
	in.DeputyVoid = false

	if a := flow.NewestAnswer(in.Asks); a != nil && a.By == tracker.AuthorDeputy && landAnswer(a) {
		in.DeputyVoid = !r.deputyLandStands(ctx, in, a)
	}

	in.Approved, in.Carried = r.approvedOf(ctx, in)
	in.LandReload = landReloadAnswered(in.Asks)
}

// landReloadAnswered says the newest answered ask was a Land with the reload toggle on.
func landReloadAnswered(asks []tracker.Ask) bool {
	a := flow.NewestAnswer(asks)

	return a != nil && landAnswer(a) && a.AnswerKey == flow.KeyLandReload
}

func landAnswer(a *tracker.Ask) bool {
	return slices.ContainsFunc(a.Options, func(o tracker.Option) bool { return o.Key == a.AnswerKey && o.Action == tracker.ActLand })
}

// named says the question carries the reason's line and every one of its items.
func named(question string, r *flow.Reason) bool {
	return strings.Contains(question, engine.ReasonTexts()[r.Kind]) &&
		!slices.ContainsFunc(r.Items, func(it string) bool { return !strings.Contains(question, it) })
}

// blockedSince says a review or design round started at or after since found blockers.
func blockedSince(steps []tracker.Step, since int64) bool {
	return slices.ContainsFunc(steps, func(s tracker.Step) bool {
		return (s.Step == tracker.StepReview || s.Step == tracker.StepDesign) && s.Started >= since &&
			contract.Blocking(s.Output.Findings)
	})
}

// guarded are the files of a protected or risky reason, nil for any other.
func guarded(r *flow.Reason) []string {
	if r.Kind == flow.ReasonProtected || r.Kind == flow.ReasonRisky {
		return r.Items
	}

	return nil
}

// answeredOnTree says the step a was asked on saw the tree the checkout has now.
func answeredOnTree(in *flow.Input, a *tracker.Ask) bool {
	k := slices.IndexFunc(in.Steps, func(s tracker.Step) bool { return s.ID == a.Step })

	return k >= 0 && in.Tree != "" && in.Steps[k].Tree == in.Tree
}

// landQuestions are the newest Land's question, then the earlier Lands' of the attempt back to the first other answer,
// the tree-bound ones of a phone and the deputy left out.
func landQuestions(in *flow.Input, newest *tracker.Ask) []string {
	earlier := slices.DeleteFunc(slices.Clone(in.Asks), func(a tracker.Ask) bool {
		return a.Answered == 0 || a.Answered >= newest.Answered
	})
	slices.SortFunc(earlier, func(x, y tracker.Ask) int { return cmp.Compare(y.Answered, x.Answered) })

	out := []string{newest.Question}

	for k := range earlier {
		a := &earlier[k]
		if a.Tree != "" {
			continue
		}

		if !landAnswer(a) || !slices.ContainsFunc(in.Steps, func(s tracker.Step) bool { return s.ID == a.Step }) {
			break
		}

		out = append(out, a.Question)
	}

	return out
}

// approvedOf are the tap reasons the newest answered Land covered, with no blocked round since: all on its tree, else,
// unless tree-bound, after a conflict or rebase with no new code those a Land question named; carried: no guarded change.
func (r *Runner) approvedOf(ctx context.Context, in *flow.Input) (approved []flow.Reason, carried bool) {
	a := flow.NewestAnswer(in.Asks)
	if a == nil || !landAnswer(a) || blockedSince(in.Steps, a.Answered) ||
		a.Tree != "" && (!answeredOnTree(in, a) || flow.LandVoid(in)) {
		return nil, false
	}

	if a.Tree != "" || answeredOnTree(in, a) {
		return flow.TapReasons(in), true
	}

	if fixedAfterChecks(in.Steps, a.Step) || r.recodedSince(ctx, in, a) {
		return nil, false
	}

	ref := conflictRef(in.Item.ID)
	if !r.unchangedSince(ctx, in.Item.ID, ref, a.Answered, nil) {
		ref = answeredRef(in.Item.ID)
		if !landAnsweredLast(in) || !r.unchangedSince(ctx, in.Item.ID, ref, a.Answered, nil) {
			return nil, false
		}
	}

	carried = true
	questions := landQuestions(in, a)

	for _, reason := range flow.TapReasons(in) {
		files := guarded(&reason)

		if slices.ContainsFunc(questions, func(q string) bool { return named(q, &reason) }) &&
			r.unchangedSince(ctx, in.Item.ID, ref, a.Answered, files) {
			approved = append(approved, reason)
		} else if files != nil {
			carried = false
		}
	}

	return approved, carried
}

// recodedSince says a code step after the Land's ask did more than resolve a conflict; patrol's own retries don't count.
func (r *Runner) recodedSince(ctx context.Context, in *flow.Input, a *tracker.Ask) bool {
	later := func(s tracker.Step) bool { return s.Step == tracker.StepCode && s.ID > a.Step }
	if !slices.ContainsFunc(in.Steps, later) {
		return false
	}

	if in.CardAt > a.Answered || slices.ContainsFunc(in.Steps, func(s tracker.Step) bool {
		return later(s) && s.Result == tracker.ResDone && len(s.Output.Conflict) == 0
	}) {
		return true
	}

	retries, err := r.t.Reruns(ctx, in.Item.ID, tracker.StepCode, a.Step)
	if err != nil {
		r.sayf("#%d: the Land is not carried: %v", in.Item.ID, err)

		return true
	}

	return slices.ContainsFunc(retries, func(re tracker.Rerun) bool { return re.Actor != tracker.RolePatrol })
}

// fixedAfterChecks says full checks failed after the step asked, main not red, and a code step then ended done.
func fixedAfterChecks(steps []tracker.Step, asked int64) bool {
	k := slices.IndexFunc(steps, func(s tracker.Step) bool {
		return s.ID > asked && s.Step == tracker.StepChecks && s.Result == tracker.ResFailed && !s.Output.Quick &&
			s.Output.MainRed == ""
	})

	return k >= 0 && slices.ContainsFunc(steps[k:], func(s tracker.Step) bool {
		return s.Step == tracker.StepCode && s.Result == tracker.ResDone
	})
}

// landAnsweredLast says the newest answer is a Land that stands and no code step has started since its ask.
func landAnsweredLast(in *flow.Input) bool {
	a := flow.NewestAnswer(in.Asks)

	return a != nil && landAnswer(a) && !flow.LandVoid(in) && !slices.ContainsFunc(in.Steps, func(s tracker.Step) bool {
		return s.Step == tracker.StepCode && s.ID > a.Step
	})
}

// unchangedSince says ref holds a lane commit set aside after since and each path changes against main in the
// worktree as in that commit.
func (r *Runner) unchangedSince(ctx context.Context, id int64, ref string, since int64, files []string) bool {
	wt := r.Worktree(id)

	sha, err := proc.VerifyRef(ctx, wt, ref)
	if err != nil {
		return false
	}

	if at, terr := r.commitTime(ctx, wt, sha); terr != nil || at < since {
		return false
	}

	if len(files) == 0 {
		return true
	}

	key, keyed := patchKey(ctx, wt, sha, files)
	if same, seen := r.seenUnchanged(id, key); keyed && seen {
		return same
	}

	before, after, err := r.commitAndLanePatches(ctx, wt, sha)
	if err != nil {
		return false
	}

	same := !slices.ContainsFunc(files, func(p string) bool { return patchID(before[p]) != patchID(after[p]) })
	if keyed {
		r.keepUnchanged(id, key, same)
	}

	return same
}
