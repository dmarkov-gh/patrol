// Package issues is the issues service a feature runs the steward's issue commands and lanes through.
package issues

import (
	"context"

	"patrol/internal/features"
	"patrol/sdk/journal"
	"patrol/sdk/store"
	"patrol/sdk/tracker"
)

// Service is the issue commands, the lanes of gone issues and the issues' sidebar rows.
type Service interface {
	// IssueCommand runs the issue command cmd over the arguments arg; DeleteIssue erases the issue in arg.
	IssueCommand(ctx context.Context, cmd, arg string) error
	DeleteIssue(ctx context.Context, arg string) error
	// IssueLanes lists the worktrees and branches of gone or settled issues; SweepIssueLanes removes them.
	IssueLanes(ctx context.Context) ([]string, error)
	SweepIssueLanes(ctx context.Context) (int, error)
	// QueueUnblocks tells the steward of a land that may unblock an issue, and the owner of a plan of its item that landed
	// or settled, reading and writing through q.
	QueueUnblocks(ctx context.Context, q store.Querier, e *journal.Event) error
	// PullSeen tells the issue flow the head and check of an open pull request of patrol's GitHub repository.
	PullSeen(ctx context.Context, number int, head, check string) error
	// TakePull files the pull request number of that repository as an issue.
	TakePull(ctx context.Context, number int) error
	// BoardTracker is the read store a board block reads.
	BoardTracker() *tracker.Store
	// SetDeputyLevel stores the deputy's level, off, 1, 2 or 3, on the user's tap alone.
	SetDeputyLevel(ctx context.Context, level string) error
	// TakeAsk keeps an open ask for the user, so the deputy neither judges nor answers it, on the user's tap alone.
	TakeAsk(ctx context.Context, id int64) error
	// AskDeputySummary asks for a summary of what happened since the last one the user read, and ReadDeputySummary marks
	// one read, on the user's tap alone.
	AskDeputySummary(ctx context.Context) error
	ReadDeputySummary(ctx context.Context, id int64) error
	// DeputyPass has the approvers judge the asks, answers what a rule or their verdicts settle at that level and writes a
	// due summary.
	DeputyPass(ctx context.Context) error
	// ClassPass counts the findings that repeat across issues and sends supervisor those of three issues or more.
	ClassPass(ctx context.Context) error
	// NoteDeputyAnswer compares the user's answer e with the verdicts on its ask, writing through q.
	NoteDeputyAnswer(ctx context.Context, q store.Querier, e *journal.Event) error
	// SidebarIssues is the steward's leader row.
	SidebarIssues(ctx context.Context) []features.SidebarRow
}
