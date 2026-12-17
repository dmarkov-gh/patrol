package tasks

import (
	"context"
	"time"

	"patrol/internal/features"
)

// Commands are the task, part, release and rollout commands: each runs over arg, the line as the page or the terminal
// sent it.
type Commands interface {
	StartTask(ctx context.Context, arg string) error
	StartAll(ctx context.Context)
	EndTask(ctx context.Context, cmd, arg string) error
	RestartTask(ctx context.Context, arg string) error
	ChatTask(ctx context.Context, arg string) error
	// ReposChat opens the coder's chat on new worktrees of the repos in arg.
	ReposChat(ctx context.Context, arg string) error
	ResumeTask(ctx context.Context, arg string) error
	ShowTask(ctx context.Context, cmd, arg string) error
	Console(ctx context.Context, arg string) error
	ApproveDesign(ctx context.Context, arg string) error
	Seen(ctx context.Context, arg string) error
	DeleteResearch(ctx context.Context, arg string) error
	CloseItem(ctx context.Context, cmd, arg string) error
	RemoveWorktree(ctx context.Context, arg string) error
	TapPart(ctx context.Context, cmd, arg string) error
	PartCommand(ctx context.Context, cmd, arg string) error
	SkipPart(ctx context.Context, arg string) error
	RetryPart(ctx context.Context, arg string) error
	ReleaseCommand(ctx context.Context, cmd, arg string) error
	Untrack(ctx context.Context, arg string) error
	ShellRollout(ctx context.Context, arg string) error
	RolloutCommand(ctx context.Context, cmd, arg string) error
	PickRollout(ctx context.Context, arg string) error
	// StartOffer opens the chat that files the task of offer id.
	StartOffer(ctx context.Context, id int64) error
	// DeclineOffer closes the requests of offer id with the reason.
	DeclineOffer(ctx context.Context, id int64, reason string) error
	// StartRequest opens the chat that files a task from the request id alone, approving a proposed one.
	StartRequest(ctx context.Context, id int64) error
}

// Marks are the empty card dirs and the old marks the prune job drops.
type Marks interface {
	// SweepEmpty removes the empty card dirs and says which.
	SweepEmpty(ctx context.Context) string
	CountMarks(ctx context.Context, now time.Time, keep time.Duration) (int64, error)
	PruneMarks(ctx context.Context, keep time.Duration) error
}

// Rows are the tasks' sidebar rows.
type Rows interface {
	// SidebarTasks are the foreman's leader row, then the tasks, each with its research chat and parts.
	SidebarTasks(ctx context.Context) []features.SidebarRow
}

// Publisher puts the tasks on the board.
type Publisher interface {
	// PublishTasks lists the tasks and puts them on the board.
	PublishTasks(ctx context.Context) ([]Task, error)
	// RefreshHolds runs the releases job when a releasable task's card or unfinished rollouts changed.
	RefreshHolds(ctx context.Context, list []Task)
}
