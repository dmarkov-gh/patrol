package patrol

import (
	"cmp"
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"patrol/internal/area"
	"patrol/internal/bus"
	"patrol/internal/dashboard"
	"patrol/internal/jobrun"
	"patrol/internal/supervise"
)

// agentJobTick is how often an agent job looks at whether it is due.
const agentJobTick = time.Minute

// Scripts reads the runs of the agents' job scripts.
func (p *Patrol) Scripts() *jobrun.Scripts { return p.scripts() }

func (p *Patrol) scripts() *jobrun.Scripts { return p.scriptsOn(p.db) }

func (p *Patrol) scriptsOn(db *sql.DB) *jobrun.Scripts {
	now := p.scriptNow
	if now == nil {
		now = time.Now
	}

	return &jobrun.Scripts{DB: db, Cap: p.cfg.JobOutput, Spool: p.paths.RunPath("jobs"), Now: now, Sup: p.sup.Child("scripts")}
}

// adoptScripts watches the scripts the last process left running, each until its row closes.
func (p *Patrol) adoptScripts(ctx context.Context) {
	if p.db == nil {
		return
	}

	scripts := p.scripts()

	open, err := scripts.OpenDetached(ctx)
	if err != nil {
		p.board.Errorf(ctx, "job-run:adopt", "  %v", err)

		return
	}

	for i := range open {
		d := open[i]

		p.board.Sayf("  job %s of the last process runs on", d.Job)

		p.loops.Go("adopt "+d.Job, supervise.Cut, func() {
			p.guard(ctx, "adopt "+d.Job, func() {
				run, err := scripts.Watch(ctx, &d)
				if run.Fresh {
					p.board.Warnf("job %s failed (exit %d)", d.Job, run.Exit)
				}

				if err != nil {
					p.board.Failf(ctx, "job:"+d.Job, "job %s: %v", d.Job, err)
				}

				p.syncJobFaults(ctx)
			})
		})
	}
}

// startJobs seeds the agents' job subscriptions and the modules' own, then schedules every job.
func (p *Patrol) startJobs(ctx context.Context) error {
	if err := p.seedJobSubscriptions(ctx); err != nil {
		return err
	}

	if err := p.seedModuleSubscriptions(ctx); err != nil {
		return err
	}

	err := p.schedule()
	p.syncJobFaults(ctx)

	return err
}

// seedModuleSubscriptions gives each subscription the modules declare its fixed `patrol` row and drops the undeclared ones.
func (p *Patrol) seedModuleSubscriptions(ctx context.Context) error {
	declared := p.modules().Subscriptions()
	subs := make([]bus.PatrolSub, 0, len(declared))

	for i := range declared {
		subs = append(subs, bus.PatrolSub{Handler: declared[i].Name, Kind: declared[i].Kind, Match: declared[i].Match})
	}

	return p.areaRuns().Bus().SeedPatrol(ctx, subs)
}

// scheduleAgentJobs adds each agent job as its own scheduler entry, so a slow one holds no other. None runs at start.
func (p *Patrol) scheduleAgentJobs() error {
	for i := range p.cfg.Areas {
		a := &p.cfg.Areas[i]

		for _, j := range a.Jobs {
			id := j.ID()

			err := p.sched.Add(id, func() time.Duration { return agentJobTick }, func(ctx context.Context) error {
				// The scheduler would log a returned error past the board, which has already reported it.
				_ = p.runAgentJob(ctx, a.Agent, &j)

				return nil
			})
			if err != nil {
				return fmt.Errorf("schedule %s: %w", id, err)
			}
		}

		if id := a.DeepJobID(); id != "" {
			err := p.sched.Add(id, func() time.Duration { return agentJobTick }, func(ctx context.Context) error {
				_ = p.areaRunner().RunDeepJob(ctx, a, false)

				return nil
			})
			if err != nil {
				return fmt.Errorf("schedule %s: %w", id, err)
			}
		}
	}

	return nil
}

// runAgentJob runs the job's script when its interval has passed since its last finished run; it runs none while stopping.
func (p *Patrol) runAgentJob(ctx context.Context, owner string, j *area.AgentJob) error {
	if p.stopping.Load() {
		return nil
	}

	if p.switched(p.manifest.OwnerOfScript(owner, j.ID())) {
		return nil
	}

	err := p.runDueJob(ctx, owner, j)
	if err != nil {
		id := j.ID()
		p.board.Failf(ctx, "job:"+id, "job %s: %v", id, err)
	}

	return err
}

