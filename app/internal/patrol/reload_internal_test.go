package patrol

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	gitlabfeature "patrol/features/gitlab"
	osfeature "patrol/features/os"
	"patrol/internal/area"
	"patrol/internal/awake"
	"patrol/internal/bus"
	"patrol/internal/cmux"
	"patrol/internal/dashboard"
	"patrol/internal/dispatch"
	"patrol/internal/issueflow"
	"patrol/internal/jira"
	"patrol/internal/jobrun"
	"patrol/internal/mrwatch"
	"patrol/internal/proc"
	"patrol/internal/proposal"
	releaser "patrol/internal/release"
	"patrol/internal/scheduler"
	"patrol/internal/supervise"
	"patrol/internal/testkit"
	"patrol/internal/tracker"
	"patrol/internal/web"
)

// handPatrol is stopPatrol with a short reload poll, an exec that only counts and a running reload action; timeout
// bounds the runner's own steps.
func handPatrol(t *testing.T, timeout time.Duration) (p *Patrol, execs *atomic.Int32) {
	t.Helper()

	p = stopPatrol(t)
	p.runner = issueflow.Build(p.paths, p.tracker, p.sessions, &issueflow.Config{StepTimeout: timeout})
	p.sup.Adopt("runner", p.runner.Flights())
	p.handPoll = 10 * time.Millisecond
	p.halted = make(chan error, 1)
	execs = &atomic.Int32{}
	p.execFn = func(string, []string, []string) error {
		execs.Add(1)

		return nil
	}

	p.board.Action(dispatch.CmdReload, dispatch.CmdReload, dashboard.ActionRunning, nil)

	return p, execs
}

// openChecks opens a checks step of role patrol on AB-1's part.
func openChecks(t *testing.T, p *Patrol) (item, step int64) {
	t.Helper()

	part, err := p.tracker.PartOf(t.Context(), "AB-1", "grp/svc", "AB-1-api")
	noErr(t, err)
	noErr(t, p.tracker.SetState(t.Context(), part.ID, tracker.RolePatrol, tracker.StateWorking, tracker.Waiting{}))

	st, err := p.tracker.StartStep(t.Context(), part.ID, tracker.StepChecks, tracker.RolePatrol, tracker.Tier{})
	noErr(t, err)

	return part.ID, st.ID
}

func reloadAction(p *Patrol) (a dashboard.Action) {
	p.board.View(func(b *dashboard.Board) { a = b.Actions[dispatch.CmdReload] })

	return a
}

func TestHandOverWaitsForOwnChecks(t *testing.T) {
	t.Parallel()

	p, execs := handPatrol(t, time.Hour)
	ctx := t.Context()
	item, step := openChecks(t, p)

	done := make(chan error, 1)

	go func() { done <- p.handOver(ctx, "") }()

	want := "waiting for #" + strconv.FormatInt(item, 10) + " checks"

	testkit.Eventually(t, "the action names the step", func() bool { return reloadAction(p).Detail == want })

	if !p.runner.Holding() || execs.Load() != 0 {
		t.Fatalf("holding %v, %d execs while the step is open", p.runner.Holding(), execs.Load())
	}

	_, err := p.tracker.EndStep(ctx, step, &tracker.End{Result: tracker.ResPassed})
	noErr(t, err)

	if reloadEnd(t, done) == nil {
		t.Fatal("handOver returned nil after an exec that came back")
	}

	if execs.Load() != 1 || reloadAction(p).Detail != "" {
		t.Fatalf("%d execs, detail %q", execs.Load(), reloadAction(p).Detail)
	}
}

func TestHandOverExecsAtOnce(t *testing.T) {
	t.Parallel()

	p, execs := handPatrol(t, time.Hour)
	p.handPoll = time.Hour

	start := time.Now()
	_ = p.handOver(t.Context(), "")

	if execs.Load() != 1 || time.Since(start) > testkit.Bound(5*time.Second) {
		t.Fatalf("%d execs after %s", execs.Load(), time.Since(start))
	}
}

func TestHandOverTimeout(t *testing.T) {
	t.Parallel()

	const bound = 200 * time.Millisecond

	p, execs := handPatrol(t, bound)
	p.handPoll = time.Hour
	openChecks(t, p)

	start := time.Now()
	_ = p.handOver(t.Context(), "")
	took := time.Since(start)

	if execs.Load() != 1 || took < bound || took > bound+testkit.Bound(5*time.Second) {
		t.Fatalf("%d execs after %s, bound %s", execs.Load(), took, bound)
	}
}

// countJob adds a scheduler job that counts its runs.
func countJob(t *testing.T, p *Patrol) *atomic.Int32 {
	t.Helper()

	runs := &atomic.Int32{}

	noErr(t, p.sched.Add("count", func() time.Duration { return time.Hour }, func(context.Context) error {
		runs.Add(1)

		return nil
	}))

	return runs
}

func TestReloadHoldsJobsWhileStepsOpen(t *testing.T) {
	t.Parallel()

	p, _ := handPatrol(t, time.Hour)
	ctx := t.Context()
	_, step := openChecks(t, p)
	runs := countJob(t, p)

	done := make(chan error, 1)

	go func() { done <- p.handOver(ctx, "") }()

	testkit.Eventually(t, "the reload waits for the step", func() bool { return strings.HasPrefix(reloadAction(p).Detail, "waiting for #") })

	noErr(t, p.sched.RunNow("count"))

	if busy := p.sched.Busy(); len(busy) != 0 || runs.Load() != 0 {
		t.Fatalf("busy %v, %d runs while the reload waits for a step", busy, runs.Load())
	}

	_, err := p.tracker.EndStep(ctx, step, &tracker.End{Result: tracker.ResPassed})
	noErr(t, err)

	if reloadEnd(t, done) == nil {
		t.Fatal("handOver returned nil after an exec that came back")
	}
}

func TestReloadStopDuringStepWaitReleasesJobs(t *testing.T) {
	t.Parallel()

	p, execs := handPatrol(t, time.Hour)
	ctx := t.Context()
	openChecks(t, p)

	runs := countJob(t, p)
	done := make(chan error, 1)

	go func() { done <- p.handOver(ctx, "") }()

	testkit.Eventually(t, "the reload holds", p.runner.Holding)

	if exit := p.startExclusive(ctx, dispatch.CmdStop, ""); exit {
		t.Fatal("stop exited the loop")
	}

	if err := reloadEnd(t, done); !errors.Is(err, ErrStopping) {
		t.Fatalf("handOver: %v, want ErrStopping", err)
	}

	noErr(t, p.sched.RunNow("count"))
	testkit.Eventually(t, "a job runs again", func() bool { return runs.Load() == 1 })

	if execs.Load() != 0 {
		t.Fatalf("%d execs after stop", execs.Load())
	}
}

// scriptJob writes the script store/slow with body and adds a scheduler job that runs it as runAgentJob does.
func scriptJob(t *testing.T, p *Patrol, body string) (id string, j *area.AgentJob) {
	t.Helper()

	dir := filepath.Join(p.paths.Root, area.Dir("store"))
	noErr(t, os.MkdirAll(dir, 0o755))
	noErr(t, os.WriteFile(filepath.Join(dir, "slow"), []byte("#!/bin/sh\n"+body), 0o755))

	j = &area.AgentJob{Feature: "store", Name: "slow", Every: time.Hour, Timeout: time.Minute}
	id = j.ID()

	noErr(t, p.sched.Add(id, func() time.Duration { return time.Hour }, func(ctx context.Context) error {
		return p.runAgentJob(ctx, "keeper", j)
	}))

	ctx := context.WithoutCancel(t.Context())

	t.Cleanup(func() {
		open, _ := p.scripts().OpenDetached(ctx)
		for _, d := range open {
			_ = syscall.Kill(-d.Pid, syscall.SIGKILL)
		}
	})

	return id, j
}

// heldScriptJob is a scriptJob that exits 3 with output `out` once letGo is called.
func heldScriptJob(t *testing.T, p *Patrol) (id string, letGo func()) {
	t.Helper()

	file := filepath.Join(p.paths.Root, "release")
	body := "while [ ! -e '" + file + "' ]; do sleep 0.05; done\necho out\nexit 3\n"
	id, _ = scriptJob(t, p, body)

	return id, func() { noErr(t, os.WriteFile(file, nil, 0o600)) }
}

// openScripts are the open runs of detached scripts.
func openScripts(t *testing.T, p *Patrol) []jobrun.Detached {
	t.Helper()

	open, err := p.scripts().OpenDetached(t.Context())
	noErr(t, err)

	return open
}

// nextStart is a second Patrol on p's database running what a start does for jobs: the lost marking, then the adoption.
func nextStart(t *testing.T, p *Patrol) *Patrol {
	t.Helper()

	n := &Patrol{manifest: testManifest(), db: p.db, board: dashboard.NewKeeper("", testManifest(), jobSpecs()), sched: scheduler.New(t.Context()), cfg: p.cfg, paths: p.paths}
	n.markLost(t.Context())
	n.adoptScripts(t.Context())

	return n
}

