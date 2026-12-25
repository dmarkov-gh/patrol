package team

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"patrol/internal/checks"
	"patrol/internal/dispatch"
	"patrol/internal/features"
	"patrol/internal/paths"
	"patrol/internal/store/storetest"
	"patrol/sdk"
	"patrol/sdk/sdktest"
)

var errBoom = errors.New("boom")

// fakeHost is the module's Host over a real database; it records the work-module calls in order.
type fakeHost struct {
	db       *sql.DB
	stopping bool

	publish    func(context.Context) error
	areasErr   error
	commandErr error
	orphans    []string

	calls  []string
	ran    []string
	failed []string
}

func newHost(t *testing.T) (h *fakeHost, work string) {
	t.Helper()

	dir := t.TempDir()
	pp := &paths.Paths{Root: dir, Work: filepath.Join(dir, "_work"), Run: filepath.Join(dir, ".run"), DB: filepath.Join(dir, "patrol.db")}

	db, err := storetest.Open(t, pp)
	if err != nil {
		t.Fatal(err)
	}

	return &fakeHost{db: db}, pp.Work
}

func (h *fakeHost) Store(string) *sdk.Store {
	if h.db == nil {
		return nil
	}

	return sdktest.OwnStore("test", h.db)
}

func (h *fakeHost) CheckRegistry() *checks.Registry { return nil }

func (h *fakeHost) Ready(string) bool { return true }

func (h *fakeHost) Dismiss(string) {}

func (h *fakeHost) Push(...string) {}

func (h *fakeHost) RunNow(ids ...string) { h.ran = append(h.ran, ids...) }

func (h *fakeHost) ApplyChecks(context.Context, time.Time) error { return nil }

func (h *fakeHost) Failf(_ context.Context, key, _ string, _ ...any) {
	h.failed = append(h.failed, key)
}

func (h *fakeHost) Prune(_ context.Context, feature string) error {
	h.calls = append(h.calls, "Prune "+feature)

	return nil
}

func (h *fakeHost) CountRuleCites(context.Context) error {
	h.calls = append(h.calls, "CountRuleCites")

	return nil
}

func (h *fakeHost) Stopping() bool { return h.stopping }

func (h *fakeHost) TickItems(context.Context) { h.calls = append(h.calls, "TickItems") }

func (h *fakeHost) PublishItemSteps(ctx context.Context) error {
	h.calls = append(h.calls, "PublishItemSteps")

	if h.publish == nil {
		return nil
	}

	return h.publish(ctx)
}

func (h *fakeHost) TickAreas(_ context.Context, start bool) error {
	h.calls = append(h.calls, "TickAreas "+boolText(start))

	return h.areasErr
}

func boolText(b bool) string {
	if b {
		return "start"
	}

	return "settle"
}

func (h *fakeHost) AnswerAsk(_ context.Context, arg string) error { return h.command("AnswerAsk", arg) }

func (h *fakeHost) AreaClear(_ context.Context, agent string) error {
	return h.command("AreaClear", agent)
}

func (h *fakeHost) AreaDeep(_ context.Context, agent string) error {
	return h.command("AreaDeep", agent)
}

func (h *fakeHost) AgentLaunch(_ context.Context, cmd, arg string) error {
	return h.command("AgentLaunch "+cmd, arg)
}

func (*fakeHost) ServeAgentActs(context.Context) error { return nil }

func (*fakeHost) ServeLandedPages(context.Context) error { return nil }

func (h *fakeHost) SetIntake(_ context.Context, arg string) error { return h.command("SetIntake", arg) }

func (h *fakeHost) ResumeItem(_ context.Context, arg string) error {
	return h.command("ResumeItem", arg)
}

func (h *fakeHost) AcceptItem(_ context.Context, arg string) error {
	return h.command("AcceptItem", arg)
}

func (h *fakeHost) RunItem(_ context.Context, cmd, arg string) error {
	return h.command("RunItem "+cmd, arg)
}

func (h *fakeHost) StepLogs(_ context.Context, cutoff int64) ([]string, error) {
	h.calls = append(h.calls, "StepLogs "+time.Unix(cutoff, 0).UTC().Format(time.DateOnly))

	return nil, nil
}

