package repositories

// JobRepoWatch is the loop that re-reads a repo whose worktrees or fetch stamp changed.
const JobRepoWatch = "repo-watch"

// The commands the feature owns.
const (
	CmdRepoSync = "repo-sync"
)
