package docker

import (
	"context"
	"errors"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"patrol/internal/dispatch"
	"patrol/internal/features"
	"patrol/internal/standby"
	"patrol/internal/tracker"
)

func part(task string) tracker.Item { return tracker.Item{Task: task} }

// needOf is who needs the feature itself, its row as given.
func needOf(r *rig, feature string, wanted, now time.Time) []string {
	return r.d.ownNeed(context.Background(), &standby.Node{Name: feature, Power: *r.h.features[feature].Power,
		Row: standby.Row{WantedAt: wanted}}, now)
}

func TestOwnNeed(t *testing.T) {
	t.Parallel()

	now := time.Now()
	r := standbyRig(t, true, nil)
	r.h.leases = []string{"devkube core"}

	if n := needOf(r, featKind, time.Time{}, now); !slices.Equal(n, []string{"devkube core"}) {
		t.Fatalf("a live lease: kind needs %q", n)
	}

	if n := needOf(r, featDocker, time.Time{}, now); len(n) != 0 {
		t.Fatalf("docker needs %q of its own for a lease", n)
	}

	r.h.leases = nil

	if n := needOf(r, featKind, time.Time{}, now); len(n) != 0 {
		t.Errorf("no lease: kind needs %q", n)
	}

	r.h.steps, r.h.waiting[featDocker] = []tracker.Item{part("T-api")}, []tracker.Item{part("T-db"), part("T-api")}

	got := needOf(r, featDocker, time.Time{}, now)
	if len(got) != 2 || !slices.Contains(got, "T-api") || !slices.Contains(got, "T-db") {
		t.Errorf("docker needs %q, want the tasks of its steps and waiting parts, each once", got)
	}

	if n := needOf(r, featKind, time.Time{}, now); len(n) != 0 {
		t.Errorf("kind needs %q for docker's steps", n)
	}
}

func TestOwnNeedWants(t *testing.T) {
	t.Parallel()

	r := standbyRig(t, true, nil)
	now := time.Now()

	if n := needOf(r, featDocker, now.Add(-time.Minute), now); !slices.Contains(n, "a command") {
		t.Errorf("a recent want: docker needs %q", n)
	}

	if n := needOf(r, featKind, now.Add(-time.Hour), now); slices.Contains(n, "a command") {
		t.Errorf("an old want: kind needs %q", n)
	}
}

func TestPowerNeedsKindForWaitingParts(t *testing.T) {
	t.Parallel()

	r := standbyRig(t, true, nil)
	r.f.set(func(f *fakeDocker) { f.kind = "dev-worker\tworker\texited\ndev-control-plane\tcontrol-plane\texited\n" })
	r.h.waiting[featKind] = []tracker.Item{part("T-api")}

	if n := needOf(r, featKind, time.Time{}, time.Now()); !slices.Equal(n, []string{"T-api"}) {
		t.Fatalf("kind needs %q, want the waiting part's task", n)
	}
}

// movesRan are the calls of f among want, in order.
func movesRan(f *fakeDocker, want []string) []string {
	f.mu.Lock()
	defer f.mu.Unlock()

	return slices.DeleteFunc(slices.Clone(f.calls), func(c string) bool { return !slices.Contains(want, c) })
}

func TestRefreshPowerNeitherManaged(t *testing.T) {
	t.Parallel()

	r := standbyRig(t, false, func(c *standby.Config) { c.Start, c.Stop = nil, nil })
	r.refreshPower(t)

	// The orphan sweep reads the list, managed or not.
	if !slices.Equal(r.f.calls, []string{"docker ps -a --no-trunc --format json"}) {
		t.Errorf("a probe ran with nothing managed: %q", r.f.calls)
	}

	if v := r.d.powerViewLast(); v == nil || len(v.Units) != 2 || unitNamed(v, featDocker).Managed || unitNamed(v, featKind).Managed {
		t.Errorf("power view %+v, want unmanaged docker and kind rows alone", v)
	}
}

// unitNamed is the view's row of the feature.
func unitNamed(v *PowerView, name string) PowerUnit {
	for i := range v.Units {
		if v.Units[i].Name == name {
			return v.Units[i]
		}
	}

	return PowerUnit{}
}

