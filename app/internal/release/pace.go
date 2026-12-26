package release

import (
	"cmp"
	"slices"
	"sync"
	"time"

	"patrol/internal/forge"
	"patrol/internal/mrwatch"
	"patrol/internal/rollouts"
)

// deployPace is what the deploy jobs' intervals remember between runs.
type deployPace struct {
	mu sync.Mutex
	// rolling holds since when each service, env and version has been rolling.
	rolling map[[3]string]time.Time
	busy    bool
}

// DeployBusy tells that a deploy is under way: a release's pipeline or deploy job runs, a recent rollout waits for its
// deploy or for running to show its ref, or a service is rolling. Waits on the cluster end after RolloutStuck.
func (p *Releaser) DeployBusy(rels []Release, list []*rollouts.Rollout, running map[string]map[string][]Runs, now time.Time) bool {
	// Rolling runs are recorded on every call, so their age does not depend on the other conditions.
	rolling := p.rollingNow(running, now)

	for i := range rels {
		if releaseBusy(&rels[i]) {
			return true
		}
	}

	return rolling || slices.ContainsFunc(list, func(o *rollouts.Rollout) bool { return p.awaited(o, running, now) })
}

// releaseBusy reads the jobs, as Stage and Prod show a manual job over a running one.
func releaseBusy(r *Release) bool {
	underWay := func(j forge.Job) bool { return j.Status == forge.StatusPending || j.Status == forge.StatusRunning }

	return slices.Contains(pipelineBusy(), r.Pipeline) ||
		slices.ContainsFunc(r.stageJobs, underWay) || slices.ContainsFunc(r.prodJobs, underWay)
}

// awaited is a recent rollout in a watched env that is deploying, or whose ref no settled run shows yet.
func (p *Releaser) awaited(o *rollouts.Rollout, running map[string]map[string][]Runs, now time.Time) bool {
	if o.Failed() || len(p.kube.Watched(o.Env)) == 0 || now.Sub(time.Unix(o.DeployAt, 0)) > p.cfg.RolloutStuck {
		return false
	}

	return o.Status == rollouts.Deploying || !slices.ContainsFunc(running[o.Service][o.Env], func(r Runs) bool {
		return !r.Rolling && p.cfg.servesDeploy(image{cmp.Or(r.Tag, r.Version), r.Commit}, o)
	})
}

// rollingNow tells that some run has been rolling for no longer than RolloutStuck.
func (p *Releaser) rollingNow(running map[string]map[string][]Runs, now time.Time) bool {
	p.pace.mu.Lock()
	defer p.pace.mu.Unlock()

	seen := map[[3]string]time.Time{}
	busy := false

	for service, envs := range running {
		for env, runs := range envs {
			for _, r := range runs {
				if !r.Rolling {
					continue
				}

				key := [3]string{service, env, r.Version}

				since, ok := p.pace.rolling[key]
				if !ok {
					since = now
				}

				seen[key] = since
				busy = busy || now.Sub(since) <= p.cfg.RolloutStuck
			}
		}
	}

	p.pace.rolling = seen

	return busy
}

// DeployIdle tells that there is nothing to deploy: no release, active rollout, rollout wait or MR out of draft.
func DeployIdle(rels []Release, list []*rollouts.Rollout, waits []RolloutWait, mrs []mrwatch.MROut) bool {
	return len(rels) == 0 && len(waits) == 0 && !slices.ContainsFunc(list, isActive) &&
		!slices.ContainsFunc(mrs, func(m mrwatch.MROut) bool { return !m.Draft })
}

// BusyBegan records whether a deploy is under way and tells that it just began.
func (p *Releaser) BusyBegan(busy bool) bool {
	p.pace.mu.Lock()
	defer p.pace.mu.Unlock()

	began := busy && !p.pace.busy
	p.pace.busy = busy

	return began
}
