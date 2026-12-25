package area

import "context"

// Runs are the area agents' runs and the commands on them.
type Runs interface {
	// TickAreas settles the area runs that ended and, with start, starts what each idle area has waiting.
	TickAreas(ctx context.Context, start bool) error
	// AnswerAsk answers an agent's ask: `ID done|refused|reply|option KEY[ -- TEXT]`.
	AnswerAsk(ctx context.Context, arg string) error
	// AreaClear hides an agent's conversation on the page and in its next brief.
	AreaClear(ctx context.Context, agent string) error
	// AreaDeep runs an agent's deep job now, past its interval and its intake.
	AreaDeep(ctx context.Context, agent string) error
	// ServeAgentActs carries out the answers agent chats send on the act socket until ctx ends.
	ServeAgentActs(ctx context.Context) error
	// ServeLandedPages serves an expert call the pages with a land and before it on the landed socket until ctx ends.
	ServeLandedPages(ctx context.Context) error
	// SetIntake turns a leader's intake on or off: `LEADER on|off`.
	SetIntake(ctx context.Context, arg string) error
}

// Asks files an agent's ask for the user.
type Asks interface {
	// AskUser files the agent's ask in Your move; one it has open already is no error.
	AskUser(ctx context.Context, agent string, a *Ask) error
}

// Chats opens a chat with an agent.
type Chats interface {
	// AgentLaunch opens the user's chat with an agent or the designer's chat on a worktree with a live page.
	AgentLaunch(ctx context.Context, cmd, arg string) error
}

// Steps are the leaders' item steps and what they leave on disk.
type Steps interface {
	// TickItems advances the item steps and takes new items and the inspector's reviews.
	TickItems(ctx context.Context)
	// PublishItemSteps starts the foreman's next tasks and publishes the steward's state, the reviews and the leaders.
	PublishItemSteps(ctx context.Context) error
	// CountRuleCites recounts the design rules' cites the board shows.
	CountRuleCites(ctx context.Context) error
	// ResumeItem and AcceptItem run the item commands over the item id in arg; RunItem sets the run cmd names of the id or task key in arg.
	ResumeItem(ctx context.Context, arg string) error
	AcceptItem(ctx context.Context, arg string) error
	RunItem(ctx context.Context, cmd, arg string) error
	// StepLogs lists the step logs of closed items still whole past cutoff, a unix time, and their saved check output;
	// TrimStepLogs cuts the logs to their result and removes the output.
	StepLogs(ctx context.Context, cutoff int64) ([]string, error)
	TrimStepLogs(ctx context.Context, cutoff int64) (int, error)
	// OrphanProposed lists the proposed dirs of gone issues; SweepProposed removes them.
	OrphanProposed() ([]string, error)
	SweepProposed() (int, error)
}