func TestRefreshPowerStartsForAPart(t *testing.T) {
	t.Parallel()

	r := standbyRig(t, false, nil)
	r.h.steps = []tracker.Item{part("T-api")}

	r.refresh(t)

	if r.f.ran("vm start") != 0 {
		t.Fatalf("docker started with its switch off: %q", r.f.calls)
	}

	r.switchOn(t, featDocker)
	r.refresh(t)

	if r.f.ran("vm start") != 1 || !r.f.up {
		t.Errorf("calls %q, want one docker start for the part's code step", r.f.calls)
	}

	if d := unitNamed(r.d.powerViewLast(), featDocker); !d.On || d.Moving != "" || len(d.Needs) == 0 {
		t.Errorf("docker row %+v, want its switch on, no move left and needed", d)
	}

	if k := unitNamed(r.d.powerViewLast(), featKind); k.On {
		t.Errorf("kind row %+v, want its own switch off", k)
	}
}

func TestRefreshPowerStopsDockerAfterAnOrphan(t *testing.T) {
	t.Parallel()

	r := standbyRig(t, false, func(c *standby.Config) { c.Idle = time.Nanosecond })
	r.f.set(func(f *fakeDocker) {
		f.up, f.containers, f.ps = true, "left\n", psRow("left", "dev.patrol.make=1,patrol.make.run=dead")
	})
	r.switchOn(t, featDocker)

	r.refresh(t)
	r.refresh(t)

	if r.f.ran("vm stop") != 0 {
		t.Fatalf("docker stopped under a running container: %q", r.f.calls)
	}

	r.d.orphans["left"] = time.Now().Add(-orphanGrace)

	r.refresh(t)
	r.refresh(t)

	if r.f.ran("docker kill left") != 1 || r.f.ran("vm stop") != 1 {
		t.Errorf("calls %q, want the orphan killed and docker stopped", r.f.calls)
	}
}

func TestRefreshPowerStartsKindForALease(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	r := standbyRig(t, true, nil)
	r.f.set(func(f *fakeDocker) { f.kind = "dev-worker\tworker\texited\ndev-control-plane\tcontrol-plane\texited\n" })
	r.h.leases = []string{"devkube core"}

	r.switchOn(t, featDocker, featKind)
	r.refresh(t)

	want := []string{"vm start", "docker start dev-control-plane", "docker start dev-worker"}
	if got := movesRan(r.f, want); !slices.Equal(got, want) {
		t.Fatalf("moves %q, want docker, then the control-plane, then the worker (calls %q)", got, r.f.calls)
	}

	// The lease ends: after the kind idle time the cluster stops, docker only after its own.
	r.h.leases = nil

	noErr(t, r.d.powerStore().Need(ctx, featKind, time.Now().Add(-2*time.Minute)))
	r.refresh(t)

	if r.f.ran("docker stop dev-worker") != 1 || r.f.ran("docker stop dev-control-plane") != 1 || r.f.ran("vm stop") != 0 {
		t.Errorf("calls %q, want the cluster stopped and docker left up", r.f.calls)
	}

	if r.row(t, featKind).SleptAt.IsZero() || !r.row(t, featDocker).SleptAt.IsZero() {
		t.Error("want kind asleep and docker awake")
	}
}

func TestRefreshPowerKeepHoldsDocker(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	r := standbyRig(t, false, nil)
	r.f.set(func(f *fakeDocker) { f.up, f.containers = true, "abc\n" })

	r.switchOn(t, featDocker)
	noErr(t, r.d.powerStore().Need(ctx, featDocker, time.Now().Add(-time.Hour)))
	r.refresh(t)

	if r.f.ran("vm stop") != 0 {
		t.Fatalf("docker stopped with a container running: %q", r.f.calls)
	}

	if d := unitNamed(r.d.powerViewLast(), featDocker); d.Containers != 1 || d.StopAt != 0 {
		t.Errorf("docker row %+v, want one container and no stop time", d)
	}

	r.f.set(func(f *fakeDocker) { f.containers, f.psErr = "", true })
	r.refresh(t)

	if r.f.ran("vm stop") != 0 {
		t.Fatalf("docker stopped with an unreadable container list: %q", r.f.calls)
	}

	r.f.set(func(f *fakeDocker) { f.psErr = false })
	r.refresh(t)

	if r.f.ran("vm stop") != 1 || r.f.up {
		t.Errorf("calls %q, want docker stopped once it idled with no container", r.f.calls)
	}
}

