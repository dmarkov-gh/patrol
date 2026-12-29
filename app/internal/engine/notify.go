package engine

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"patrol/internal/tracker"
)

// unrunTitle is the title of the issue patrol files for a repo and cause that kept the reviewer from running checks.
const unrunTitle = "Let the reviewer run its checks in %s: %s"

// FileUnrun files one friction issue for each (repo, cause) of the checks a review step could not run, unless an open issue has its title.
func (r *Engine) FileUnrun(ctx context.Context, st *tracker.Step, unrun []tracker.Unrun) {
	if len(unrun) == 0 {
		return
	}

	list, err := r.t.List(ctx, tracker.Filter{Kinds: []tracker.Kind{tracker.KindIssue}})
	if err != nil {
		r.Errorf(ctx, "runner-main", err, "steward: #%d unrun checks: %v", st.Item, err)

		return
	}

	var open []string

	for k := range list {
		if list[k].Open() {
			open = append(open, list[k].Title)
		}
	}

	for _, g := range groupUnrun(unrun) {
		title := fmt.Sprintf(unrunTitle, g.repo, g.cause)
		if slices.Contains(open, title) {
			continue
		}

		body := fmt.Sprintf("The reviewer of #%d (step %s) could not run these checks in %s: %s.\n\n%s\n\nDone when the "+
			"reviewer can run them.", st.Item, st.Step, g.repo, g.cause, strings.Join(g.checks, "\n"))
		if _, err = r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryFriction, Origin: tracker.OriginSteward,
			Title: title, Body: body}); err != nil {
			r.Errorf(ctx, "runner-main", err, "steward: #%d unrun %s: %v", st.Item, g.repo, err)

			continue
		}

		open = append(open, title)
	}
}

// unrunGroup is the checks that share a repo and a cause.
type unrunGroup struct {
	repo, cause string
	checks      []string
}

// groupUnrun groups the entries by trimmed repo and cause in first-seen order, skipping an entry without either.
func groupUnrun(unrun []tracker.Unrun) []unrunGroup {
	var groups []unrunGroup

	for _, u := range unrun {
		repo, cause, check := strings.TrimSpace(u.Repo), strings.TrimSpace(u.Cause), strings.TrimSpace(u.Check)
		if repo == "" || cause == "" {
			continue
		}

		k := slices.IndexFunc(groups, func(g unrunGroup) bool { return g.repo == repo && g.cause == cause })
		if k < 0 {
			groups, k = append(groups, unrunGroup{repo: repo, cause: cause}), len(groups)
		}

		if check != "" && !slices.Contains(groups[k].checks, check) {
			groups[k].checks = append(groups[k].checks, check)
		}
	}

	return groups
}

// pendingProblem is a feed write that failed.
type pendingProblem struct {
	id   int64
	text string
}

// pendingNotice is a leader message held while its item cannot be read.
type pendingNotice struct {
	id           int64
	reason, hint string
}

const noticeTimeout = 10 * time.Second

// RestoreNotices fills the told, flagged, dirtyTold, described, unready and orphaned maps from the stored notices,
// keeping the keys already set; a failed read is tried again by the next call.
func (r *Engine) RestoreNotices(ctx context.Context) {
	if r.t == nil {
		return
	}

	r.toldMu.Lock()
	done := r.noticesRestored
	r.toldMu.Unlock()

	if done {
		return
	}

	ctx, cancel := BoundedCtx(ctx)
	defer cancel()

	ns, err := r.t.Notices(ctx)
	if err != nil {
		r.Errorf(ctx, "runner-problem", err, "runner: %v", err)

		return
	}

	r.toldMu.Lock()
	defer r.toldMu.Unlock()

	for _, n := range ns {
		switch n.Kind {
		case tracker.NoticeTold:
			setMissing(r.told, n.Item, n.Text)
		case tracker.NoticeFlagged:
			setMissing(r.flagged, n.Item, n.Text)
		case tracker.NoticeDirty:
			setMissing(r.dirtyTold, n.Item, n.Text)
		case tracker.NoticeDescribed:
			setMissing(r.described, n.Item, n.Text)
		case tracker.NoticeUnready:
			setMissing(r.unready, n.Item, n.Text)
		case tracker.NoticeOrphaned:
			setMissing(r.orphaned, n.Item, true)
		case tracker.NoticeStalled:
		}
	}

	r.noticesRestored = true
}

// BoundedCtx is ctx's values under a timeout of its own, so a problem or notice is stored even when ctx ends.
func BoundedCtx(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), noticeTimeout)
}

func setMissing[V any](m map[int64]V, id int64, v V) {
	if _, ok := m[id]; !ok {
		m[id] = v
	}
}

