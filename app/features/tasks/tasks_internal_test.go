package tasks

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"patrol/internal/checks"
	"patrol/internal/dispatch"
	"patrol/internal/features"
	"patrol/internal/paths"
	"patrol/internal/rollouts"
	"patrol/internal/store"
	"patrol/internal/store/storetest"
	"patrol/internal/tasks"
	"patrol/sdk"
	"patrol/sdk/sdktest"
	"patrol/sdk/tracker"
)

var errBoom = errors.New("boom")

// fakeHost is the module's Host over a real database; it records the core calls in order.
type fakeHost struct {
	db         *sql.DB
	commandErr error
	marks      int64
	swept      string

	calls []string
	ran   []string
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

func (h *fakeHost) SidebarTasks(context.Context) []sdk.SidebarRow { return nil }

func (h *fakeHost) ApplyChecks(context.Context, time.Time) error { return nil }

func (h *fakeHost) Failf(context.Context, string, string, ...any) {}

func (h *fakeHost) Prune(_ context.Context, feature string) error { return h.record("Prune", feature) }

func (h *fakeHost) StartTask(_ context.Context, arg string) error { return h.record("StartTask", arg) }

func (h *fakeHost) StartAll(context.Context) { _ = h.record("StartAll") }

func (h *fakeHost) EndTask(_ context.Context, cmd, arg string) error {
	return h.record("EndTask", cmd, arg)
}

func (h *fakeHost) RestartTask(_ context.Context, arg string) error {
	return h.record("RestartTask", arg)
}

func (h *fakeHost) ChatTask(_ context.Context, arg string) error  { return h.record("ChatTask", arg) }
func (h *fakeHost) ReposChat(_ context.Context, arg string) error { return h.record("ReposChat", arg) }

func (h *fakeHost) ResumeTask(_ context.Context, arg string) error {
	return h.record("ResumeTask", arg)
}

func (h *fakeHost) ShowTask(_ context.Context, cmd, arg string) error {
	return h.record("ShowTask", cmd, arg)
}

func (h *fakeHost) Console(_ context.Context, arg string) error { return h.record("Console", arg) }

func (h *fakeHost) ApproveDesign(_ context.Context, key string) error {
	return h.record("ApproveDesign", key)
}

func (h *fakeHost) Seen(_ context.Context, arg string) error { return h.record("Seen", arg) }

func (h *fakeHost) DeleteResearch(_ context.Context, arg string) error {
	return h.record("DeleteResearch", arg)
}

func (h *fakeHost) CloseItem(_ context.Context, cmd, arg string) error {
	return h.record("CloseItem", cmd, arg)
}

func (h *fakeHost) RemoveWorktree(_ context.Context, arg string) error {
	return h.record("RemoveWorktree", arg)
}

func (h *fakeHost) TapPart(_ context.Context, cmd, arg string) error {
	return h.record("TapPart", cmd, arg)
}

func (h *fakeHost) PartCommand(_ context.Context, cmd, arg string) error {
	return h.record("PartCommand", cmd, arg)
}

func (h *fakeHost) SkipPart(_ context.Context, arg string) error { return h.record("SkipPart", arg) }

func (h *fakeHost) RetryPart(_ context.Context, arg string) error { return h.record("RetryPart", arg) }

func (h *fakeHost) ReleaseCommand(_ context.Context, cmd, arg string) error {
	return h.record("ReleaseCommand", cmd, arg)
}

func (h *fakeHost) Untrack(_ context.Context, arg string) error { return h.record("Untrack", arg) }

func (h *fakeHost) ShellRollout(_ context.Context, arg string) error {
	return h.record("ShellRollout", arg)
}

func (h *fakeHost) RolloutCommand(_ context.Context, cmd, arg string) error {
	return h.record("RolloutCommand", cmd, arg)
}

func (h *fakeHost) PickRollout(_ context.Context, arg string) error {
	return h.record("PickRollout", arg)
}

func (h *fakeHost) StartOffer(_ context.Context, id int64) error {
	return h.record("StartOffer", strconv.FormatInt(id, 10))
}

func (h *fakeHost) DeclineOffer(_ context.Context, id int64, reason string) error {
	return h.record("DeclineOffer", strconv.FormatInt(id, 10), reason)
}

func (h *fakeHost) StartRequest(_ context.Context, id int64) error {
	return h.record("StartRequest", strconv.FormatInt(id, 10))
}

func (h *fakeHost) SweepEmpty(context.Context) string {
	_ = h.record("SweepEmpty")

	return h.swept
}

func (h *fakeHost) CountMarks(context.Context, time.Time, time.Duration) (int64, error) {
	return h.marks, nil
}

func (h *fakeHost) PruneMarks(context.Context, time.Duration) error { return h.record("PruneMarks") }

// record notes a core call as its method and words; the call fails with commandErr.
func (h *fakeHost) record(method string, words ...string) error {
	h.calls = append(h.calls, strings.TrimSpace(method+" "+strings.Join(words, " ")))

	return h.commandErr
}

func commandOf(t *testing.T, m *features.Module, name string) features.Command {
	t.Helper()

	i := slices.IndexFunc(m.Commands, func(x features.Command) bool { return x.Name == name })
	if i < 0 {
		t.Fatalf("no command %s", name)
	}

	return m.Commands[i]
}

func classOf(t *testing.T, m *features.Module, name string) features.Reclaim {
	t.Helper()

	i := slices.IndexFunc(m.Reclaim, func(x features.Reclaim) bool { return x.Class == name })
	if i < 0 {
		t.Fatalf("no class %s", name)
	}

	return m.Reclaim[i]
}

// wantClassRuns fails for a class of m with no Held or Drop, or on request but for tasks.
func wantClassRuns(t *testing.T, m *features.Module) {
	t.Helper()

	for _, c := range m.Reclaim {
		if c.Held == nil || c.Drop == nil {
			t.Errorf("class %s has no Held or Drop", c.Class)
		}

		if c.OnRequest != (c.Class == classTasks) {
			t.Errorf("class %s on request %t", c.Class, c.OnRequest)
		}
	}
}

func TestModuleBindsEveryRun(t *testing.T) {
	t.Parallel()

	h, work := newHost(t)
	m := New(h, Config{Work: work, Tasks: &tasks.Tasks{}, Rollouts: rollouts.NewRepository(h.db), RolloutKeep: time.Hour,
		MarkKeep: time.Minute}).Module()

	if len(m.Jobs) != 1 || m.Jobs[0].ID != JobTaskPrune || m.Jobs[0].Run == nil {
		t.Errorf("jobs %+v, want the bound task prune", m.Jobs)
	}

	if m.Sidebar == nil {
		t.Error("the sidebar rows have no source")
	}

	for i := range m.Commands {
		if m.Commands[i].Run == nil {
			t.Errorf("command %s has no run", m.Commands[i].Name)
		}
	}

	wantClassRuns(t, &m)

	for class, keep := range map[string]time.Duration{classCardDirs: tasks.EmptyKeep, classMarks: time.Minute,
		classRollouts: time.Hour, classRolloutLogs: 0, classTasks: 0} {
		if got := classOf(t, &m, class).Keep; got != keep {
			t.Errorf("class %s keeps %v, want %v", class, got, keep)
		}
	}
}

// writeAged writes the file name under work, last written at.
func writeAged(t *testing.T, work, name string, at time.Time) {
	t.Helper()

	path := filepath.Join(work, name)

	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := os.Chtimes(path, at, at); err != nil {
		t.Fatal(err)
	}
}

func TestTaskScratchAndDebriefs(t *testing.T) {
	t.Parallel()

	t.Run("scratch", func(t *testing.T) {
		t.Parallel()
		taskScratchDropsOld(t)
	})
	t.Run("debriefs", func(t *testing.T) {
		t.Parallel()
		debriefsDropDonePastKeep(t)
	})
}

func taskScratchDropsOld(t *testing.T) {
	t.Helper()

	h, work := newHost(t)
	m := New(h, Config{Work: work, Run: filepath.Join(work, ".run")}).Module()
	old := time.Now().Add(-30 * 24 * time.Hour)

	for name, at := range map[string]time.Time{".run/refresh-a.log": old, ".run/renovator-plan.md": old, "tasks/drafts/issue-x.md": old,
		"shared/tmp/draft.md": old, "shared/tmp/fresh.md": time.Now(), ".run/refresh-b.log": time.Now(), ".run/patrol.log": old,
		"tasks/epics/E-1/epic.md": old} {
		writeAged(t, work, name, at)
	}

	scratch := classOf(t, &m, classScratch)

	if got, err := scratch.Held(t.Context(), time.Now(), scratch.Keep); err != nil || got.Count != 4 {
		t.Fatalf("scratch held %+v, %v; want the four old files", got, err)
	}

	if _, err := scratch.Drop(t.Context(), time.Now(), scratch.Keep); err != nil {
		t.Fatal(err)
	}

	for name, want := range map[string]bool{".run/refresh-a.log": false, ".run/renovator-plan.md": false, "tasks/drafts/issue-x.md": false,
		"shared/tmp/draft.md": false, "shared/tmp/fresh.md": true, "shared/tmp": true, ".run/refresh-b.log": true, ".run/patrol.log": true, "tasks/epics/E-1/epic.md": true} {
		if _, err := os.Stat(filepath.Join(work, name)); (err == nil) != want {
			t.Errorf("%s kept %t, want %t", name, err == nil, want)
		}
	}
}

func debriefsDropDonePastKeep(t *testing.T) {
	t.Helper()

	h, work := newHost(t)
	m := New(h, Config{Work: work}).Module()
	old := time.Now().Add(-31 * 24 * time.Hour)

	for key, done := range map[string]int64{"A-1": old.Unix(), "A-2": time.Now().Unix(), "A-3": 0} {
		_, err := h.db.ExecContext(t.Context(), `INSERT INTO debrief (task_key, at, journal, done_at) VALUES (?, 1, 'j', ?)`, key, done)
		if err != nil {
			t.Fatal(err)
		}
	}

	debriefs := classOf(t, &m, classDebriefs)

	if got, err := debriefs.Held(t.Context(), time.Now(), debriefs.Keep); err != nil || got.Count != 1 {
		t.Fatalf("debriefs held %+v, %v; want the one done long ago", got, err)
	}

	if _, err := debriefs.Drop(t.Context(), time.Now(), debriefs.Keep); err != nil {
		t.Fatal(err)
	}

	left, err := store.All(t.Context(), h.db, func(s store.Scanner) (string, error) {
		var key string

		err := s.Scan(&key)

		return key, err
	}, `SELECT task_key FROM debrief ORDER BY task_key`)
	if err != nil || !slices.Equal(left, []string{"A-2", "A-3"}) {
		t.Errorf("debriefs left %v, %v; want the recent and the undone", left, err)
	}
}

func TestPruneJobReachesTheHost(t *testing.T) {
	t.Parallel()

	h, _ := newHost(t)
	m := New(h, Config{}).Module()

	if err := m.Jobs[0].Run(t.Context()); err != nil {
		t.Fatal(err)
	}

	if want := []string{"Prune " + Name}; !slices.Equal(h.calls, want) {
		t.Errorf("calls %v, want %v", h.calls, want)
	}
}

func TestPartRetryStepsMatchRoute(t *testing.T) {
	t.Parallel()

	var steps []string

	for _, c := range partCommands() {
		for _, a := range c.Args {
			if c.Name == dispatch.CmdPartRetry && a.Name == "step" {
				steps = a.Values
			}
		}
	}

	if !slices.Equal(steps, tracker.PartRouteSteps()) {
		t.Errorf("part retry steps %v, want %v", steps, tracker.PartRouteSteps())
	}
}

func TestCommandsReachTheHost(t *testing.T) {
	t.Parallel()

	var (
		session = []string{dispatch.JobSessionUpkeep, dispatch.JobWorkspacesDock}
		items   = []string{dispatch.JobItemSteps}
		part    = append(slices.Clone(session), items...)
	)

	cases := []commandCase{
		{dispatch.CmdStart, "K-1", "StartTask K-1", nil},
		{dispatch.CmdStartAll, "", "StartAll", nil},
		{dispatch.CmdDrop, "K-1", "EndTask drop K-1", nil},
		{dispatch.CmdPurge, "K-1", "EndTask purge K-1", nil},
		{dispatch.CmdRelease, "K-1", "EndTask release K-1", nil},
		{dispatch.CmdRestart, "K-1", "RestartTask K-1", nil},
		{dispatch.CmdTaskChat, "K-1", "ChatTask K-1", nil},
		{CmdReposChat, "a/b,c feat/x model=opus browser=cmux", "ReposChat a/b,c feat/x model=opus browser=cmux", session},
		{dispatch.CmdTaskResume, "K-1", "ResumeTask K-1", nil},
		{dispatch.CmdHome, "K-1", "ShowTask home K-1", nil},
		{dispatch.CmdCard, "K-1", "ShowTask card K-1", nil},
		{dispatch.CmdConsole, "K-1 a/b x", "Console K-1 a/b x", nil},
		{CmdDesignApprove, "K-1", "ApproveDesign K-1", session},
		{dispatch.CmdSeen, "K-1 3", "Seen K-1 3", nil},
		{CmdResearchDelete, "slug", "DeleteResearch slug", nil},
		{CmdItemDone, "K-1 2", "CloseItem task-item-done K-1 2", nil},
		{dispatch.CmdItemDrop, "K-1 2", "CloseItem task-item-drop K-1 2", nil},
		{CmdWorktreeRemove, "K-1 a/b x", "RemoveWorktree K-1 a/b x", items},
		{CmdShip, "7", "TapPart ship 7", items},
		{dispatch.CmdPost, "7 ok", "TapPart post 7 ok", items},
		{dispatch.CmdPartStop, "7 -- hung", "PartCommand part-stop 7 -- hung", part},
		{dispatch.CmdPartReset, "7", "PartCommand part-reset 7", part},
		{dispatch.CmdPartClose, "7", "PartCommand part-close 7", part},
		{CmdPartAccept, "7", "PartCommand part-accept 7", part},
		{CmdPartThreads, "7 -- look at d1", "PartCommand part-threads 7 -- look at d1", part},
		{CmdPartSkip, "7 ci -- why", "SkipPart 7 ci -- why", part},
		{dispatch.CmdPartRetry, "7 ci", "RetryPart 7 ci", part},
		{dispatch.CmdStage, "u", "ReleaseCommand stage u", nil},
		{dispatch.CmdRebase, "u", "ReleaseCommand rebase u", nil},
		{dispatch.CmdMerge, "u sha", "ReleaseCommand merge u sha", nil},
		{dispatch.CmdTag, "u", "ReleaseCommand tag u", nil},
		{dispatch.CmdProd, "u v1.2.3", "ReleaseCommand prod u v1.2.3", nil},
		{dispatch.CmdMRDraft, "u draft", "ReleaseCommand mr-draft u draft", nil},
		{dispatch.CmdMRReviewers, "u ann,bob", "ReleaseCommand mr-reviewers u ann,bob", nil},
		{dispatch.CmdUntrack, "u", "Untrack u", nil},
		{CmdRolloutShell, "4", "ShellRollout 4", nil},
		{dispatch.CmdRolloutNow, "4", "RolloutCommand rollout-now 4", nil},
		{dispatch.CmdRolloutStop, "4", "RolloutCommand rollout-stop 4", nil},
		{dispatch.CmdRolloutCancel, "4", "RolloutCommand rollout-cancel 4", nil},
		{dispatch.CmdRolloutDelete, "4", "RolloutCommand rollout-delete 4", nil},
		{dispatch.CmdRolloutExtend, "4", "RolloutCommand rollout-extend 4", nil},
		{dispatch.CmdRolloutSkip, "4", "RolloutCommand rollout-skip 4", nil},
		{dispatch.CmdRolloutRun, "4 5m", "PickRollout 4 5m", nil},
		{CmdRequestStart, "4", "StartOffer 4", session},
		{CmdRequestTask, "4", "StartRequest 4", session},
		{CmdRequestDecline, "4 -- not now", "DeclineOffer 4 not now", nil},
	}

	covered := map[string]bool{}

	for i := range cases {
		covered[cases[i].name] = true

		cases[i].check(t, false)
		cases[i].check(t, true)
	}

	for _, c := range Declaration().Commands {
		if !covered[c.Name] {
			t.Errorf("command %s has no case", c.Name)
		}
	}

	h := &fakeHost{}
	m := New(h, Config{}).Module()

	for _, arg := range []string{"4", "4 -- ", "x -- why"} {
		if _, err := commandOf(t, &m, CmdRequestDecline).Run(t.Context(), arg); err == nil || len(h.calls) != 0 {
			t.Errorf("%s %q: %v, calls %v; want it refused", CmdRequestDecline, arg, err, h.calls)
		}
	}
}

// commandCase is a command, its argument, the core call it makes and the jobs it runs after.
type commandCase struct {
	name, arg, call string
	ran             []string
}

// check runs the command over a host whose calls fail when failing; the jobs run either way.
func (c *commandCase) check(t *testing.T, failing bool) {
	t.Helper()

	h := &fakeHost{}
	if failing {
		h.commandErr = errBoom
	}

	m := New(h, Config{}).Module()

	quit, err := commandOf(t, &m, c.name).Run(t.Context(), c.arg)
	wantErr := failing && c.name != dispatch.CmdStartAll

	if quit || errors.Is(err, errBoom) != wantErr || (err != nil) != wantErr {
		t.Errorf("%s (failing %t): quit %t, err %v", c.name, failing, quit, err)
	}

	if !slices.Equal(h.calls, []string{c.call}) || !slices.Equal(h.ran, c.ran) {
		t.Errorf("%s (failing %t): calls %v, ran %v; want %q and %v", c.name, failing, h.calls, h.ran, c.call, c.ran)
	}
}
