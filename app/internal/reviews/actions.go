package reviews

import (
	"context"
	"errors"
	"fmt"

	"patrol/internal/forge"
	"patrol/internal/tracker"
)

const gitlabRequestedChanges = "requested_changes"

var (
	ErrHead = errors.New("the MR moved past the reviewed commit; review it again")
	ErrNoMR = errors.New("the review has no MR")
	// ErrNoRequestChanges comes after the comments were published; only the state is missing.
	ErrNoRequestChanges = errors.New("GitLab did not set requested changes, likely as I am not a reviewer: set it in the MR")
)

// Post comments each finding on its line, added or removed, of the reviewed commit, which must still be the head; a line
// outside the diff gets an MR-level comment. posted hears each number GitLab took; its error stops the post.
func (r *Reviews) Post(ctx context.Context, i *tracker.Item, fs []tracker.Finding, posted func(n int) error) error {
	if i.MR == "" {
		return ErrNoMR
	}

	mr, err := r.gitlab.MR(ctx, i.MR)
	if err != nil {
		return err
	}

	if i.SHA == "" || mr.SHA != i.SHA {
		return ErrHead
	}

	for k := range fs {
		if err = r.postFinding(ctx, i.MR, mr, &fs[k]); err != nil {
			return fmt.Errorf("finding %d: %w", fs[k].N, err)
		}

		if err = posted(fs[k].N); err != nil {
			return fmt.Errorf("finding %d posted, then: %w", fs[k].N, err)
		}
	}

	return nil
}

// Approve publishes my pending comments and approves the item's sha, which must still be the head; once is enough.
func (r *Reviews) Approve(ctx context.Context, i *tracker.Item) error {
	if err := r.atHead(ctx, i); err != nil {
		return err
	}

	drafts, err := r.gitlab.DraftNotes(ctx, i.MR)
	if err != nil {
		return err
	}

	if drafts > 0 {
		if perr := r.gitlab.PublishDrafts(ctx, i.MR, ""); perr != nil {
			return perr
		}
	}

	me, err := r.gitlab.CurrentUser(ctx)
	if err != nil {
		return err
	}

	ap, err := r.gitlab.Approvals(ctx, i.MR)
	if err != nil {
		return err
	}

	if approvedBy(ap, me) {
		return nil
	}

	return r.gitlab.Approve(ctx, i.MR, i.SHA)
}

// Approved says my approval stands on the MR.
func (r *Reviews) Approved(ctx context.Context, i *tracker.Item) (bool, error) {
	if i.MR == "" {
		return false, ErrNoMR
	}

	me, err := r.gitlab.CurrentUser(ctx)
	if err != nil {
		return false, err
	}

	ap, err := r.gitlab.Approvals(ctx, i.MR)
	if err != nil {
		return false, err
	}

	return approvedBy(ap, me), nil
}

// RequestChanges publishes my pending comments and sets my reviewer state to requested changes on the reviewed head.
func (r *Reviews) RequestChanges(ctx context.Context, i *tracker.Item) error {
	if err := r.atHead(ctx, i); err != nil {
		return err
	}

	if err := r.gitlab.PublishDrafts(ctx, i.MR, gitlabRequestedChanges); err != nil {
		return err
	}

	return r.changesRequested(ctx, i.MR)
}

// atHead says the MR's head is still the commit the review read.
func (r *Reviews) atHead(ctx context.Context, i *tracker.Item) error {
	if i.MR == "" {
		return ErrNoMR
	}

	mr, err := r.gitlab.MR(ctx, i.MR)
	if err != nil {
		return err
	}

	if i.SHA == "" || mr.SHA != i.SHA {
		return ErrHead
	}

	return nil
}

// Body is the comment a finding posts: its text, then its fix.
func Body(f *tracker.Finding) string {
	if f.Fix == "" {
		return f.Text
	}

	return f.Text + "\n\n" + f.Fix
}

// postFinding comments f on its added line, else its removed line, else on the MR.
func (r *Reviews) postFinding(ctx context.Context, url string, mr *forge.MergeRequest, f *tracker.Finding) error {
	text := Body(f)

	if f.Path == "" || f.Line <= 0 {
		return r.gitlab.CreateDiscussion(ctx, url, text, nil, "", 0, false)
	}

	err := r.gitlab.CreateDiscussion(ctx, url, text, mr.DiffRefs, f.Path, f.Line, false)
	if err != nil && mr.DiffRefs != nil {
		err = r.gitlab.CreateDiscussion(ctx, url, text, mr.DiffRefs, f.Path, f.Line, true)
	}

	if err != nil && mr.DiffRefs != nil {
		err = r.gitlab.CreateDiscussion(ctx, url, fmt.Sprintf("`%s:%d` %s", f.Path, f.Line, text), nil, "", 0, false)
	}

	return err
}

// changesRequested checks that my reviewer state on the MR is requested changes.
func (r *Reviews) changesRequested(ctx context.Context, url string) error {
	me, err := r.gitlab.CurrentUser(ctx)
	if err != nil {
		return err
	}

	reviewers, err := r.gitlab.Reviewers(ctx, url)
	if err != nil {
		return err
	}

	// GitLab sets no state unless I am a reviewer.
	for _, rv := range reviewers {
		if rv.User.Username == me && rv.State == gitlabRequestedChanges {
			return nil
		}
	}

	return ErrNoRequestChanges
}