func TestRefreshPowerDockerWaitsForKind(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	r := standbyRig(t, true, nil)
	r.f.set(func(f *fakeDocker) {
		f.up, f.kind = true, "dev-worker\tworker\trunning\ndev-control-plane\tcontrol-plane\trunning\n"
	})

	r.switchOn(t, featDocker)
	noErr(t, r.d.powerStore().Need(ctx, featDocker, time.Now().Add(-time.Hour)))
	r.refresh(t)

	if r.f.ran("vm stop") != 0 {
		t.Fatalf("docker stopped under an up kind cluster: %q", r.f.calls)
	}

	r.tapAndRefresh(t, "stop kind")

	if r.f.ran("docker stop dev-control-plane") != 1 {
		t.Fatalf("calls %q, want the tapped kind stop", r.f.calls)
	}

	noErr(t, r.d.powerStore().Need(ctx, featDocker, time.Now().Add(-time.Hour)))
	r.refresh(t)

	if r.f.ran("vm stop") != 1 {
		t.Errorf("calls %q, want docker stopped once kind slept", r.f.calls)
	}
}

// wantStartJobs wants the jobs a docker start ran, the items and docker's own, and a forced checks pass.
func wantStartJobs(t *testing.T, r *rig) {
	t.Helper()

	started := []string{dispatch.JobItemSteps, JobDockerUsage, JobDockerDisk}
	if got := r.h.jobsRan(); !slices.Equal(got, started) || r.h.forced.Load() == 0 {
		t.Errorf("jobs run %q, forced %d, want a checks pass and, once docker started, the items and its own jobs", got, r.h.forced.Load())
	}
}

func TestRefreshPowerRequestedMoves(t *testing.T) {
	t.Parallel()

	r := standbyRig(t, false, nil)

	r.tapAndRefresh(t, "start docker")

	if r.f.ran("vm start") != 1 || !r.f.up {
		t.Fatalf("calls %q, want the tapped start", r.f.calls)
	}

	if row := r.row(t, featDocker); row.Requested != "" || row.NeededAt.IsZero() {
		t.Fatalf("row %+v, want the request served and the idle clock set", row)
	}

	wantStartJobs(t, r)

	r.refresh(t)

	if r.f.ran("vm start") != 1 {
		t.Errorf("a served request ran again: %q", r.f.calls)
	}

	ran, forced := len(r.h.jobsRan()), r.h.forced.Load()

	r.tapAndRefresh(t, "stop docker")

	if r.f.ran("vm stop") != 1 || r.f.up {
		t.Errorf("calls %q, want the tapped stop", r.f.calls)
	}

	if got := r.h.jobsRan(); len(got) != ran || r.h.forced.Load() != forced+1 {
		t.Errorf("jobs run %q, forced %d after a stop, want no job and one more checks pass", got[ran:], r.h.forced.Load()-forced)
	}
}

func TestRefreshPowerTapBringsNeeds(t *testing.T) {
	t.Parallel()

	r := standbyRig(t, true, nil)
	r.f.set(func(f *fakeDocker) { f.kind = "dev-worker\tworker\texited\ndev-control-plane\tcontrol-plane\texited\n" })

	r.tapAndRefresh(t, "start kind")

	want := []string{"vm start", "docker start dev-control-plane", "docker start dev-worker"}
	if got := movesRan(r.f, want); !slices.Equal(got, want) {
		t.Fatalf("moves %q, want docker brought up for the tapped kind start", got)
	}

	r.tapAndRefresh(t, "stop docker")

	if got := movesRan(r.f, []string{"docker stop dev-worker", "vm stop"}); !slices.Equal(got, []string{"docker stop dev-worker", "vm stop"}) {
		t.Errorf("moves %q, want kind taken down before the tapped docker stop", got)
	}
}

