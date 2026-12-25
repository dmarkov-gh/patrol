package issueflow

import (
	"context"
	"errors"
	"os"
	"time"

	"patrol/internal/issueflow/checks"
	"patrol/internal/proc"
	"patrol/internal/tracker"
)

// checkIssue runs the issue's check commands itself as a checks step; a leader's retry text goes into the report, as no
// session reads it. A quick step runs only the lint and type commands of the changed files.
func (r *Runner) checkIssue(ctx context.Context, item *tracker.Item, retry string, quick bool) error {
	i, wt := *item, r.Worktree(item.ID)
	tree, base, changed := r.treeAndBase(ctx, &i)
	timeout := r.OwnTimeout()

	work := func(wctx context.Context, _ int64) tracker.End {
		end := checks.Timed(wctx, timeout, func(rctx context.Context) tracker.End {
			return r.issueChecks(rctx, &i, wt, changed, timeout, quick)
		})

		if retry != "" {
			end.Output.Report = "leader's retry: " + retry + "\n" + end.Output.Report
		}

		end.Output.Quick = quick

		end.Tree, end.Base, end.Output.Changed = tree, base, changed

		return end
	}
	release := func() { r.land.DropChecks(i.ID, tracker.StepChecks) }

	var err error
	if quick {
		err = r.FlyQuick(ctx, &i, work, release)
	} else {
		err = r.FlyFor(ctx, &i, tracker.StepChecks, 0, work, nil, release)
	}

	if errors.Is(err, errHeld) {
		return nil
	}

	return err
}

// issueChecks runs the lane's checks for its changed files; a worktree or modules patrol cannot set up end blocked, not
// failed.
func (r *Runner) issueChecks(
	ctx context.Context, i *tracker.Item, wt string, changed []string, timeout time.Duration, quick bool,
) tracker.End {
	blocked := func(what string, err error) tracker.End {
		return tracker.End{Result: tracker.ResBlocked, Output: tracker.Output{Report: what + ": " + err.Error()}}
	}

	if _, err := os.Stat(wt); err != nil {
		return blocked("worktree", err)
	}

	// The check commands, the Makefile's git among them, run git without this check.
	if err := proc.CheckConfig(ctx, wt); err != nil {
		return blocked("worktree", err)
	}

	if err := r.laneModules(ctx, wt); err != nil {
		return blocked("modules", err)
	}

	if quick {
		return r.checks.Lane(checks.WithQuick(ctx), i, wt, checks.QuickCommands(wt, changed), timeout)
	}

	edits, err := r.localEdits(ctx, i.ID)
	if err != nil {
		return blocked("local edits", err)
	}

	local, err := r.localChecks(i.ID, edits)
	if err != nil {
		return blocked("local checks", err)
	}

	return r.checks.Lane(ctx, i, wt, checks.Commands(wt, changed, local), timeout)
}

// WarmMain queues a warm run of main's checks; the page's join it when main's ui/ tree has no settled run.
func (r *Runner) WarmMain(_ context.Context) { r.checks.QueueWarm(false) }

// checksHost is the issue flow as the checks see it.
type checksHost struct{ r *Runner }

func (h checksHost) Modules(ctx context.Context, wt string) error { return h.r.laneModules(ctx, wt) }
func (h checksHost) MainHead(ctx context.Context) (string, error) { return h.r.mainHead(ctx) }
func (h checksHost) LaneBase(ctx context.Context, wt string) (string, error) {
	return h.r.laneBase(ctx, wt)
}
func (h checksHost) ReloadPending() bool                { return h.r.lands.ReloadPending() }
func (h checksHost) Hot(ctx context.Context) bool       { return h.r.lands.Hot(ctx) }
func (h checksHost) DockerUp(ctx context.Context) error { return h.r.steps.DockerUp(ctx) }

// Wanted says an issue waits for full checks, or the open ones fill their limit. Under mu.
func (h checksHost) Wanted(ctx context.Context) bool {
	r := h.r

	for id, waits := range r.LimitWait {
		if waits && r.Waiting[id] == tracker.StepChecks && !r.quickWait(id) {
			return true
		}
	}

	limit := r.lvl().StepLimit(tracker.StepChecks)

	return limit > 0 && len(checksHolds(r.limitHolders(ctx))) >= limit
}

func (h checksHost) Holders(ctx context.Context) (n int, list string) {
	holds := checksHolds(h.r.limitHolders(ctx))

	return len(holds), HolderList(holds)
}
