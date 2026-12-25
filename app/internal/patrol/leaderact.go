package patrol

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"patrol/internal/area"
	"patrol/internal/areaplan"
	"patrol/internal/bus"
	"patrol/internal/contract"
	"patrol/internal/expert"
	"patrol/internal/flow"
	"patrol/internal/journal"
	"patrol/internal/leader"
	"patrol/internal/mrwatch"
	"patrol/internal/partflow"
	"patrol/internal/proc"
	"patrol/internal/release"
	"patrol/internal/store"
	"patrol/internal/supervise"
	"patrol/internal/tracker"
)

// leaderActions carries out what a leader answered, one line of what was done each; a run is told each refusal, a
// chat reads it in its reply.
func (p *Patrol) leaderActions(ctx context.Context, run *area.Run, o *area.Outcome) {
	for i := range run.Output.Actions {
		x := &run.Output.Actions[i]

		done, err := p.leaderAction(ctx, run, x)
		p.journalLeaderAct(ctx, run, x, done, err)

		if err != nil {
			subject := fmt.Sprintf("#%d", x.Item)
			if x.Do == area.DoAskOff {
				subject = fmt.Sprintf("instruction #%d", x.Instruction)
			}

			o.Errors = append(o.Errors, fmt.Sprintf("%s %s: %v", subject, x.Do, err))

			if run.Kind != area.KindChat && !staleAction(run, err) {
				p.tell(ctx, run.Area, fmt.Sprintf("Your action %s on %s was not carried out: %v. Correct your report and course.",
					x.Do, subject, err), bus.Topic{})
			}

			continue
		}

		if x.Item != 0 {
			o.Acted = append(o.Acted, x.Item)
		}

		o.Actions = append(o.Actions, done)
	}
}

// staleAction says the steward's action was refused because the item's state moved on; it is dropped, not told.
func staleAction(run *area.Run, err error) bool {
	return run.Area == leader.Steward && errors.Is(err, tracker.ErrState)
}

// journalLeaderAct records a leader's typed action, applied or refused, as `act.DO`; an unknown DO is `act.unknown`.
func (p *Patrol) journalLeaderAct(ctx context.Context, run *area.Run, x *area.Action, done string, err error) {
	if p.db == nil {
		return
	}

	kind, outcome, text := x.Do, actOK, done
	payload := map[string]any{}

	if err != nil {
		outcome, text = err.Error(), err.Error()
	}

	if errors.Is(err, errAction) {
		kind = "unknown"
		payload["do"] = x.Do
	}

	if x.Do == area.DoAskOff {
		payload["instruction"] = x.Instruction
	}

	if staleAction(run, err) {
		payload["stale"] = true
	}

	if errors.Is(err, contract.ErrCommandText) {
		payload["command_text"] = true
	}

	payload["outcome"] = outcome

	e := &journal.Event{Kind: "act." + kind, Actor: run.Area, Session: run.Session, Item: x.Item, Task: x.Task, Text: text,
		Payload: journal.JSON(payload)}
	if _, rerr := journal.Record(context.WithoutCancel(ctx), p.db, e); rerr != nil {
		p.board.Sayf("journal act.%s: %v", kind, rerr)
	}
}

var (
	errAction       = errors.New("unknown action")
	errRetryRefused = errors.New("retry refused")
	errKind         = errors.New("not an item of this leader")
)

func (p *Patrol) leaderAction(ctx context.Context, run *area.Run, x *area.Action) (string, error) {
	who := run.Area

	if x.Do == area.DoAskOff {
		if err := p.askOffBy(ctx, p.areaBrief().ReaderOfAgent(who, run.Kind), x.Instruction, x.Text, x.Repo); err != nil {
			return "", err
		}

		return fmt.Sprintf("asked the user to turn instruction #%d off", x.Instruction), nil
	}

	if done, ok, err := p.foremanAction(ctx, run, x); ok {
		return done, err
	}

	if err := p.leaderItem(ctx, x.Item, tracker.KindOf(who)); err != nil {
		return "", err
	}

	held := ""
	if p.runner != nil {
		held = p.runner.Held()[x.Item]
	}

	if bareComment(who, x, held) {
		return "", errAskUser
	}

	do, err := p.leaderDo(ctx, x, held)
	if err != nil {
		return "", err
	}

	return p.leaderDoes(ctx, run, x, do, held)
}