func TestRefreshPowerFailedMove(t *testing.T) {
	t.Parallel()

	r := standbyRig(t, false, nil)
	r.f.set(func(f *fakeDocker) { f.startErr = true })
	r.set(t, "start docker")

	r.refresh(t)
	wantStartFailure(t, r)

	r.refresh(t)
	wantStartFailure(t, r)

	// With the switch on and a part needing docker, a failed start is not tried again within retry.
	r.h.steps = []tracker.Item{part("T-api")}
	r.switchOn(t, featDocker)

	before := r.f.ran("vm start")

	for range 2 {
		r.refresh(t)
	}

	if got := r.f.ran("vm start"); got != before {
		t.Errorf("%d starts, want %d: an automatic start retried within retry", got, before)
	}

	if at := r.row(t, featDocker).SleptAt; !at.IsZero() {
		t.Errorf("a needed docker that failed to start slept at %v", at)
	}
}

func TestRefreshPowerIdleDownIsAsleep(t *testing.T) {
	t.Parallel()

	r := standbyRig(t, false, nil)
	r.switchOn(t, featDocker)

	r.refreshPower(t)

	if at := r.row(t, featDocker).SleptAt; !at.IsZero() {
		t.Fatalf("slept at %v before the check answered", at)
	}

	r.set(t, "off docker")
	r.refresh(t)

	if at := r.row(t, featDocker).SleptAt; !at.IsZero() {
		t.Fatalf("slept at %v with the switch off", at)
	}

	r.switchOn(t, featDocker)
	r.refresh(t)

	if _, ok := r.d.Asleep(t.Context())[featDocker]; !ok || r.h.applied != 1 || r.f.ran("vm start") != 0 {
		t.Fatalf("asleep %v, applied %d, calls %q, want down docker asleep, its checks reapplied and no start",
			r.d.Asleep(t.Context()), r.h.applied, r.f.calls)
	}

	r.h.steps = []tracker.Item{part("T-api")}
	r.refresh(t)

	if r.f.ran("vm start") != 1 || !r.row(t, featDocker).SleptAt.IsZero() {
		t.Errorf("calls %q, slept %v, want a need to start docker and end its sleep", r.f.calls, r.row(t, featDocker).SleptAt)
	}
}

// wantStartFailure wants docker's failed start on its row, in the store with no request left, and in Problems.
func wantStartFailure(t *testing.T, r *rig) {
	t.Helper()

	if row := r.row(t, featDocker); row.Error == "" || row.Requested != "" {
		t.Fatalf("row %+v, want the error kept and the request cleared", row)
	}

	if r.h.problem(powerKey(featDocker)) == "" {
		t.Errorf("problems %v, want the failed start reported", r.h.problems)
	}

	if d := unitNamed(r.d.powerViewLast(), featDocker); d.Error == "" || d.Verb != "start" {
		t.Errorf("docker row %+v shows no failed start", d)
	}
}

func TestRefreshPowerStartDoneOnReadyChecks(t *testing.T) {
	t.Parallel()

	r := standbyRig(t, false, func(c *standby.Config) { c.StartWait = 100 * time.Millisecond })
	r.f.set(func(f *fakeDocker) { f.startLag = true })

	r.tapAndRefresh(t, "start docker")

	if row := r.row(t, featDocker); !strings.Contains(row.Error, standby.ErrTimeout.Error()) {
		t.Fatalf("row %+v, want the start failed at start_wait while the docker check fails", row)
	}

	r.f.set(func(f *fakeDocker) { f.startLag = false })

	r.h.features[featDocker].Power.StartWait = standby.DefaultConfig().StartWait
	r.tapAndRefresh(t, "start docker")

	if row := r.row(t, featDocker); row.Error != "" || !standby.ReadsUp(r.h.reg, []string{"docker"}) {
		t.Errorf("row %+v, want the start done once the docker check passed", row)
	}
}

