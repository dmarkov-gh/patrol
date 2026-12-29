package arearun

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"patrol/internal/area"
	"patrol/internal/areabrief"
	"patrol/internal/areamsg"
	"patrol/internal/issueflow"
	"patrol/internal/session"
	"patrol/internal/tasks"
	"patrol/internal/tracker"
	"patrol/internal/usage"
)

var errNoConversation = errors.New("no conversation to resume")

// RefusedPrefix opens the message that tells an agent what patrol refused of its run.
const RefusedPrefix = "Refused in run #"

// RefusedText is the message that tells the agent what its run's output got refused.
func RefusedText(run int64, errs []string) string {
	var b strings.Builder

	fmt.Fprintf(&b, "%s%d, patrol refused:\n", RefusedPrefix, run)

	for _, e := range errs {
		b.WriteString("- " + e + "\n")
	}

	b.WriteString("Fix and send again only what was refused: what patrol carried out, such as a filed #N, stays and is not sent again.")

	return b.String()
}

// RefusedRun is the run a message of RefusedText names.
func RefusedRun(body string) (run int64, ok bool) {
	rest, ok := strings.CutPrefix(body, RefusedPrefix)
	if !ok {
		return 0, false
	}

	id, _, ok := strings.Cut(rest, ",")
	run, err := strconv.ParseInt(id, 10, 64)

	return run, ok && err == nil
}

func clock(unix int64) string { return time.Unix(unix, 0).Format("15:04") }

// resumeUnanswered resumes the conversation of a message or call run whose output left a taken message that owes a
// reply without a fitting reply, once per run; true when it resumed, the run then still open.
func (r *Runner) resumeUnanswered(ctx context.Context, run *area.Run) bool {
	if !areamsg.AnswersMessages(run) || run.Session == "" {
		return false
	}

	runs := r.st.Runs()

	missing, err := runs.Unanswered(ctx, run)
	if err != nil || len(missing) == 0 {
		return false
	}

	err = runs.SetFirstOutput(ctx, run.ID, &run.Output)
	if err == nil {
		if err = r.relaunch(ctx, run, area.UnansweredPrompt(missing)); err != nil {
			err = errors.Join(err, runs.DropFirstOutput(ctx, run.ID))
		}
	}

	if err != nil {
		r.env.Board().Warnf("  area %s: %s run #%d not resumed: %v", run.Area, run.Kind, run.ID, err)

		return false
	}

	r.env.Board().Sayf("  area %s: %s run #%d resumed for %s without a fitting reply", run.Area, run.Kind, run.ID, area.UnfitRefs(missing))

	return true
}

// resumeOrFirst resumes a run once, and has a resumed run that gave no answer settle with its first answer.
func (r *Runner) resumeOrFirst(ctx context.Context, run *area.Run, out *area.Output, ok bool, end string) (resumed, has bool, err error) {
	first, err := r.st.Runs().FirstOutput(ctx, run.ID)
	if err != nil {
		return false, false, err
	}

	if first != nil {
		if !ok {
			*out = *first
		}

		return false, true, nil
	}

	if !ok || end != "" {
		return false, ok, nil
	}

	run.Output = *out

	return r.resumeUnanswered(ctx, run), true, nil
}

// relaunch starts the run's session again in its conversation with prompt.
func (r *Runner) relaunch(ctx context.Context, run *area.Run, prompt string) error {
	s, err := r.env.Sessions().Get(ctx, run.Session)
	if err != nil {
		return err
	}

	if s == nil || s.ClaudeID == "" {
		return errNoConversation
	}

	args, err := r.args(ctx, run, run.Session)
	if err != nil {
		return err
	}

	return r.env.Sessions().Detached(ctx, s, args, prompt, r.AreaLog(run), nil)
}

// SettleRun ends a run whose session exited or ran past area_timeout; false while it still runs.
func (r *Runner) SettleRun(ctx context.Context, run *area.Run) (bool, error) {
	end, running, err := r.RunEnd(ctx, run)
	if err != nil || running {
		return false, err
	}

	run.Minutes = max(1, int(time.Since(time.Unix(run.Started, 0)).Round(time.Minute)/time.Minute))

	if run.Kind == area.KindChat {
		return true, r.settleAgentChat(ctx, run, end)
	}

	out, tokens, ok := area.Result(r.AreaLog(run))
	run.Tokens = tokens

	resumed, ok, err := r.resumeOrFirst(ctx, run, &out, ok, end)
	if err != nil || resumed {
		return false, err
	}

	if lim, found := usage.ReadLimits(r.AreaLog(run)); !ok && found && lim.Rejected {
		return true, r.endLimited(ctx, run, &lim)
	}

	if ok {
		run.Outcome = r.acts.Execute(ctx, run, &out)
	} else {
		r.endUnanswered(ctx, run, end)
	}

	r.AfterRun(ctx, run)
	r.env.Board().Sayf("  area %s: %s run #%d %s %s", run.Area, run.Kind, run.ID, run.Result, run.Output.Report)

	return true, r.endRun(ctx, run)
}

