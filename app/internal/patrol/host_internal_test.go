package patrol

import (
	"context"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"patrol/features/docker"
	"patrol/internal/checks"
	"patrol/internal/dashboard"
	"patrol/internal/devkube"
	"patrol/internal/dispatch"
	"patrol/internal/features"
	"patrol/internal/issueflow"
	"patrol/internal/paths"
	"patrol/internal/repocfg"
	"patrol/internal/roles/rolestest"
	"patrol/internal/scheduler"
	"patrol/internal/session"
	"patrol/internal/standby"
	"patrol/internal/store/storetest"
	"patrol/internal/tasks"
	"patrol/internal/tracker"
	"patrol/internal/web"
)

const (
	featDocker = "docker"
	featKind   = "kind"
)

// vmDocker answers `vm start` and `vm stop`, which flip the file the docker check reads.
type vmDocker struct {
	mu    sync.Mutex
	dir   string
	up    bool
	calls []string
	// afterStop runs once docker is down, before vm stop returns.
	afterStop func(ctx context.Context)
}

func (f *vmDocker) exec(ctx context.Context, argv []string) ([]byte, error) {
	line := strings.Join(argv, " ")

	f.mu.Lock()
	f.calls = append(f.calls, line)

	switch line {
	case "vm start":
		f.up = true
	case "vm stop":
		f.up = false
	}

	f.syncLocked()
	f.mu.Unlock()

	if line == "vm stop" && f.afterStop != nil {
		f.afterStop(ctx)
	}

	return nil, nil
}

func (f *vmDocker) set(up bool) {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.up = up
	f.syncLocked()
}

func (f *vmDocker) syncLocked() {
	path := filepath.Join(f.dir, "docker-up")
	if f.up {
		_ = os.WriteFile(path, nil, 0o600)
	} else {
		_ = os.Remove(path)
	}
}

func (f *vmDocker) dockerCalls() int {
	f.mu.Lock()
	defer f.mu.Unlock()

	n := 0

	for _, c := range f.calls {
		if strings.HasPrefix(c, "docker ") {
			n++
		}
	}

	return n
}

// dockerCheck is the docker check, reading the file the fake keeps.
func dockerCheck(t *testing.T, dir string) *checks.Registry {
	t.Helper()

	c := checks.Config{"docker": {Type: checks.TypeCmd, Run: []string{"test", "-e", filepath.Join(dir, "docker-up")}, Every: time.Minute}}
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}

	return checks.NewRegistry(&c, dir)
}

// hostPatrol has A-1 holding kind-dev/core with B-2 queued, a tracker with a runner that says every worktree uses docker,
// and the docker module used with docker powered by the section edit makes.
func hostPatrol(t *testing.T, planner bool, edit func(*standby.Config)) (*Patrol, *vmDocker) {
	t.Helper()

	dir := t.TempDir()
	pp := &paths.Paths{Root: dir, Work: filepath.Join(dir, "_work"), Run: filepath.Join(dir, ".run"), DB: filepath.Join(dir, "patrol.db")}

	db, err := storetest.Open(t, pp)
	if err != nil {
		t.Fatal(err)
	}

	sessions := session.New(pp, db).WithRoles(rolestest.Must())
	cfg := standby.DefaultConfig()
	cfg.Start, cfg.Stop = []string{"vm", "start"}, []string{"vm", "stop"}
	cfg.Retry = time.Hour

	if edit != nil {
		edit(cfg)
	}

	f := &vmDocker{dir: dir}
	p := &Patrol{
		manifest: testManifest(),
		db:       db, sessions: sessions, tasks: tasks.New(pp, db, sessions, nil, nil), paths: pp, tracker: tracker.New(db),
		board: dashboard.NewKeeper(filepath.Join(dir, "patrol.json"), testManifest(), jobSpecsOf(testManifest(), []features.Module{docker.Declaration()})),
		sched: scheduler.New(t.Context()), standby: cfg,
		cfg: &Config{Tuning: *DefaultTuning(), Jobs: map[string]JobConfig{dispatch.JobPower: {Every: 30 * time.Second}},
			Features: docker.WithPower(DefaultFeatures(testManifest()), cfg, nil)},
		reg: dockerCheck(t, dir),
	}
	p.runner = issueflow.Build(pp, p.tracker, sessions, &issueflow.Config{
		Steps: dockerSteps{waits: cfg.Waits},
	})
	p.Use(docker.New(p, docker.Config{Standby: cfg, Exec: f.exec}).Module())

	seedLeases(t, p, planner)

	return p, f
}

