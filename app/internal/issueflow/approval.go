package issueflow

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"patrol/internal/area"
	"patrol/internal/tracker"
)

// The answers to an approval.
const (
	Approve = "approve"
	Rework  = "rework"
	Wontfix = "wontfix"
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
		r.askApproval(ctx, i, a, g)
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

// askApproval files the approval's ask for the work of cover, to the user or as its agent's check, and records it open.
func (r *Runner) askApproval(ctx context.Context, i *tracker.Item, a *tracker.Approval, cover *tracker.Step) {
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
		err = r.t.OpenApproval(ctx, i.ID, a.Bind, cover.ID, cover.Step, id)
	}

	if err != nil {
		r.errorf(ctx, "runner-approval", err, "#%d approval %s: %v", i.ID, a.String(), err)

		return
	}

	a.Asked, a.Step, a.Ask, a.Open = cover.ID, cover.Step, id, true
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
// step with text, wontfix closes the issue; the caller holds mu.
func (r *Runner) answerApproval(ctx context.Context, id int64, bind, actor, answer, text string) error {
	i, err := r.issueOf(ctx, id)
	if err != nil {
		return err
	}

	a := i.Approving(bind)
	if a == nil || !a.Open {
		return fmt.Errorf("%w %s on #%d", ErrNoApproval, bind, id)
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
