package docker

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"patrol/internal/checks"
	"patrol/internal/features"
	"patrol/internal/paths"
	"patrol/internal/standby"
	"patrol/internal/store/storetest"
	"patrol/internal/tracker"
	"patrol/sdk"
	"patrol/sdk/sdktest"
)

var errExec = errors.New("exec failed")

const (
	featDocker = Name
	featKind   = "kind"
)

// fakeHost is the core the module reads: the database and the checks are real, the rest is what a test sets.
type fakeHost struct {
	db       *sql.DB
	features map[string]features.Feature
	reg      *checks.Registry

	mu       sync.Mutex
	ready    map[string]bool // a feature it lacks is ready
	problems map[string]string
	pushes   int
	pushed   [][]string // the keys of each Push
	ran      []string
	applied  int
	forced   atomic.Int32

	steps   []tracker.Item
	waiting map[string][]tracker.Item
	leases  []string
	work    string
}

func (h *fakeHost) WorkDir() string { return h.work }

func (h *fakeHost) Store(string) *sdk.Store {
	if h.db == nil {
		return nil
	}

	return sdktest.OwnStore("test", h.db)
}
func (h *fakeHost) Features() map[string]features.Feature { return h.features }
func (h *fakeHost) CheckRegistry() *checks.Registry       { return h.reg }

func (h *fakeHost) Ready(feature string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()

	r, ok := h.ready[feature]

	return !ok || r
}

func (h *fakeHost) Failf(_ context.Context, key, format string, args ...any) {
	h.mu.Lock()
	defer h.mu.Unlock()

	h.problems[key] = fmt.Sprintf(format, args...)
}

func (h *fakeHost) Dismiss(key string) {
	h.mu.Lock()
	defer h.mu.Unlock()

	delete(h.problems, key)
}

func (h *fakeHost) Push(keys ...string) {
	h.mu.Lock()
	defer h.mu.Unlock()

	h.pushes++
	h.pushed = append(h.pushed, keys)
}

func (h *fakeHost) RunNow(ids ...string) {
	h.mu.Lock()
	defer h.mu.Unlock()

	h.ran = append(h.ran, ids...)
}

func (h *fakeHost) ForceChecks() { h.forced.Add(1) }

func (h *fakeHost) ApplyChecks(context.Context, time.Time) error {
	h.mu.Lock()
	defer h.mu.Unlock()

	h.applied++

	return nil
}

func (h *fakeHost) DockerSteps(context.Context) []tracker.Item { return h.steps }

func (h *fakeHost) WaitingParts(_ context.Context, feature string) []tracker.Item {
	return h.waiting[feature]
}

func (h *fakeHost) LeaseNeeds(context.Context, string) []string { return h.leases }

func (h *fakeHost) problem(key string) string {
	h.mu.Lock()
	defer h.mu.Unlock()

	return h.problems[key]
}

func (h *fakeHost) jobsRan() []string {
	h.mu.Lock()
	defer h.mu.Unlock()

	return slices.Clone(h.ran)
}

func (h *fakeHost) setReady(feature string, ready bool) {
	h.mu.Lock()
	defer h.mu.Unlock()

	h.ready[feature] = ready
}

// fakeDocker answers the argv the module runs; vm start and stop flip docker, docker start and stop the kind nodes. The
// docker and kind checks read the files it keeps: docker-up while docker answers, kind-up while every kind node runs.
type fakeDocker struct {
	mu         sync.Mutex
	dir        string
	calls      []string
	up         bool
	containers string
	psErr      bool
	startErr   bool
	// startLag leaves docker down after vm start, so the start never settles.
	startLag bool
	kind     string
	// ps is the reply of the container list; docker kill drops its row and its line of containers.
	ps string
}

func (f *fakeDocker) exec(_ context.Context, argv []string) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	defer f.syncLocked()

	line := strings.Join(argv, " ")
	f.calls = append(f.calls, line)

	switch {
	case line == "kind start" || line == "kind stop":
		return nil, f.moveKindLocked(strings.TrimPrefix(line, "kind "))
	case line == "docker ps -a --no-trunc --format json":
		return []byte(f.ps), nil
	case strings.HasPrefix(line, "docker ps -a"):
		return []byte(f.kind), nil
	case strings.HasPrefix(line, "docker kill "):
		f.ps, f.containers = "", ""
	case strings.HasPrefix(line, "docker start "):
		f.kind = strings.ReplaceAll(f.kind, "exited", "running")
	case strings.HasPrefix(line, "docker stop "):
		f.kind = strings.ReplaceAll(f.kind, "running", "exited")
	}

	return f.answer(line)
}

// moveKindLocked is the site's kind power through the real node order, its docker calls recorded as patrol's own.
func (f *fakeDocker) moveKindLocked(verb string) error {
	units := &standby.Units{Config: standby.DefaultConfig(), Exec: func(_ context.Context, argv []string) ([]byte, error) {
		line := strings.Join(argv, " ")
		f.calls = append(f.calls, line)

		switch {
		case strings.HasPrefix(line, "docker ps -a"):
			return []byte(f.kind), nil
		case strings.HasPrefix(line, "docker start "):
			f.kind = strings.ReplaceAll(f.kind, "exited", "running")
		case strings.HasPrefix(line, "docker stop "):
			f.kind = strings.ReplaceAll(f.kind, "running", "exited")
		}

		return nil, nil
	}}

	if verb == standby.VerbStart {
		return units.StartKind(context.Background(), "dev")
	}

	return units.StopKind(context.Background(), "dev")
}

