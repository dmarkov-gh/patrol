package engine

import (
	"context"
	"time"

	"patrol/internal/bus"
	"patrol/internal/flow"
	"patrol/internal/session"
	"patrol/internal/tracker"
)

// Sessions is what the engine needs of patrol's sessions.
type Sessions interface {
	Detached(ctx context.Context, s *session.Session, args []string, prompt, log string, onExit func()) error
	Get(ctx context.Context, name string) (*session.Session, error)
	Stop(ctx context.Context, name string) error
	Models() *session.Models
	ContextPercent(s *session.Session, log string) int
	Transcript(s *session.Session) string
	FolderProfile(path string) string
	OpenReviewChat(ctx context.Context, id int64, cwd, claudeID, profile, prompt string, mdl session.Model) error
}

// Board is where the runner's lines and its messages to the leaders go.
type Board interface {
	Sayf(format string, args ...any)
	// SayItemf is Sayf for a line the log finds by its item's id.
	SayItemf(item int64, format string, args ...any)
	// Errorf journals a failure line under key, with the item (0: none) and task it concerns.
	Errorf(ctx context.Context, key string, item int64, task, format string, args ...any)
	// Warnf logs a line that is no failure as a warning and journals nothing.
	Warnf(key string, item int64, task, format string, args ...any)
	// Tell is a message to a leader's area about an item or task.
	Tell(ctx context.Context, leader, text string, about bus.Topic)
	// NotReady says why nothing of kind is ready, "" for no reason.
	NotReady(kind tracker.Kind) string
}

// Gates say what the runner may take and start now.
type Gates interface {
	// Paused: no item of kind is taken.
	Paused(ctx context.Context, kind tracker.Kind) bool
	// Live false: nothing of kind starts, and a cut step waits.
	Live(kind tracker.Kind) bool
	// Ready false: nothing of kind is taken or advanced.
	Ready(kind tracker.Kind) bool
	// Frozen: the kind's leader takes no work, so no move that starts work on an auto item of kind runs.
	Frozen(ctx context.Context, kind tracker.Kind) bool
	// FeatureReady says the feature takes new work.
	FeatureReady(feature string) bool
	// RoleProvider is the feature that provides role, "" for none.
	RoleProvider(role string) string
	// Held: no new part of the task is taken.
	Held(ctx context.Context, task string) bool
	// Sketching says a designer's chat works on the issue's lane, so no move of the issue is taken.
	Sketching(ctx context.Context, id int64) bool
	// LeaderBusy says the leader has a run or a queued message.
	LeaderBusy(ctx context.Context, leader string) bool
	// Overload names the check that says the Mac is overloaded, "" for none.
	Overload() string
	// TaskRun is the user's run of the task, which its parts follow.
	TaskRun(ctx context.Context, task string) tracker.Run
	SetTaskRun(ctx context.Context, task string, run tracker.Run) error
}

// Asks are the issue's checks and asks to the user and the instructions its steps read and propose.
type Asks interface {
	// StepAsks are the issue's open checks and asks, each bound to a step of its flow.
	StepAsks(ctx context.Context, item int64) ([]tracker.StepAsk, error)
	// FiledAsks are the issue's filed checks and asks, open and settled, which its plan step reads.
	FiledAsks(ctx context.Context, item int64) ([]tracker.FiledAsk, error)
	// FileStepAsk keeps one ask a step of item returned, as run's; 0: none was kept.
	FileStepAsk(ctx context.Context, item, run int64, a *tracker.StepAsk) (int64, error)
	// CheckStepAsk refuses an ask FileStepAsk would, before the step's answer is kept.
	CheckStepAsk(ctx context.Context, item int64, step string, a *tracker.StepAsk) error
	// DropOverturned closes the open checks and asks of lines the issue's latest card no longer files.
	DropOverturned(ctx context.Context, item int64) ([]int64, error)
	// ArmChecks sets the due time of the landed issue's after:land checks.
	ArmChecks(ctx context.Context, item int64) error
	// ArmBound sets the due time of the issue's checks bound at bind, which the flow holds it on.
	ArmBound(ctx context.Context, item int64, bind string) error
	// AskOff asks the user to turn off an instruction the agent of a step of item i names.
	AskOff(ctx context.Context, agent, step string, i *tracker.Item, a *tracker.AskOff) error
	// Instruct proposes to the user an instruction a step of agent returned, into target for repos, as source's.
	Instruct(ctx context.Context, agent, source, target string, repos []string, text, detail string) error
	// Route proposes a request of repo for a routed finding and returns its id, 0 when that text is already asked.
	Route(ctx context.Context, agent, source, repo, text, detail string) (int64, error)
	// Proposable are the ids of the targets agent may propose into.
	Proposable(agent string) []string
	// Instructions is the block of instructions agent reads at step of item i.
	Instructions(ctx context.Context, agent, step string, i *tracker.Item) string
}