// bareComment says the steward's action is a comment that answers no one on an issue held by a step's question.
func bareComment(who string, x *area.Action, held string) bool {
	return who == leader.Steward && x.Do == area.DoComment && x.Reply == 0 && flow.Questioned(held)
}

// leaderItem refuses an item that is not of kind.
func (p *Patrol) leaderItem(ctx context.Context, id int64, kind tracker.Kind) error {
	it, err := p.tracker.Get(ctx, id)
	if err == nil && it.Kind != kind {
		err = fmt.Errorf("%w: #%d is a %s", errKind, id, it.Kind)
	}

	return err
}

func (p *Patrol) leaderDoes(ctx context.Context, run *area.Run, x *area.Action, do, held string) (string, error) {
	who := run.Area

	switch do {
	case area.DoRetry:
		return p.leaderRetry(ctx, run, x, held)
	case area.DoAccept:
		if who != leader.Steward {
			break
		}

		return fmt.Sprintf("#%d accepted as it stands", x.Item), p.runner.Accept(ctx, x.Item, who, x.Text, run.Started)
	case area.DoClose:
		return fmt.Sprintf("#%d closed wontfix", x.Item), p.runner.Close(ctx, x.Item, x.Text)
	case area.DoComment:
		return p.leaderComment(ctx, run, x)
	case area.DoAsk:
		p.askSage(ctx, run, x.Item, held, x.Text)

		return fmt.Sprintf("#%d asked the sage", x.Item), nil
	case area.DoReject, area.DoDropDep, area.DoDep, area.DoAskUser, area.DoLevel, area.DoMerge:
		if who == leader.Steward {
			return p.stewardOwn(ctx, who, x)
		}
	}

	return "", fmt.Errorf("%w %q", errAction, x.Do)
}

func (p *Patrol) leaderComment(ctx context.Context, run *area.Run, x *area.Action) (string, error) {
	var err error

	switch {
	case x.Reply != 0:
		_, err = p.tracker.ReplyOpen(ctx, x.Item, run.Area, x.Text, x.Reply, run.Started)
	case strings.Contains(x.Text, "```"):
		return "", errCommentCommand
	default:
		_, err = p.tracker.AddComment(ctx, x.Item, run.Area, x.Text, 0)
	}

	return fmt.Sprintf("#%d commented", x.Item), err
}

// stewardOwn carries out the steward's reject, drop-dep, dep, ask-user, level and merge.
func (p *Patrol) stewardOwn(ctx context.Context, who string, x *area.Action) (string, error) {
	switch x.Do {
	case area.DoMerge:
		return fmt.Sprintf("#%d merged into #%d", x.Item, x.Into), p.runner.MergeGrouped(ctx, x.Item, x.Into, who, x.Text)
	case area.DoLevel:
		return fmt.Sprintf("#%d level %s", x.Item, x.Level), p.runner.LevelIssue(ctx, x.Item, who, x.Level, x.Text)
	case area.DoDropDep:
		return fmt.Sprintf("#%d dep #%d dropped", x.Item, x.Dep), p.tracker.DropDep(ctx, x.Item, x.Dep, who, x.Text)
	case area.DoDep:
		return fmt.Sprintf("#%d waits for #%d", x.Item, x.Dep), p.runner.AddDep(ctx, x.Item, x.Dep, who, x.Text)
	case area.DoAskUser:
		opts := make([]tracker.Option, 0, len(x.Options))
		for _, o := range x.Options {
			opts = append(opts, tracker.Option{Key: o.Key, Label: o.Label})
		}

		return fmt.Sprintf("#%d asked the user", x.Item), p.runner.AskQuestion(ctx, x.Item, x.Text, opts, p.askUserAsIs(ctx, x.Item))
	}

	return fmt.Sprintf("#%d proposal %d rejected", x.Item, x.Proposal), p.runner.RejectProposal(ctx, x.Item, x.Proposal, x.Text)
}

