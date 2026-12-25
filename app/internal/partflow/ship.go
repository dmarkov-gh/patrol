package partflow

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"unicode/utf8"

	"patrol/internal/flow"
	"patrol/internal/mrwatch"
	"patrol/internal/proc"
	"patrol/internal/tasks"
	"patrol/internal/tracker"
)

const (
	diffCap     = 8000
	subjectCap  = 72
	textNone    = "none"
	TextForeign = "pushed to a non-GitLab origin"
)

// Move is a move patrol makes on a part's branch and MR itself: ship, post, or open the wait an event ends.
func (f *Flow) Move(ctx context.Context, in *flow.Input, d *flow.Decision) error {
	switch d.Kind {
	case flow.Ship:
		return f.Ship(ctx, in)
	case flow.Post:
		return f.postPart(ctx, in, d.Reason)
	}

	return f.Await(ctx, &in.Item, d.Step)
}

// Ship squashes and pushes the part's branch as a ship step; a pushed one opens its CI step at once.
func (f *Flow) Ship(ctx context.Context, in *flow.Input) error {
	i, subject := in.Item, shipSubject(in)
	landed := ""

	return f.h.Fly(ctx, &i, tracker.StepShip, func(wctx context.Context, _ int64) tracker.End {
		unread := func(err error) tracker.End {
			return tracker.End{Result: tracker.ResFailed, Output: tracker.Output{Subject: subject,
				Report: "ship: threads of the MR: " + err.Error()}}
		}

		open, err := f.unansweredThreads(wctx, &i)
		if err != nil {
			return unread(err)
		}

		if len(open) > 0 {
			return tracker.End{Result: tracker.ResFailed, Output: tracker.Output{Subject: subject,
				Report: "ship refused: threads " + strings.Join(open, ", ") + " have no reply or refusal; reply on the MR, then ship again"}}
		}

		replaced, err := f.replacedThreads(wctx, &i, nil)
		if err != nil {
			return unread(err)
		}

		end, sha, late := f.Push(wctx, &i, subject)
		landed = sha

		if end.Result == tracker.ResPushed && landed == "" {
			f.recordSent(wctx, in)
			f.keepReplaced(wctx, i.ID, mergeThreadLines(replaced, late))
		}

		return end
	}, func(actx context.Context, _ *tracker.End) {
		if landed != "" {
			f.settleLanded(actx, &i, landed)
		}
	})
}

// recordSent records the drafted MR texts a ship pushed, and titles the MR with a subject the user edited: a push
// keeps a title patrol did not set.
func (f *Flow) recordSent(ctx context.Context, in *flow.Input) {
	draft := MRDraft(in.Steps)
	if draft == nil {
		return
	}

	i := &in.Item
	desc := cmp.Or(DescDraft(in.Steps), draft)

	edited, err := f.db().RecordSentMRText(ctx, i.ID, draft.ID, desc.ID)
	if err == nil && edited && i.MR != "" {
		err = f.forge.Retitle(ctx, i.Task, i.Repo, i.Branch)
	}

	if err != nil {
		f.h.Problem(ctx, i.ID, "pushed, then: "+err.Error())
	}
}

// CheckMRText refuses a user's subject that is no single line of at most subjectCap characters.
func CheckMRText(t tracker.MRText) error {
	if strings.ContainsAny(t.Subject, "\r\n") || utf8.RuneCountInString(t.Subject) > subjectCap {
		return fmt.Errorf("the title is one line of at most %d characters", subjectCap)
	}

	return nil
}