// wantAdopted waits for the adopted job's run to end and expects the exit 3 and output of scriptJob's body.
func wantAdopted(t *testing.T, p, next *Patrol, id string) {
	t.Helper()

	var run jobrun.Run

	testkit.Eventually(t, "the next start closes the run", func() bool {
		latest, err := p.scripts().Latest(t.Context(), []string{id})

		if err == nil && len(latest) == 1 {
			run = latest[0]
		}

		return run.ID != 0
	})
	next.loops.Wait()

	var events int

	noErr(t, p.db.QueryRowContext(t.Context(), `SELECT count(*) FROM event WHERE kind = ?`, jobrun.EventFailed).Scan(&events))

	if run.Exit != 3 || run.Output != "out\n" || !run.Fresh || events != 1 || len(openScripts(t, p)) != 0 {
		t.Fatalf("adopted run %+v, %d job.failed events", run, events)
	}
}

func TestHandOverLeavesARunningScriptToTheNextStart(t *testing.T) {
	t.Parallel()

	p, execs := handPatrol(t, time.Hour)
	p.cfg.JobHandoverWait = 300 * time.Millisecond
	id, letGo := heldScriptJob(t, p)

	p.execFn = func(string, []string, []string) error {
		execs.Add(1)

		return p.sched.Stop(t.Context())
	}

	noErr(t, p.sched.RunNow(id))
	testkit.Eventually(t, "the script runs detached", func() bool { return len(openScripts(t, p)) == 1 })

	start := time.Now()
	_ = p.handOver(t.Context(), "")

	open := openScripts(t, p)
	if execs.Load() != 1 || time.Since(start) < p.cfg.JobHandoverWait || time.Since(start) > p.cfg.JobHandoverWait+testkit.Bound(5*time.Second) || len(open) != 1 {
		t.Fatalf("%d execs after %s with %d open scripts", execs.Load(), time.Since(start), len(open))
	}

	if err := syscall.Kill(open[0].Pid, 0); err != nil {
		t.Fatalf("the script did not outlive the reload: %v", err)
	}

	letGo()

	wantAdopted(t, p, nextStart(t, p), id)
}

func TestHandOverPastTheBoundKeepsTheGoJobRow(t *testing.T) {
	t.Parallel()

	p, execs := handPatrol(t, time.Hour)
	p.cfg.JobHandoverWait = 200 * time.Millisecond
	stuck := make(chan struct{})

	t.Cleanup(func() { close(stuck) })

	noErr(t, p.sched.Add("go", func() time.Duration { return time.Hour }, func(ctx context.Context) error {
		_, err := jobrun.NewRepository(p.db).Open(ctx, "go", "patrol", "patrol", time.Now())

		<-stuck

		return err
	}))
	noErr(t, p.sched.RunNow("go"))
	testkit.Eventually(t, "the job opens its row", func() bool {
		var n int

		return p.db.QueryRowContext(t.Context(), `SELECT count(*) FROM job_run WHERE job = 'go'`).Scan(&n) == nil && n == 1
	})

	_ = p.handOver(t.Context(), "")

	if execs.Load() != 1 {
		t.Fatalf("%d execs past the bound", execs.Load())
	}

	nextStart(t, p)

	var status string

	noErr(t, p.db.QueryRowContext(t.Context(), `SELECT status FROM job_run WHERE job = 'go'`).Scan(&status))

	if status != jobrun.StatusLost {
		t.Fatalf("the row of the cut job is %q, want lost", status)
	}
}

func TestHandOverFailedExecResumesJobs(t *testing.T) {
	t.Parallel()

	p, _ := handPatrol(t, time.Hour)
	ran := make(chan struct{}, 1)

	noErr(t, p.sched.Add("go", func() time.Duration { return time.Hour }, func(context.Context) error {
		ran <- struct{}{}

		return nil
	}))

	if err := p.handOver(t.Context(), ""); err == nil {
		t.Fatal("handOver returned nil after an exec that came back")
	}

	if p.runner.Holding() {
		t.Fatal("the runner stayed held after the failed exec")
	}

	noErr(t, p.sched.RunNow("go"))
	recv(t, "the schedule runs again after the failed exec", ran)
}

// landFlight starts a drained runner flight `land #7` that runs until the returned func is called.
func landFlight(t *testing.T, p *Patrol) (end func()) {
	t.Helper()

	release := make(chan struct{})

	p.runner.Flights().Go("land #7", supervise.Drain, func() { <-release })

	var once sync.Once

	end = func() { once.Do(func() { close(release) }) }
	t.Cleanup(end)

	return end
}

func TestHandOverWaitsForAFlight(t *testing.T) {
	t.Parallel()

	p, execs := handPatrol(t, time.Hour)
	p.cfg.ShutdownWait = time.Hour
	end := landFlight(t, p)

	done := make(chan error, 1)

	go func() { done <- p.handOver(t.Context(), "") }()

	testkit.Eventually(t, "the action names the flight", func() bool { return reloadAction(p).Detail == "waiting for runner/land #7" })

	if !p.runner.Holding() || execs.Load() != 0 {
		t.Fatalf("holding %v, %d execs while the flight runs", p.runner.Holding(), execs.Load())
	}

	end()

	if reloadEnd(t, done) == nil {
		t.Fatal("handOver returned nil after an exec that came back")
	}

	if execs.Load() != 1 {
		t.Fatalf("%d execs after the flight ended", execs.Load())
	}
}

func TestHandOverCutsFlightsPastTheDeadline(t *testing.T) {
	t.Parallel()

	p, execs := handPatrol(t, time.Hour)
	p.cfg.ShutdownWait = 100 * time.Millisecond
	log := filepath.Join(t.TempDir(), "patrol.log")
	p.board.SetLog(log)
	landFlight(t, p)

	_ = p.handOver(t.Context(), "")

	text := logged(t, log)
	if _, cut, ok := strings.Cut(text, "reload cuts:"); execs.Load() != 1 || !ok || !strings.Contains(cut, "runner/land #7") {
		t.Fatalf("%d execs, log %q", execs.Load(), text)
	}
}

func TestReloadStopDuringFlightWaitReleasesHolds(t *testing.T) {
	t.Parallel()

	p, execs := handPatrol(t, time.Hour)
	p.cfg.ShutdownWait = time.Hour
	ctx := t.Context()
	landFlight(t, p)

	done := make(chan error, 1)

	go func() { done <- p.handOver(ctx, "") }()

	testkit.Eventually(t, "the reload waits for the flight", func() bool { return reloadAction(p).Detail == "waiting for runner/land #7" })

	if exit := p.startExclusive(ctx, dispatch.CmdStop, ""); exit {
		t.Fatal("stop exited the loop")
	}

	if err := reloadEnd(t, done); !errors.Is(err, ErrStopping) {
		t.Fatalf("handOver: %v, want ErrStopping", err)
	}

	jobsHeld, _ := p.sched.HoldState()

	p.userMu.Lock()
	closed := p.userClosed
	p.userMu.Unlock()

	if p.runner.Holding() || jobsHeld || closed || execs.Load() != 0 {
		t.Fatalf("runner held %v, jobs held %v, user gate closed %v, %d execs after stop", p.runner.Holding(), jobsHeld, closed, execs.Load())
	}
}

func TestReloadRunsAndAwaitsReleaseRefresh(t *testing.T) {
	t.Parallel()

	p, execs := handPatrol(t, time.Hour)
	p.cfg.ShutdownWait = time.Hour
	// Without a stage deploy job the command fails before it reaches GitLab.
	rc := p.cfg.releaseConfig()
	rc.DeployJobs.Stage = ""
	p.release = releaser.New(rc, releaseHost{p}, p.kube, p.paths, p.cards, p.tasks, p.sessions, nil, nil, p.rollouts)

	var mrs, rows atomic.Int32

	letMRs := make(chan struct{})

	noErr(t, p.sched.Add(dispatch.JobMRFlows, func() time.Duration { return time.Hour }, func(context.Context) error {
		mrs.Add(1)
		<-letMRs
		gitlabfeature.New(p, gitlabfeature.Config{}).ReleasesForMerged([]mrwatch.MR{{State: mrwatch.StateMerged}})

		return nil
	}))
	noErr(t, p.sched.Add(dispatch.JobReleaseRows, func() time.Duration { return time.Hour }, func(context.Context) error {
		rows.Add(1)

		return nil
	}))

	end := landFlight(t, p)
	done := make(chan error, 1)

	go func() { done <- p.handOver(t.Context(), "") }()

	testkit.Eventually(t, "the reload waits past the job hold", func() bool { return reloadAction(p).Detail == "waiting for runner/land #7" })

	if err := p.releaseCommand(t.Context(), "stage", []string{"https://gl.test/g/x/-/merge_requests/6"}); err == nil {
		t.Fatal("stage without a deploy job returned nil")
	}

	testkit.Eventually(t, "both refreshes run under the hold", func() bool { return mrs.Load() == 1 && rows.Load() == 1 })
	end()
	testkit.Eventually(t, "the wait for the refresh", func() bool { return reloadAction(p).Detail == "waiting for "+dispatch.JobMRFlows })

	if execs.Load() != 0 {
		t.Fatalf("%d execs while the refresh runs", execs.Load())
	}

	close(letMRs)

	if reloadEnd(t, done) == nil || execs.Load() != 1 || rows.Load() != 2 {
		t.Fatalf("%d execs, %d releases runs: want one more after the merged MR", execs.Load(), rows.Load())
	}
}