// askUserAsIs says the item's two newest ask-user actions were both refused for a command in the text, so the next
// one goes to the user as is; a failed read says no.
func (p *Patrol) askUserAsIs(ctx context.Context, item int64) bool {
	if p.db == nil {
		return false
	}

	const refusals = 2

	events, err := journal.List(ctx, p.db, &journal.Query{Item: item, Kinds: []string{"act." + area.DoAskUser}, Limit: refusals, Newest: true})
	if err != nil || len(events) < refusals {
		return false
	}

	for k := range events {
		var refused struct {
			CommandText bool `json:"command_text"`
		}

		if json.Unmarshal(events[k].Payload, &refused) != nil || !refused.CommandText {
			return false
		}
	}

	return true
}

// leaderRetry reruns the step unless the round caps of an issue refuse it, in which case nothing is recorded.
func (p *Patrol) leaderRetry(ctx context.Context, run *area.Run, x *area.Action, held string) (string, error) {
	step := cmp.Or(x.Step, tracker.StepCode)

	if err := p.retryAllowed(ctx, x.Item, step); err != nil {
		return "", err
	}

	text, err := p.stewardFiles(ctx, run.Area, x, step, held)
	if err != nil {
		return "", err
	}

	x.Text = text

	if step == tracker.StepTeamReview {
		return fmt.Sprintf("#%d reruns %s", x.Item, step), p.retryTeamReview(ctx, run, x)
	}

	return fmt.Sprintf("#%d reruns %s", x.Item, step), p.tracker.Retry(ctx, x.Item, run.Area, step, x.Text, run.Started)
}

// codeAsks is the leader reason of a code step's question.
const codeAsks = tracker.StepCode + " asks: "

// stewardFiles checks the steward's retry against the files its decision adds outside the plan and returns the retry's
// text: a code retry on a code question must state them, and one that adds any goes to the plan or groom instead, whose
// text then asks to name them.
func (p *Patrol) stewardFiles(ctx context.Context, who string, x *area.Action, step, held string) (string, error) {
	if who != leader.Steward || p.runner == nil {
		return x.Text, nil
	}

	switch step {
	case tracker.StepCode:
		if strings.HasPrefix(held, codeAsks) && x.Files == nil {
			return "", fmt.Errorf("%w: a retry of code on its question states `files`, the files outside the plan the "+
				"decision adds, `[]` when it adds none", errRetryRefused)
		}

		unplanned, planStep, err := p.runner.Unplanned(ctx, x.Item, x.Files)
		if err != nil {
			return "", err
		}

		if len(unplanned) > 0 {
			return "", fmt.Errorf("%w: %s lie outside the plan: retry %s with them in `files`, so the step names them "+
				"before code", errRetryRefused, strings.Join(unplanned, ", "), planStep)
		}
	case tracker.StepPlan, tracker.StepGroom:
		if len(x.Files) > 0 {
			return strings.TrimSpace(x.Text + "\nName these files in the " + map[string]string{tracker.StepPlan: "plan's `files`",
				tracker.StepGroom: "groom's `fix`"}[step] + ": " + strings.Join(x.Files, ", ")), nil
		}
	}

	return x.Text, nil
}

// retryAllowed is errRetryRefused when the round caps of an issue refuse rerunning step.
func (p *Patrol) retryAllowed(ctx context.Context, id int64, step string) error {
	if p.runner == nil {
		return nil
	}

	refused, err := p.runner.RetryRefused(ctx, id, step)
	if err != nil {
		return err
	}

	if refused != "" {
		return fmt.Errorf("%w: %s", errRetryRefused, refused)
	}

	return nil
}

