package reviewflow

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"patrol/internal/contract"
	"patrol/internal/flow"
	"patrol/internal/proc"
	"patrol/internal/reviews"
	"patrol/internal/session"
	"patrol/internal/tracker"
)

// Create checks the MR's head out, detached in its repo, and keeps where it left the target branch.
func (f *Flow) Create(ctx context.Context, i *tracker.Item) error {
	_, err := f.Prepare(ctx, i)

	return err
}

func (f *Flow) Prepare(ctx context.Context, i *tracker.Item) (*reviews.Target, error) {
	t, err := f.reviewer.Prepare(ctx, i)
	if err != nil {
		return nil, err
	}

	if t.Phases != "" {
		f.h.WarnfFor("review-prepare", i.ID, i.Task, "review #%d prepare was slow: %s", i.ID, t.Phases)
	}

	err = f.db().SetExtra(ctx, i.ID, tracker.RolePatrol, func(x *tracker.Extra) { x.Base, x.Head = t.Base, t.Head })
	i.Extra.Base, i.Extra.Head = t.Base, t.Head

	if err != nil {
		return t, err
	}

	return t, f.db().PutDescription(ctx, i.ID, tracker.RolePatrol, t.Description)
}

// readsTarget says the step's text reads the MR's checkout: a review step, not a refute, answer or edit.
func readsTarget(step string) bool {
	switch step {
	case tracker.StepRefute, tracker.StepAnswer, tracker.StepEdit, tracker.StepAnswerEdit:
		return false
	}

	return true
}

