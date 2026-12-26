package patrol

import (
	"context"
	"time"

	"patrol/internal/tasktracker"
)

// SweepKept retries the cleanup of the tasks' kept worktrees.
func (p *Patrol) SweepKept(ctx context.Context) { p.pilot.Sweep(ctx) }

// TaskTracker is the configured tracker and its request timeout, nil without one.
func (p *Patrol) TaskTracker() (tasktracker.Tracker, time.Duration) {
	if p.taskTracker == nil {
		return nil, 0
	}

	return p.taskTracker, p.cards.Tracker().Timeout
}