func (h *fakeHost) TrimStepLogs(_ context.Context, cutoff int64) (int, error) {
	h.calls = append(h.calls, "TrimStepLogs "+time.Unix(cutoff, 0).UTC().Format(time.DateOnly))

	return 3, nil
}

func (h *fakeHost) OrphanProposed() ([]string, error) { return slices.Clone(h.orphans), nil }

func (h *fakeHost) SweepProposed() (int, error) {
	h.calls = append(h.calls, "SweepProposed")

	return len(h.orphans), nil
}

func (h *fakeHost) command(name, arg string) error {
	h.calls = append(h.calls, name+" "+arg)

	return h.commandErr
}

func classOf(t *testing.T, m *features.Module, class string) *features.Reclaim {
	t.Helper()

	for i := range m.Reclaim {
		if m.Reclaim[i].Class == class {
			return &m.Reclaim[i]
		}
	}

	t.Fatalf("no class %s", class)

	return nil
}

func jobOf(t *testing.T, m *features.Module, id string) features.Job {
	t.Helper()

	for i := range m.Jobs {
		if m.Jobs[i].ID == id {
			return m.Jobs[i]
		}
	}

	t.Fatalf("no job %s", id)

	return features.Job{}
}

func TestModuleBindsEveryRun(t *testing.T) {
	t.Parallel()

	h, work := newHost(t)
	m := New(h, &Config{Work: work}).Module()

	if m.Name != Name {
		t.Errorf("module %s, want %s", m.Name, Name)
	}

	bound := slices.IndexFunc(m.Jobs, func(j features.Job) bool { return j.Run == nil }) < 0 &&
		slices.IndexFunc(m.Commands, func(c features.Command) bool { return c.Run == nil || !c.Page }) < 0 &&
		slices.IndexFunc(m.Reclaim, func(c features.Reclaim) bool { return c.Held == nil || c.Drop == nil }) < 0
	if !bound {
		t.Errorf("a job, command or class has no run or pattern: %+v", m)
	}
}

// addRun stores an ended run of area and kind that ended at the unix time, 0 for a run still going; it returns the id.
func addRun(t *testing.T, h *fakeHost, area, kind string, ended int64) int64 {
	t.Helper()

	result := "clean"
	if ended == 0 {
		result = ""
	}

	res, err := h.db.ExecContext(t.Context(), `INSERT INTO area_run (area, kind, started, ended, result) VALUES (?, ?, 1, ?, ?)`,
		area, kind, ended, result)
	if err != nil {
		t.Fatal(err)
	}

	id, err := res.LastInsertId()
	if err != nil {
		t.Fatal(err)
	}

	return id
}

func TestAreaRunsKeepReferenced(t *testing.T) {
	t.Parallel()

	h, work := newHost(t)
	m := New(h, &Config{Work: work}).Module()
	c := classOf(t, &m, classAreaRuns)
	old, now := time.Now().Add(-40*24*time.Hour).Unix(), time.Now().Unix()

	p1, p2 := addRun(t, h, "p", "message", old), addRun(t, h, "p", "message", old)
	p3 := addRun(t, h, "p", "message", old)
	q0, q1, q2 := addRun(t, h, "q", "message", old), addRun(t, h, "q", "message", old), addRun(t, h, "q", "message", old)
	q3 := addRun(t, h, "q", "message", old)
	r0, r1 := addRun(t, h, "r", "message", old), addRun(t, h, "r", "message", 0)
	s1, s2 := addRun(t, h, "s", "message", now), addRun(t, h, "s", "message", now)
	d1 := addRun(t, h, "d", "deep", old)

	for _, ids := range [][2]int64{{p1, 0}, {0, q1}} {
		_, err := h.db.ExecContext(t.Context(), `INSERT INTO delivery (at, channel, recipient, sender, body, taken_by_run, about_run)
			VALUES (1, 'run', 'a', 'b', 'c', nullif(?, 0), ?)`, ids[0], ids[1])
		if err != nil {
			t.Fatal(err)
		}
	}

	if _, err := h.db.ExecContext(t.Context(), `INSERT INTO area_cleared (area, run, at, by) VALUES ('q', ?, 1, 'user')`, q2); err != nil {
		t.Fatal(err)
	}

	if got, err := c.Held(t.Context(), time.Now(), c.Keep); err != nil || got.Count != 3 {
		t.Fatalf("held %+v, %v; want p2, q0 and r0", got, err)
	}

	if _, err := c.Drop(t.Context(), time.Now(), c.Keep); err != nil {
		t.Fatal(err)
	}

	for id, want := range map[int64]bool{p1: true, p2: false, p3: true, q0: false, q1: true, q2: true, q3: true, r0: false, r1: true,
		s1: true, s2: true, d1: true} {
		var n int
		if err := h.db.QueryRowContext(t.Context(), `SELECT count(*) FROM area_run WHERE id = ?`, id).Scan(&n); err != nil || (n == 1) != want {
			t.Errorf("run %d kept %t, %v; want %t", id, n == 1, err, want)
		}
	}
}

