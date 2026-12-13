package patrol

import (
	"context"

	"patrol/internal/issueflow"
	"patrol/internal/tracker"
)

// gatesStub is issueflow.NoGates with the gates its funcs set.
type gatesStub struct {
	issueflow.NoGates

	paused     func(ctx context.Context, kind tracker.Kind) bool
	frozen     func(ctx context.Context, kind tracker.Kind) bool
	taskRun    func(ctx context.Context, task string) tracker.Run
	setTaskRun func(ctx context.Context, task string, run tracker.Run) error
}

func (g gatesStub) Paused(ctx context.Context, kind tracker.Kind) bool {
	return g.paused != nil && g.paused(ctx, kind)
}

func (g gatesStub) Frozen(ctx context.Context, kind tracker.Kind) bool {
	return g.frozen != nil && g.frozen(ctx, kind)
}

func (g gatesStub) TaskRun(ctx context.Context, task string) tracker.Run {
	if g.taskRun == nil {
		return g.NoGates.TaskRun(ctx, task)
	}

	return g.taskRun(ctx, task)
}

func (g gatesStub) SetTaskRun(ctx context.Context, task string, run tracker.Run) error {
	if g.setTaskRun == nil {
		return nil
	}

	return g.setTaskRun(ctx, task, run)
}

// builtLands is issueflow.NoLands whose Built is built.
type builtLands struct {
	issueflow.NoLands

	built func(ctx context.Context, i *tracker.Item) bool
}

func (l builtLands) Built(ctx context.Context, i *tracker.Item) bool { return l.built(ctx, i) }

// dockerSteps is issueflow.NoSteps on docker for every repo, waiting as waits says.
type dockerSteps struct {
	issueflow.NoSteps

	waits func(repo string) bool
}

func (dockerSteps) UsesDocker(string, string) bool { return true }
func (s dockerSteps) DockerWaits(repo string) bool { return s.waits(repo) }

// matchFunc is a review rule match as a func.
type matchFunc func(ctx context.Context, i *tracker.Item) (string, bool)

func (m matchFunc) Match(ctx context.Context, i *tracker.Item) (string, bool) { return m(ctx, i) }
