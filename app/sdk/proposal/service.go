package proposal

import "context"

// Owners tells the owner of a proposal's task.
type Owners interface {
	// TellOwner tells the task's planner what the user decided about pr, or journals it once the task is past design.
	TellOwner(ctx context.Context, pr *Proposal, text string) error
}