// StoreNotice stores the text just set in a notice map; callers hold no lock.
func (r *Engine) StoreNotice(ctx context.Context, kind tracker.NoticeKind, id int64, text string) {
	if r.t == nil {
		return
	}

	ctx, cancel := BoundedCtx(ctx)
	defer cancel()

	if err := r.t.SetNotice(ctx, kind, id, text); err != nil {
		r.Errorf(ctx, "runner-problem", err, "#%d notice: %v", id, err)
	}
}

// DropNotices drops the stored notices of the kinds for the item; callers hold no lock.
func (r *Engine) DropNotices(ctx context.Context, id int64, kinds ...tracker.NoticeKind) {
	if r.t == nil {
		return
	}

	ctx, cancel := BoundedCtx(ctx)
	defer cancel()

	if err := r.t.ClearNotices(ctx, id, kinds...); err != nil {
		r.Errorf(ctx, "runner-problem", err, "#%d notice: %v", id, err)
	}
}

// Notify tells the item's leader once per item and reason, which the page shows until the item moves on.
func (r *Engine) Notify(ctx context.Context, id int64, reason, hint string) {
	r.RestoreNotices(ctx)

	r.toldMu.Lock()
	same := r.told[id] == reason
	r.told[id] = reason
	r.toldMu.Unlock()

	if same {
		return
	}

	r.StoreNotice(ctx, tracker.NoticeTold, id, reason)

	n := pendingNotice{id: id, reason: reason, hint: hint}

	i, err := r.t.Get(ctx, id)

	switch {
	case errors.Is(err, tracker.ErrNoItem):
		i = tracker.Item{ID: id, Kind: tracker.KindIssue}
	case err != nil:
		u := tracker.Unsent{Kind: tracker.UnsentNotice, Item: id, Text: reason, Hint: hint}

		qctx, cancel := BoundedCtx(ctx)
		defer cancel()

		if aerr := r.t.AddUnsent(qctx, &u); aerr != nil {
			r.Errorf(ctx, "runner-problem", aerr, "#%d notice: %v", id, aerr)
		}

		r.Errorf(ctx, "runner-problem", err, "#%d notice: %v", id, err)

		return
	}

	r.sendNotice(ctx, &i, n)
}

func (r *Engine) sendNotice(ctx context.Context, i *tracker.Item, n pendingNotice) {
	r.Tell(ctx, i, fmt.Sprintf("#%d needs you: %s%s", n.id, n.reason, n.hint))
}

// HandOver tells the item's leader it needs them, unless the feed shows the same reason since the item last moved.
func (r *Engine) HandOver(ctx context.Context, id int64, reason, hint string, comment bool) {
	text := "needs you: " + reason

	stands, err := r.t.ProblemStands(ctx, id, text, comment)
	if err != nil {
		r.Errorf(ctx, "runner-problem", err, "%s #%d problem: %v", r.LeaderFor(ctx, id), id, err)
	}

	r.RestoreNotices(ctx)

	stands = stands || r.problemUnwritten(ctx, pendingProblem{id: id, text: text})

	r.toldMu.Lock()

	if stands {
		r.told[id] = reason
		r.flagged[id] = text
	} else {
		delete(r.told, id)
		delete(r.flagged, id)
	}

	r.toldMu.Unlock()

	if stands {
		r.StoreNotice(ctx, tracker.NoticeTold, id, reason)
		r.StoreNotice(ctx, tracker.NoticeFlagged, id, text)

		return
	}

	r.DropNotices(ctx, id, tracker.NoticeTold, tracker.NoticeFlagged)

	r.Problem(ctx, id, text)
	r.Notify(ctx, id, reason, hint)
}

// Unstick is Unflag for an item that moved on: what is still pending for it is dropped.
func (r *Engine) Unstick(ctx context.Context, id int64) {
	r.dropPending(ctx, id)
	r.Unflag(ctx, id)
}

// Unflag clears the item's flags and, when its leader was told, notes the old reason on its feed.
func (r *Engine) Unflag(ctx context.Context, id int64) {
	r.RestoreNotices(ctx)

	r.toldMu.Lock()
	reason, was := r.told[id]
	r.toldMu.Unlock()

	r.ClearFlags(ctx, id)

	if was && (reason != UserComment || !r.unstuckNoted(ctx, id)) {
		r.NoteKind(ctx, id, tracker.CmtUnstuck, nil, reason)
	}
}

// unstuckNoted reports an unstuck note of UserComment newer than the item's newest user comment.
func (r *Engine) unstuckNoted(ctx context.Context, id int64) bool {
	comments, err := r.t.Comments(ctx, id)
	if err != nil {
		r.Errorf(ctx, "runner-note", err, "#%d: conversation: %v", id, err)

		return false
	}

	noted := false

	for i := range comments {
		switch c := &comments[i]; {
		case c.Author == tracker.AuthorUser:
			noted = false
		case c.Kind == tracker.CmtUnstuck && c.Body == UserComment:
			noted = true
		}
	}

	return noted
}