// rootGit runs git in the patrol root.
func rootGit(t *testing.T, p *Patrol, args ...string) string {
	t.Helper()

	argv := append([]string{"-C", p.paths.Root, "-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false"}, args...)

	out, err := exec.CommandContext(t.Context(), "git", argv...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}

	return strings.TrimSpace(string(out))
}

// mainPatrol is handPatrol over a root that is a git repo with a bin dir; each build writes a script that accepts
// `config check` and names its number.
func mainPatrol(t *testing.T) (p *Patrol, execs, builds *atomic.Int32) {
	t.Helper()

	p, execs = handPatrol(t, time.Hour)
	builds = &atomic.Int32{}

	rootGit(t, p, "init", "-q", "-b", "main")
	rootGit(t, p, "commit", "-q", "--allow-empty", "-m", "base")
	noErr(t, os.MkdirAll(filepath.Join(p.paths.Root, "bin"), 0o755))

	p.buildFn = func(_ context.Context, tmp string) error {
		body := "#!/bin/sh\n# build " + strconv.Itoa(int(builds.Add(1))) + "\nexit 0\n"

		return os.WriteFile(tmp, []byte(body), 0o755)
	}

	return p, execs, builds
}

func writeBin(t *testing.T, p *Patrol, name, body string) string {
	t.Helper()

	path := filepath.Join(p.paths.Root, "bin", name)
	noErr(t, os.WriteFile(path, []byte(body), 0o755))

	return path
}

func readBin(t *testing.T, path string) string {
	t.Helper()

	data, err := os.ReadFile(path)
	noErr(t, err)

	return string(data)
}

// stageBuild writes the staged build a handOver of a non-empty head installs.
func stageBuild(t *testing.T, p *Patrol) {
	t.Helper()

	writeBin(t, p, filepath.Base(stagedBuild("patrol")), "#!/bin/sh\n# staged\nexit 0\n")
}

// wantNoStaged fails when the staged build stayed.
func wantNoStaged(t *testing.T, bin string) {
	t.Helper()

	if _, err := os.Stat(stagedBuild(bin)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the staged build stayed: %v", err)
	}
}

// waitingReload is a reload of mainPatrol's running build that waits for an open own checks step.
func waitingReload(t *testing.T, p *Patrol) (bin string, step int64, done chan error) {
	t.Helper()

	bin = writeBin(t, p, "patrol", "running")
	_, step = openChecks(t, p)
	done = make(chan error, 1)

	go func() { done <- p.reload(t.Context()) }()

	testkit.Eventually(t, "the reload waits for the step", func() bool { return strings.HasPrefix(reloadAction(p).Detail, "waiting for #") })

	return bin, step, done
}

func endChecks(t *testing.T, p *Patrol, step int64) {
	t.Helper()

	_, err := p.tracker.EndStep(t.Context(), step, &tracker.End{Result: tracker.ResPassed})
	noErr(t, err)
}

// recv receives from ch, failing the test with what when nothing comes.
func recv[V any](t *testing.T, what string, ch <-chan V) V {
	t.Helper()

	var v V

	testkit.Eventually(t, what, func() bool {
		select {
		case v = <-ch:
			return true
		default:
			return false
		}
	})

	return v
}

func reloadEnd(t *testing.T, done <-chan error) error {
	t.Helper()

	return recv(t, "the reload ends", done)
}

func TestReloadKeepsTheRunningBuildWhileStepsOpen(t *testing.T) {
	t.Parallel()

	p, execs, _ := mainPatrol(t)
	bin, step, done := waitingReload(t, p)

	if got := readBin(t, bin); got != "running" {
		t.Fatalf("bin/patrol is %q while the reload waits, want the running build", got)
	}

	if got := readBin(t, stagedBuild(bin)); !strings.Contains(got, "# build 1") || execs.Load() != 0 {
		t.Fatalf("staged build %q, %d execs while the reload waits", got, execs.Load())
	}

	endChecks(t, p, step)
	_ = reloadEnd(t, done)

	if got, prev := readBin(t, bin), readBin(t, bin+".prev"); !strings.Contains(got, "# build 1") || prev != "running" || execs.Load() != 1 {
		t.Fatalf("bin/patrol %q, bin/patrol.prev %q, %d execs", got, prev, execs.Load())
	}

	wantNoStaged(t, bin)
}

func TestReloadKeepsTheRunningBuildWhileAUserCommandRunsAfterMainMoved(t *testing.T) {
	t.Parallel()

	p, execs, builds := mainPatrol(t)
	started := make(chan func(), 1)
	build := p.buildFn
	p.buildFn = func(ctx context.Context, tmp string) error {
		// The first rebuild of the moved main: the gate is still open.
		if builds.Load() == 1 {
			if end, ok := p.userStarted("merge grp!4"); ok {
				started <- end
			}
		}

		return build(ctx, tmp)
	}

	bin, step, done := waitingReload(t, p)

	rootGit(t, p, "commit", "-q", "--allow-empty", "-m", "landed")
	endChecks(t, p, step)

	testkit.Eventually(t, "the wait for the command", func() bool { return reloadAction(p).Detail == "waiting for merge grp!4" })

	if got := readBin(t, bin); got != "running" || execs.Load() != 0 {
		t.Fatalf("bin/patrol is %q after %d execs while the command runs, want the running build", got, execs.Load())
	}

	(<-started)()

	_ = reloadEnd(t, done)

	last := "# build " + strconv.Itoa(int(builds.Load()))
	if got := readBin(t, bin); builds.Load() < 2 || !strings.Contains(got, last) || execs.Load() != 1 {
		t.Fatalf("bin/patrol is %q after %d builds and %d execs, want the last rebuild", got, builds.Load(), execs.Load())
	}

	wantNoStaged(t, bin)
}

func TestReloadStoppedDuringTheWaitDropsTheStagedBuild(t *testing.T) {
	t.Parallel()

	p, execs, _ := mainPatrol(t)
	bin, _, done := waitingReload(t, p)

	if exit := p.startExclusive(t.Context(), dispatch.CmdStop, ""); exit {
		t.Fatal("stop exited the loop")
	}

	if err := reloadEnd(t, done); !errors.Is(err, ErrStopping) {
		t.Fatalf("reload: %v, want ErrStopping", err)
	}

	if got := readBin(t, bin); got != "running" || execs.Load() != 0 {
		t.Fatalf("bin/patrol is %q after %d execs, want the running build", got, execs.Load())
	}

	wantNoStaged(t, bin)
}

func TestReloadRefusedAtInstallKeepsTheRunningBuild(t *testing.T) {
	t.Parallel()

	p, execs, _ := mainPatrol(t)
	refuse := filepath.Join(p.paths.Root, "refuse")
	p.buildFn = func(_ context.Context, tmp string) error {
		return os.WriteFile(tmp, []byte("#!/bin/sh\ntest ! -e '"+refuse+"'\n"), 0o755)
	}

	bin, step, done := waitingReload(t, p)

	noErr(t, os.WriteFile(refuse, nil, 0o600))
	endChecks(t, p, step)

	if err := reloadEnd(t, done); !errors.Is(err, errConfigCheck) {
		t.Fatalf("reload: %v, want errConfigCheck", err)
	}

	if got := readBin(t, bin); got != "running" || execs.Load() != 0 || callProblem(p, failUpdate) == nil {
		t.Fatalf("bin/patrol is %q after %d execs, update problem %v", got, execs.Load(), callProblem(p, failUpdate))
	}

	if p.runner.Holding() || !mainFree(t, p) {
		t.Fatalf("runner holding %v after the refusal, or the main lock stayed held", p.runner.Holding())
	}

	end, ok := p.userStarted("merge grp!4")
	if !ok {
		t.Fatal("the refused install left the gate closed")
	}

	end()
	wantNoStaged(t, bin)
}

// mainFree says whether the main lock can be taken.
func mainFree(t *testing.T, p *Patrol) bool {
	t.Helper()

	got := make(chan struct{})

	go func() {
		if unlock, err := issueflow.LockMain(p.paths.Work); err == nil {
			unlock()
		}

		close(got)
	}()

	return testkit.Await(t, "the main lock is free", got)
}

func TestHandOverRebuildsWhenMainMovedDuringTheWait(t *testing.T) {
	t.Parallel()

	p, execs, builds := mainPatrol(t)
	bin := writeBin(t, p, "patrol", "running")
	prev := writeBin(t, p, "patrol.prev", "previous")
	head := rootGit(t, p, "rev-parse", "HEAD")

	rootGit(t, p, "commit", "-q", "--allow-empty", "-m", "landed")

	_ = p.handOver(t.Context(), head)

	if builds.Load() != 1 || execs.Load() != 1 {
		t.Fatalf("%d builds, %d execs, want one each", builds.Load(), execs.Load())
	}

	if got := readBin(t, bin); !strings.Contains(got, "# build 1") {
		t.Fatalf("bin/patrol is %q, want the rebuild", got)
	}

	if got := readBin(t, prev); got != "previous" {
		t.Fatalf("bin/patrol.prev is %q, want it untouched", got)
	}
}