// TellRefused sends the agent its run's new refusals; one a taken refusal message lists only journals patrol.error.
func (r *Runner) TellRefused(ctx context.Context, run *area.Run) {
	if len(run.Outcome.Errors) == 0 || run.Kind == area.KindChat {
		return
	}

	taken, err := r.st.Runs().Taken(ctx, run.ID)
	if err != nil {
		run.Outcome.Errors = append(run.Outcome.Errors, err.Error())

		return
	}

	var repeated, fresh []string

	for _, e := range run.Outcome.Errors {
		if slices.ContainsFunc(taken, func(m area.Message) bool {
			return m.Author == patrolName && strings.HasPrefix(m.Body, RefusedPrefix) &&
				strings.Contains(m.Body, "\n- "+e+"\n")
		}) {
			repeated = append(repeated, e)
		} else {
			fresh = append(fresh, e)
		}
	}

	if len(repeated) > 0 {
		r.env.Board().Errorf(ctx, "area-refused:"+run.Area, "  area %s: run #%d refused again: %s", run.Area, run.ID,
			strings.Join(repeated, "; "))
	}

	if len(fresh) == 0 {
		return
	}

	if _, err = r.st.Runs().SayAnswer(ctx, run.Area, patrolName, RefusedText(run.ID, fresh)); err != nil {
		run.Outcome.Errors = append(run.Outcome.Errors, err.Error())
	}
}

// endUnanswered ends a run with no answer: end names why patrol ended it, else its claude never started or gave none.
func (r *Runner) endUnanswered(ctx context.Context, run *area.Run, end string) {
	switch {
	case end != "":
		run.Result = end
	case run.Kind == area.KindMessage && !area.Started(r.AreaLog(run)):
		r.endNotStarted(ctx, run)

		return
	default:
		run.Result = area.EndNoAnswer
	}

	r.st.Messages().ReleaseMessages(ctx, run)
}

// endNotStarted requeues a not-started run's messages uncounted; a second one in a row releases them.
func (r *Runner) endNotStarted(ctx context.Context, run *area.Run) {
	reason := area.LogTail(r.AreaLog(run))
	if reason == "" {
		reason = area.EmptyLog
	}

	run.Result, run.Output.Report = area.EndNotStarted, "claude did not start: "+reason

	runs := r.st.Runs()

	prev, err := runs.LastResult(ctx, run.Area, run.ID)
	if err == nil && prev != area.EndNotStarted {
		err = runs.Requeue(ctx, run.ID)
		if err == nil {
			return
		}
	}

	if err != nil {
		run.Outcome.Errors = append(run.Outcome.Errors, err.Error())
	}

	r.st.Messages().ReleaseMessages(ctx, run)
}

// endRun records the run's end; the mechanic's message run then files the issues of its repeating errors.
func (r *Runner) endRun(ctx context.Context, run *area.Run) error {
	if err := r.st.Runs().End(ctx, run); err != nil {
		return err
	}

	if run.Area == areabrief.Mechanic && run.Kind == area.KindMessage {
		if err := r.st.ErrorRepeats(ctx); err != nil {
			r.env.Board().Warnf("error repeats: %v", err)
		}
	}

	return nil
}

// endLimited ends a run the account's usage limit rejected: its messages queue again, no attempt counted, and the
// reset time reaches the usage checks even when the session's exit went unseen.
func (r *Runner) endLimited(ctx context.Context, run *area.Run, lim *usage.Limits) error {
	run.Result, run.Output.Report = area.EndLimited, "usage limit rejected until "+clock(lim.Until)

	if lim.Until > time.Now().Unix() {
		r.lim.Note(ctx, r.lim.Profile(run.Area), *lim)
	}

	if err := r.st.Runs().Requeue(ctx, run.ID); err != nil {
		run.Outcome.Errors = append(run.Outcome.Errors, err.Error())
	}

	r.AfterRun(ctx, run)
	r.env.Board().Sayf("  area %s: %s run #%d %s %s", run.Area, run.Kind, run.ID, run.Result, run.Output.Report)

	return r.st.Runs().End(ctx, run)
}

// settleAgentChat ends the run of a closed agent chat with the output and outcome its acts and close stored, else
// closed without a result.
func (r *Runner) settleAgentChat(ctx context.Context, run *area.Run, end string) error {
	defer r.acts.LockActs()()

	if cur, err := r.acts.OpenRun(ctx, run.ID); err == nil {
		run.Output, run.Outcome = cur.Output, cur.Outcome
	}

	r.st.Chats().SettleSketch(ctx, run)

	if run.Output.Report != "" {
		run.Result = cmp.Or(run.Output.Result, area.ResAnswer)
	} else {
		run.Result, run.Output.Report = cmp.Or(end, area.EndClosed), "closed without a result"
	}

	r.AfterRun(ctx, run)
	r.env.Board().Sayf("  area %s: chat run #%d %s %s", run.Area, run.ID, run.Result, run.Output.Report)

	return r.st.Runs().End(ctx, run)
}