func TestRefreshPowerWakesAsleep(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	r := standbyRig(t, false, nil)

	if _, err := r.h.reg.Run(ctx, time.Now(), true); err != nil {
		t.Fatal(err)
	}

	noErr(t, r.d.powerStore().Slept(ctx, featDocker, time.Unix(5000, 0)))
	r.refreshPower(t)

	if r.row(t, featDocker).SleptAt.IsZero() || r.h.forced.Load() > 0 {
		t.Fatal("an asleep feature still down lost its sleep")
	}

	r.f.set(func(f *fakeDocker) { f.up = true })
	r.refreshPower(t)

	if !r.row(t, featDocker).SleptAt.IsZero() || r.h.forced.Load() == 0 {
		t.Error("an asleep feature brought up outside patrol kept its sleep, though its ready check passes when run")
	}
}

func TestApplyPowerSlept(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	r := standbyRig(t, true, nil)
	store, now := r.d.powerStore(), time.Unix(5000, 0)
	stop := standby.Move{Feature: featDocker, Verb: standby.VerbStop}
	start := standby.Move{Feature: featDocker, Verb: standby.VerbStart}
	pass := r.d.readPower(ctx, r.d.powerFeatures(), map[string]standby.Row{}, now)

	sleptAt := func() time.Time { return r.row(t, featDocker).SleptAt }

	r.f.set(func(f *fakeDocker) { f.up = true })

	r.d.applyPower(ctx, store, pass, []standby.Move{stop}, now)

	if got := sleptAt(); !got.Equal(now) {
		t.Fatalf("after a stop: slept %v, want %v", got, now)
	}

	if got := r.d.Asleep(ctx); !maps.Equal(got, map[string]time.Time{featDocker: now}) {
		t.Errorf("asleep features %v, want docker since the stop", got)
	}

	r.d.applyPower(ctx, store, pass, []standby.Move{start}, now.Add(time.Minute))

	if got := sleptAt(); !got.IsZero() {
		t.Errorf("after a start: slept %v, want cleared", got)
	}

	pass.node(featDocker).Power.Stop = []string{"vm", "noop"}
	pass.node(featDocker).Power.StartWait = 50 * time.Millisecond

	r.d.applyPower(ctx, store, pass, []standby.Move{stop}, now)

	if got := sleptAt(); !got.IsZero() {
		t.Errorf("after a stop that never settled: slept %v, want it left alone", got)
	}
}

// TestApplyPowerStopReadsAsleepMidStop: while the stop runs, the module holds docker asleep, and the host reapplies its checks.
func TestApplyPowerStopReadsAsleepMidStop(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	r := standbyRig(t, false, nil)
	store, now := r.d.powerStore(), time.Unix(5000, 0)
	stop := standby.Move{Feature: featDocker, Verb: standby.VerbStop}
	pass := r.d.readPower(ctx, r.d.powerFeatures(), map[string]standby.Row{}, now)

	r.f.set(func(f *fakeDocker) { f.up = true })

	seen, exec := false, r.d.c.Exec

	r.d.c.Exec = func(ctx context.Context, argv []string) ([]byte, error) {
		out, err := exec(ctx, argv)
		if strings.Join(argv, " ") != "vm stop" {
			return out, err
		}

		seen = true

		if got := r.d.Asleep(ctx); !maps.Equal(got, map[string]time.Time{featDocker: now}) {
			t.Errorf("mid-stop: asleep %v, want docker since the stop's start", got)
		}

		if r.h.applied == 0 {
			t.Error("mid-stop: the host's checks were not reapplied before the stop ran")
		}

		return out, err
	}

	r.d.applyPower(ctx, store, pass, []standby.Move{stop}, now)

	if !seen {
		t.Fatal("vm stop never ran")
	}

	if got := r.row(t, featDocker).SleptAt; !got.Equal(now) {
		t.Errorf("slept %v, want %v", got, now)
	}

	if len(r.d.going) != 0 {
		t.Errorf("%d marks left after the stop", len(r.d.going))
	}
}

