package patrol

import (
	"context"
	"time"

	"patrol/internal/mrwatch"
)

// WatchMRs records what changed on the MRs.
func (p *Patrol) WatchMRs(ctx context.Context) (*mrwatch.Output, error) { return p.watcher.Run(ctx) }

// Through are the jobs passing a reload's hold.
func (p *Patrol) Through() []string { return p.sched.Through() }

// RunThrough runs job through a reload's hold.
func (p *Patrol) RunThrough(job string) { _ = p.sched.RunThrough(job) }

// NoPipelineEnd ends the ci step of the part whose MR got no pipeline, nil without a runner.
func (p *Patrol) NoPipelineEnd() func(ctx context.Context, url string, optional bool, grace time.Duration) bool {
	if p.runner == nil {
		return nil
	}

	return p.runner.NoPipeline
}

// PurgeDone purges the cards of the tasks done in Jira.
func (p *Patrol) PurgeDone(ctx context.Context) { p.purgeDone(ctx) }

// DispatchEvents hands the foreman the MR events no part took.
func (p *Patrol) DispatchEvents(ctx context.Context, out *mrwatch.Output) error {
	return p.dispatch(ctx, out)
}