// replacedThreads are the unsorted kept ThreadLines, with the MR's open threads when the newest team review wait was
// stopped. Read them before a push, which drops the kept ones and may resolve a thread.
func (f *Flow) replacedThreads(ctx context.Context, i *tracker.Item, sorted *tracker.Threads) (string, error) {
	if i.MR == "" {
		return "", nil
	}

	steps, err := f.db().Steps(ctx, i.ID, 0)
	if err != nil {
		return "", err
	}

	lines, err := f.keptThreads(ctx, i.ID)
	if err != nil {
		return "", err
	}

	if tr := flow.LastEnded(steps, tracker.StepTeamReview); tr != nil && tr.Result == tracker.ResStopped {
		me, discussions, err := f.mrDiscussions(ctx, i.MR)
		if err != nil {
			return "", err
		}

		var open []string

		for _, t := range mrwatch.OpenThreads(discussions, me) {
			open = append(open, ThreadLine(t.Discussion, t.Last, t.Path, t.Line, t.Body))
		}

		lines = mergeThreadLines(lines, strings.Join(open, "\n"))
	}

	return unsortedLines(lines, sorted), nil
}

// unsortedLines are the lines of threads missing from sorted or with another text than the sorted one, which holds a
// newer reply; all of them when sorted is nil.
func unsortedLines(lines string, sorted *tracker.Threads) string {
	if sorted == nil {
		return lines
	}

	unsorted := slices.DeleteFunc(strings.Split(lines, "\n"), func(l string) bool {
		m := threadLine.FindStringSubmatch(l)
		if m == nil {
			return false
		}

		x, ok := sorted.Thread(m[1])

		return ok && (x.Text == "" || x.Text == m[5])
	})

	return strings.Join(unsorted, "\n")
}

// dropEarly drops the kept events and returns the thread lines among them, in one lock so that no event falls between.
func (f *Flow) dropEarly(ctx context.Context, id int64) (threads string) {
	f.h.Locked(func() {
		kept, readErr := f.keptThreads(ctx, id)
		threads = kept

		if err := errors.Join(readErr, f.db().DropEarly(ctx, id)); err != nil {
			f.h.Problem(ctx, id, "pushed, then: "+err.Error())
		}
	})

	return threads
}

// keepReplaced keeps the lines for the next team review wait; call it after the push, which drops the kept events.
func (f *Flow) keepReplaced(ctx context.Context, id int64, lines string) {
	if lines == "" {
		return
	}

	f.h.Locked(func() {
		// An event kept since the push is newer than lines.
		newer, err := f.keptThreads(ctx, id)
		if err == nil {
			end := &tracker.End{Result: tracker.ResThreads, Output: tracker.Output{Report: mergeThreadLines(lines, newer)}}
			err = f.db().KeepEarly(ctx, id, tracker.StepTeamReview, end)
		}

		if err != nil {
			f.h.Problem(ctx, id, "pushed, then: "+err.Error())
		}
	})
}

// dropSorted leaves only the unsorted lines in the threads kept for the next team review; a kept approval stays.
func (f *Flow) dropSorted(ctx context.Context, id int64, sorted *tracker.Threads) (err error) {
	f.h.Locked(func() {
		var kept string
		if kept, err = f.keptThreads(ctx, id); err != nil {
			return
		}

		switch lines := unsortedLines(kept, sorted); lines {
		case kept:
		case "":
			_, _, err = f.db().TakeEarly(ctx, id, tracker.StepTeamReview)
		default:
			err = f.db().KeepEarly(ctx, id, tracker.StepTeamReview,
				&tracker.End{Result: tracker.ResThreads, Output: tracker.Output{Report: lines}})
		}
	})

	return err
}

// settleLanded records the sha an earlier ship squashed, which the default branch already holds, as the part's merge.
func (f *Flow) settleLanded(ctx context.Context, i *tracker.Item, sha string) {
	if err := f.db().SetMerged(ctx, i.ID, tracker.RolePatrol, sha); err != nil {
		f.h.Problem(ctx, i.ID, "landed: "+err.Error())

		return
	}

	f.SettleEvent(ctx, i, tracker.StepMerged, &tracker.End{Result: tracker.ResMerged,
		Output: tracker.Output{Report: "the branch head " + sha + " already sits on the default branch"}})
}

