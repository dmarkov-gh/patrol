package patrol

import (
	"testing"
	"time"

	"patrol/internal/area"
	"patrol/internal/leader"
	"patrol/internal/scheduler"
	"patrol/internal/web"
)

func TestTickAfter(t *testing.T) {
	t.Parallel()

	next := time.Unix(1000, 0)

	for _, tc := range []struct {
		due  int64
		want int64
	}{
		{900, 1000},
		{1000, 1000},
		{1001, 1060},
		{1060, 1060},
		{1200, 1240},
	} {
		if got := tickAfter(next, time.Minute, time.Unix(tc.due, 0)).Unix(); got != tc.want {
			t.Errorf("tickAfter due %d = %d, want %d", tc.due, got, tc.want)
		}
	}

	if got := tickAfter(next, 0, time.Unix(5000, 0)); !got.Equal(next) {
		t.Errorf("no interval: %v, want the next tick", got)
	}
}

func TestJobsNextPlansAndRuns(t *testing.T) {
	t.Parallel()

	p, ctx := areaPatrol(t), t.Context()
	p.sched = scheduler.New(t.Context())
	a := &area.Area{Agent: leader.Steward, Jobs: []area.AgentJob{{Feature: "issues", Name: "board", Every: time.Minute}, {Feature: "issues", Name: "health", Every: time.Minute}}}

	for _, j := range a.JobIDs() {
		noErr(t, p.sched.Add(j, func() time.Duration { return time.Minute }, nil))
	}

	by := func(list []web.NextRun, name string) web.NextRun {
		for _, n := range list {
			if n.Name == name {
				return n
			}
		}

		t.Fatalf("no entry %q in %+v", name, list)

		return web.NextRun{}
	}

	now := time.Now().Unix()
	idle := p.jobsNext(ctx, p.scripts(), a, true)

	if n := by(idle, "board"); n.At < now+50 || n.At > now+70 || n.Does == "" || n.Every != "1m" || n.Start != 0 {
		t.Errorf("idle board %+v, want planned about a minute out", n)
	}

	if n := by(p.jobsNext(ctx, p.scripts(), a, false), "board"); n.At != 0 {
		t.Errorf("held board %+v, want no plan", n)
	}

	_, err := p.db.ExecContext(ctx, `INSERT INTO job_run (job, owner, feature, started, status) VALUES ('issues/health', 'steward', '', ?, 'running')`, now-5)
	noErr(t, err)

	run := by(p.jobsNext(ctx, p.scripts(), a, true), "health")
	if run.At != 0 || run.Start != now-5 || run.Ended != 0 {
		t.Errorf("running health %+v, want no plan and an open run", run)
	}
}
