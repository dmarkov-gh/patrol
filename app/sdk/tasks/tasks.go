// Package tasks is the tasks service a feature reads task cards, planners and reviews through.
package tasks

import (
	"context"

	"patrol/internal/features"
	"patrol/internal/reviews"
	"patrol/internal/tasks"
)

type (
	// Task is one task.
	Task = tasks.Task
	// Tasks is the task store.
	Tasks = tasks.Tasks
	// WorktreeConfig is the worktree keys of the tasks section.
	WorktreeConfig = tasks.WorktreeConfig
	// Reviews is the review store.
	Reviews = reviews.Reviews
)

// EmptyKeep is how long a task without content is kept.
const EmptyKeep = tasks.EmptyKeep

// KindSession is the journal kind of a task's session note.
const KindSession = tasks.KindSession

// DefaultWorktreeConfig is the worktree keys' defaults.
func DefaultWorktreeConfig() *WorktreeConfig { return tasks.DefaultWorktree() }

// PlannerCommand is the command line a planner session starts with.
func PlannerCommand() string { return tasks.PlannerCommand() }

// StaleDebriefs counts the debriefs PruneDebriefs would delete.
func StaleDebriefs(ctx context.Context, db features.Conn, before int64) (int64, error) {
	return tasks.StaleDebriefs(ctx, features.ServiceDB(db, features.Reads), before)
}

// PruneDebriefs deletes the debriefs before before.
func PruneDebriefs(ctx context.Context, db features.Conn, before int64) (int64, error) {
	return tasks.PruneDebriefs(ctx, features.ServiceDB(db, features.Deletes), before)
}
