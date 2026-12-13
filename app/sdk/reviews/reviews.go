// Package reviews is the reviews service a feature runs the review commands through.
package reviews

import (
	"context"

	"patrol/internal/features"
)

// Service is the review commands and the reviews' sidebar rows.
type Service interface {
	// RefreshReviews files the MRs to review, settles gone ones and forwards the authors' replies.
	RefreshReviews(ctx context.Context) error
	// ReviewCommand runs the review or rule command cmd over arg and the jobs it changed.
	ReviewCommand(ctx context.Context, cmd, arg string) error
	// ReviewChat opens the user's chat on the review in arg; ShowReview shows the review page named in arg.
	ReviewChat(ctx context.Context, arg string) error
	ShowReview(ctx context.Context, arg string) error
	// RetryReview runs `ID STEP` of the review.
	RetryReview(ctx context.Context, arg string) error
	// ReviewStep runs review-stop or review-reset on the review in arg.
	ReviewStep(ctx context.Context, cmd, arg string) error
	// SidebarReviews are the inspector's leader row, then the reviews in work.
	SidebarReviews(ctx context.Context) []features.SidebarRow
}
