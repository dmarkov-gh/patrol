package issueflow

import (
	"context"
	"time"

	"patrol/internal/flow"
	"patrol/internal/partflow"
	"patrol/internal/tracker"
)

// ErrFlight refuses a user command on an item whose step patrol runs itself.
var ErrFlight = flow.ErrFlight

// MREvent ends the part's open step the event on its MR settles; false when no part has the MR or the kind is not
// the runner's, so the event takes its old path.
func (r *Runner) MREvent(ctx context.Context, url, kind, detail string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()

	return r.part.MREvent(ctx, url, kind, detail)
}

// NoPipeline ends the part's ci step older than grace as skipped (optional) or failed; false when none ended.
func (r *Runner) NoPipeline(ctx context.Context, url string, optional bool, grace time.Duration) bool {
	r.mu.Lock()
	defer r.mu.Unlock()

	return r.part.NoPipeline(ctx, url, optional, grace)
}

// RolloutEvent ends the part's rollout step: passed once its deploy's checks passed, failed on the first that did not.
func (r *Runner) RolloutEvent(ctx context.Context, url string, passed bool, detail string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()

	return r.part.RolloutEvent(ctx, url, passed, detail)
}

// RolloutSkipped ends the part's rollout step as skipped, so the part goes done: the user skipped the rollout's checks.
func (r *Runner) RolloutSkipped(ctx context.Context, url, detail string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()

	return r.part.RolloutSkipped(ctx, url, detail)
}

// RolloutWaits lists the open parts whose rollout step is open and that have an MR and a merge commit.
func (r *Runner) RolloutWaits(ctx context.Context) ([]partflow.RolloutWait, error) {
	return r.part.RolloutWaits(ctx)
}

// RolloutAbandoned closes the part on MR url as done when its failed rollout was the last step and the user dropped it.
func (r *Runner) RolloutAbandoned(ctx context.Context, url, reason string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	return r.part.RolloutAbandoned(ctx, url, reason)
}

// UserDraft has the part on MR url keep the draft state the user set.
func (r *Runner) UserDraft(ctx context.Context, url string, draft bool) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	return r.part.UserDraft(ctx, url, draft)
}

// UserReviewers has the part on MR url keep the reviewers the user set.
func (r *Runner) UserReviewers(ctx context.Context, url string, names []string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	return r.part.UserReviewers(ctx, url, names)
}

// AcceptRollout closes the open part id as done when its last step is a failed rollout and none is open.
func (r *Runner) AcceptRollout(ctx context.Context, id int64) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	return r.part.AcceptRollout(ctx, id)
}

// OpenReviewChat opens the user's chat with the reviewer on the model t picks in the review's worktree.
func (r *Runner) OpenReviewChat(ctx context.Context, id int64, t tracker.Tier) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	return r.review.OpenChat(ctx, id, t)
}

// Reapprove approves again a done review's head after a rebase dropped the auto approval, where its rule and MR still allow.
func (r *Runner) Reapprove(ctx context.Context, id int64) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	return r.review.Reapprove(ctx, id)
}

// TakeReview starts a review, or starts it again, at level review whatever the slots and the intake, with the user's note.
func (r *Runner) TakeReview(ctx context.Context, id int64, note string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	return r.review.Take(ctx, id, note)
}

// Verdict is the user's ✓ or ✗ on a review: approve settles it done, need-work requests changes and waits for the author.
func (r *Runner) Verdict(ctx context.Context, id int64, verdict string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	return r.review.Verdict(ctx, id, verdict)
}

// SettleApproved closes an open review done after I approved its MR in GitLab, without a call to it.
func (r *Runner) SettleApproved(ctx context.Context, id int64) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	return r.review.SettleApproved(ctx, id)
}

// SkipStep skips a step of the open part id for the user; the flow goes on as if it passed.
func (r *Runner) SkipStep(ctx context.Context, id int64, step, reason string) error {
	return r.Engine.SkipStep(ctx, id, step, reason, r.stopOpen)
}

// stopOpen stops the open agent step, ends it as end says and puts the item back to work, its asks closed.
func (r *Runner) stopOpen(ctx context.Context, i *tracker.Item, open *tracker.Step, end *tracker.End) error {
	if err := r.stopStep(ctx, open, end); err != nil {
		return err
	}

	return r.backToWork(ctx, i)
}

// backToWork closes the asks of an item not in working and puts it back there.
func (r *Runner) backToWork(ctx context.Context, i *tracker.Item) error {
	return flow.BackToWork(ctx, r.t, i)
}
