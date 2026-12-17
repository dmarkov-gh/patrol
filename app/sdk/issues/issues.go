// Package issues is the issues service a feature runs the steward's issue commands and lanes through.
package issues

import (
	"context"

	"patrol/internal/features"
	"patrol/sdk/journal"
	"patrol/sdk/store"
)

// Service is the issue commands, the lanes of gone issues and the issues' sidebar rows.
type Service interface {
	// IssueCommand runs the issue command cmd over the arguments arg; DeleteIssue erases the issue in arg.
	IssueCommand(ctx context.Context, cmd, arg string) error
	DeleteIssue(ctx context.Context, arg string) error
	// IssueLanes lists the worktrees and branches of gone or settled issues; SweepIssueLanes removes them.
	IssueLanes(ctx context.Context) ([]string, error)
	SweepIssueLanes(ctx context.Context) (int, error)
	// QueueUnblocks tells the steward of a land that may unblock an issue, reading and writing through q.
	QueueUnblocks(ctx context.Context, q store.Querier, e *journal.Event) error
	// Release starts a release of patrol's main with tag in the background; CheckRelease reads the GitHub check of the
	// last pushed release while it is unsettled.
	Release(ctx context.Context, tag, notes string) error
	CheckRelease(ctx context.Context) error
	// WriteReleaseText has editor write the text of the next release in the background; it releases nothing.
	WriteReleaseText(ctx context.Context) error
	// CheckPulls reads the open pull requests of patrol's GitHub repository.
	CheckPulls(ctx context.Context) error
	// TakePull files the pull request number of that repository as an issue.
	TakePull(ctx context.Context, number string) error
	// SidebarIssues is the steward's leader row.
	SidebarIssues(ctx context.Context) []features.SidebarRow
}