// Push squashes the branch into one commit with subject and pushes it; a squash that stops on conflicts leaves them
// for the coder. A head the default branch already holds is not pushed: the second result is its sha. late are the
// thread lines kept until the push, which drops them.
func (f *Flow) Push(ctx context.Context, i *tracker.Item, subject string) (end tracker.End, landed, late string) {
	failed := func(what string, err error) (tracker.End, string, string) {
		return tracker.End{Result: tracker.ResFailed, Output: tracker.Output{Subject: subject, Report: what + ": " + err.Error()}}, "", ""
	}

	head, err := f.forge.Squash(ctx, i.Task, i.Repo, i.Branch, subject)
	if err != nil {
		if l, ok := errors.AsType[*tasks.LandedError](err); ok {
			return tracker.End{Result: tracker.ResPushed, Output: tracker.Output{Subject: subject,
				Report: "already on the default branch: " + l.SHA}}, l.SHA, ""
		}

		if p, ok := errors.AsType[*tasks.PushedError](err); ok {
			return alreadyPushed(subject, p.SHA), "", ""
		}

		switch {
		case errors.Is(err, errNoForge):
			return failed("ship", err)
		case errors.Is(err, tasks.ErrConflict):
			return failed("squash stopped on conflicts, which the coder resolves", err)
		}

		return failed("squash", err)
	}

	// A push that errors or is cut may still reach origin, so the old head's verdicts go first.
	if err = f.db().DropVerdicts(ctx, i.ID); err != nil {
		f.h.Problem(ctx, i.ID, "before the push: "+err.Error())
	}

	if err = f.forge.Push(ctx, i.Task, i.Repo, i.Branch, ""); err != nil {
		return failed("push", err)
	}

	late = f.dropEarly(ctx, i.ID)

	if !f.forge.OnGitLab(ctx, i.Repo) {
		return tracker.End{Result: tracker.ResPushed, Output: tracker.Output{Subject: subject, Foreign: true,
			Report: TextForeign + " " + strings.TrimSpace(head)}}, "", late
	}

	return tracker.End{Result: tracker.ResPushed, Output: tracker.Output{Subject: subject,
		Report: "pushed " + strings.TrimSpace(head)}}, "", late
}

// alreadyPushed ends a ship whose head holds nothing past the open MR's pushed tip: nothing to push, the CI step opens as
// after a push, and the events kept since stay.
func alreadyPushed(subject, sha string) tracker.End {
	return tracker.End{Result: tracker.ResPushed, Output: tracker.Output{Subject: subject,
		Report: "already pushed to the open MR: " + sha}}
}

// shipSubject is the draft's commit subject, else the coder's, else the part's title.
func shipSubject(in *flow.Input) string {
	var draft, code string

	if d := MRDraft(in.Steps); d != nil {
		draft = d.Output.Subject
	}

	if c := flow.LastCode(in.Steps); c != nil {
		code = c.Output.Subject
	}

	return strings.TrimSpace(cmp.Or(draft, code, in.Item.Title))
}

// MRDraft is the newest draft that wrote the MR texts, not thread replies.
func MRDraft(steps []tracker.Step) *tracker.Step { return flow.MRDraft(steps) }

// DescDraft is the newest done draft that wrote MR texts, a fix-reply draft included; its description may be blank.
func DescDraft(steps []tracker.Step) *tracker.Step {
	for k := range slices.Backward(steps) {
		s := &steps[k]
		if wroteTexts(s) {
			return s
		}
	}

	return nil
}

func wroteTexts(s *tracker.Step) bool {
	return s.Step == tracker.StepDraft && s.Result == tracker.ResDone &&
		strings.TrimSpace(s.Output.Subject+s.Output.Description) != ""
}

