package patrol

import (
	"context"
	"slices"
	"time"

	"patrol/internal/area"
	"patrol/internal/dashboard"
	"patrol/internal/jobrun"
	"patrol/internal/leader"
	"patrol/internal/web"
)

// What a leader's job and deep pass say they do, on the page's countdown block.
const (
	deepRuns = 8
	deepDoes = "Reads its whole zone and files what it finds"
)

// doesOf is what a leader's job id says on the countdown block; "" for an unlisted job.
func doesOf(id string) string {
	switch id {
	case "issues/board":
		return "Checks the board of issues for drift"
	case "issues/stuck":
		return "Looks for issues that stand still"
	case "issues/groups":
		return "Groups the issues by theme"
	case "tasks/stuck":
		return "Looks for tasks and parts that stand still"
	case "reviews/stuck":
		return "Looks for reviews that wait long"
	case "issues/health", "tasks/health", "reviews/health":
		return "Checks the board for circles, repeats and idling"
	case "issues/load", "tasks/load", "reviews/load":
		return "Checks whether the Mac needs lighter settings"
	}

	return ""
}

// tickAfter is the first tick of a schedule whose next tick is next, every apart, at or after due.
func tickAfter(next time.Time, every time.Duration, due time.Time) time.Time {
	if every <= 0 || !due.After(next) {
		return next
	}

	steps := int64((due.Sub(next) + every - 1) / every)

	return next.Add(time.Duration(steps * int64(every)))
}

// leaderNext fills each leader's planned and running jobs and deep pass. Nothing is planned
// while patrol stops or the scheduler is held.
func (p *Patrol) leaderNext(ctx context.Context, d *web.Dashboard) {
	if p.sched == nil || p.db == nil {
		return
	}

	ro := p.readDB()
	runs, scripts := p.areaRunsOn(ro), p.scriptsOn(ro)
	held, _ := p.sched.HoldState()
	plan := !held && !p.stopping.Load()

	for i := range p.cfg.Areas {
		a := &p.cfg.Areas[i]
		if !leader.IsLeader(a.Agent) {
			continue
		}

		c := d.Leader(a.Agent)
		c.Next = p.jobsNext(ctx, scripts, a, plan)

		if deep, ok := p.deepNext(ctx, runs, a, plan); ok {
			c.Next = append(c.Next, deep)
		}
	}
}

// jobsNext are the agent's jobs: the planned start of an idle one, the run of the newest.
func (p *Patrol) jobsNext(ctx context.Context, scripts *jobrun.Scripts, a *area.Area, plan bool) []web.NextRun {
	ids := a.JobIDs()
	starts, _ := scripts.LastStarts(ctx, ids)
	latest, _ := scripts.Latest(ctx, ids)

	out := make([]web.NextRun, 0, len(a.Jobs))

	for k := range a.Jobs {
		j := &a.Jobs[k]
		id := j.ID()
		n := web.NextRun{Kind: "job", Name: j.Name, Does: textOr(doesOf(id), j.Name), Every: dashboard.Span(j.Every)}

		open, _ := scripts.Running(ctx, id)
		if open {
			n.Start = starts[id]
		} else if k := slices.IndexFunc(latest, func(r jobrun.Run) bool { return r.Job == id }); k >= 0 {
			n.Start, n.Ended = latest[k].Started, latest[k].Ended
		}

		if !open && plan && !p.switched(p.manifest.OwnerOfScript(a.Agent, id)) {
			if last, err := scripts.LastStart(ctx, id); err == nil {
				n.At = p.planned(id, agentJobTick, time.Unix(last, 0).Add(j.Every))
			}
		}

		out = append(out, n)
	}

	return out
}

// deepNext is the agent's deep pass: its planned start, none when something known would keep it from starting, and its
// newest run.
func (p *Patrol) deepNext(ctx context.Context, runs *area.Runs, a *area.Area, plan bool) (web.NextRun, bool) {
	if a.Deep == 0 {
		return web.NextRun{}, false
	}

	n := web.NextRun{Kind: "deep", Name: "deep pass", Does: deepDoes}

	list, err := runs.Of(ctx, a.Agent, deepRuns)
	if err != nil {
		return n, false
	}

	var open bool

	for k := range list {
		if list[k].Kind != area.KindDeep {
			continue
		}

		n.Start, n.Ended, open = list[k].Started, list[k].Ended, list[k].Ended == 0

		break
	}

	if open || !plan || p.areaRunner().DeepHeld(ctx, a.Agent) != "" || !p.deepPlanned(ctx, runs, a) {
		return n, true
	}

	if due, err := p.areaRunner().DeepJobDue(ctx, runs, a); err == nil {
		n.At = p.planned(a.DeepJobID(), agentJobTick, due)
	}

	return n, true
}

// deepPlanned says the pass the agent's deep job queues by its interval would start: its agent is idle and unheld,
// nothing waits for it and the parallel limit has room; a queued pass starts without a countdown.
func (p *Patrol) deepPlanned(ctx context.Context, runs *area.Runs, a *area.Area) bool {
	if p.usageHeld(p.agentProfile(a.Agent)) != "" {
		return false
	}

	if asked, err := runs.DeepAsked(ctx, a.Agent); err != nil || asked {
		return false
	}

	queued, err := runs.Messages(ctx, a.Agent, queuedCountMax, true)
	if err != nil || slices.ContainsFunc(queued, func(m area.Message) bool { return !m.ReadsOnly() }) {
		return false
	}

	open, err := runs.Open(ctx)
	if err != nil {
		return false
	}

	deep := 0

	for k := range open {
		if open[k].Area == a.Agent {
			return false
		}

		if open[k].Kind == area.KindDeep {
			deep++
		}
	}

	return deep < p.cfg.AreaParallel
}

// planned is the Unix time of the job's first tick at or after due, 0 when the job is not scheduled.
func (p *Patrol) planned(id string, every time.Duration, due time.Time) int64 {
	next, ok := p.sched.Next(id)
	if !ok {
		return 0
	}

	return tickAfter(next, every, due).Unix()
}

func textOr(s, or string) string {
	if s != "" {
		return s
	}

	return or
}