// answer is the reply to a docker or vm command, which flips docker and counts containers.
func (f *fakeDocker) answer(line string) ([]byte, error) {
	switch line {
	case "vm start":
		if f.startErr {
			return nil, errExec
		}

		f.up = !f.startLag
	case "vm stop":
		f.up = false
	case "docker ps -q":
		if f.psErr {
			return nil, errExec
		}

		return []byte(f.containers), nil
	}

	return nil, nil
}

// set changes the fake under its lock and syncs the files the checks read.
func (f *fakeDocker) set(edit func(f *fakeDocker)) {
	f.mu.Lock()
	defer f.mu.Unlock()

	edit(f)
	f.syncLocked()
}

func (f *fakeDocker) syncLocked() {
	mark := func(name string, on bool) {
		path := filepath.Join(f.dir, name)
		if on {
			_ = os.WriteFile(path, nil, 0o600)
		} else {
			_ = os.Remove(path)
		}
	}

	mark("docker-up", f.up)
	mark("kind-up", f.up && f.kind != "" && !strings.Contains(f.kind, "exited"))
}

func (f *fakeDocker) ran(line string) int {
	f.mu.Lock()
	defer f.mu.Unlock()

	n := 0

	for _, c := range f.calls {
		if c == line {
			n++
		}
	}

	return n
}

// fakeChecks are the docker and kind checks reading the fake's files.
func fakeChecks(t *testing.T, dir string) *checks.Registry {
	t.Helper()

	c := checks.Config{
		"docker": {Type: checks.TypeCmd, Run: []string{"test", "-e", filepath.Join(dir, "docker-up")}, Every: time.Minute},
		"kind":   {Type: checks.TypeCmd, Run: []string{"test", "-e", filepath.Join(dir, "kind-up")}, Every: time.Minute},
	}
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}

	return checks.NewRegistry(&c, dir)
}

// rig is the module over a fake host and a fake docker.
type rig struct {
	d *Docker
	h *fakeHost
	f *fakeDocker
}

// standbyRig has docker and kind powered by the docker section after edit: kind's start and stop are the site's, with a
// kind section for cluster dev when kind.
func standbyRig(t *testing.T, kind bool, edit func(*standby.Config)) *rig {
	t.Helper()

	dir := t.TempDir()
	pp := &paths.Paths{Root: dir, Work: filepath.Join(dir, "_work"), Run: filepath.Join(dir, ".run"), DB: filepath.Join(dir, "patrol.db")}

	db, err := storetest.Open(t, pp)
	if err != nil {
		t.Fatal(err)
	}

	cfg := standby.DefaultConfig()
	cfg.Start, cfg.Stop = []string{"vm", "start"}, []string{"vm", "stop"}
	cfg.Retry = time.Hour

	if edit != nil {
		edit(cfg)
	}

	f := &fakeDocker{dir: dir}
	h := &fakeHost{db: db, reg: fakeChecks(t, dir), ready: map[string]bool{}, problems: map[string]string{},
		waiting: map[string][]tracker.Item{}, work: pp.Work}
	c := Config{Standby: cfg, Exec: f.exec}

	if kind {
		c.Kind = &standby.Kind{Cluster: "dev", SystemNamespaces: []string{"kube-system"}}

		fs := builtinSet(t)
		fs[featKind] = features.Feature{Role: features.RoleCluster, Needs: []string{featDocker}, Ready: []string{featKind}, Power: &standby.Power{
			Start: []string{"kind", "start"}, Stop: []string{"kind", "stop"}, Idle: time.Minute, StartWait: cfg.StartWait, Retry: cfg.Retry,
		}}
		h.features = WithPower(fs, cfg, c.Kind)
	} else {
		h.features = WithPower(builtinSet(t), cfg, nil)
	}

	return &rig{d: New(h, c), h: h, f: f}
}

func (r *rig) refreshPower(t *testing.T) {
	t.Helper()

	if err := r.d.refreshPower(t.Context()); err != nil {
		t.Fatal(err)
	}
}

// refresh runs the checks, as the online job does, then the power job once.
func (r *rig) refresh(t *testing.T) {
	t.Helper()

	if _, err := r.h.reg.Run(t.Context(), time.Now(), true); err != nil {
		t.Fatal(err)
	}

	r.refreshPower(t)
}

func (r *rig) set(t *testing.T, arg string) {
	t.Helper()

	if err := r.d.setPower(t.Context(), arg); err != nil {
		t.Fatal(err)
	}
}

func (r *rig) switchOn(t *testing.T, names ...string) {
	t.Helper()

	for _, name := range names {
		r.set(t, "on "+name)
	}
}

func (r *rig) tapAndRefresh(t *testing.T, tap string) {
	t.Helper()

	r.set(t, tap)
	r.refresh(t)
}

func (r *rig) row(t *testing.T, feature string) standby.Row {
	t.Helper()

	rows, err := r.d.powerStore().Rows(t.Context(), []string{feature})
	if err != nil {
		t.Fatal(err)
	}

	return rows[feature]
}

func noErr(t *testing.T, err error) {
	t.Helper()

	if err != nil {
		t.Fatal(err)
	}
}