// heldDraft is DescDraft without the description-only reply drafts whose replies no post step posted.
func heldDraft(steps []tracker.Step) *tracker.Step {
	var replies int64 // the newest done reply draft so far

	posted := map[int64]bool{}

	for k := range steps {
		switch s := &steps[k]; {
		case s.Step == tracker.StepDraft && s.Result == tracker.ResDone && len(s.Output.Replies) > 0:
			replies = s.ID
		case s.Step == tracker.StepPost && s.Result == tracker.ResPosted:
			posted[replies] = true
		}
	}

	for k := range slices.Backward(steps) {
		s := &steps[k]
		if wroteTexts(s) && (s.Output.Subject != "" || len(s.Output.Replies) == 0 || posted[s.ID]) {
			return s
		}
	}

	return nil
}

// mrText is the MR description patrol writes: the draft's, then the key, closed only by the task's last open part.
func mrText(d *tracker.Step, key string, siblingOpen bool) string {
	word := "Closes"
	if siblingOpen {
		word = "Refs"
	}

	return strings.TrimSpace(strings.TrimSpace(d.Output.Description) + "\n\n" + word + " " + key)
}

// pushedDraft is heldDraft once a ship pushed and a pushed ship or posted post follows the last code step, else nil.
func pushedDraft(steps []tracker.Step) *tracker.Step {
	var pushed, code int64

	for k := range steps {
		s := &steps[k]

		switch {
		case s.Step == tracker.StepShip && s.Result == tracker.ResPushed, s.Step == tracker.StepPost && s.Result == tracker.ResPosted:
			pushed = max(pushed, s.ID)
		case s.Step == tracker.StepCode:
			code = max(code, s.ID)
		}
	}

	if flow.Count(steps, tracker.StepShip, tracker.ResPushed) == 0 || code > pushed {
		return nil
	}

	return heldDraft(steps)
}

// PartText is the description a pushed, unmerged part's linked MR should hold, "" when it has none yet.
func (f *Flow) PartText(ctx context.Context, i *tracker.Item) string {
	if i.Kind != tracker.KindPart || !i.Open() || i.MR == "" || i.SHA != "" {
		return ""
	}

	all, err := f.db().AllSteps(ctx, i.ID)
	if err != nil {
		return ""
	}

	d := pushedDraft(all)
	if d == nil {
		return ""
	}

	parts, err := f.db().Parts(ctx, i.Task)
	if err != nil {
		return ""
	}

	return mrText(d, i.Task, siblingOpen(parts, i.ID))
}

// siblingOpen says a part other than self is still open with no merge.
func siblingOpen(parts []tracker.Item, self int64) bool {
	return slices.ContainsFunc(parts, func(p tracker.Item) bool { return p.ID != self && p.Open() && p.SHA == "" })
}

// Describe writes the part's MR text to its MR when it differs from the last text written, so a person's edit stands.
func (f *Flow) Describe(ctx context.Context, i *tracker.Item) {
	if f.describing[i.ID] {
		return
	}

	text := f.PartText(ctx, i)
	if text == "" || text == i.Extra.Described {
		return
	}

	item := *i

	f.describing[item.ID] = f.h.Aside(ctx, fmt.Sprintf("describe #%d", item.ID), func(wctx context.Context) error {
		return f.forge.Describe(wctx, item.MR, text)
	}, func(dctx context.Context, err error) {
		delete(f.describing, item.ID)
		f.described(dctx, &item, text, err)
	})
}

// described records how the write of text to the part's MR ended.
func (f *Flow) described(ctx context.Context, i *tracker.Item, text string, err error) {
	if err != nil {
		if f.h.DescribeFailure(ctx, i.ID, err.Error()) {
			f.warn(ctx, i, "describe: "+err.Error())
		}

		return
	}

	f.h.DescribeFailure(ctx, i.ID, "")

	if err := f.db().SetExtra(ctx, i.ID, tracker.RolePatrol, func(x *tracker.Extra) { x.Described = text }); err != nil {
		f.h.Problem(ctx, i.ID, "describe: "+err.Error())
	}

	f.h.Wake()
}