// requestRebase is the foreman's rebase of a part.
func (p *Patrol) requestRebase(ctx context.Context, run *area.Run, x *area.Action) (string, error) {
	if err := p.leaderItem(ctx, x.Item, tracker.KindPart); err != nil {
		return "", err
	}

	return p.rebasePart(ctx, x.Item, run.Area, x.Text, run.Started)
}

// rebasePart records the rebase of the part's pushed branch and reruns code; a failed rerun takes the record back.
func (p *Patrol) rebasePart(ctx context.Context, id int64, actor, text string, before int64) (string, error) {
	it, err := p.tracker.Get(ctx, id)
	if err != nil {
		return "", err
	}

	if rerr := p.tasks.RequestRebase(ctx, it.Repo, it.Branch); rerr != nil {
		return "", rerr
	}

	err = p.retryAllowed(ctx, id, tracker.StepCode)
	if err == nil {
		err = p.tracker.Retry(ctx, id, actor, tracker.StepCode, text, before)
	}

	if err != nil {
		return "", errors.Join(err, p.tasks.DropRebase(ctx, it.Repo, it.Branch))
	}

	return fmt.Sprintf("#%d reruns %s after a rebase", id, tracker.StepCode), nil
}

// ErrRebaseForeman is RebaseFailed's error when patrol started nothing and the foreman decides.
var ErrRebaseForeman = release.ErrRebaseForeman

// RebaseFailed sends the part holding the MR at url back to code on GitLab's first failed rebase, else to the foreman.
func (p *Patrol) RebaseFailed(ctx context.Context, url, failed string) (bool, error) {
	it, err := p.tracker.ByMR(ctx, url)
	if errors.Is(err, tracker.ErrNoItem) {
		return false, nil
	}

	if err != nil {
		return false, err
	}

	name := fmt.Sprintf("rebase-retried:%d", it.ID)

	seen, err := p.mark(ctx, name)
	if err != nil {
		return true, err
	}

	line, _, _ := strings.Cut(strings.TrimSpace(failed), "\n")
	why := "patrol already sent it back to code once"
	lost := p.approvalLoss(ctx, it.Task, url)

	if seen == "" {
		text := "GitLab could not rebase the MR (" + line + "). Rebase the branch onto the default branch, " +
			"resolve every conflict keeping both sides, and change nothing else."

		_, err = p.rebasePart(ctx, it.ID, tracker.RolePatrol, text, 0)
		if err == nil {
			p.tell(ctx, leader.Foreman, fmt.Sprintf("%s: part #%d sent back to code after GitLab could not rebase %s (%s).%s %s",
				it.Task, it.ID, url, line, lost, flow.NoticeNothingToDecide), bus.Topic{Item: it.ID, Task: it.Task})
			p.journal(ctx, kindPatrol, it.Task, fmt.Sprintf("sent part #%d back to code after GitLab could not rebase it", it.ID))

			return true, p.setMark(ctx, name, "1")
		}

		why = "patrol could not send it back to code: " + err.Error()
	}

	p.tell(ctx, leader.Foreman, fmt.Sprintf("%s: GitLab could not rebase %s of part #%d (%s); %s.%s Decide: your rebase action or another.",
		it.Task, url, it.ID, line, why, lost), bus.Topic{Item: it.ID, Task: it.Task})

	return true, ErrRebaseForeman
}

// approvalLoss warns that the conflict rebase of the MR at url resets its approval, in the task's MR news and in the
// returned sentence; empty when nobody approved.
func (p *Patrol) approvalLoss(ctx context.Context, task, url string) string {
	snapshots, err := mrwatch.NewRepository(p.db).Snapshots(ctx)
	if err != nil {
		p.board.Errorf(ctx, "rebase", "  %s %s: %v", task, url, err)

		return ""
	}

	approvers := snapshots[url].ApprovedBy
	if len(approvers) == 0 {
		return ""
	}

	text := mrwatch.NameOf(url) + ": approval by " + strings.Join(approvers, ", ") +
		" will be lost by the conflict rebase: ask for it again"
	if err = p.watcher.Notify(ctx, task, text, false); err != nil {
		p.board.Errorf(ctx, "rebase", "  %s %s: %v", task, url, err)
	}

	return " " + text + "."
}