// usedJob is the run of the used module's job id.
func usedJob(t *testing.T, p *Patrol, id string) func(context.Context) error {
	t.Helper()

	for i := range p.outer {
		for k := range p.outer[i].Jobs {
			if j := &p.outer[i].Jobs[k]; j.ID == id {
				return j.Run
			}
		}
	}

	t.Fatalf("no used module runs %s", id)

	return nil
}

// skipRepo is a repositories section whose repo grp/skip runs without waiting for docker.
func skipRepo() repocfg.Config {
	return repocfg.Config{"grp/skip": {Docker: repocfg.Docker{Without: true}}}
}

// seedLeases gives A-1 the lease on kind-dev/core, its planner alive when planner, and B-2 a place in the queue.
func seedLeases(t *testing.T, p *Patrol, planner bool) {
	t.Helper()

	for _, k := range []string{"A-1", "B-2"} {
		if _, err := p.db.ExecContext(t.Context(), `INSERT INTO task (key, stage) VALUES (?, 'parts')`, k); err != nil {
			t.Fatal(err)
		}
	}

	if planner {
		s := &session.Session{Name: "A-1", Kind: session.KindPlanner, State: session.StateRunning, PID: fakeClaude(t, filepath.Dir(p.paths.DB))}
		if err := p.sessions.Put(t.Context(), s); err != nil {
			t.Fatal(err)
		}
	}

	claim := func(task string) {
		c := &devkube.Claim{Context: "kind-dev", Namespace: "core", Task: task, Worktree: "/w/" + task, Session: task}
		if _, err := devkube.NewLeases(p.db, p.devkube).Take(t.Context(), c, func(devkube.Lease) string { return "" }); err != nil {
			t.Fatal(err)
		}
	}

	claim("A-1")
	claim("B-2")
}

func filePart(t *testing.T, p *Patrol, repo, name string) tracker.Item {
	t.Helper()

	ids, err := p.tracker.FileParts(t.Context(), "T-"+name, "planner", []tracker.PartSpec{{Name: name, Repo: repo, Branch: "T-" + name + "-" + name,
		Title: "Part " + name, Items: []string{"add " + name}, DoneWhen: []string{name + " exists"}, Size: tracker.SizeS}})
	if err != nil {
		t.Fatal(err)
	}

	if err = p.tracker.SetState(t.Context(), ids[0], tracker.RolePatrol, tracker.StateWorking, tracker.Waiting{}); err != nil {
		t.Fatal(err)
	}

	i, err := p.tracker.Get(t.Context(), ids[0])
	if err != nil {
		t.Fatal(err)
	}

	return i
}

func tasksOf(items []tracker.Item) []string {
	out := make([]string, 0, len(items))
	for i := range items {
		out = append(out, items[i].Task)
	}

	slices.Sort(out)

	return out
}