// postPart pushes the fixes of the sorted threads and posts the drafted replies as a post step; the user's answer to
// the question threads goes to the foreman.
func (f *Flow) postPart(ctx context.Context, in *flow.Input, answer string) error {
	var post int64 // the post step's id, set when its work starts

	told := func(ctx context.Context, end *tracker.End) {
		if th := in.Threads; end.Result == tracker.ResPosted && th != nil && th.Questions() && strings.TrimSpace(answer) != "" {
			ids := questionIDs(th)
			if left := slices.DeleteFunc(slices.Clone(ids), func(id string) bool {
				return repliedIn(end.Output.Replies, id)
			}); len(left) > 0 {
				ids = left
			}

			f.h.TellStep(ctx, &in.Item, &tracker.Step{ID: post}, fmt.Sprintf("#%d: %s %s of %s: %s", in.Item.ID, flow.ReasonThreadsAnswered,
				strings.Join(ids, ", "), in.Item.MR, answer))
		}
	}

	return f.h.Fly(ctx, &in.Item, tracker.StepPost, func(wctx context.Context, step int64) tracker.End {
		post = step

		return f.Post(wctx, in, step)
	}, told)
}

// Post records each reply as it goes, so a restart that cuts the step off sends none twice.
func (f *Flow) Post(ctx context.Context, in *flow.Input, step int64) tracker.End {
	i := &in.Item

	if i.MR == "" {
		return tracker.End{Result: tracker.ResFailed, Output: tracker.Output{Report: "the part has no MR"}}
	}

	if in.Threads != nil && (in.Threads.Fixes() || flow.Unpushed(in.Steps)) {
		replaced, err := f.replacedThreads(ctx, i, in.Threads)
		if err != nil {
			return tracker.End{Result: tracker.ResFailed, Output: tracker.Output{Report: "post: threads of the MR: " + err.Error()}}
		}

		end, landed, late := f.Push(ctx, i, shipSubject(in))
		if landed != "" {
			return tracker.End{Result: tracker.ResFailed, Output: tracker.Output{Report: "push: " + end.Output.Report}}
		}

		if end.Result != tracker.ResPushed {
			return end
		}

		f.keepReplaced(ctx, i.ID, mergeThreadLines(replaced, unsortedLines(late, in.Threads)))
	} else if err := f.dropSorted(ctx, i.ID, in.Threads); err != nil {
		return tracker.End{Result: tracker.ResFailed, Output: tracker.Output{Report: "post: kept threads: " + err.Error()}}
	}

	var replies []tracker.Reply
	if d := flow.LastEnded(in.Steps, tracker.StepDraft); d != nil && !flow.RepliesStale(in, d) {
		replies = d.Output.Replies
	}

	return f.reply(ctx, i.MR, replies, postedSince(in.Steps), step, in.Threads)
}

// reply posts and resolves what is not done yet, recording each move on the step once GitLab took it.
func (f *Flow) reply(ctx context.Context, mr string, replies, done []tracker.Reply, step int64, th *tracker.Threads) tracker.End {
	failed := func(format string, args ...any) tracker.End {
		return tracker.End{Result: tracker.ResFailed, Output: tracker.Output{Replies: done, Report: fmt.Sprintf(format, args...)}}
	}

	for _, rep := range replies {
		if rep.Skip {
			continue
		}

		k := slices.IndexFunc(done, func(p tracker.Reply) bool { return p.Thread == rep.Thread })
		if k < 0 {
			if err := f.forge.Reply(ctx, mr, rep.Thread, rep.Body); err != nil {
				return failed("reply to %s: %v", rep.Thread, err)
			}

			rep.Resolved = false
			done = append(done, rep)
			k = len(done) - 1

			if err := f.db().SetStepOutput(ctx, step, &tracker.Output{Replies: done}); err != nil {
				return failed("replied to %s, then: %v", rep.Thread, err)
			}
		}

		if err := f.resolve(ctx, mr, &done[k], rep.Open); err != nil {
			return failed("%v", err)
		}

		if err := f.db().SetStepOutput(ctx, step, &tracker.Output{Replies: done}); err != nil {
			return failed("resolved %s, then: %v", rep.Thread, err)
		}
	}

	resolved := 0

	for _, p := range done {
		if p.Resolved {
			resolved++
		}
	}

	return tracker.End{Result: tracker.ResPosted, Output: tracker.Output{Replies: done,
		Report: PostReport(th, done, resolved)}}
}