func TestHandOverSkipsRebuildWhenMainStayed(t *testing.T) {
	t.Parallel()

	p, execs, builds := mainPatrol(t)
	writeBin(t, p, "patrol", "running")
	stageBuild(t, p)

	_ = p.handOver(t.Context(), rootGit(t, p, "rev-parse", "HEAD"))

	if builds.Load() != 0 || execs.Load() != 1 {
		t.Fatalf("%d builds, %d execs, want none and one", builds.Load(), execs.Load())
	}
}

func TestHandOverHoldsMainLockUntilExec(t *testing.T) {
	t.Parallel()

	p, _, _ := mainPatrol(t)
	stageBuild(t, p)

	var probe error

	p.execFn = func(string, []string, []string) error {
		f, err := os.OpenFile(filepath.Join(p.paths.Work, "issues", "main.lock"), os.O_RDWR, 0)
		noErr(t, err)

		defer func() { _ = f.Close() }()

		probe = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)

		return errors.New("exec failed")
	}

	if err := p.handOver(t.Context(), rootGit(t, p, "rev-parse", "HEAD")); err == nil {
		t.Fatal("handOver returned nil after a failed exec")
	}

	if !errors.Is(probe, syscall.EWOULDBLOCK) {
		t.Fatalf("locking the main lock during the exec: %v, want EWOULDBLOCK", probe)
	}

	if !mainFree(t, p) {
		t.Fatal("the main lock stayed held after the exec failed")
	}
}

func TestHandOverFailedRebuildKeepsRunning(t *testing.T) {
	t.Parallel()

	p, execs, _ := mainPatrol(t)
	writeBin(t, p, "patrol", "running")

	head := rootGit(t, p, "rev-parse", "HEAD")

	rootGit(t, p, "commit", "-q", "--allow-empty", "-m", "landed")

	p.buildFn = func(context.Context, string) error { return errors.New("compile error") }

	ran := make(chan struct{}, 1)

	noErr(t, p.sched.Add("go", func() time.Duration { return time.Hour }, func(context.Context) error {
		ran <- struct{}{}

		return nil
	}))

	if err := p.handOver(t.Context(), head); err == nil {
		t.Fatal("handOver returned nil after a failed rebuild")
	}

	if pr := callProblem(p, failUpdate); pr == nil || !strings.Contains(pr.Text, "compile error") {
		t.Fatalf("update problem %+v, want the build error", pr)
	}

	if free := mainFree(t, p); execs.Load() != 0 || p.runner.Holding() || !free {
		t.Fatalf("%d execs, runner holding %v, main free %v", execs.Load(), p.runner.Holding(), free)
	}

	noErr(t, p.sched.RunNow("go"))
	recv(t, "the schedule runs again after the failed rebuild", ran)
}

func TestBuildLockedWrapsBuildFailed(t *testing.T) {
	t.Parallel()

	p, _, _ := mainPatrol(t)
	p.buildFn = func(context.Context, string) error { return errors.New("compile error") }

	_, err := p.buildLocked(t.Context(), filepath.Join(p.paths.Root, "bin", "patrol"))
	if !errors.Is(err, errBuildFailed) || !strings.HasPrefix(err.Error(), "build failed: ") {
		t.Fatalf("err = %v, want errBuildFailed leading it", err)
	}
}

func TestHandOverStopWhileWaitingForMain(t *testing.T) {
	t.Parallel()

	p, execs, builds := mainPatrol(t)
	head := rootGit(t, p, "rev-parse", "HEAD")

	rootGit(t, p, "commit", "-q", "--allow-empty", "-m", "landed")

	land, err := issueflow.LockMain(p.paths.Work)
	noErr(t, err)

	done := make(chan error, 1)

	go func() { done <- p.handOver(t.Context(), head) }()

	testkit.Eventually(t, "the reload waits for the main lock", func() bool { return reloadAction(p).Detail == "waiting for the main lock" })

	if exit := p.startExclusive(t.Context(), dispatch.CmdStop, ""); exit {
		t.Fatal("stop exited the loop")
	}

	if err = reloadEnd(t, done); !errors.Is(err, ErrStopping) {
		t.Fatalf("handOver: %v, want ErrStopping", err)
	}

	land()

	if builds.Load() != 0 || execs.Load() != 0 || p.runner.Holding() || !mainFree(t, p) {
		t.Fatalf("%d builds, %d execs, holding %v", builds.Load(), execs.Load(), p.runner.Holding())
	}
}

func TestHandOverStopDuringRebuild(t *testing.T) {
	t.Parallel()

	p, execs, builds := mainPatrol(t)
	writeBin(t, p, "patrol", "running")

	head := rootGit(t, p, "rev-parse", "HEAD")

	rootGit(t, p, "commit", "-q", "--allow-empty", "-m", "landed")

	build := p.buildFn
	p.buildFn = func(ctx context.Context, tmp string) error {
		p.stopping.Store(true)

		return build(ctx, tmp)
	}

	if err := p.handOver(t.Context(), head); !errors.Is(err, ErrStopping) {
		t.Fatalf("handOver: %v, want ErrStopping", err)
	}

	if builds.Load() != 1 || execs.Load() != 0 || p.runner.Holding() || !mainFree(t, p) {
		t.Fatalf("%d builds, %d execs, holding %v", builds.Load(), execs.Load(), p.runner.Holding())
	}

	if callProblem(p, failUpdate) != nil {
		t.Fatal("a stop is no update problem")
	}
}

func TestReloadKeepsThePreviousBuild(t *testing.T) {
	t.Parallel()

	p, execs, _ := mainPatrol(t)
	bin := writeBin(t, p, "patrol", "running")
	prev := writeBin(t, p, "patrol.prev", "older")

	_ = p.reload(t.Context())

	if got := readBin(t, prev); got != "running" {
		t.Fatalf("bin/patrol.prev is %q, want the running build", got)
	}

	if got := readBin(t, bin); !strings.Contains(got, "# build 1") || execs.Load() != 1 {
		t.Fatalf("bin/patrol is %q after %d execs, want the build and one exec", got, execs.Load())
	}
}

func TestReloadRefusedWithoutPreviousBuild(t *testing.T) {
	t.Parallel()

	p, execs, _ := mainPatrol(t)

	if err := p.reload(t.Context()); err == nil {
		t.Fatal("reload without a bin/patrol returned nil")
	}

	if callProblem(p, failUpdate) == nil || execs.Load() != 0 {
		t.Fatalf("update problem %v, %d execs", callProblem(p, failUpdate), execs.Load())
	}

	if _, err := os.Stat(filepath.Join(p.paths.Root, "bin", "patrol.tmp")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("bin/patrol.tmp stayed: %v", err)
	}
}

// logTo sends the board's log to a file in the test's dir and returns a reader of its text.
func logTo(t *testing.T, p *Patrol) func() string {
	t.Helper()

	path := filepath.Join(t.TempDir(), "patrol.log")
	p.board.SetLog(path)

	return func() string {
		data, err := os.ReadFile(path)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}

		return string(data)
	}
}

func TestLandedChangesSetsPendingReload(t *testing.T) {
	t.Parallel()

	for _, path := range []string{"app/internal/x.go", "ui/src/a.ts", "cmux/patrol.js"} {
		t.Run(path, func(t *testing.T) {
			t.Parallel()

			p, execs, builds := mainPatrol(t)
			log := logTo(t, p)

			p.landedChanges(t.Context(), 7, []string{"docs/a.md", path}, false)

			if !pendingIs(p.pendingReload.Load(), 7, false) || !pendingIs(boardReload(p), 7, false) {
				t.Fatalf("pending reload %+v, board %+v, want #7 not critical", p.pendingReload.Load(), boardReload(p))
			}

			if p.reloading.Load() || execs.Load() != 0 || builds.Load() != 0 || p.reloadHolds() {
				t.Fatalf("reloading %v, %d execs, %d builds, holds %v", p.reloading.Load(), execs.Load(), builds.Load(), p.reloadHolds())
			}

			if !strings.Contains(log(), "reload pending: #7 changed app/ui/cmux") || strings.Contains(log(), "holding") {
				t.Fatalf("log %q", log())
			}
		})
	}
}

func pendingIs(pr *web.PendingReload, issue int64, critical bool) bool {
	return pr != nil && pr.Issue == issue && pr.Critical == critical && pr.Since != 0
}

func boardReload(p *Patrol) (r *web.PendingReload) {
	p.board.View(func(b *dashboard.Board) { r = b.Reload })

	return r
}

func TestLandedChangesSkipsOtherPaths(t *testing.T) {
	t.Parallel()

	p, execs, builds := mainPatrol(t)
	log := logTo(t, p)

	p.landedChanges(t.Context(), 7, []string{"docs/a.md", "application/x.go", "scripts/areas/a/job"}, false)

	if p.pendingReload.Load() != nil || p.reloading.Load() || execs.Load() != 0 || builds.Load() != 0 || strings.Contains(log(), "reload") {
		t.Fatalf("pending %v, reloading %v, %d execs, %d builds, log %q", p.pendingReload.Load(), p.reloading.Load(), execs.Load(), builds.Load(), log())
	}
}

// logOnFail is logTo that also prints the board's log when the test fails.
func logOnFail(t *testing.T, p *Patrol) func() string {
	t.Helper()

	log := logTo(t, p)

	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("board log:\n%s", log())
		}
	})

	return log
}