// retryTeamReview reruns a part's team review with the open threads of its MR as what the review left.
func (p *Patrol) retryTeamReview(ctx context.Context, run *area.Run, x *area.Action) error {
	it, err := p.tracker.Get(ctx, x.Item)
	if err != nil {
		return err
	}

	lines, err := p.openThreadLines(ctx, &it)
	if err != nil {
		return err
	}

	return p.tracker.RetryTeamReview(ctx, x.Item, run.Area, x.Text, lines, run.Started)
}

// openThreadLines is a ThreadLine per open thread of the part's MR, "" for none.
func (p *Patrol) openThreadLines(ctx context.Context, it *tracker.Item) (string, error) {
	switch {
	case it.Kind != tracker.KindPart:
		return "", fmt.Errorf("%w: #%d is a %s", errKind, it.ID, it.Kind)
	case it.MR == "":
		return "", fmt.Errorf("%w: #%d has no MR", errNoMR, it.ID)
	}

	me, err := p.gitlab.CurrentUser(ctx)
	if err != nil {
		return "", fmt.Errorf("gitlab user: %w", err)
	}

	discussions, err := p.gitlab.Discussions(ctx, it.MR)
	if err != nil {
		return "", fmt.Errorf("discussions of %s: %w", it.MR, err)
	}

	open := mrwatch.OpenThreads(discussions, me)
	lines := make([]string, 0, len(open))

	for _, t := range open {
		lines = append(lines, partflow.ThreadLine(t.Discussion, t.Last, t.Path, t.Line, t.Body))
	}

	return strings.Join(lines, "\n"), nil
}

// startThreads runs `part-threads ID[ -- TEXT]`: the part's team review ends with the open threads of its MR, and its
// task starts when a stop or the foreman's off intake holds it.
func (p *Patrol) startThreads(ctx context.Context, arg string) error {
	id, note, err := idNote(arg)
	if err != nil {
		return err
	}

	it, err := p.tracker.Get(ctx, id)
	if err != nil {
		return err
	}

	if it.Kind != tracker.KindPart {
		return fmt.Errorf("#%d is a %s, not a part", id, it.Kind)
	}

	if refused := p.threadsMayStart(ctx, &it); refused != nil {
		return refused
	}

	lines, err := p.openThreadLines(ctx, &it)
	if err != nil {
		return err
	}

	if lines == "" {
		return fmt.Errorf("%s has no open threads", it.MR)
	}

	if err := p.tracker.RetryTeamReview(ctx, id, tracker.AuthorUser, note, lines, 0); err != nil {
		return err
	}

	run := p.taskRun(ctx, it.Task)
	if run == tracker.RunStop || run == tracker.RunAuto && !p.readIntake().On(ctx, leader.Foreman) {
		return p.setTaskRun(ctx, it.Task, tracker.RunStart)
	}

	return nil
}

// threadsMayStart refuses a part that is not working or runs a step no MR event ends.
func (p *Patrol) threadsMayStart(ctx context.Context, it *tracker.Item) error {
	if it.State != tracker.StateWorking {
		return fmt.Errorf("%w: #%d is %s: answer its question or resume it first", tracker.ErrState, it.ID, it.State)
	}

	steps, err := p.tracker.Steps(ctx, it.ID, 0)
	if err != nil {
		return err
	}

	for k := range steps {
		if s := &steps[k]; s.Ended == 0 && !partflow.Awaited(s.Step) {
			return fmt.Errorf("%w: the %s step of #%d runs: its threads go to the foreman after it", tracker.ErrState, s.Step, it.ID)
		}
	}

	return nil
}