// resolve resolves the posted reply's thread unless it is kept open or resolved already.
func (f *Flow) resolve(ctx context.Context, mr string, posted *tracker.Reply, open bool) error {
	if open || posted.Resolved {
		return nil
	}

	if err := f.forge.Resolve(ctx, mr, posted.Thread); err != nil {
		return fmt.Errorf("resolve %s: %w", posted.Thread, err)
	}

	posted.Resolved = true

	return nil
}

// postedSince is the newest record of each reply the post steps since the newest team review already posted.
func postedSince(steps []tracker.Step) []tracker.Reply {
	var out []tracker.Reply

	for k := range slices.Backward(steps) {
		switch s := &steps[k]; s.Step {
		case tracker.StepTeamReview:
			return out
		case tracker.StepPost:
			for _, rep := range s.Output.Replies {
				if !slices.ContainsFunc(out, func(p tracker.Reply) bool { return p.Thread == rep.Thread }) {
					out = append(out, rep)
				}
			}
		}
	}

	return out
}

// failedShipReport is the report of the failed ship step the ask follows, else "".
func failedShipReport(in *flow.Input, d *flow.Decision) string {
	if d.Ask == nil {
		return ""
	}

	for k := range in.Steps {
		if s := &in.Steps[k]; s.ID == d.Ask.Step && s.Step == tracker.StepShip && s.Result == tracker.ResFailed {
			return s.Output.Report
		}
	}

	return ""
}

// ShipQuestion asks for the Ship tap with the texts the MR opens with.
func ShipQuestion(in *flow.Input, d *flow.Decision) string {
	var b strings.Builder

	if report := failedShipReport(in, d); report != "" {
		fmt.Fprintf(&b, "%s %s\n\n", flow.Template("The last ship failed:"), report)
	}

	b.WriteString(flow.Lead(fmt.Sprintf("Ship %s %s?", in.Item.Repo, in.Item.Branch)))

	if dr := MRDraft(in.Steps); dr != nil {
		o := &dr.Output
		reviewer := in.Item.Extra.Reviewer

		chosenNone := reviewer == tracker.NoReviewer

		switch {
		case chosenNone:
			reviewer = textNone
		case reviewer != "":
			reviewer = strings.Join(in.Item.Extra.Reviewers(), ", ")
		case len(in.Pick) > 0:
			reviewer = "you pick them at Ship, or none"
		default:
			reviewer = textNone
		}

		fmt.Fprintf(&b, "\n\n%s %s\n%s %s", flow.Template("Commit:"), o.Subject, flow.Template("Reviewer:"), reviewer)

		if desc := strings.TrimSpace(cmp.Or(DescDraft(in.Steps), dr).Output.Description); desc != "" {
			b.WriteString("\n\n" + desc)
		}

		switch {
		case chosenNone:
			b.WriteString("\n\n" + flow.Template("The MR opens with no reviewer."))
		case reviewer == textNone:
			b.WriteString("\n\n" + flow.Template("The MR will stay a draft: the project has no reviewer, so nobody will be asked to review it."))
		}
	}

	return b.String()
}