// runDueJob runs the job's script when its interval has passed since its last finished run and no run of it is open.
func (p *Patrol) runDueJob(ctx context.Context, owner string, j *area.AgentJob) error {
	id := j.ID()
	scripts := p.scripts()

	if open, err := scripts.Running(ctx, id); err != nil || open {
		return err
	}

	last, err := scripts.LastStart(ctx, id)
	if err != nil || time.Since(time.Unix(last, 0)) < j.Every {
		return err
	}

	return p.runScript(ctx, scripts, owner, j)
}

// runAgentJobNow runs the job's script at once, whatever its interval; it runs none while stopping or while a run of it is open.
func (p *Patrol) runAgentJobNow(ctx context.Context, owner string, j *area.AgentJob) error {
	if p.stopping.Load() {
		return nil
	}

	id := j.ID()
	if p.switched(p.manifest.OwnerOfScript(owner, id)) {
		return nil
	}

	scripts := p.scripts()

	open, err := scripts.Running(ctx, id)
	if err == nil && !open {
		err = p.runScript(ctx, scripts, owner, j)
	}

	if err != nil {
		p.board.Failf(ctx, "job:"+id, "job %s: %v", id, err)
	}

	return err
}

// agentJob finds the agent job with the id owner/name among the configured agents.
func (p *Patrol) agentJob(id string) (owner string, j *area.AgentJob, ok bool) {
	for i := range p.cfg.Areas {
		a := &p.cfg.Areas[i]

		for k := range a.Jobs {
			if a.Jobs[k].ID() == id {
				return a.Agent, &a.Jobs[k], true
			}
		}
	}

	return "", nil, false
}

func (p *Patrol) runScript(ctx context.Context, scripts *jobrun.Scripts, owner string, j *area.AgentJob) error {
	id := j.ID()

	run, err := scripts.Run(ctx, &jobrun.Script{Job: id, Owner: owner, Feature: p.manifest.OwnerOfScript(owner, id),
		Path: filepath.Join(p.paths.Root, j.Path()), Dir: p.paths.Root, Timeout: j.Timeout})
	if run.Fresh {
		p.board.Warnf("job %s failed (exit %d)", id, run.Exit)
	}

	p.syncJobFaults(ctx)

	return err
}

// syncJobFaults publishes the agent jobs whose latest run is a fault, the jobs of a feature turned off left out. A job
// whose next run passes or finds something leaves the list.
func (p *Patrol) syncJobFaults(ctx context.Context) {
	if p.db == nil {
		return
	}

	var ids []string

	every := map[string]time.Duration{}
	owners := map[string]string{}

	for i := range p.cfg.Areas {
		a := &p.cfg.Areas[i]

		for k := range a.Jobs {
			id := a.Jobs[k].ID()
			ids, every[id], owners[id] = append(ids, id), a.Jobs[k].Every, a.Agent
		}

		if id := a.DeepJobID(); id != "" {
			ids, every[id], owners[id] = append(ids, id), a.Deep, a.Agent
		}
	}

	runs, err := p.scripts().Latest(context.WithoutCancel(ctx), ids)
	if err != nil {
		p.board.Errorf(ctx, "job-run:faults", "  %v", err)

		return
	}

	var faults []dashboard.JobFault

	for i := range runs {
		r := &runs[i]
		owner, feature := owners[r.Job], p.manifest.OwnerOfScript(owners[r.Job], r.Job)

		if !r.Faulty() || p.switched(feature) {
			continue
		}

		faults = append(faults, dashboard.JobFault{Job: r.Job, Label: strings.TrimPrefix(r.Job, owner+"/"), Owner: owner,
			Feature: feature, Every: dashboard.Span(every[r.Job]), Why: faultWhy(r), At: cmp.Or(r.Ended, r.Started)})
	}

	p.board.SetJobFaults(faults)
}

// faultWhy is the kind of a fault, or its exit, then the last line of its stderr; `no output` when it has none.
func faultWhy(r *jobrun.Run) string {
	kind := r.Fault
	if kind == "" {
		kind = fmt.Sprintf("exit %d", r.Exit)
		if r.Exit == jobrun.ExitLost {
			kind = jobrun.FaultLost
		}
	}

	lines := strings.Split(strings.TrimSpace(r.Error), "\n")

	return kind + ": " + cmp.Or(strings.TrimSpace(lines[len(lines)-1]), "no output")
}

// seedJobSubscriptions gives each agent with jobs its fixed subscription to their failures, whatever its subscriptions switch.
func (p *Patrol) seedJobSubscriptions(ctx context.Context) error {
	runs := p.areaRuns()

	for i := range p.cfg.Areas {
		if a := &p.cfg.Areas[i]; len(a.Jobs) > 0 {
			if err := runs.Bus().EnsureJobFailed(ctx, a.Agent); err != nil {
				return err
			}
		}
	}

	return nil
}