func TestApplyPowerFailedStopClearsMark(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	r := standbyRig(t, false, func(c *standby.Config) { c.StartWait = 50 * time.Millisecond })
	store, now := r.d.powerStore(), time.Unix(5000, 0)
	stop := standby.Move{Feature: featDocker, Verb: standby.VerbStop}
	pass := r.d.readPower(ctx, r.d.powerFeatures(), map[string]standby.Row{}, now)

	r.f.set(func(f *fakeDocker) { f.up = true })

	if _, err := r.h.reg.Run(ctx, now, true); err != nil {
		t.Fatal(err)
	}

	if !standby.ReadsUp(r.h.reg, []string{"docker"}) {
		t.Fatal("docker check does not read Up before the stop")
	}

	pass.node(featDocker).Power.Stop = []string{"vm", "noop"}

	r.d.applyPower(ctx, store, pass, []standby.Move{stop}, now)

	if len(r.d.going) != 0 || len(r.d.Asleep(ctx)) != 0 {
		t.Errorf("after a failed stop: marks %v, asleep %v, want none", r.d.going, r.d.Asleep(ctx))
	}

	if r.h.applied != 2 {
		t.Errorf("the host applied its checks %d times, want before the stop and after its failure", r.h.applied)
	}

	row := r.row(t, featDocker)
	if row.Error == "" || !row.SleptAt.IsZero() {
		t.Errorf("after a failed stop: error %q, slept %v, want the error and no sleep", row.Error, row.SleptAt)
	}
}

func TestReadPowerAsleepRunsChecks(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	r := standbyRig(t, false, nil)
	asleep := map[string]standby.Row{featDocker: {SleptAt: time.Unix(5000, 0)}}

	if _, err := r.h.reg.Run(ctx, time.Now(), true); err != nil {
		t.Fatal(err)
	}

	r.f.set(func(f *fakeDocker) { f.up = true })

	if pass := r.d.readPower(ctx, r.d.powerFeatures(), map[string]standby.Row{}, time.Now()); pass.node(featDocker).Up {
		t.Error("awake: read up before its check ran again")
	}

	if pass := r.d.readPower(ctx, r.d.powerFeatures(), asleep, time.Now()); !pass.node(featDocker).Up {
		t.Error("asleep and brought up outside patrol: want up, its resting check run now")
	}
}

func TestDockerDownReadsKindDown(t *testing.T) {
	t.Parallel()

	r := standbyRig(t, true, nil)
	r.f.set(func(f *fakeDocker) { f.kind = "dev-worker\tworker\texited\ndev-control-plane\tcontrol-plane\texited\n" })

	if _, err := r.h.reg.Run(t.Context(), time.Now(), true); err != nil {
		t.Fatal(err)
	}

	pass := r.d.readPower(t.Context(), r.d.powerFeatures(), map[string]standby.Row{}, time.Now())
	if pass.node(featDocker).Up || pass.node(featKind).Up {
		t.Errorf("docker down read %+v, want both down", pass.nodes)
	}
}

func TestPowerCommand(t *testing.T) {
	t.Parallel()

	r, ctx := standbyRig(t, false, nil), t.Context()
	run := r.d.Module().Commands[0].Run

	for _, c := range []struct {
		arg  string
		want bool
	}{{"on docker", true}, {"off docker", false}, {"on docker", true}, {"off docker", false}} {
		if _, err := run(ctx, c.arg); err != nil {
			t.Fatal(err)
		}

		if got := r.d.powerStore().On(ctx, featDocker); got != c.want {
			t.Fatalf("%s: on %t", c.arg, got)
		}
	}

	for _, arg := range []string{"start docker", "stop docker"} {
		if _, err := run(ctx, arg); err != nil {
			t.Fatalf("%q with the switch off: %v", arg, err)
		}
	}

	if row := r.row(t, featDocker); row.Requested != standby.VerbStop || row.NeededAt.IsZero() {
		t.Errorf("row %+v, want the last tap and the start's need", row)
	}

	if got := r.h.jobsRan(); len(got) != 6 || got[0] != dispatch.JobPower {
		t.Errorf("jobs run %q, want the power job after each command", got)
	}
}