// reloadingPatrol is mainPatrol whose exec waits for the returned release, then comes back as a failed exec.
func reloadingPatrol(t *testing.T) (p *Patrol, execs *atomic.Int32, release chan struct{}) {
	t.Helper()

	p, execs, _ = mainPatrol(t)
	writeBin(t, p, "patrol", "running")

	release = make(chan struct{})

	p.execFn = func(string, []string, []string) error {
		execs.Add(1)
		<-release

		return nil
	}

	return p, execs, release
}

func TestLandAndReloadHoldsNewWork(t *testing.T) {
	t.Parallel()

	p, execs, release := reloadingPatrol(t)
	log := logOnFail(t, p)

	defer close(release)

	p.landedChanges(t.Context(), 7, []string{"docs/a.md", "app/x.go"}, true)

	testkit.Eventually(t, "the exec", func() bool { return execs.Load() == 1 })

	if pr := p.pendingReload.Load(); pr == nil || !pr.Critical || pr.Issue != 7 {
		t.Fatalf("pending reload %+v, want #7 critical", pr)
	}

	for _, kind := range []tracker.Kind{tracker.KindIssue, tracker.KindPart, tracker.KindReview} {
		if !p.intakeFrozen(t.Context(), kind) {
			t.Fatalf("%s intake runs steps while a land with reload waits", kind)
		}
	}

	if !strings.Contains(log(), "reload pending: #7 changed app/ui/cmux; holding new work until the reload") {
		t.Fatalf("log %q", log())
	}
}

func TestFailedReloadLiftsHold(t *testing.T) {
	t.Parallel()

	p, execs, release := reloadingPatrol(t)
	logOnFail(t, p)

	p.landedChanges(t.Context(), 7, []string{"app/x.go"}, true)

	testkit.Eventually(t, "the exec", func() bool { return execs.Load() == 1 })
	close(release)

	testkit.Eventually(t, "the hold to lift", func() bool { return !p.reloading.Load() && !p.reloadHolds() })

	if pr := p.pendingReload.Load(); pr == nil || pr.Critical {
		t.Fatalf("pending reload %+v after a failed reload, want it kept and not critical", pr)
	}

	if onBoard := boardReload(p); onBoard == nil || onBoard.Critical {
		t.Fatalf("board reload %+v after a failed reload", onBoard)
	}
}

func TestReloadAwaitedUntilFailedReload(t *testing.T) {
	t.Parallel()

	p, execs, release := reloadingPatrol(t)
	logOnFail(t, p)

	defer close(release)

	awaited := func(when string, want bool) {
		t.Helper()

		if got := p.reloadAwaited(); got != want {
			t.Fatalf("%s: reload awaited %v, want %v", when, got, want)
		}
	}
	reload := func(n int32) {
		t.Helper()

		p.startExclusive(t.Context(), dispatch.CmdReload, "")
		testkit.Eventually(t, "the exec", func() bool { return execs.Load() == n })
	}
	fail := func() {
		t.Helper()

		release <- struct{}{}

		testkit.Eventually(t, "the reload to end", func() bool { return !p.reloading.Load() })
	}

	awaited("with nothing pending", false)
	p.landedChanges(t.Context(), 7, []string{"app/x.go"}, false)
	awaited("after a land", true)

	reload(1)
	fail()
	awaited("after a failed reload", false)

	if p.pendingReload.Load() == nil {
		t.Fatal("the failed reload dropped the pending one")
	}

	reload(2)
	awaited("during a retry", true)
	fail()
	awaited("after a failed retry", false)

	p.landedChanges(t.Context(), 8, []string{"app/x.go"}, false)
	awaited("after a later land", true)
}

func TestLandedChangesDropsSecondReload(t *testing.T) {
	t.Parallel()

	p, execs, _ := mainPatrol(t)
	log := logTo(t, p)
	p.reloading.Store(true)

	p.landedChanges(t.Context(), 7, []string{"app/x.go"}, true)

	if !strings.Contains(log(), "an update already waits") || execs.Load() != 0 || !p.reloading.Load() {
		t.Fatalf("log %q, %d execs, reloading %v", log(), execs.Load(), p.reloading.Load())
	}
}

func TestReloadWaitsForUserCommands(t *testing.T) {
	t.Parallel()

	for _, cmd := range []string{dispatch.CmdMerge, dispatch.CmdTag, dispatch.CmdRelease, dispatch.CmdStage, dispatch.CmdProd, dispatch.CmdRolloutRun,
		dispatch.CmdMRDraft, dispatch.CmdMRReviewers} {
		if !userCommand(cmd) {
			t.Errorf("%s is not a user command", cmd)
		}
	}

	p, execs := handPatrol(t, time.Hour)

	end, ok := p.userStarted("merge grp!4")
	if !ok {
		t.Fatal("an idle patrol refused a merge")
	}

	var ended atomic.Bool

	p.execFn = func(string, []string, []string) error {
		if !ended.Load() {
			t.Error("exec while a merge runs")
		}

		execs.Add(1)

		return nil
	}

	done := make(chan error, 1)

	go func() { done <- p.handOver(t.Context(), "") }()

	testkit.Eventually(t, "the action names the command", func() bool { return reloadAction(p).Detail == "waiting for merge grp!4" })

	if execs.Load() != 0 {
		t.Fatalf("%d execs while a merge runs", execs.Load())
	}

	ended.Store(true)
	end()

	if reloadEnd(t, done) == nil {
		t.Fatal("handOver returned nil after an exec that came back")
	}

	if execs.Load() != 1 {
		t.Fatalf("%d execs", execs.Load())
	}
}

func TestReloadWaitsForACommandStartedDuringItsWaits(t *testing.T) {
	t.Parallel()

	p, execs := handPatrol(t, time.Hour)
	p.cfg.JobHandoverWait = time.Minute
	release := make(chan struct{})

	noErr(t, p.sched.Add("go", func() time.Duration { return time.Hour }, func(context.Context) error {
		<-release

		return nil
	}))
	noErr(t, p.sched.RunNow("go"))

	done := make(chan error, 1)

	go func() { done <- p.handOver(t.Context(), "") }()

	testkit.Eventually(t, "the wait for the job", func() bool { return reloadAction(p).Detail == "waiting for go" })

	if execs.Load() != 0 {
		t.Fatal("exec while a Go job runs")
	}

	end, ok := p.userStarted("merge grp!4")
	if !ok {
		t.Fatal("a merge tapped while the update waits for a job was refused")
	}

	close(release)

	testkit.Eventually(t, "the wait for the command", func() bool { return reloadAction(p).Detail == "waiting for merge grp!4" })

	if execs.Load() != 0 {
		t.Fatalf("%d execs while a merge started during the wait still runs", execs.Load())
	}

	end()

	if reloadEnd(t, done) == nil {
		t.Fatal("handOver returned nil after an exec that came back")
	}

	if execs.Load() != 1 {
		t.Fatalf("%d execs", execs.Load())
	}

	// The exec came back: the gate opens again.
	end, ok = p.userStarted("merge grp!4")
	if !ok {
		t.Fatal("a failed update left the gate closed")
	}

	end()
}

func TestReloadKeepsQueuedDeliveries(t *testing.T) {
	t.Parallel()

	p, execs := handPatrol(t, time.Hour)
	ctx := t.Context()

	p.tell(ctx, "mechanic", "patrol.error: boom", bus.Topic{})

	_ = p.handOver(ctx, "")

	if execs.Load() != 1 {
		t.Fatalf("%d execs", execs.Load())
	}

	kind, msgs, err := p.areaRunner().NextRun(ctx, &area.Area{Agent: "mechanic"})
	if err != nil || kind != area.KindMessage || len(msgs) != 1 {
		t.Fatalf("next run after the handover: %q, %d messages, %v", kind, len(msgs), err)
	}
}

func TestReloadWaitingLogsOnChange(t *testing.T) {
	t.Parallel()

	p, _ := handPatrol(t, time.Hour)
	log := logTo(t, p)

	for range 3 {
		p.reloadWaiting("#1 checks")
	}

	if n := strings.Count(log(), "reload waiting for #1 checks"); n != 1 {
		t.Fatalf("%d lines for one reason, log %q", n, log())
	}

	p.reloadWaiting("the main lock")
	p.reloadWaiting("")
	p.reloadWaiting("#1 checks")

	if n := strings.Count(log(), "reload waiting for"); n != 3 {
		t.Fatalf("%d lines, want a line per change and one after the reset, log %q", n, log())
	}

	if reloadAction(p).Detail != "waiting for #1 checks" {
		t.Fatalf("detail %q", reloadAction(p).Detail)
	}
}

func TestStartExclusiveDropsSecondReload(t *testing.T) {
	t.Parallel()

	p, _ := handPatrol(t, time.Hour)
	p.reloading.Store(true)

	if exit := p.startExclusive(t.Context(), dispatch.CmdReload, ""); exit {
		t.Fatal("a dropped reload exited the loop")
	}

	if a := reloadAction(p); a.State != dashboard.ActionRunning {
		t.Fatalf("the waiting reload's action became %q", a.State)
	}
}

