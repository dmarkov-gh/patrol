package tasks

// The commands the feature owns.
const (
	CmdResearchDelete = "research-delete"
	CmdReposChat      = "repos-chat"
	CmdItemDone       = "task-item-done"
	CmdShip           = "ship"
	CmdPartAccept     = "part-accept"
	CmdPartSkip       = "part-skip"
	CmdPartThreads    = "part-threads"
	CmdWorktreeRemove = "worktree-remove"
	CmdDesignApprove  = "design-approve"
	CmdRolloutShell   = "rollout-shell"
	// CmdRequestStart and CmdRequestDecline answer an offer of the foreman, CmdRequestTask starts a task from one request.
	CmdRequestStart   = "request-start"
	CmdRequestDecline = "request-decline"
	CmdRequestTask    = "request-task"
)

// The jobs the feature owns.
const (
	JobTaskPrune = "task-prune"
)