// Warm checks the MR out for the review's step, outside the tick, and keeps the Target for the step's text; a review
// that closed meanwhile keeps nothing.
func (f *Flow) Warm(ctx context.Context, i *tracker.Item, step string) error {
	if !readsTarget(step) {
		return nil
	}

	t, err := f.Prepare(ctx, i)
	if err != nil {
		return err
	}

	cur, err := f.db().Get(ctx, i.ID)
	if err != nil {
		return err
	}

	if !cur.Open() {
		return f.Remove(ctx, &cur)
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	for id, w := range f.warmed {
		if time.Since(w.at) >= warmedTTL {
			delete(f.warmed, id)
		}
	}

	f.warmed[i.ID] = warmedTarget{target: t, at: time.Now()}

	return nil
}

// Ready says the step has its checkout made by Warm, or needs none.
func (f *Flow) Ready(_ context.Context, i *tracker.Item, step string) bool {
	if !readsTarget(step) {
		return true
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	w, ok := f.warmed[i.ID]

	return ok && time.Since(w.at) < warmedTTL
}

// takeWarmed hands over the item's fresh checkout from Warm once; nil for none.
func (f *Flow) takeWarmed(id int64) *reviews.Target {
	f.mu.Lock()
	defer f.mu.Unlock()

	w, ok := f.warmed[id]
	delete(f.warmed, id)

	if !ok || time.Since(w.at) >= warmedTTL {
		return nil
	}

	return w.target
}

// Remove leaves the worktree while the review chat is open and notes it for RemoveChatKept.
func (f *Flow) Remove(ctx context.Context, i *tracker.Item) error {
	f.mu.Lock()
	delete(f.warmed, i.ID)
	f.mu.Unlock()

	if _, none := f.reviewer.(NoReviewer); none {
		return nil
	}

	if f.ChatOpen(ctx, i.ID) {
		f.mu.Lock()
		f.chatKept[i.ID] = true
		f.mu.Unlock()

		return nil
	}

	return f.reviewer.Remove(ctx, i)
}

// ChatOpen: the review's chat row runs; a row that cannot be read counts as open.
func (f *Flow) ChatOpen(ctx context.Context, id int64) bool {
	s, err := f.h.Sessions().Get(ctx, session.ReviewChatName(id))

	return err != nil || s != nil && s.State == session.StateRunning
}

// RemoveChatKept removes each worktree kept for a review chat once the chat has closed and the review is settled.
func (f *Flow) RemoveChatKept(ctx context.Context) {
	f.mu.Lock()
	ids := slices.Collect(maps.Keys(f.chatKept))
	f.mu.Unlock()

	for _, id := range ids {
		if f.ChatOpen(ctx, id) {
			continue
		}

		f.mu.Lock()
		delete(f.chatKept, id)
		f.mu.Unlock()

		i, err := f.db().Get(ctx, id)
		if err == nil && !i.Open() {
			err = f.reviewer.Remove(ctx, &i)
		}

		if err != nil {
			f.h.Errorf(ctx, "runner-chat-kept", err, "runner: remove the worktree of #%d: %v", id, err)
		}
	}
}

// OpenChat opens the user's chat with the reviewer on the model t picks in the review's worktree; its steps wait while it runs.
func (f *Flow) OpenChat(ctx context.Context, id int64, t tracker.Tier) error {
	i, err := f.db().Get(ctx, id)
	if err != nil {
		return err
	}

	ss := f.h.Sessions()

	reviewer := ss.Models().AgentProfile(tracker.RoleReviewer)

	mdl, err := reviewer.Pick(t)
	if err != nil {
		return err
	}

	if i.Kind != tracker.KindReview {
		return fmt.Errorf("%w: #%d is no review", tracker.ErrState, id)
	}

	wt := f.Dir(&i)
	if _, serr := os.Stat(wt); serr != nil {
		return fmt.Errorf("%w: #%d has no worktree on disk", tracker.ErrState, id)
	}

	open, err := f.db().OpenSteps(ctx)
	if err != nil {
		return fmt.Errorf("open steps: %w", err)
	}

	if k := slices.IndexFunc(open, func(st tracker.Step) bool { return st.Item == id }); k >= 0 {
		return fmt.Errorf("%w: #%d runs its %s step", flow.ErrFlight, id, open[k].Step)
	}

	claudeID, err := f.chatConversation(ctx, &i)
	if err != nil {
		return err
	}

	text, err := f.chatText(ctx, &i, claudeID != "")
	if err != nil {
		return err
	}

	return ss.OpenReviewChat(ctx, id, wt, claudeID, ss.FolderProfile(wt), text, mdl)
}

// chatConversation is the conversation a review chat resumes: the chat's own when it opened after the newest ended review or
// answer step, else that step's; "" when its log is gone.
func (f *Flow) chatConversation(ctx context.Context, i *tracker.Item) (claudeID string, err error) {
	steps, err := f.db().AllSteps(ctx, i.ID)
	if err != nil {
		return "", err
	}

	row, err := f.h.Sessions().Get(ctx, session.ReviewChatName(i.ID))
	if err != nil {
		return "", err
	}

	if row != nil && row.ClaudeID != "" && row.StartedAt >= lastAnswerEnd(steps) {
		claudeID = row.ClaudeID
	} else if claudeID, err = f.h.AnswerConversation(ctx, i.ID); err != nil {
		return "", err
	}

	if !f.chatLogExists(i, claudeID) {
		return "", nil
	}

	return claudeID, nil
}

// lastAnswerEnd is when the newest review or answer step in steps ended.
func lastAnswerEnd(steps []tracker.Step) int64 {
	var newest int64

	for k := range steps {
		if st := &steps[k]; st.Step == tracker.StepReview || st.Step == tracker.StepAnswer {
			newest = max(newest, st.Ended)
		}
	}

	return newest
}

// chatLogExists says the conversation claudeID has its log in the review's worktree on that folder's profile.
func (f *Flow) chatLogExists(i *tracker.Item, claudeID string) bool {
	ss := f.h.Sessions()
	dir := f.Dir(i)
	probe := &session.Session{Name: session.ReviewChatName(i.ID), Cwd: dir, ClaudeID: claudeID, Profile: ss.FolderProfile(dir)}
	_, err := os.Stat(ss.Transcript(probe))

	return claudeID != "" && err == nil
}

// chatText is a review chat's first message: the review, its checkout, what the chat may do and the newest review's findings.
func (f *Flow) chatText(ctx context.Context, i *tracker.Item, resumed bool) (string, error) {
	where, err := f.answerWorktree(ctx, i)
	if err != nil {
		return "", err
	}

	var b strings.Builder

	fmt.Fprintf(&b, "Review #%d of %s by %s: %s.\n", i.ID, i.MR, cmp.Or(i.Extra.Author, "?"), i.Title)
	b.WriteString(where)
	b.WriteString("This is an interactive chat with the user about this review: answer what they ask from the checkout. " +
		"GitLab is read-only here: patrol posts, approves and resolves only through the review flow and the page. " +
		"`scripts/patrol review show " + strconv.FormatInt(i.ID, 10) + "` shows more.\n")

	if resumed {
		b.WriteString("This continues your conversation of the review.\n")
	}

	steps, err := f.db().Steps(ctx, i.ID, 0)
	if err != nil {
		return "", err
	}

	rv := flow.LastEnded(steps, tracker.StepReview)
	if rv == nil {
		b.WriteString("No review step has ended: there are no findings yet.\n")

		return b.String(), nil
	}

	fs, err := f.db().Findings(ctx, i.ID, rv.ID)
	if err != nil {
		return "", err
	}

	if len(fs) == 0 {
		b.WriteString("The newest review step stored no findings.\n")

		return b.String(), nil
	}

	b.WriteString("The findings of the newest review step:\n")

	for k := range fs {
		x := &fs[k]
		fmt.Fprintf(&b, "%d. [%s, %s] %s\n", k+1, x.Severity, x.Status, contract.Lines([]contract.Finding{x.Finding})[0])
	}

	return b.String(), nil
}

// Dir is the review's worktree.
func (f *Flow) Dir(i *tracker.Item) string { return f.reviewer.Dir(i) }

// State is the MR's files against its base and the head as the tree: a review reads a commit, not a change.
func (f *Flow) State(ctx context.Context, i *tracker.Item) (changed []string, tree string, err error) {
	wt := f.Dir(i)
	if _, serr := os.Stat(wt); serr != nil {
		return nil, "", nil //nolint:nilerr // gone: the next review step checks the head out again
	}

	head, err := proc.Git(ctx, wt, "rev-parse", "HEAD")
	if err != nil {
		return nil, "", err
	}

	if i.Extra.Base == "" {
		return nil, head, nil
	}

	names, err := proc.GitRaw(ctx, wt, "diff", "--no-renames", "--name-only", "-z", i.Extra.Base, "HEAD")

	return flow.NulNames(names), head, err
}

// Cwd is where a review's step runs: its worktree.
func (f *Flow) Cwd(i *tracker.Item) string { return f.Dir(i) }

// Settings are the sandbox settings of a review's step of role on item.
func (f *Flow) Settings(role string, item int64) (string, error) { return f.h.Settings(role, item) }