// foremanAction carries out the foreman's own actions; false for any other.
func (p *Patrol) foremanAction(ctx context.Context, run *area.Run, x *area.Action) (done string, ok bool, err error) {
	who := run.Area
	if who != leader.Foreman {
		return "", false, nil
	}

	switch x.Do {
	case area.DoRebase:
		done, err = p.requestRebase(ctx, run, x)

		return done, true, err
	case area.DoThreads:
		if x.Threads == nil {
			return "", true, errNoThreads
		}

		err = p.leaderItem(ctx, x.Item, tracker.KindPart)
		if err == nil {
			err = p.sortThreads(ctx, x.Item, x.Threads)
		}

		if err == nil {
			err = p.tracker.PutDoc(ctx, x.Item, who, x.Threads)
		}

		return fmt.Sprintf("#%d threads sorted", x.Item), true, err
	case area.DoHold, area.DoUnhold:
		reason := strings.TrimSpace(x.Text)
		if x.Do == area.DoUnhold {
			reason = ""
		} else if reason == "" {
			return "", true, errHoldWhy
		}

		return fmt.Sprintf("%s %s", x.Task, x.Do), true, p.tasks.SetHold(ctx, x.Task, reason, who)
	}

	return "", false, nil
}

// teamReviewReport is the report of the part's newest team review that ended in threads; empty with no such step.
func (p *Patrol) teamReviewReport(ctx context.Context, id int64) (string, error) {
	steps, err := p.tracker.Steps(ctx, id, 0)
	if err != nil {
		return "", err
	}

	for k := range slices.Backward(steps) {
		if s := &steps[k]; s.Step == tracker.StepTeamReview && s.Result == tracker.ResThreads {
			return s.Output.Report, nil
		}
	}

	return "", nil
}

// roundWaits is errNoRound when the part's newest thread round was approved or its replies are posted.
func (p *Patrol) roundWaits(ctx context.Context, id int64) error {
	steps, err := p.tracker.Steps(ctx, id, 0)
	if err != nil {
		return err
	}

	tr := flow.ThreadRound(steps)
	if tr == nil {
		return nil
	}

	posted := slices.ContainsFunc(steps, func(s tracker.Step) bool {
		return s.ID > tr.ID && s.Step == tracker.StepPost && s.Result == tracker.ResPosted
	})
	if tr.Result != tracker.ResThreads || posted {
		return errNoRound
	}

	return nil
}

// sortThreads refuses a sort no round waits for, checks that th holds every thread of the team review report, then fills
// their place and text from it; with no report nothing is checked.
func (p *Patrol) sortThreads(ctx context.Context, id int64, th *tracker.Threads) error {
	if err := p.roundWaits(ctx, id); err != nil {
		return err
	}

	detail, err := p.teamReviewReport(ctx, id)
	if err != nil {
		return err
	}

	if lines := partflow.MissingThreads(th, detail); len(lines) > 0 {
		return fmt.Errorf("%w:\n%s", errThreadsMissing, strings.Join(lines, "\n"))
	}

	partflow.PlaceThreads(th, detail)

	return nil
}

var (
	errThreadsMissing = errors.New("threads without every thread of the team review")
	errNoThreads      = errors.New("threads without the sorted threads")
	errNoRound        = errors.New("no thread round waits for replies: retry team-review first, or retry code when the decision changes code")
	errHoldWhy        = errors.New("hold needs its reason in text")
	errNoMR           = errors.New("no MR to read the threads of")
	errAskUser        = errors.New("a step's question goes to the user as ask-user with options, or retry the step with your answer")
	errCommentCommand = errors.New("a comment with a code block: file the command as an `asks` entry with `command` and `dir`")
)

// leaderDo is the action patrol carries out: on an item held for the sage, or a kept card's comment, the sage first.
func (p *Patrol) leaderDo(ctx context.Context, x *area.Action, held string) (string, error) {
	sage := strings.HasSuffix(held, flow.AskSage) &&
		!slices.Contains([]string{area.DoAsk, area.DoClose, area.DoReject, area.DoAccept, area.DoLevel}, x.Do)
	kept := x.Do == area.DoComment && strings.HasSuffix(held, flow.KeptCard)

	if !sage && !kept {
		return x.Do, nil
	}

	answered, err := p.tracker.ExpertAnswered(ctx, x.Item, expert.Sage)
	if err != nil || answered {
		return x.Do, err
	}

	return area.DoAsk, nil
}

