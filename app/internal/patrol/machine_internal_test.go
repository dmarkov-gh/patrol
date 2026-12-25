package patrol

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"patrol/internal/jobrun"
	"patrol/internal/machine"
	"patrol/internal/preview"
	"patrol/internal/proc"
	"patrol/internal/session"
	"patrol/internal/tracker"
)

func TestMachineHot(t *testing.T) {
	t.Parallel()

	near := &machine.Host{CPUTemp: 60, CPUMax: 85}

	for name, tc := range map[string]struct {
		// hosts are the samples' hosts, newest first and a second apart.
		hosts []*machine.Host
		age   time.Duration
		want  bool
	}{
		"10 under the stop":        {[]*machine.Host{near}, 0, true},
		"below":                    {[]*machine.Host{{CPUTemp: 60, CPUMax: 84}}, 0, false},
		"cooled":                   {[]*machine.Host{{CPUTemp: 60, CPUMax: 70}, near}, 0, false},
		"old":                      {[]*machine.Host{near}, machine.StaleAfter, false},
		"no sample":                {nil, 0, false},
		"the newest has no host":   {[]*machine.Host{nil, near}, 0, true},
		"no maximum, the average":  {[]*machine.Host{{CPUTemp: 90}}, 0, true},
		"no sample here has hosts": {[]*machine.Host{nil, nil}, 0, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			p := areaPatrol(t)
			p.cfg.MachineTempStop = 95
			repo := machine.NewRepository(p.db)

			for i, h := range tc.hosts {
				noErrT(t, repo.Insert(t.Context(),
					&machine.Sample{At: time.Now().Add(-tc.age - time.Duration(i)*time.Second), Host: h}))
			}

			if got := p.machineHot(t.Context()); got != tc.want {
				t.Errorf("hot = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestMachineOwners(t *testing.T) {
	t.Parallel()

	p, ctx := areaPatrol(t), t.Context()

	id, err := p.tracker.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "load"})
	noErrT(t, err)

	coder := tracker.StepSession(id, "coder", 1)
	_, err = p.db.ExecContext(ctx, `INSERT INTO item_step (item, attempt, step, round, role, session, started)
		VALUES (?, 1, ?, 1, 'coder', ?, 1)`, id, tracker.StepCode, coder)
	noErrT(t, err)

	reviewer := tracker.StepSession(id, "reviewer", 101)

	for _, s := range []session.Session{
		{Name: coder, Kind: session.KindStep, PID: 7000001, PIDStart: 11},
		{Name: reviewer, Kind: session.KindStep, PID: 7000002},
		{Name: "DEMO-1", Kind: session.KindPlanner, Task: "DEMO-1", PID: 7000003},
		{Name: "rollout:svc:stage:v1", Kind: session.KindRollout, Task: "DEMO-1", PID: 7000004},
		{Name: "chat-9", Kind: session.KindChat, PID: 7000005, PIDStart: 12},
	} {
		s.State, s.Cwd = session.StateRunning, p.paths.Root
		noErrT(t, p.sessions.Put(ctx, &s))
	}

	runs := jobrun.NewRepository(p.db)
	run, err := runs.Open(ctx, "store/disk", "keeper", "store", time.Now())
	noErrT(t, err)
	noErrT(t, runs.Detach(ctx, run, 7000006, t.TempDir(), time.Now().Add(time.Hour)))

	h := proc.NewHost()
	ctx = proc.With(ctx, h)
	t.Cleanup(h.Mark(7000007, proc.Label{Name: "checks", Item: id, Step: tracker.StepChecks}))

	release, err := preview.HoldPreview(ctx, p.paths.Work, "i7", io.Discard)
	noErrT(t, err)
	t.Cleanup(release)

	noErrT(t, os.WriteFile(filepath.Join(p.paths.Run, "steward", "preview.lock"), []byte("i7 7000008 10:00\n"), 0o600))

	own, err := preview.HoldBeside(ctx, p.paths.Work, "main", io.Discard)
	noErrT(t, err)
	t.Cleanup(own)

	got, err := p.machineOwners(ctx, func(pid int) (int64, error) {
		if pid == 7000001 {
			return 11, nil
		}

		return 0, errors.New("another process")
	})
	noErrT(t, err)

	for pid, want := range map[int]machine.Owner{
		7000001:     {Name: coder, Item: id, Step: tracker.StepCode, Session: coder},
		7000002:     {Name: reviewer, Item: id, Session: reviewer},
		7000003:     {Name: "DEMO-1", Session: "DEMO-1"},
		7000004:     {Name: "rollout:svc:stage:v1", Session: "rollout:svc:stage:v1"},
		7000005:     {},
		7000006:     {Name: "store/disk"},
		7000007:     {Name: "checks", Item: id, Step: tracker.StepChecks},
		7000008:     {Name: "preview i7"},
		os.Getpid(): {Name: machine.SelfOwner},
	} {
		if got[pid] != want {
			t.Errorf("owner of %d = %+v, want %+v", pid, got[pid], want)
		}
	}
}
