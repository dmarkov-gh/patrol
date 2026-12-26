package patrol

import (
	"context"
	"time"

	"patrol/internal/card"
	"patrol/internal/release"
	"patrol/internal/rollouts"
)

// Releaser follows merged MRs and checks the deploys.
func (p *Patrol) Releaser() *release.Releaser { return p.release }

// LoadCards reads the task cards.
func (p *Patrol) LoadCards(ctx context.Context) ([]card.Card, error) { return p.cards.Load(ctx) }

// RolloutChat says o has a conversation the user can open.
func (p *Patrol) RolloutChat(o *rollouts.Rollout) bool {
	_, ok := p.rolloutConversation(o)

	return ok
}

// SetEvery sets the next interval of job.
func (p *Patrol) SetEvery(job string, d time.Duration) {
	if s := p.jobs[job]; s != nil {
		s.every.Store(int64(d))
	}
}

// PaceDeploys paces the deploy jobs after a run of job.
func (p *Patrol) PaceDeploys(ctx context.Context, job string) { p.paceDeploys(ctx, job) }

// SetRolloutPublisher sets how the release commands publish the rollouts.
func (p *Patrol) SetRolloutPublisher(fn func(context.Context) error) { p.publishRollouts = fn }

// republishRollouts publishes the rollouts after a command; a failure shows at the job's next run.
func (p *Patrol) republishRollouts(ctx context.Context) {
	if p.publishRollouts != nil {
		_ = p.publishRollouts(ctx)
	}
}