// ThreadsQuestion asks for the Post tap with the threads and the fixes' diff since the push; the page's form shows the
// drafted replies.
func (f *Flow) ThreadsQuestion(ctx context.Context, in *flow.Input, d *flow.Decision) string {
	var b strings.Builder

	if th := in.Threads; th != nil && th.Questions() && slices.ContainsFunc(in.Steps, func(s tracker.Step) bool {
		return s.ID == d.Ask.Step && s.Step == tracker.StepPost
	}) {
		q, posted := &tracker.Threads{}, flow.Posted(in.Steps)

		for _, x := range th.Threads {
			if x.Question && !posted[x.ID] {
				q.Threads = append(q.Threads, x)
			}
		}

		fmt.Fprintf(&b, "The Post of %s left questions for you; a row's reply is posted once you turn it on, and the reply "+
			"box goes to the foreman.\n\nThe questions:%s", cmp.Or(in.Item.MR, in.Item.Branch), threadLines(q))

		for i := range d.Notes {
			b.WriteString("\n- " + d.Notes[i].Text)
		}

		return b.String()
	}

	fmt.Fprintf(&b, "Post the answers to the review threads of %s?", cmp.Or(in.Item.MR, in.Item.Branch))

	if th := in.Threads; th != nil {
		b.WriteString("\n\nThe threads:" + threadLines(th))

		if th.Questions() {
			b.WriteString("\n\nThe questions are for you: a row's reply is posted once you turn it on; the reply box goes to " +
				"the foreman.")
		}
	}

	if in.Threads != nil && in.Threads.Fixes() {
		if diff := pushedDiff(ctx, f.Dir(&in.Item)); diff != "" {
			b.WriteString("\n\nThe fixes:\n```diff\n" + diff + "\n```")
		}
	}

	for i := range d.Notes {
		b.WriteString("\n- " + d.Notes[i].Text)
	}

	b.WriteString("\n\n" + f.postDescription(ctx, in))

	return b.String()
}

// postDescription says what the Post does to the MR description.
func (f *Flow) postDescription(ctx context.Context, in *flow.Input) string {
	after := append(slices.Clone(in.Steps), tracker.Step{ID: math.MaxInt64, Step: tracker.StepPost, Result: tracker.ResPosted})

	if d := pushedDraft(after); d != nil {
		parts, err := f.db().Parts(ctx, in.Item.Task)
		if err != nil {
			f.h.Problem(ctx, in.Item.ID, "post question: "+err.Error())

			return "The new MR description could not be read: " + err.Error()
		}

		if text := mrText(d, in.Item.Task, siblingOpen(parts, in.Item.ID)); text != in.Item.Extra.Described {
			return "Post changes the MR description to:\n\n" + text
		}
	}

	return "The MR description stays as it is."
}

// pushedDiff is the worktree's change since its last push, cut to diffCap.
func pushedDiff(ctx context.Context, wt string) string {
	diff, err := proc.Git(ctx, wt, "diff", "@{upstream}")
	if err != nil {
		return ""
	}

	if len(diff) > diffCap {
		return diff[:diffCap] + "\n…"
	}

	return diff
}

// DraftPrompt is what the editor writes for a part: the MR texts before its first ship, else the replies to the
// threads the foreman sorted.
func (f *Flow) DraftPrompt(ctx context.Context, i *tracker.Item, wt string) (string, error) {
	steps, err := f.db().Steps(ctx, i.ID, 0)
	if err != nil {
		return "", err
	}

	th, err := f.openThreads(ctx, i.ID, steps)
	if err != nil {
		return "", err
	}

	tx := f.h.Texts()

	var b strings.Builder

	fmt.Fprintf(&b, "Worktree: %s; write no file. You draft texts for people here, not proofread them; apply your rules "+
		"to what you write.\n", wt)

	b.WriteString(flow.GuideBlock(tx.Guide))

	if th != nil {
		settled, err := f.settledFor(ctx, i.ID, flow.ThreadRound(steps).ID, i.MR)
		if err != nil {
			return "", err
		}

		RepliesPrompt(ctx, &b, steps, th, settled, wt, &tx)

		return b.String(), nil
	}

	b.WriteString(MRPrompt(ctx, steps, wt, &tx))

	return b.String(), nil
}