func TestPowerCommandRefusals(t *testing.T) {
	t.Parallel()

	r, ctx := standbyRig(t, false, nil), t.Context()
	run := r.d.Module().Commands[0].Run

	for _, arg := range []string{"start kind", "stop kind", "on kind"} {
		if _, err := run(ctx, arg); !errors.Is(err, standby.ErrUnmanaged) {
			t.Errorf("%q on an unmanaged feature: %v", arg, err)
		}
	}

	for _, arg := range []string{"", "start", "on", "restart docker", "start tasks", "stop pods", "docker"} {
		if _, err := run(ctx, arg); err == nil {
			t.Errorf("%q: want a refusal", arg)
		}
	}

	if _, err := run(ctx, "on docker"); err != nil {
		t.Fatal(err)
	}

	for _, arg := range []string{"start docker", "stop docker"} {
		if _, err := run(ctx, arg); !errors.Is(err, standby.ErrAuto) {
			t.Errorf("%q with the switch on: %v", arg, err)
		}
	}
}

func TestPowerCommandSwitchOnly(t *testing.T) {
	t.Parallel()

	r, ctx := standbyRig(t, false, nil), t.Context()
	r.h.features["gauge"] = features.Feature{Power: &standby.Power{Switch: true}}
	run := r.d.Module().Commands[0].Run

	for _, c := range []struct {
		arg  string
		want bool
	}{{"on gauge", true}, {"off gauge", false}} {
		if _, err := run(ctx, c.arg); err != nil {
			t.Fatalf("%q: %v", c.arg, err)
		}

		if got := r.d.powerStore().On(ctx, "gauge"); got != c.want {
			t.Errorf("%s: on %t", c.arg, got)
		}
	}

	for _, arg := range []string{"start gauge", "stop gauge"} {
		if _, err := run(ctx, arg); !errors.Is(err, standby.ErrUnmanaged) {
			t.Errorf("%q on a switch: %v", arg, err)
		}
	}

	unit := powerView(&powerPass{nodes: []standby.Node{{Name: "gauge", Power: *r.h.features["gauge"].Power}}}, nil, time.Now()).Units[0]
	if !unit.Switch || unit.Managed {
		t.Errorf("unit %+v, want a switch that is not managed", unit)
	}
}

func viewPass(edit func(n []standby.Node)) *powerPass {
	now := time.Now()
	pass := &powerPass{
		nodes: []standby.Node{
			{Name: featDocker, Power: standby.Power{Start: []string{"vm", "start"}, Stop: []string{"vm", "stop"}, Idle: 30 * time.Minute,
				Retry: 5 * time.Minute}, On: true, Up: true, Row: standby.Row{NeededAt: now.Add(-time.Minute)}},
			{Name: featKind, Needs: []string{featDocker}, Power: standby.Power{Start: []string{"kind", "start"},
				Stop: []string{"kind", "stop"}, Cluster: "dev", Idle: 10 * time.Minute, Retry: 5 * time.Minute},
				On: true, Up: true, Row: standby.Row{NeededAt: now.Add(-time.Minute)}},
		},
		facts: map[string]unitFacts{featDocker: {containers: 2}, featKind: {nodesUp: 1, nodes: 2}},
	}

	for i := range pass.nodes {
		pass.nodes[i].Row.On = pass.nodes[i].On
	}

	if edit != nil {
		edit(pass.nodes)
	}

	pass.needed = standby.Needed(pass.nodes)

	return pass
}

