package repositories

import (
	"time"

	"patrol/sdk"
	"patrol/sdk/repos"
	"patrol/sdk/tasks"
)

// Section is the repositories section of config.yml: the common blocks and the keys the feature declares.
type Section struct {
	sdk.Common `yaml:",inline"`

	Repos    repos.Config         `yaml:"repos" doc:"the repos' own settings by path"`
	Worktree tasks.WorktreeConfig `yaml:"worktree" doc:"how a new worktree is made"`

	RefreshTimeout time.Duration `yaml:"refresh_timeout" doc:"how long one refresh command of a repo's worktree may run"`
	SyncParallel   int           `yaml:"sync_parallel"   doc:"how many checkouts a repos sync fetches at once"`
	GitTimeout     time.Duration `yaml:"git_timeout"     doc:"how long a git call without a deadline of its own may run"`
}

// DefaultSection is the section of a site that sets nothing.
func DefaultSection() *Section { return &Section{Worktree: *tasks.DefaultWorktreeConfig()} }