const unknownMigration = "99999999999999_ahead.sql"

func insertMigration(t *testing.T, p *Patrol, id string) {
	t.Helper()

	_, err := p.db.ExecContext(t.Context(), `INSERT INTO gorp_migrations (id, applied_at) VALUES (?, datetime('now'))`, id)
	noErr(t, err)
}

func TestCheckSchemaReloadsOnNewMigration(t *testing.T) {
	t.Parallel()

	p, execs, release := reloadingPatrol(t)
	logOnFail(t, p)

	defer close(release)

	p.checkSchema(t.Context())

	if p.reloadHolds() || execs.Load() != 0 {
		t.Fatal("checkSchema reloaded on a migrated database")
	}

	insertMigration(t, p, unknownMigration)
	p.checkSchema(t.Context())

	testkit.Eventually(t, "the exec", func() bool { return execs.Load() == 1 })

	if !p.reloadHolds() || !pendingIs(boardReload(p), 0, true) {
		t.Fatalf("pending %+v, board %+v, want #0 critical", p.pendingReload.Load(), boardReload(p))
	}
}

func TestCheckSchemaBaselineNoLoop(t *testing.T) {
	t.Parallel()

	p, execs, _ := mainPatrol(t)

	insertMigration(t, p, unknownMigration)
	p.noteSchemaAtStart(t.Context())
	p.checkSchema(t.Context())

	var problem bool

	p.board.View(func(b *dashboard.Board) { _, problem = b.Problems[failSchema] })

	if !problem {
		t.Fatal("no board problem for a database ahead at start")
	}

	if p.reloading.Load() || p.reloadHolds() || execs.Load() != 0 || p.pendingReload.Load() != nil {
		t.Fatalf("reloading %v, holds %v, %d execs for an id known at start", p.reloading.Load(), p.reloadHolds(), execs.Load())
	}
}

func schemaPause(p *Patrol) (delay time.Duration, next time.Time) {
	p.schemaMu.Lock()
	defer p.schemaMu.Unlock()

	return p.schemaDelay, p.schemaNext
}

// endSchemaPause makes the next schema reload due now.
func endSchemaPause(p *Patrol) {
	p.schemaMu.Lock()
	defer p.schemaMu.Unlock()

	p.schemaNext = time.Now()
}

// failBuilds has p's next n builds fail and counts every build.
func failBuilds(p *Patrol, n int32) (tries *atomic.Int32) {
	tries = &atomic.Int32{}
	build := p.buildFn
	p.buildFn = func(ctx context.Context, tmp string) error {
		if tries.Add(1) <= n {
			return errors.New("compile error")
		}

		return build(ctx, tmp)
	}

	return tries
}

func TestCheckSchemaRetriesFailedReload(t *testing.T) {
	t.Parallel()

	t.Run("builds on the retry", schemaRetryBuilds)
	t.Run("the migration goes", schemaRetryDropped)
}

func schemaRetryBuilds(t *testing.T) {
	t.Parallel()

	p, execs, release := reloadingPatrol(t)

	defer close(release)

	p.schemaRetry = time.Hour
	tries := failBuilds(p, 1)

	insertMigration(t, p, unknownMigration)
	p.checkSchema(t.Context())
	testkit.Eventually(t, "the failed reload to end", func() bool { return tries.Load() == 1 && !p.reloading.Load() })

	p.checkSchema(t.Context())

	if !p.reloadHolds() || p.reloading.Load() || tries.Load() != 1 {
		t.Fatalf("holds %v, reloading %v, %d builds before the delay", p.reloadHolds(), p.reloading.Load(), tries.Load())
	}

	endSchemaPause(p)
	p.checkSchema(t.Context())
	testkit.Eventually(t, "the exec", func() bool { return execs.Load() == 1 })

	if tries.Load() != 2 || !p.reloadHolds() {
		t.Fatalf("%d builds, holds %v", tries.Load(), p.reloadHolds())
	}
}

func schemaRetryDropped(t *testing.T) {
	t.Parallel()

	p, _, _ := mainPatrol(t)
	writeBin(t, p, "patrol", "running")
	tries := failBuilds(p, 100)
	log := logTo(t, p)

	const schemaErr = "no such column: hold"

	insertMigration(t, p, unknownMigration)
	p.checkSchema(t.Context())
	testkit.Eventually(t, "the failed reload to end", func() bool { return tries.Load() == 1 && !p.reloading.Load() })

	p.board.Errorf(t.Context(), "runner-tick", "runner: %s", schemaErr)

	if !p.reloadHolds() || strings.Contains(log(), schemaErr) {
		t.Fatalf("holds %v after the failed schema reload, log %q", p.reloadHolds(), log())
	}

	_, err := p.db.ExecContext(t.Context(), `DELETE FROM gorp_migrations WHERE id = ?`, unknownMigration)
	noErr(t, err)
	p.checkSchema(t.Context())

	if p.schemaPending() || p.reloadHolds() || p.reloading.Load() {
		t.Fatalf("pending %v, holds %v, reloading %v", p.schemaPending(), p.reloadHolds(), p.reloading.Load())
	}

	p.board.Errorf(t.Context(), "runner-tick", "runner: %s", schemaErr)

	if !strings.Contains(log(), schemaErr) {
		t.Fatalf("the schema error stays muted, log %q", log())
	}
}

func TestCheckSchemaRetryBacksOff(t *testing.T) {
	t.Parallel()

	p, _, _ := mainPatrol(t)
	writeBin(t, p, "patrol", "running")
	tries := failBuilds(p, 100)

	insertMigration(t, p, unknownMigration)

	var want int32

	for _, delay := range []time.Duration{30 * time.Second, time.Minute, 2 * time.Minute, 4 * time.Minute,
		8 * time.Minute, 10 * time.Minute, 10 * time.Minute} {
		want++

		p.checkSchema(t.Context())
		testkit.Eventually(t, "the failed reload to end", func() bool { return tries.Load() == want && !p.reloading.Load() })

		got, next := schemaPause(p)
		if got != delay || time.Until(next) <= delay/2 {
			t.Fatalf("delay %s, next in %s, want %s", got, time.Until(next), delay)
		}

		p.checkSchema(t.Context())

		if p.reloading.Load() || tries.Load() != want {
			t.Fatalf("a reload started before the delay: %d builds, want %d", tries.Load(), want)
		}

		endSchemaPause(p)
	}

	insertMigration(t, p, "99999999999999_later.sql")
	p.checkSchema(t.Context())
	testkit.Eventually(t, "the failed reload to end", func() bool { return tries.Load() == want+1 && !p.reloading.Load() })

	if got, _ := schemaPause(p); got != 30*time.Second {
		t.Fatalf("delay %s after a new id, want the base", got)
	}
}

var errStubExec = errors.New("stub exec")

// useAuth has p hand over the auth of a jira client seeded with auth.
func useAuth(p *Patrol, auth string) {
	client := jira.New(&jira.Config{})
	client.SetAuth(auth)

	p.SetAuthHandover(AuthHandover{Env: jira.HandoverEnv, Auth: client.Auth})
}

// readFd reads fd to EOF without taking ownership of it.
func readFd(t *testing.T, fd int) string {
	t.Helper()

	var got []byte

	buf := make([]byte, 512)

	for {
		n, err := unix.Read(fd, buf)
		if err != nil {
			t.Fatalf("read fd %d: %v", fd, err)
		}

		if n == 0 {
			return string(got)
		}

		got = append(got, buf[:n]...)
	}
}

// Not parallel: parallel tests are paused meanwhile, so none reuses the closed fd number.
//
//nolint:paralleltest // see above
func TestExecRunHandsOverJiraAuth(t *testing.T) {
	const auth = "Basic SECRET-RELOAD-AUTH"

	p, _ := handPatrol(t, time.Hour)
	useAuth(p, auth)

	fd := -1

	var before unix.Stat_t

	p.execFn = func(_ string, _, env []string) error {
		for _, kv := range env {
			if strings.Contains(kv, "SECRET-RELOAD-AUTH") {
				t.Errorf("env holds the auth: %q", kv)
			}

			if v, ok := strings.CutPrefix(kv, jira.HandoverEnv+"="); ok {
				fd, _ = strconv.Atoi(v)
			}
		}

		if fd < 0 {
			t.Fatalf("no %s in env %q", jira.HandoverEnv, env)
		}

		flags, err := unix.FcntlInt(uintptr(fd), unix.F_GETFD, 0)
		if err != nil || flags&unix.FD_CLOEXEC != 0 {
			t.Errorf("handover fd %d flags = %d, %v; want FD_CLOEXEC cleared", fd, flags, err)
		}

		if err := unix.Fstat(fd, &before); err != nil {
			t.Errorf("fstat of handover fd %d = %v", fd, err)
		}

		if got := readFd(t, fd); got != auth {
			t.Errorf("handover fd %d holds %q, want %q", fd, got, auth)
		}

		return errStubExec
	}

	if err := p.execRun(t.Context()); err == nil {
		t.Fatal("execRun returned nil after an exec that came back")
	}

	requireFdReleased(t, fd, &before)

	// A fork lock still read-held would hang this child.
	noErr(t, exec.CommandContext(t.Context(), "true").Run())
}