func TestPowerViewStopAt(t *testing.T) {
	t.Parallel()

	now := time.Now()

	stops := func(pass *powerPass) []int64 {
		v := powerView(pass, nil, now)

		return []int64{v.Units[0].StopAt, v.Units[1].StopAt}
	}

	kept := viewPass(func(n []standby.Node) { n[0].Kept = true })
	if got := stops(kept); got[0] != 0 || got[1] != kept.nodes[1].Row.NeededAt.Add(10*time.Minute).Unix() {
		t.Errorf("stop_at with docker kept: %v, want docker 0 and kind set", got)
	}

	free := viewPass(func(n []standby.Node) { n[1].Up = false })
	if got := stops(free); got[0] != free.nodes[0].Row.NeededAt.Add(30*time.Minute).Unix() || got[1] != 0 {
		t.Errorf("stop_at with kind down: %v, want docker set and kind 0", got)
	}

	off := viewPass(func(n []standby.Node) { n[0].On = false })
	if got := stops(off); got[0] != 0 || got[1] == 0 {
		t.Errorf("stop_at with docker's switch off: %v, want docker 0 and kind set", got)
	}

	needed := viewPass(func(n []standby.Node) { n[1].Need = []string{"devkube core"} })
	if got := stops(needed); got[0] != 0 || got[1] != 0 {
		t.Errorf("stop_at with kind needed: %v, want both 0", got)
	}
}

func TestPowerViewFacts(t *testing.T) {
	t.Parallel()

	now := time.Now()
	tried := now.Add(-time.Minute)
	failed := func(n []standby.Node) {
		n[0].Up, n[0].Row.TriedAt, n[0].Row.Error = false, tried, "start docker: exit 1"
		n[0].Row.By, n[0].Row.At = "user", 77
		n[1].Row.Error = "no verb here"
	}

	v := powerView(viewPass(failed), nil, now)
	docker, kind := v.Units[0], v.Units[1]

	moves := []standby.Move{{Feature: featDocker, Verb: standby.VerbStart}}
	moving := powerView(viewPass(nil), moves, now)
	off := powerView(viewPass(func(n []standby.Node) { failed(n); n[0].On = false }), nil, now)

	got := []any{
		docker.Verb, docker.RetryAt, docker.Idle, docker.On, docker.By, docker.At, docker.Containers,
		kind.Verb, kind.Cluster, kind.NodesUp, kind.Nodes, kind.Idle,
		off.Units[0].RetryAt,
		moving.Units[0].Moving, moving.Units[0].MovedAt, moving.Units[1].MovedAt, v.Units[0].Moving,
	}
	want := []any{
		"start", tried.Add(5 * time.Minute).Unix(), int64(1800), true, "user", int64(77), 2,
		"", "dev", 1, 2, int64(600),
		int64(0),
		stateStarting, now.Unix(), int64(0), "",
	}

	for i := range want {
		if got[i] != want[i] {
			t.Errorf("fact %d = %v, want %v", i, got[i], want[i])
		}
	}
}

func TestPowerViewMoving(t *testing.T) {
	t.Parallel()

	moves := []standby.Move{{Feature: featKind, Verb: standby.VerbStop}}
	v := powerView(viewPass(nil), moves, time.Now())

	if got := []string{v.Units[0].Moving, v.Units[1].Moving}; !slices.Equal(got, []string{"", stateStopping}) {
		t.Errorf("moving %q, want only kind stopping", got)
	}

	if d := v.Units[0]; !slices.Equal(d.Needs, nil) {
		t.Errorf("docker needs %q with nothing needing kind", d.Needs)
	}

	needed := powerView(viewPass(func(n []standby.Node) { n[1].Need = []string{"devkube core"} }), nil, time.Now())
	if d := needed.Units[0]; !slices.Equal(d.Needs, []string{featKind}) {
		t.Errorf("docker needs %q, want kind while kind is needed", d.Needs)
	}
}

func TestPublishPowerSkipsUnchangedView(t *testing.T) {
	t.Parallel()

	r := standbyRig(t, false, nil)
	now := time.Now()

	r.d.publishPower(viewPass(nil), nil, now)
	r.d.publishPower(viewPass(nil), nil, now.Add(30*time.Second))

	if got := r.h.pushed; !reflect.DeepEqual(got, [][]string{{KeyPower}}) {
		t.Fatalf("pushes %v, want one of power for two equal views", got)
	}

	r.d.publishPower(viewPass(func(n []standby.Node) { n[1].Need = []string{"devkube core"} }), nil, now)

	if got := r.h.pushed; !reflect.DeepEqual(got, [][]string{{KeyPower}, {KeyPower}}) {
		t.Errorf("pushes %v, want power pushed again for a changed view", got)
	}
}