func TestItemsTicksThenPublishes(t *testing.T) {
	t.Parallel()

	h, _ := newHost(t)
	m := New(h, &Config{ItemsTimeout: time.Minute}).Module()
	run := jobOf(t, &m, dispatch.JobItemSteps).Run

	if err := run(t.Context()); err != nil {
		t.Fatal(err)
	}

	if want := []string{"TickItems", "PublishItemSteps"}; !slices.Equal(h.calls, want) {
		t.Errorf("calls %v, want %v", h.calls, want)
	}

	h.calls, h.stopping = nil, true

	if err := run(t.Context()); err != nil {
		t.Fatal(err)
	}

	if want := []string{"PublishItemSteps"}; !slices.Equal(h.calls, want) {
		t.Errorf("calls while stopping %v, want %v", h.calls, want)
	}
}

func TestItemsPublishTimesOut(t *testing.T) {
	t.Parallel()

	h, _ := newHost(t)
	h.publish = func(ctx context.Context) error {
		<-ctx.Done()

		return ctx.Err()
	}

	m := New(h, &Config{ItemsTimeout: 20 * time.Millisecond}).Module()
	run := jobOf(t, &m, dispatch.JobItemSteps).Run

	if err := run(t.Context()); err == nil || !strings.Contains(err.Error(), "timed out after 20ms") {
		t.Errorf("a publish past the timeout returned %v", err)
	}

	h.publish = func(context.Context) error { return errBoom }

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	if err := run(ctx); !errors.Is(err, errBoom) {
		t.Errorf("a cancelled run returned %v, want the publish's own error", err)
	}
}

func TestAreasRun(t *testing.T) {
	t.Parallel()

	h, _ := newHost(t)
	m := New(h, &Config{}).Module()
	run := jobOf(t, &m, dispatch.JobAreas).Run

	if err := run(t.Context()); err != nil || !slices.Equal(h.calls, []string{"TickAreas start"}) || len(h.failed) != 0 {
		t.Fatalf("run: %v, calls %v, failed %v", err, h.calls, h.failed)
	}

	h.calls, h.stopping, h.areasErr = nil, true, errBoom

	if err := run(t.Context()); !errors.Is(err, errBoom) {
		t.Errorf("a failed tick returned %v", err)
	}

	if !slices.Equal(h.calls, []string{"TickAreas settle"}) || !slices.Equal(h.failed, []string{"areas"}) {
		t.Errorf("calls %v, failed %v; want a settle only while stopping and the failure under areas", h.calls, h.failed)
	}
}

func TestTeamPruneRun(t *testing.T) {
	t.Parallel()

	h, _ := newHost(t)
	m := New(h, &Config{}).Module()

	if err := jobOf(t, &m, JobTeamPrune).Run(t.Context()); err != nil {
		t.Fatal(err)
	}

	if want := []string{"Prune " + Name}; !slices.Equal(h.calls, want) {
		t.Errorf("calls %v, want %v", h.calls, want)
	}
}