// askSage puts a leader's question on an item to the sage in the background and messages the answer back.
func (p *Patrol) askSage(ctx context.Context, run *area.Run, id int64, held, question string) {
	who := run.Area
	caller := &expert.Caller{Session: run.Session, Agent: who, Item: id}
	q := fmt.Sprintf("The %s's item #%d, read with `scripts/patrol %s show %d`; held: %s.\n%s", who, id, tracker.KindOf(who), id,
		cmp.Or(held, "no"), question)
	ctx = context.WithoutCancel(ctx)

	p.inflight.Go(fmt.Sprintf("sage ask #%d", id), supervise.Drain, func() {
		ask := p.ask
		if ask == nil {
			ask = p.Ask
		}

		c, err := ask(ctx, caller, expert.Sage, "", q)

		text := fmt.Sprintf("#%d sage: no answer: %v", id, err)
		if err == nil {
			text = fmt.Sprintf("#%d sage: %s", id, c.Text())
		}

		if _, err = p.areaRuns().Say(ctx, who, patrolName, text); err != nil {
			p.board.ErrorfFor(ctx, "sage-say", id, "", "%s #%d sage: %v", who, id, err)
		}
	})
}

var testFunc = regexp.MustCompile(`func (Test\w+)`)

// QueueUnblocks tells the owner of the plan whose item e lands or settles, and hands the steward the land e records when
// it may unblock an issue waiting for it; it runs in q's transaction.
func (p *Patrol) QueueUnblocks(ctx context.Context, q store.Querier, e *journal.Event) error {
	if err := p.tellPlanOwner(ctx, q, e); err != nil {
		return err
	}

	line, err := p.tracker.Unblocks(ctx, q, e, p.landTouched)
	if err != nil || line == "" {
		return err
	}

	_, err = p.areaRuns().SayOnceOn(ctx, q, area.Steward, patrolName, line, bus.Topic{})

	return err
}

// tellPlanOwner starts a run of the owner of the plan item e lands, drops or merges. The message carries no topic: a
// settled item closes the messages about it.
func (p *Patrol) tellPlanOwner(ctx context.Context, q store.Querier, e *journal.Event) error {
	var move struct {
		From tracker.State `json:"from"`
		To   tracker.State `json:"to"`
		Into int64         `json:"into"`
	}

	_ = json.Unmarshal(e.Payload, &move)

	if move.To == "" || move.From == tracker.StateLanded && move.To == tracker.StateDone {
		return nil
	}

	it, ok, err := p.tracker.PlanItemOf(ctx, q, e.Item)
	if err != nil || !ok || !areaplan.Has(p.paths.Root, it.Owner(), it.Ref) {
		return err
	}

	if _, known := p.cfg.Areas.Get(it.Owner()); !known {
		return nil
	}

	_, err = p.areaRuns().SayOnceOn(ctx, q, it.Owner(), patrolName, areaplan.Settled(&it, move.To, move.Into), bus.Topic{})

	return err
}

// landTouched is the paths and Go test names the commit changed; none when git cannot show it.
func (p *Patrol) landTouched(ctx context.Context, sha string) []string {
	out, err := proc.Git(ctx, p.paths.Root, "show", "--format=", "-U0", sha)
	if err != nil {
		return nil
	}

	var tokens []string

	for line := range strings.SplitSeq(out, "\n") {
		if path, ok := strings.CutPrefix(line, "+++ b/"); ok {
			tokens = append(tokens, path)
		}

		for _, m := range testFunc.FindAllStringSubmatch(line, -1) {
			tokens = append(tokens, m[1])
		}
	}

	slices.Sort(tokens)

	return slices.Compact(tokens)
}