func (r *Engine) Forget(ctx context.Context, id int64) {
	r.dropPending(ctx, id)
	r.ClearFlags(ctx, id)

	r.toldMu.Lock()
	delete(r.described, id)
	delete(r.unready, id)
	delete(r.orphaned, id)
	r.toldMu.Unlock()

	r.DropNotices(ctx, id, tracker.NoticeDescribed, tracker.NoticeUnready, tracker.NoticeOrphaned, tracker.NoticeStalled)
}

// Noticed is the items holding a told, described, unready or orphaned notice; under toldMu.
func (r *Engine) Noticed() map[int64]bool {
	out := map[int64]bool{}

	for id := range r.told {
		out[id] = true
	}

	for id := range r.described {
		out[id] = true
	}

	for id := range r.unready {
		out[id] = true
	}

	for id := range r.orphaned {
		out[id] = true
	}

	return out
}

func (r *Engine) dropPending(ctx context.Context, id int64) {
	if r.t == nil {
		return
	}

	ctx, cancel := BoundedCtx(ctx)
	defer cancel()

	if err := r.t.DropUnsentOf(ctx, id); err != nil {
		r.Errorf(ctx, "runner-problem", err, "#%d unsent: %v", id, err)
	}
}

func (r *Engine) ClearFlags(ctx context.Context, id int64) {
	r.RestoreNotices(ctx)

	r.toldMu.Lock()
	delete(r.told, id)
	delete(r.flagged, id)
	delete(r.dirtyTold, id)
	delete(r.dirtyAt, id)
	r.toldMu.Unlock()

	r.DropNotices(ctx, id, tracker.NoticeTold, tracker.NoticeFlagged, tracker.NoticeDirty)
	r.DropFailure(ctx, id)
}

// Problem records a failure on the item's feed, once per text until the item moves on; true when it was new.
func (r *Engine) Problem(ctx context.Context, id int64, text string) bool {
	r.RestoreNotices(ctx)

	r.toldMu.Lock()
	same := r.flagged[id] == text
	r.flagged[id] = text
	r.toldMu.Unlock()

	if same {
		return false
	}

	r.StoreNotice(ctx, tracker.NoticeFlagged, id, text)
	r.writeProblem(ctx, pendingProblem{id: id, text: text})

	return true
}

// problemUnwritten says a feed write of p failed and waits to be retried.
func (r *Engine) problemUnwritten(ctx context.Context, p pendingProblem) bool {
	us, err := r.t.Unsent(ctx, tracker.UnsentProblem)
	if err != nil {
		r.Errorf(ctx, "runner-problem", err, "#%d problem: %v", p.id, err)

		return false
	}

	return slices.ContainsFunc(us, func(u tracker.Unsent) bool { return u.Item == p.id && u.Text == p.text })
}

// writeProblem records p on the feed, keeping it queued until a write succeeds.
func (r *Engine) writeProblem(ctx context.Context, p pendingProblem) {
	u := tracker.Unsent{Kind: tracker.UnsentProblem, Item: p.id, Text: p.text}
	err := r.t.Problem(ctx, p.id, tracker.RolePatrol, p.text)

	qctx, cancel := BoundedCtx(ctx)
	defer cancel()

	var qerr error

	if err == nil {
		qerr = r.t.DropUnsent(qctx, &u)
	} else {
		qerr = r.t.AddUnsent(qctx, &u)
	}

	if qerr != nil {
		r.Errorf(ctx, "runner-problem", qerr, "#%d problem queue: %v", p.id, qerr)
	}

	if err != nil {
		r.Errorf(ctx, "runner-problem", err, "%s #%d problem: %v", r.LeaderFor(ctx, p.id), p.id, err)
	}
}

// RetryProblems writes the queued problems in order, then sends the queued notices.
func (r *Engine) RetryProblems(ctx context.Context) {
	problems, err := r.t.Unsent(ctx, tracker.UnsentProblem)
	if err != nil {
		r.Errorf(ctx, "runner-problem", err, "runner: %v", err)

		return
	}

	for i := range problems {
		r.writeProblem(ctx, pendingProblem{id: problems[i].Item, text: problems[i].Text})
	}

	notices, err := r.t.Unsent(ctx, tracker.UnsentNotice)
	if err != nil {
		r.Errorf(ctx, "runner-problem", err, "runner: %v", err)

		return
	}

	for i := range notices {
		n := &notices[i]

		item, err := r.t.Get(ctx, n.Item)
		if err != nil && !errors.Is(err, tracker.ErrNoItem) {
			r.Errorf(ctx, "runner-problem", err, "#%d notice: %v", n.Item, err)

			continue
		}

		if derr := r.t.DropUnsent(ctx, n); derr != nil {
			r.Errorf(ctx, "runner-problem", derr, "#%d notice: %v", n.Item, derr)

			continue
		}

		if err == nil {
			r.sendNotice(ctx, &item, pendingNotice{id: n.Item, reason: n.Text, hint: n.Hint})
		}
	}
}