func TestCommandsRunTheirJobs(t *testing.T) {
	t.Parallel()

	sessionJobs := []string{dispatch.JobSessionUpkeep, dispatch.JobWorkspacesDock}

	for _, c := range []struct {
		name, arg, call string
		ran             []string
	}{
		{dispatch.CmdAreaAsk, "7 done", "AnswerAsk 7 done", nil},
		{dispatch.CmdAreaClear, "keeper", "AreaClear keeper", nil},
		{dispatch.CmdAreaDeep, "keeper", "AreaDeep keeper", nil},
		{dispatch.CmdIntake, "steward on", "SetIntake steward on", nil},
		{dispatch.CmdAgentChat, "keeper", "AgentLaunch agent-chat keeper", sessionJobs},
		{dispatch.CmdAgentSketch, "designer", "AgentLaunch agent-sketch designer", sessionJobs},
		{CmdItemResume, "5", "ResumeItem 5", []string{dispatch.JobItemSteps}},
		{CmdItemAccept, "5", "AcceptItem 5", []string{dispatch.JobItemSteps}},
		{CmdItemStart, "5", "RunItem item-start 5", append(slices.Clone(sessionJobs), dispatch.JobItemSteps)},
		{CmdItemStop, "5", "RunItem item-stop 5", append(slices.Clone(sessionJobs), dispatch.JobItemSteps)},
		{CmdItemAuto, "AB-12", "RunItem item-auto AB-12", append(slices.Clone(sessionJobs), dispatch.JobItemSteps)},
	} {
		for _, failing := range []bool{false, true} {
			h, _ := newHost(t)
			if failing {
				h.commandErr = errBoom
			}

			m := New(h, &Config{}).Module()

			i := slices.IndexFunc(m.Commands, func(x features.Command) bool { return x.Name == c.name })
			if i < 0 {
				t.Fatalf("no command %s", c.name)
			}

			quit, err := m.Commands[i].Run(t.Context(), c.arg)
			if quit || errors.Is(err, errBoom) != failing || (err != nil) != failing {
				t.Errorf("%s (failing %t): quit %t, err %v", c.name, failing, quit, err)
			}

			if !slices.Equal(h.calls, []string{c.call}) || !slices.Equal(h.ran, c.ran) {
				t.Errorf("%s (failing %t): calls %v, ran %v; want %q and %v", c.name, failing, h.calls, h.ran, c.call, c.ran)
			}
		}
	}
}

// age sets the modification time of path to d ago.
func age(t *testing.T, path string, d time.Duration) {
	t.Helper()

	at := time.Now().Add(-d)
	if err := os.Chtimes(path, at, at); err != nil {
		t.Fatal(err)
	}
}