func TestExecRunDropsAwake(t *testing.T) {
	t.Parallel()

	p, _ := handPatrol(t, time.Hour)

	var held atomic.Bool

	keeper := awake.NewKeeper(func(int) (func(), error) {
		held.Store(true)

		return func() { held.Store(false) }, nil
	})
	p.runner = issueflow.Build(p.paths, p.tracker, p.sessions, &issueflow.Config{Awake: keeper})

	defer keeper.Hold()()

	var moduleDropped atomic.Bool

	m := osfeature.New(p, osfeature.Config{}).Module()
	m.Drop = func() func() {
		moduleDropped.Store(true)

		return func() { moduleDropped.Store(false) }
	}
	p.Use(m)

	p.execFn = func(string, []string, []string) error {
		if held.Load() || !moduleDropped.Load() {
			t.Error("held at the exec")
		}

		return errStubExec
	}

	_ = p.execRun(t.Context())

	if !held.Load() || moduleDropped.Load() {
		t.Fatal("not held after the failed exec")
	}

	p.runner.DropAwake()

	_ = p.execRun(t.Context())

	if held.Load() {
		t.Fatal("a failed exec in Low Power Mode took the hold back")
	}
}

func TestExecEndsHeldBuild(t *testing.T) {
	t.Parallel()

	h := proc.NewHost()
	defer h.HoldGroups()()

	held := proc.With(t.Context(), h)
	p, _ := handPatrol(t, time.Hour)
	started := filepath.Join(t.TempDir(), "started")
	returned := make(chan error, 1)

	go func() {
		returned <- proc.RunHeld(held, func(ctx context.Context) *exec.Cmd {
			return exec.CommandContext(ctx, "sh", "-c", `echo $$ > "$0.tmp" && mv "$0.tmp" "$0" && exec sleep 60`, started)
		})
	}()

	var pid int

	testkit.Eventually(t, "the build starts", func() bool {
		data, err := os.ReadFile(started)
		if err != nil {
			return false
		}

		pid, err = strconv.Atoi(strings.TrimSpace(string(data)))
		noErr(t, err)

		return true
	})

	p.execFn = func(string, []string, []string) error {
		if err := syscall.Kill(pid, 0); !errors.Is(err, syscall.ESRCH) {
			t.Errorf("signalling the held build at the exec: %v, want ESRCH", err)
		}

		return errStubExec
	}

	_ = p.execRun(held)

	if err := recv(t, "the held build returns", returned); !errors.Is(err, proc.ErrStopped) {
		t.Errorf("the held build returned %v, want ErrStopped", err)
	}

	if err := proc.RunHeld(held, func(ctx context.Context) *exec.Cmd { return exec.CommandContext(ctx, "true") }); err != nil {
		t.Errorf("a command after the failed exec = %v", err)
	}
}

func TestStoppedBuildNoReloadFailed(t *testing.T) {
	t.Parallel()

	p, _, _ := mainPatrol(t)
	writeBin(t, p, "patrol", "running")

	p.buildRev = rootGit(t, p, "rev-parse", "HEAD")
	rootGit(t, p, "commit", "-q", "--allow-empty", "-m", "fix the reload")
	sha := rootGit(t, p, "rev-parse", "HEAD")
	p.runner = issueflow.Build(p.paths, p.tracker, p.sessions, &issueflow.Config{StepTimeout: time.Hour, Lands: builtLands{built: p.runsLanded}})

	landed := landBreakage(t, p, sha)
	p.buildFn = func(context.Context, string) error { return fmt.Errorf("go: %w: build failed", proc.ErrStopped) }

	if err := p.reload(t.Context()); !errors.Is(err, proc.ErrStopped) {
		t.Fatalf("reload: %v, want ErrStopped", err)
	}

	wantIssue(t, p, landed, tracker.StateLanded, "")
}

func TestReloadCutByStopRaisesNothing(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name   string
		cut    func(t *testing.T, p *Patrol, ctx context.Context, cancel func())
		raises bool
	}{
		{"step wait", func(t *testing.T, p *Patrol, ctx context.Context, cancel func()) {
			t.Helper()

			openChecks(t, p)

			done := reloadInBackground(ctx, p)

			testkit.Eventually(t, "the step wait", func() bool { return strings.HasPrefix(reloadAction(p).Detail, "waiting for #") })
			cancel()
			recv(t, "the reload ends", done)
		}, false},
		{"main lock wait", func(t *testing.T, p *Patrol, ctx context.Context, cancel func()) {
			t.Helper()

			_, step := openChecks(t, p)
			done := reloadInBackground(ctx, p)

			testkit.Eventually(t, "the step wait", func() bool { return strings.HasPrefix(reloadAction(p).Detail, "waiting for #") })

			land, err := issueflow.LockMain(p.paths.Work)
			noErr(t, err)

			defer land()

			endChecks(t, p, step)
			testkit.Eventually(t, "the main lock wait", func() bool { return reloadAction(p).Detail == "waiting for the main lock" })
			cancel()
			recv(t, "the reload ends", done)
		}, false},
		{"stopped build", func(_ *testing.T, p *Patrol, ctx context.Context, _ func()) {
			p.buildFn = func(context.Context, string) error { return fmt.Errorf("go: %w", proc.ErrStopped) }
			p.runExclusive(ctx, dispatch.CmdReload, "")
		}, false},
		{"failed build", func(_ *testing.T, p *Patrol, ctx context.Context, _ func()) {
			p.buildFn = func(context.Context, string) error { return errors.New("compile error") }
			p.runExclusive(ctx, dispatch.CmdReload, "")
		}, true},
		{"build timeout", func(_ *testing.T, p *Patrol, ctx context.Context, _ func()) {
			p.cfg.BuildTimeout = 200 * time.Millisecond
			p.buildFn = func(ctx context.Context, _ string) error {
				<-ctx.Done()

				return ctx.Err()
			}
			p.runExclusive(ctx, dispatch.CmdReload, "")
		}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			p, _, _ := mainPatrol(t)
			writeBin(t, p, "patrol", "running")
			p.board.SetJournal(p.db)
			log := logTo(t, p)

			notes := filepath.Join(t.TempDir(), "notes")
			fake := filepath.Join(t.TempDir(), "cmux")
			noErr(t, os.WriteFile(fake, []byte("#!/bin/sh\necho \"$@\" >>'"+notes+"'\n"), 0o755))

			ctx, cancel := context.WithCancel(cmux.WithBinary(t.Context(), fake))
			defer cancel()

			tc.cut(t, p, ctx, cancel)

			problem := callProblem(p, "command:"+dispatch.CmdReload)
			_, err := os.Stat(notes)
			notified := err == nil
			logged := strings.Contains(log(), "ERROR")

			if tc.raises {
				if problem == nil || !logged || errorEvents(t, p) == 0 {
					t.Fatalf("problem %v, ERROR logged %v, %d patrol.error events", problem, logged, errorEvents(t, p))
				}

				return
			}

			if problem != nil || callProblem(p, failUpdate) != nil || logged || notified || errorEvents(t, p) != 0 {
				t.Fatalf("problem %v, update %v, ERROR logged %v, notified %v, %d patrol.error events",
					problem, callProblem(p, failUpdate), logged, notified, errorEvents(t, p))
			}
		})
	}
}

// reloadInBackground runs an exclusive reload and closes the channel when it returns.
func reloadInBackground(ctx context.Context, p *Patrol) <-chan struct{} {
	done := make(chan struct{})

	go func() {
		defer close(done)

		p.runExclusive(ctx, dispatch.CmdReload, "")
	}()

	return done
}

// requireFdReleased accepts a closed fd or one reopened onto another file (other dev/ino).
func requireFdReleased(t *testing.T, fd int, before *unix.Stat_t) {
	t.Helper()

	var st unix.Stat_t

	err := unix.Fstat(fd, &st)
	if err != nil && !errors.Is(err, unix.EBADF) {
		t.Fatalf("fstat of handover fd %d after the failed exec = %v, want EBADF or another file", fd, err)
	}

	if err == nil && st.Dev == before.Dev && st.Ino == before.Ino {
		t.Fatalf("handover fd %d still open on dev %d ino %d (mode %#o) after the failed exec",
			fd, st.Dev, st.Ino, st.Mode)
	}
}

func TestExecRunNoAuthKeepsEnv(t *testing.T) {
	t.Parallel()

	p, _ := handPatrol(t, time.Hour)
	useAuth(p, "")

	var got, want []string

	p.execFn = func(_ string, _, env []string) error {
		got, want = env, append(os.Environ(), reloadedEnv+"=1")

		return errStubExec
	}

	_ = p.execRun(t.Context())

	if !slices.Equal(got, want) {
		t.Fatalf("env = %v, want os.Environ plus %s=1", got, reloadedEnv)
	}
}

