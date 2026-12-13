package patrol

import (
	"context"

	"patrol/internal/tracker"
)

// FilePhoneIssue files the user's issue marked as from a phone.
func (d desk) FilePhoneIssue(ctx context.Context, kind tracker.Category, text string) (int64, error) {
	n := userIssue(kind, text)
	n.FromPhone = true

	id, err := d.p.tracker.File(ctx, n)

	d.p.stepExited()
	d.p.web.Push()

	return id, err
}

// CommentFromPhone adds the user's comment to an open issue and answers no ask, unlike CommentIssue.
func (d desk) CommentFromPhone(ctx context.Context, id int64, text string) error {
	_, err := d.p.tracker.AddPhoneComment(ctx, id, text)

	d.p.web.Push()

	return err
}