// mrDescriptionRule is the MR description's shape, shared by the MR and the fix-reply drafts.
const mrDescriptionRule = "only a consequence this change causes, for users or the rollout, that the task, the " +
	"subject and the diff do not already tell. Each item is clear to a reader who sees only the MR: when it happens, " +
	"what this MR changes and for whom. Never a weakness or gap the change leaves, or one there before it. Usually and " +
	"in doubt there is nothing: then leave description empty. Never why the task exists, the subject restated, what " +
	"was missing before or that nothing else changes. Never steps to take after the merge, a manual sync (e.g. " +
	"ArgoCD) or the order of a rollout. When there is something, a `- ` list of three short items at most, one line " +
	"each; no endpoint, field, function or config key names and no logic; no retelling of files or commits; never " +
	"what was tried or reversed."

func MRPrompt(ctx context.Context, steps []tracker.Step, wt string, tx *flow.Texts) string {
	var b strings.Builder

	fmt.Fprintf(&b, "Write the MR texts of the branch: subject, the one commit's subject in English, one short imperative "+
		"line of at most 60 characters naming the main change, with no task key or branch; description, in %s, "+
		mrDescriptionRule+"\n", tx.Team)
	b.WriteString("No thread takes a reply in this draft: leave replies empty, whatever the coder's lines or comments ask; " +
		"patrol asks for replies after a team review names the threads.\n")
	b.WriteString("gaps: each weakness the change leaves that the user may want fixed before the MR exists, one sentence " +
		"saying when it happens and who is hit; usually none.\n")

	if d := MRDraft(steps); d != nil && len(d.Output.Gaps) > 0 {
		b.WriteString("The previous draft's gaps; repeat word for word each that still stands:\n")

		for _, g := range d.Output.Gaps {
			b.WriteString("- " + g + "\n")
		}
	}

	if c := flow.LastCode(steps); c != nil {
		fmt.Fprintf(&b, "The coder's subject: %s\n", c.Output.Subject)

		for _, l := range c.Output.Lines {
			b.WriteString("- " + l + "\n")
		}
	}

	if base, err := OriginBase(ctx, wt); err == nil {
		log, _ := proc.Git(ctx, wt, "log", "--format=%s", base+"..HEAD")
		stat, _ := proc.Git(ctx, wt, "diff", "--stat", base)
		fmt.Fprintf(&b, "Commits:\n%s\nChanged:\n%s\n", log, stat)
	}

	return b.String()
}

// ApplyDraft checks the draft against what it was for: replies to every sorted thread but the settled ones, which get
// a skipped empty reply, a question's being a skipped proposal; or the MR texts.
func (f *Flow) ApplyDraft(ctx context.Context, st *tracker.Step, end *tracker.End) error {
	steps, err := f.db().Steps(ctx, st.Item, 0)
	if err != nil {
		return err
	}

	th, err := f.openThreads(ctx, st.Item, steps)
	if err != nil {
		return err
	}

	out := &end.Output
	out.Subject = strings.TrimSpace(out.Subject)

	if out.Subject != "" && (strings.Contains(out.Subject, "\n") || len(out.Subject) > subjectCap) {
		return fmt.Errorf("%w: subject %q", flow.ErrNoResult, out.Subject)
	}

	if th != nil {
		return f.applyReplies(ctx, st, th, out)
	}

	return checkMRTexts(steps, out)
}

// checkMRTexts checks a draft of MR texts: it needs a subject, and no thread round may wait for replies.
func checkMRTexts(steps []tracker.Step, out *tracker.Output) error {
	if tr := flow.ThreadRound(steps); tr != nil && tr.Result == tracker.ResThreads {
		if p := flow.LastEnded(steps, tracker.StepPost); p == nil || p.ID < tr.ID {
			return fmt.Errorf("%w: threads not sorted", flow.ErrNoResult)
		}
	}

	switch {
	case len(out.Replies) > 0:
		return fmt.Errorf("%w: replies without open threads", flow.ErrNoResult)
	case out.Subject == "":
		return fmt.Errorf("%w: a draft without a subject", flow.ErrNoResult)
	}

	return nil
}