// Steps are what a step's launch and run read of patrol.
type Steps interface {
	// Settings are the sandbox settings of an issue's or review's step of role on item.
	Settings(role string, item int64) (string, error)
	// StepProfile is the profile an issue's steps run on, "" for the default routing.
	StepProfile(ctx context.Context, i *tracker.Item) string
	NPMCI(ctx context.Context, ui string) error
	// Wake runs a tick soon: a step ended.
	Wake()
	Alive(s *session.Session) bool
	// LongBuildWait is how long a step session has waited on tasks.make.long builds and whether one still runs.
	LongBuildWait(session string, now time.Time) (time.Duration, bool)
	// UsesDocker says the worktree of a part in repo runs docker in its code and checks steps.
	UsesDocker(repo, worktree string) bool
	// DockerWaits says a step of a part in repo waits for docker.
	DockerWaits(repo string) bool
	// DockerUp starts docker as `patrol power` may and waits until it answers; its error is a docker that stays down.
	DockerUp(ctx context.Context) error
	// Texts are the languages and guides of the texts a step writes.
	Texts() flow.Texts
}

// NoBoard says and tells nothing.
type NoBoard struct{}

func (NoBoard) Sayf(string, ...any)                                           {}
func (NoBoard) SayItemf(int64, string, ...any)                                {}
func (NoBoard) Errorf(context.Context, string, int64, string, string, ...any) {}
func (NoBoard) Warnf(string, int64, string, string, ...any)                   {}
func (NoBoard) Tell(context.Context, string, string, bus.Topic)               {}
func (NoBoard) NotReady(tracker.Kind) string                                  { return "" }

// NoGates hold nothing: every kind and feature is live and ready, and a part follows no task run but auto.
type NoGates struct{}

func (NoGates) Paused(context.Context, tracker.Kind) bool             { return false }
func (NoGates) Live(tracker.Kind) bool                                { return true }
func (NoGates) Ready(tracker.Kind) bool                               { return true }
func (NoGates) Frozen(context.Context, tracker.Kind) bool             { return false }
func (NoGates) FeatureReady(string) bool                              { return true }
func (NoGates) RoleProvider(string) string                            { return "" }
func (NoGates) Held(context.Context, string) bool                     { return false }
func (NoGates) Sketching(context.Context, int64) bool                 { return false }
func (NoGates) LeaderBusy(context.Context, string) bool               { return false }
func (NoGates) Overload() string                                      { return "" }
func (NoGates) TaskRun(context.Context, string) tracker.Run           { return tracker.RunAuto }
func (NoGates) SetTaskRun(context.Context, string, tracker.Run) error { return nil }

// NoAsks file, check, arm and propose nothing.
type NoAsks struct{}

func (NoAsks) StepAsks(context.Context, int64) ([]tracker.StepAsk, error)   { return nil, nil }
func (NoAsks) FiledAsks(context.Context, int64) ([]tracker.FiledAsk, error) { return nil, nil }
func (NoAsks) FileStepAsk(context.Context, int64, int64, *tracker.StepAsk) (int64, error) {
	return 0, nil
}
func (NoAsks) CheckStepAsk(context.Context, int64, string, *tracker.StepAsk) error { return nil }
func (NoAsks) DropOverturned(context.Context, int64) ([]int64, error)              { return nil, nil }
func (NoAsks) ArmChecks(context.Context, int64) error                              { return nil }
func (NoAsks) ArmBound(context.Context, int64, string) error                       { return nil }
func (NoAsks) Proposable(string) []string                                          { return nil }
func (NoAsks) Instructions(context.Context, string, string, *tracker.Item) string  { return "" }

func (NoAsks) Instruct(context.Context, string, string, string, []string, string, string) error {
	return nil
}

func (NoAsks) Route(context.Context, string, string, string, string, string) (int64, error) {
	return 0, nil
}

func (NoAsks) AskOff(context.Context, string, string, *tracker.Item, *tracker.AskOff) error {
	return nil
}

// NoSteps route by default, use no docker and wait for it, and read a session's own liveness.
type NoSteps struct{}

func (NoSteps) Settings(string, int64) (string, error)                { return "", nil }
func (NoSteps) StepProfile(context.Context, *tracker.Item) string     { return "" }
func (NoSteps) NPMCI(context.Context, string) error                   { return nil }
func (NoSteps) Wake()                                                 {}
func (NoSteps) Alive(s *session.Session) bool                         { return s.Alive() }
func (NoSteps) LongBuildWait(string, time.Time) (time.Duration, bool) { return 0, false }
func (NoSteps) UsesDocker(string, string) bool                        { return false }
func (NoSteps) DockerWaits(string) bool                               { return true }
func (NoSteps) DockerUp(context.Context) error                        { return nil }
func (NoSteps) Texts() flow.Texts                                     { return flow.Texts{} }