// Note posts a patrol comment on the item; a failure goes to the board log and never replaces the caller's result.
func (r *Engine) Note(ctx context.Context, id int64, text string) {
	if _, err := r.t.AddComment(ctx, id, tracker.RolePatrol, text, 0); err != nil {
		r.Errorf(ctx, "runner-note", err, "#%d: conversation note: %v", id, err)
	}
}

// NoteKind is Note for a kinded comment; refs are the item ids it names.
func (r *Engine) NoteKind(ctx context.Context, id int64, kind tracker.CommentKind, refs []int64, text string) {
	if _, err := r.t.AddCommentKind(ctx, id, tracker.RolePatrol, kind, refs, text); err != nil {
		r.Errorf(ctx, "runner-note", err, "#%d: conversation note: %v", id, err)
	}
}

func (r *Engine) DropFailure(ctx context.Context, id int64) {
	if err := r.t.ClearFailure(ctx, id); err != nil {
		r.Errorf(ctx, "runner-tick", err, "steward: #%d failure: %v", id, err)
	}
}

// LeaderFor is the leader of the item's kind, the steward's when it cannot be read.
func (r *Engine) LeaderFor(ctx context.Context, id int64) string {
	i, err := r.t.Get(ctx, id)
	if err != nil {
		return tracker.RoleSteward
	}

	return tracker.LeaderOf(i.Kind)
}

// TellComments tells each open item's leader of a user comment awaiting a reply, whatever the item's step or slot.
func (r *Engine) TellComments(ctx context.Context) {
	ids, err := r.t.OpenUnanswered(ctx)
	if err != nil {
		r.Errorf(ctx, "runner-comments", err, "runner: %v", err)

		return
	}

	for _, id := range ids {
		r.HandOver(ctx, id, UserComment, "", true)
	}
}

// SettledComments files a child of a user comment on a landed, done or wontfix issue; a merged issue's goes to the steward.
func (r *Engine) SettledComments(ctx context.Context, open []tracker.Item) {
	r.fileFollowUps(ctx)

	ids, err := r.t.SettledUnanswered(ctx)
	if err != nil {
		r.Errorf(ctx, "runner-comments", err, "runner: %v", err)

		return
	}

	for _, id := range ids {
		r.Problem(ctx, id, "needs you: user comment")
		r.Notify(ctx, id, UserComment, "")
	}

	r.toldMu.Lock()

	var gone []int64

	for id := range r.Noticed() {
		if !slices.Contains(ids, id) && !slices.ContainsFunc(open, func(i tracker.Item) bool { return i.ID == id }) {
			gone = append(gone, id)
		}
	}

	r.toldMu.Unlock()

	for _, id := range gone {
		r.Forget(ctx, id)
	}
}

func (r *Engine) fileFollowUps(ctx context.Context) {
	filed, err := r.t.FileFollowUps(ctx)
	if err != nil {
		r.Errorf(ctx, "runner-comments", err, "runner: %v", err)
	}

	for _, f := range filed {
		r.Sayf("steward: filed #%d from comment %d on #%d", f.Child, f.Comment, f.Parent)

		if err = r.copyCommentFiles(ctx, &f); err != nil {
			r.ErrorfFor(ctx, "runner-comments", f.Child, "", err, "steward #%d files: %v", f.Child, err)
			r.Problem(ctx, f.Child, "files of comment "+strconv.FormatInt(f.Comment, 10)+": "+err.Error())
		}
	}
}

func (r *Engine) copyCommentFiles(ctx context.Context, f *tracker.FollowUp) error {
	arts, err := r.t.Artifacts(ctx, f.Parent)
	if err != nil {
		return err
	}

	var images, docs []tracker.Blob

	for k := range arts {
		a := &arts[k]
		if a.Comment != f.Comment || a.Kind != tracker.ArtShot && a.Kind != tracker.ArtDoc {
			continue
		}

		data, rerr := os.ReadFile(a.Path)
		if rerr != nil {
			return fmt.Errorf("comment file: %w", rerr)
		}

		if a.Kind == tracker.ArtShot {
			images = append(images, tracker.Blob{Name: a.Label, Data: data})
		} else {
			docs = append(docs, tracker.Blob{Name: a.Label, Data: data})
		}
	}

	return r.t.Attach(ctx, r.paths.Work, f.Child, tracker.Owner{}, images, docs)
}