// landBreakage files an issue triaged as a breakage and lands it as sha.
func landBreakage(t *testing.T, p *Patrol, sha string) int64 {
	t.Helper()

	ctx := t.Context()

	id, err := p.tracker.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "reload fails"})
	noErr(t, err)

	st, err := p.tracker.StartStep(ctx, id, tracker.StepTriage, tracker.RoleSteward, tracker.Tier{Model: "sonnet"})
	noErr(t, err)
	_, err = p.tracker.EndStep(ctx, st.ID, &tracker.End{Result: tracker.ResAccept, Output: tracker.Output{Report: "take it"}})
	noErr(t, err)
	noErr(t, p.tracker.SetLevel(ctx, id, tracker.RoleSteward, "breakage", "triage"))
	noErr(t, p.tracker.PutGroom(ctx, id, tracker.RoleLead, &tracker.Groom{Cause: "c", Size: tracker.SizeS, DoneWhen: []tracker.DoneLine{{Text: "builds"}},
		Fix: []tracker.Fix{{Path: "docs/c.md", Change: "edit"}}}))
	noErr(t, p.tracker.SetState(ctx, id, tracker.RolePatrol, tracker.StateWorking, tracker.Waiting{}))
	noErr(t, p.tracker.SetLanded(ctx, id, sha))

	return id
}

func wantIssue(t *testing.T, p *Patrol, id int64, state tracker.State, failure string) {
	t.Helper()

	i, err := p.tracker.Get(t.Context(), id)
	noErr(t, err)

	got, err := p.tracker.BuildFailure(t.Context(), id)
	noErr(t, err)

	if i.State != state || !strings.Contains(got, failure) || failure == "" && got != "" {
		t.Fatalf("#%d is %s with build failure %q, want %s with %q", id, i.State, got, state, failure)
	}
}

func TestFailedBuildReturnsBreakage(t *testing.T) {
	t.Parallel()

	p, _, _ := mainPatrol(t)
	writeBin(t, p, "patrol", "running")

	p.buildRev = rootGit(t, p, "rev-parse", "HEAD")
	rootGit(t, p, "commit", "-q", "--allow-empty", "-m", "fix the reload")
	sha := rootGit(t, p, "rev-parse", "HEAD")
	p.runner = issueflow.Build(p.paths, p.tracker, p.sessions, &issueflow.Config{StepTimeout: time.Hour, Lands: builtLands{built: p.runsLanded}})

	failed := landBreakage(t, p, sha)
	builds := p.buildFn
	p.buildFn = func(context.Context, string) error { return errors.New("compile error") }

	if err := p.reload(t.Context()); err == nil {
		t.Fatal("reload returned nil after a failed build")
	}

	wantIssue(t, p, failed, tracker.StateWorking, "compile error")

	stopped := landBreakage(t, p, sha)
	p.buildFn = builds
	p.stopping.Store(true)

	if err := p.reload(t.Context()); !errors.Is(err, ErrStopping) {
		t.Fatalf("reload: %v, want ErrStopping", err)
	}

	wantIssue(t, p, stopped, tracker.StateLanded, "")

	p.stopping.Store(false)
	p.rolledBack = "areas: unknown agent"
	p.reportRollback(t.Context())

	wantIssue(t, p, stopped, tracker.StateWorking, "areas: unknown agent")
}

func TestBuiltByRunningCommit(t *testing.T) {
	t.Parallel()

	p, _, _ := mainPatrol(t)
	base := rootGit(t, p, "rev-parse", "HEAD")
	rootGit(t, p, "commit", "-q", "--allow-empty", "-m", "later")
	later := rootGit(t, p, "rev-parse", "HEAD")
	ctx := t.Context()

	p.buildRev = base

	if !p.runsLanded(ctx, &tracker.Item{SHA: base}) || p.runsLanded(ctx, &tracker.Item{SHA: later}) {
		t.Fatal("a build of base runs base and not the later commit")
	}

	p.buildRev = later

	// A short sha, as a land stores it: proc caches only full ones.
	host := proc.From(ctx)
	calls := 0

	defer host.TraceGit(func(_ string, args []string) {
		if args[0] == "merge-base" {
			calls++
		}
	})()

	hctx := proc.With(ctx, host)
	for range 2 {
		if !p.runsLanded(hctx, &tracker.Item{SHA: base[:10]}) {
			t.Fatal("a build of the later commit lacks its ancestor")
		}
	}

	if calls != 1 {
		t.Fatalf("asked git %d times for one commit and build", calls)
	}

	id := landBreakage(t, p, issueflow.LocalSHAPrefix+"abc")
	i, err := p.tracker.Get(ctx, id)
	noErr(t, err)

	for _, c := range []struct {
		started    time.Time
		rolledBack string
		want       bool
	}{
		{time.Now().Add(-time.Hour), "", false},
		{time.Now().Add(time.Hour), "", true},
		{time.Now().Add(time.Hour), "areas: unknown agent", false},
	} {
		p.started, p.rolledBack = c.started, c.rolledBack

		if got := p.runsLanded(ctx, &i); got != c.want {
			t.Errorf("local land, start %v, rolled back %q: built %v, want %v", c.started, c.rolledBack, got, c.want)
		}
	}
}

// keyBuild is a build stub in bin/ whose `config check [-f FILE]` accepts only a config holding key at its root.
func keyBuild(key, name string) string {
	return "#!/bin/sh\n# " + name + "\nf=\"${0%/*}/../config.yml\"\n[ \"$3\" = -f ] && f=$4\n[ \"$1\" = config ] || exit 0\n" +
		"grep -q '^" + key + ":' \"$f\"\n"
}

// renamePatrol is mainPatrol whose running bin/patrol accepts only the key old in config.yml, which holds it, and an
// issue's landed config.yml renaming it to new stays open; newKey is the key the reload's build accepts.
func renamePatrol(t *testing.T, newKey string) (p *Patrol, execs *atomic.Int32, cfg, bin string) {
	t.Helper()

	p, execs, _ = mainPatrol(t)
	p.SetProposals(proposal.New(p.db), func(*proposal.Proposal) proposal.Hooks { return proposal.Hooks{} })
	cfg = filepath.Join(p.paths.Root, proposal.ConfigFile)
	bin = writeBin(t, p, "patrol", keyBuild("old", "running"))

	noErr(t, os.WriteFile(cfg, []byte("old: 1\n"), 0o600))

	_, err := p.proposals.Add(t.Context(), &proposal.Draft{Author: "coder", Issue: 7, Target: proposal.Plain,
		Root: p.paths.Root, Path: proposal.ConfigFile, Why: "rename", Data: []byte("new: 1\n")})
	noErr(t, err)
	noErr(t, p.proposals.Landed(t.Context(), 7, "abc"))

	p.buildFn = func(_ context.Context, tmp string) error {
		return os.WriteFile(tmp, []byte(keyBuild(newKey, "new build")), 0o755)
	}

	return p, execs, cfg, bin
}

// wantPending fails unless config.yml, bin/patrol and the landed proposal are as before the reload.
func wantPending(t *testing.T, p *Patrol, cfg, bin string) {
	t.Helper()

	list, err := p.proposals.List(t.Context(), proposal.Filter{Issue: 7, States: []proposal.State{proposal.Open}})
	noErr(t, err)

	if got := readBin(t, cfg); got != "old: 1\n" || !strings.Contains(readBin(t, bin), "# running") || len(list) != 1 {
		t.Fatalf("config.yml %q, bin/patrol %q, open %d; want all as before", got, readBin(t, bin), len(list))
	}
}

func TestReloadWritesPendingRenamedConfig(t *testing.T) {
	t.Parallel()

	p, execs, cfg, bin := renamePatrol(t, "new")

	// The stub exec returns, so the reload ends with its error.
	_ = p.reload(t.Context())

	list, err := p.proposals.List(t.Context(), proposal.Filter{Issue: 7, States: []proposal.State{proposal.Applied}})
	noErr(t, err)

	if got := readBin(t, cfg); got != "new: 1\n" || len(list) != 1 {
		t.Fatalf("config.yml %q, proposals %+v; want the landed file written and applied", got, list)
	}

	if !strings.Contains(readBin(t, bin), "# new build") || execs.Load() != 1 {
		t.Fatalf("bin/patrol %q after %d execs; want the new build", readBin(t, bin), execs.Load())
	}

	wantNoStaged(t, bin)
}

func TestReloadKeepsPendingConfig(t *testing.T) {
	t.Parallel()

	t.Run("new build refuses it", func(t *testing.T) {
		t.Parallel()

		p, execs, cfg, bin := renamePatrol(t, "other")

		if err := p.reload(t.Context()); !errors.Is(err, errConfigCheck) || execs.Load() != 0 {
			t.Fatalf("reload: %v after %d execs; want errConfigCheck", err, execs.Load())
		}

		wantPending(t, p, cfg, bin)
	})

	t.Run("stopped during the wait", func(t *testing.T) {
		t.Parallel()

		p, execs, cfg, bin := renamePatrol(t, "new")
		_, _ = openChecks(t, p)
		done := make(chan error, 1)

		go func() { done <- p.reload(t.Context()) }()

		testkit.Eventually(t, "the reload waits for the step", func() bool { return strings.HasPrefix(reloadAction(p).Detail, "waiting for #") })

		if exit := p.startExclusive(t.Context(), dispatch.CmdStop, ""); exit {
			t.Fatal("stop exited the loop")
		}

		if err := reloadEnd(t, done); !errors.Is(err, ErrStopping) || execs.Load() != 0 {
			t.Fatalf("reload: %v after %d execs; want ErrStopping", err, execs.Load())
		}

		wantPending(t, p, cfg, bin)
	})
}