// AfterRun stops the designer's preview, drops its board dump and commits the agent's folder.
func (r *Runner) AfterRun(ctx context.Context, run *area.Run) {
	if run.Kind == area.KindDeep && run.Area == areabrief.Designer {
		r.acts.EndDesign(ctx, run)
	}

	if t := r.st.Tasks(); t != nil {
		subject := fmt.Sprintf("Update agent folder from run #%d", run.ID)
		if run.Kind == area.KindChat {
			subject = fmt.Sprintf("Update agent folder from chat run #%d", run.ID)
		}

		if err := t.CommitAgent(ctx, run.Area, subject); err != nil {
			run.Outcome.Errors = append(run.Outcome.Errors, err.Error())
		}

		r.commitDocs(ctx, t, run)
	}
}

// commitDocs commits the doc files the agent's seats grant as one commit; a secret or a site name in the diff
// commits nothing, restores the files and files a security issue.
func (r *Runner) commitDocs(ctx context.Context, t *tasks.Tasks, run *area.Run) {
	files := r.env.Sessions().Roles().WritesOf(run.Area)
	if len(files) == 0 {
		return
	}

	names := func(ctx context.Context, added string) (string, error) {
		err := r.acts.LandNames(ctx, added)
		if ne, ok := errors.AsType[*issueflow.NamesError](err); ok {
			return "a site name in the diff: " + ne.Lines, nil
		}

		return "", err
	}

	sha, diff, err := t.CommitGranted(ctx, files, fmt.Sprintf("Update docs from run #%d", run.ID), names)

	if blocked, ok := errors.AsType[*tasks.BlockedError](err); ok {
		r.fileDocBlock(ctx, run, blocked)

		return
	}

	if err != nil {
		run.Outcome.Errors = append(run.Outcome.Errors, err.Error())

		return
	}

	run.Outcome.DocCommit, run.Outcome.DocDiff = sha, diff
}

// fileDocBlock files the security issue of a blocked doc commit, its diff masked.
func (r *Runner) fileDocBlock(ctx context.Context, run *area.Run, blocked *tasks.BlockedError) {
	id, err := r.st.Tracker().File(ctx, &tracker.NewItem{Category: tracker.CategorySecurity,
		Origin: tracker.OriginArea + run.Area, Title: fmt.Sprintf("Doc commit of %s run #%d blocked", run.Area, run.ID),
		Body: fmt.Sprintf("%s\n\nThe granted docs are back at HEAD. Diff:\n\n```diff\n%s\n```", blocked.Reason, blocked.Diff)})
	if err != nil {
		run.Outcome.Errors = append(run.Outcome.Errors, err.Error())
	} else {
		run.Outcome.Issues = append(run.Outcome.Issues, id)
	}

	run.Outcome.Errors = append(run.Outcome.Errors, blocked.Error())
}

// RunEnd is whether the run's session still runs, and why it was ended when patrol ended it.
func (r *Runner) RunEnd(ctx context.Context, run *area.Run) (end string, running bool, err error) {
	age := time.Since(time.Unix(run.Started, 0))
	if run.Session == "" && age < time.Minute {
		return "", true, nil
	}

	s, err := r.env.Sessions().Get(ctx, run.Session)

	switch {
	case err != nil:
		return "", true, err
	case s == nil:
		return area.EndLost, false, nil
	}

	open, expired := r.ChatHandingIn(run, s)

	switch {
	case expired:
		return area.EndTimeout, false, r.env.Sessions().Stop(ctx, run.Session)
	case open:
		return "", true, nil
	case s.Starting():
		return "", true, nil
	case !s.Alive():
		return "", false, nil
	}

	return r.liveRunEnd(ctx, run, s, age)
}

// liveRunEnd stops the run's live session once it is past area_timeout; age is the run's.
func (r *Runner) liveRunEnd(ctx context.Context, run *area.Run, s *session.Session,
	age time.Duration,
) (end string, running bool, err error) {
	age, err = r.SessionAge(ctx, run, s, age)
	if err != nil || age < r.cfg().AreaTimeout || run.Kind == area.KindChat {
		return "", true, err
	}

	return area.EndTimeout, false, r.env.Sessions().Stop(ctx, run.Session)
}

// SessionAge is age, or for a resumed run the age of its resumed session.
func (r *Runner) SessionAge(ctx context.Context, run *area.Run, s *session.Session, age time.Duration) (time.Duration, error) {
	first, err := r.st.Runs().FirstOutput(ctx, run.ID)
	if err != nil || first == nil {
		return age, err
	}

	return time.Since(time.Unix(s.StartedAt, 0)), nil
}

// ChatHandingIn: a running chat row with its claude gone stays open for its hand-in, and an ended one until its
// hand-in has closed it; expired past HandInWait.
func (r *Runner) ChatHandingIn(run *area.Run, s *session.Session) (open, expired bool) {
	handing := s.HandIn == session.HandInRun
	if run.Kind != area.KindChat || s.State != session.StateRunning && !handing {
		return false, false
	}

	expired = handing && time.Since(time.Unix(s.StartedAt, 0)) > r.env.Sessions().HandInWait()+session.StartGrace

	return !expired && (!s.Alive() || s.State != session.StateRunning), expired
}