func touch(t *testing.T, path string) {
	t.Helper()

	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func exists(path string) bool {
	_, err := os.Stat(path)

	return err == nil
}

func TestFileClasses(t *testing.T) {
	t.Parallel()

	h, work := newHost(t)
	keep := time.Hour
	m := New(h, &Config{Work: work, Run: filepath.Join(work, ".run"), AreaLogKeep: keep, AskLogKeep: keep, ShotKeep: keep}).Module()

	oldArea, newArea := filepath.Join(work, ".run", "areas", "old.jsonl"), filepath.Join(work, ".run", "areas", "new.jsonl")
	oldAsk, newAsk := filepath.Join(work, ".run", "asks", "old.jsonl"), filepath.Join(work, ".run", "asks", "new.jsonl")
	oldRun, newRun := filepath.Join(work, "team", "keeper", "runs", "1"), filepath.Join(work, "team", "keeper", "runs", "2")

	for _, f := range []string{oldArea, newArea, oldAsk, newAsk, filepath.Join(oldRun, "shot.png"), filepath.Join(newRun, "shot.png")} {
		touch(t, f)
	}

	for _, f := range []string{oldArea, oldAsk, oldRun} {
		age(t, f, 2*keep)
	}

	for _, c := range []struct {
		class      string
		old, fresh string
	}{{classAreaLogs, oldArea, newArea}, {classAskLogs, oldAsk, newAsk}, {classAgentRuns, oldRun, newRun}} {
		checkFileClass(t, classOf(t, &m, c.class), keep, c.old, c.fresh)
	}
}

// checkFileClass checks that the class keeps keep, holds and drops the old entry and leaves the fresh one.
func checkFileClass(t *testing.T, class *features.Reclaim, keep time.Duration, old, fresh string) {
	t.Helper()

	if class.Keep != keep {
		t.Errorf("%s keeps %s, want %s", class.Class, class.Keep, keep)
	}

	if got, err := class.Held(t.Context(), time.Now(), keep); err != nil || got.Count != 1 || got.Bytes == 0 {
		t.Errorf("%s holds %+v, %v; want the old entry", class.Class, got, err)
	}

	if text, err := class.Drop(t.Context(), time.Now(), keep); err != nil || !strings.HasPrefix(text, "swept 1 ") {
		t.Errorf("%s dropped %q, %v; want one swept", class.Class, text, err)
	}

	if exists(old) || !exists(fresh) {
		t.Errorf("%s left old %t, new %t; want the old one gone and the new one kept", class.Class, exists(old), exists(fresh))
	}
}

func TestProposedClass(t *testing.T) {
	t.Parallel()

	h, work := newHost(t)
	m := New(h, &Config{Work: work}).Module()

	h.orphans = []string{filepath.Join(work, "issues", "gone")}
	touch(t, filepath.Join(h.orphans[0], "p.json"))

	proposed := classOf(t, &m, classProposed)

	if got, err := proposed.Held(t.Context(), time.Now(), 0); err != nil || got.Count != 1 {
		t.Errorf("proposed holds %+v, %v; want the orphan", got, err)
	}

	if text, err := proposed.Drop(t.Context(), time.Now(), 0); err != nil || text != "swept 1 orphan proposed dirs" {
		t.Errorf("proposed dropped %q, %v", text, err)
	}

	if !slices.Equal(h.calls, []string{"SweepProposed"}) {
		t.Errorf("calls %v, want a sweep", h.calls)
	}
}

func TestStepLogsClass(t *testing.T) {
	t.Parallel()

	h, _ := newHost(t)
	m := New(h, &Config{StepLogKeep: 24 * time.Hour}).Module()
	class := classOf(t, &m, classStepLogs)
	now := time.Date(2026, 5, 10, 12, 0, 0, 0, time.UTC)

	if _, err := class.Held(t.Context(), now, class.Keep); err != nil {
		t.Fatal(err)
	}

	text, err := class.Drop(t.Context(), now, class.Keep)
	if err != nil || text != "swept 3 old step logs" {
		t.Errorf("dropped %q, %v", text, err)
	}

	if want := []string{"StepLogs 2026-05-09", "TrimStepLogs 2026-05-09"}; !slices.Equal(h.calls, want) {
		t.Errorf("calls %v, want %v", h.calls, want)
	}
}

func TestJobRunsClass(t *testing.T) {
	t.Parallel()

	h, _ := newHost(t)
	m := New(h, &Config{JobRunKeep: time.Hour}).Module()
	class := classOf(t, &m, classJobRuns)

	old, recent := time.Now().Add(-2*time.Hour).Unix(), time.Now().Unix()

	_, err := h.db.ExecContext(t.Context(), `INSERT INTO job_run (job, owner, feature, started, ended, status) VALUES
		('mrs', 'patrol', 'tasks', ?, ?, 'done'), ('web', 'patrol', 'patrol', ?, NULL, 'running'),
		('mrs', 'patrol', 'tasks', ?, ?, 'done')`, old, old, old, recent, recent)
	if err != nil {
		t.Fatal(err)
	}

	if got, herr := class.Held(t.Context(), time.Now(), class.Keep); herr != nil || got.Count != 1 {
		t.Errorf("holds %+v, %v; want the old finished run", got, herr)
	}

	if _, err = class.Drop(t.Context(), time.Now(), class.Keep); err != nil {
		t.Fatal(err)
	}

	var n int
	if err = h.db.QueryRowContext(t.Context(), `SELECT count(*) FROM job_run`).Scan(&n); err != nil || n != 2 {
		t.Errorf("%d rows after the drop, %v; want the running and the recent one", n, err)
	}
}