func TestLeaseNeeds(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	p, _ := hostPatrol(t, true, nil)

	if n := p.LeaseNeeds(ctx, "dev"); !slices.Equal(n, []string{"devkube core"}) {
		t.Fatalf("a live lease: needs %q", n)
	}

	if n := p.LeaseNeeds(ctx, "other"); len(n) != 0 {
		t.Errorf("a lease of another context is a need: %q", n)
	}

	if _, err := p.db.ExecContext(ctx, `UPDATE devkube_lease SET started_at = ?`, time.Now().Add(-25*time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}

	if n := p.LeaseNeeds(ctx, "dev"); len(n) != 0 {
		t.Errorf("a lease past LeaseMaxAge is a need: %q", n)
	}

	if _, err := p.db.ExecContext(ctx, `DELETE FROM devkube_lease`); err != nil {
		t.Fatal(err)
	}

	if n := p.LeaseNeeds(ctx, "dev"); len(n) != 0 {
		t.Errorf("a free queued namespace is a need: %q", n)
	}

	stale, _ := hostPatrol(t, false, nil)
	if n := stale.LeaseNeeds(ctx, "dev"); len(n) != 0 {
		t.Errorf("a lease whose planner ended is a need: %q", n)
	}
}

func TestDockerStepsAndWaitingParts(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	p, _ := hostPatrol(t, true, func(c *standby.Config) { c.Repositories = skipRepo() })

	code := filePart(t, p, "grp/svc", "api")
	if _, err := p.tracker.StartStep(ctx, code.ID, tracker.StepCode, tracker.RoleCoder, tracker.Tier{}); err != nil {
		t.Fatal(err)
	}

	skip := filePart(t, p, "grp/skip", "ui")
	if _, err := p.tracker.StartStep(ctx, skip.ID, tracker.StepCode, tracker.RoleCoder, tracker.Tier{}); err != nil {
		t.Fatal(err)
	}

	for repo, name := range map[string]string{"grp/held": "db", "grp/skip": "web"} {
		held := filePart(t, p, repo, name)
		if err := p.tracker.SetState(ctx, held.ID, tracker.RolePatrol, tracker.StateWaiting,
			tracker.Waiting{Reason: tracker.WaitFeature, Ref: featDocker}); err != nil {
			t.Fatal(err)
		}
	}

	if got := tasksOf(p.DockerSteps(ctx)); !slices.Equal(got, []string{"T-api"}) {
		t.Errorf("docker steps of %q, want the api part's alone, none for a repo in without", got)
	}

	if got := tasksOf(p.WaitingParts(ctx, featDocker)); !slices.Equal(got, []string{"T-db"}) {
		t.Errorf("parts waiting for docker %q, want the db part's alone, none for a repo in without", got)
	}

	if got := p.WaitingParts(ctx, featKind); len(got) != 0 {
		t.Errorf("parts waiting for kind %q, want none", tasksOf(got))
	}
}

// checkMidStop reads the checks down after vm stop and expects docker asleep, held by no check, its usage jobs silent.
func checkMidStop(ctx context.Context, t *testing.T, p *Patrol, f *vmDocker, now time.Time) {
	t.Helper()

	before := f.dockerCalls()

	if _, err := p.reg.Run(ctx, now, true); err != nil {
		t.Error(err)
	}

	noErr(t, p.applyChecks(ctx, now))

	p.pauseMu.Lock()
	s := p.feat[featDocker]
	p.pauseMu.Unlock()

	if p.ready(featDocker) || !s.Asleep || s.Holder != "" {
		t.Errorf("mid-stop: ready %v, state %+v, want asleep with no holder", p.ready(featDocker), s)
	}

	noErr(t, usedJob(t, p, "docker-usage")(ctx))
	noErr(t, usedJob(t, p, "docker-disk")(ctx))

	if got := f.dockerCalls(); got != before {
		t.Errorf("mid-stop: %d docker calls from the usage jobs, want none", got-before)
	}

	p.board.View(func(b *dashboard.Board) {
		if slices.ContainsFunc(b.Features, func(r web.FeatureRow) bool { return r.Name == featDocker && r.Holder != "" }) {
			t.Error("mid-stop: docker row has a holder")
		}
	})

	if c, ok := p.board.Cause("check:check docker"); ok {
		t.Errorf("mid-stop: cause %+v for docker", c)
	}
}

// TestPowerStopReadsAsleepMidStop: while the power job stops docker, its check reads down and the feature is asleep.
func TestPowerStopReadsAsleepMidStop(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	p, f := hostPatrol(t, false, nil)
	log := filepath.Join(t.TempDir(), "patrol.log")
	p.board.SetLog(log)

	f.set(true)

	if _, err := p.reg.Run(ctx, time.Now(), true); err != nil {
		t.Fatal(err)
	}

	noErr(t, standby.NewStore(p.db).Set(ctx, featDocker, true, "test"))
	noErr(t, standby.NewStore(p.db).Need(ctx, featDocker, time.Now().Add(-time.Hour)))

	seen := false
	f.afterStop = func(ctx context.Context) {
		seen = true

		checkMidStop(ctx, t, p, f, time.Now())
	}

	noErr(t, usedJob(t, p, dispatch.JobPower)(ctx))

	if !seen {
		t.Fatal("vm stop never ran")
	}

	if got := logged(t, log); strings.Contains(got, "not ready (docker)") {
		t.Errorf("log holds a not ready line:\n%s", got)
	}

	if got := p.asleep(ctx); len(got) != 1 || got[featDocker].IsZero() {
		t.Errorf("asleep after the stop %v, want docker alone, from its stored sleep", got)
	}
}

// TestPowerFailedStopLeavesDockerAwake: a stop that never settles marks nothing asleep.
func TestPowerFailedStopLeavesDockerAwake(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	p, f := hostPatrol(t, false, func(c *standby.Config) { c.StartWait = 50 * time.Millisecond })

	f.set(true)

	if _, err := p.reg.Run(ctx, time.Now(), true); err != nil {
		t.Fatal(err)
	}

	store := standby.NewStore(p.db)
	noErr(t, store.Set(ctx, featDocker, true, "test"))
	noErr(t, store.Need(ctx, featDocker, time.Now().Add(-time.Hour)))

	// The stop runs nothing that ends docker, so it fails at start_wait.
	p.cfg.Features[featDocker].Power.Stop = []string{"vm", "noop"}

	noErr(t, usedJob(t, p, dispatch.JobPower)(ctx))

	p.pauseMu.Lock()
	s := p.feat[featDocker]
	p.pauseMu.Unlock()

	if got := p.asleep(ctx); len(got) != 0 || s.Asleep {
		t.Errorf("after a failed stop: asleep %v, state %+v, want none and awake", got, s)
	}

	rows, err := store.Rows(ctx, []string{featDocker})
	if err != nil {
		t.Fatal(err)
	}

	if row := rows[featDocker]; row.Error == "" || !row.SleptAt.IsZero() {
		t.Errorf("after a failed stop: error %q, slept %v, want the error and no sleep", row.Error, row.SleptAt)
	}
}

func TestUseReplacesByName(t *testing.T) {
	t.Parallel()

	early, late := time.Unix(1000, 0), time.Unix(2000, 0)
	asleep := func(at time.Time) func(context.Context) map[string]time.Time {
		return func(context.Context) map[string]time.Time { return map[string]time.Time{"docker": at, "kind": late} }
	}

	p := &Patrol{manifest: testManifest(), cfg: &Config{Tuning: *DefaultTuning()}}
	p.Use(features.Module{Name: "docker", Asleep: asleep(late)})
	p.Use(features.Module{Name: "docker", Asleep: asleep(early)})

	if len(p.outer) != 1 {
		t.Fatalf("%d modules used, want the second to replace the first", len(p.outer))
	}

	p.Use(features.Module{Name: "kind", Asleep: func(context.Context) map[string]time.Time { return map[string]time.Time{"kind": early} }})

	want := map[string]time.Time{"docker": early, "kind": early}
	if got := p.asleep(t.Context()); !maps.Equal(got, want) {
		t.Errorf("asleep %v, want %v: the earliest sleep of each feature", got, want)
	}
}

func TestUseKeepsCoreRun(t *testing.T) {
	t.Parallel()

	var ran string

	p := &Patrol{manifest: testManifest(), cfg: &Config{Tuning: *DefaultTuning()}, jobs: map[string]*scheduledJob{dispatch.JobJiraTasks: {name: dispatch.JobJiraTasks,
		run: func(context.Context) error {
			ran = "core"

			return nil
		}}}}
	spec := features.JobSpec{ID: dispatch.JobJiraTasks}

	p.Use(features.Module{Name: "jira", Jobs: []features.Job{{JobSpec: spec}}})

	if j := p.jobs[dispatch.JobJiraTasks]; j.run == nil || j.run(t.Context()) != nil || ran != "core" {
		t.Fatalf("after a declaration without a run the job ran %q, want the core's run kept", ran)
	}

	p.Use(features.Module{Name: "jira", Jobs: []features.Job{{JobSpec: spec,
		Run: func(context.Context) error {
			ran = "module"

			return nil
		}}}})

	noErr(t, p.jobs[dispatch.JobJiraTasks].run(t.Context()))

	if ran != "module" {
		t.Errorf("after a module with a run the job ran %q, want the module's", ran)
	}
}
