package sessions

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"patrol/internal/checks"
	"patrol/internal/dashboard"
	"patrol/internal/dispatch"
	"patrol/internal/features"
	"patrol/internal/paths"
	"patrol/internal/session"
	"patrol/internal/store/storetest"
	"patrol/internal/tasks"
	"patrol/internal/usage"
	"patrol/internal/web"
	"patrol/sdk"
	"patrol/sdk/sdktest"
)

var errBoom = errors.New("boom")

// fakeHost is the module's Host over a real database and sessions; it records the work-module calls in order.
type fakeHost struct {
	db       *sql.DB
	read     *sql.DB
	board    *dashboard.Keeper
	sessions *session.Sessions

	stopping     bool
	sweepErr     error
	redeliverErr error
	leases       []web.DevkubeRow
	stopWork     func(*session.Session) (bool, error)

	calls  []string
	ran    []string
	failed []string
	held   []tasks.Task
}

func newHost(t *testing.T, build func(*paths.Paths, *sql.DB) *session.Sessions) *fakeHost {
	t.Helper()

	dir := t.TempDir()
	pp := &paths.Paths{Root: dir, Work: filepath.Join(dir, "_work"), Run: filepath.Join(dir, ".run"), DB: filepath.Join(dir, "patrol.db")}

	db, err := storetest.Open(t, pp)
	if err != nil {
		t.Fatal(err)
	}

	if build == nil {
		build = session.New
	}

	jobs := Declaration().Jobs
	specs := make([]features.JobSpec, len(jobs))

	for i := range jobs {
		specs[i] = jobs[i].JobSpec
	}

	return &fakeHost{db: db, sessions: build(pp, db), board: dashboard.NewKeeper("", nil, specs)}
}

func (h *fakeHost) Store(string) *sdk.Store {
	if h.read != nil {
		return sdktest.OwnStore("test", h.db, h.read)
	}

	return sdktest.OwnStore("test", h.db)
}

func (h *fakeHost) CheckRegistry() *checks.Registry { return nil }

func (h *fakeHost) Ready(string) bool { return true }

func (h *fakeHost) Dismiss(string) {}

func (h *fakeHost) Push(...string) {}

func (h *fakeHost) Board() *dashboard.Keeper { return h.board }

func (h *fakeHost) Sessions() *session.Sessions { return h.sessions }

func (h *fakeHost) Journal(context.Context, string, string, string) {}

func (h *fakeHost) RunNow(ids ...string) { h.ran = append(h.ran, ids...) }

func (h *fakeHost) ApplyChecks(context.Context, time.Time) error { return nil }

func (h *fakeHost) Failf(_ context.Context, key, _ string, _ ...any) {
	h.failed = append(h.failed, key)
}

func (h *fakeHost) Prune(context.Context, string) error { return nil }

func (h *fakeHost) Stopping() bool { return h.stopping }

func (h *fakeHost) PublishTasks(context.Context) ([]tasks.Task, error) {
	h.calls = append(h.calls, "PublishTasks")

	return []tasks.Task{{Key: "DEMO-1"}}, nil
}

func (h *fakeHost) RefreshHolds(_ context.Context, list []tasks.Task) {
	h.calls = append(h.calls, "RefreshHolds")
	h.held = list
}

func (h *fakeHost) CheckStale(context.Context) { h.calls = append(h.calls, "CheckStale") }

func (h *fakeHost) CheckLeases(context.Context) ([]web.DevkubeRow, error) {
	h.calls = append(h.calls, "CheckLeases")

	return h.leases, nil
}

func (h *fakeHost) Sweep(context.Context) error {
	h.calls = append(h.calls, "Sweep")

	return h.sweepErr
}

func (h *fakeHost) Redeliver(context.Context) error {
	h.calls = append(h.calls, "Redeliver")

	return h.redeliverErr
}

func (h *fakeHost) NoteStatusline(context.Context, map[string]usage.Limits) {}

func (h *fakeHost) FocusPatrol(context.Context) error {
	h.calls = append(h.calls, "FocusPatrol")

	return nil
}

func (h *fakeHost) StopWork(_ context.Context, s *session.Session) (bool, error) {
	h.calls = append(h.calls, "StopWork "+s.Name)

	if h.stopWork == nil {
		return false, nil
	}

	return h.stopWork(s)
}

func (h *fakeHost) ResultChat(_ context.Context, arg string) error {
	h.calls = append(h.calls, "ResultChat "+arg)

	return nil
}

func put(t *testing.T, h *fakeHost, s *session.Session) {
	t.Helper()

	if err := h.sessions.Put(t.Context(), s); err != nil {
		t.Fatal(err)
	}
}

func stateOf(t *testing.T, h *fakeHost, name string) session.State {
	t.Helper()

	s, err := h.sessions.Get(t.Context(), name)
	if err != nil || s == nil {
		t.Fatalf("session %s: %v %v", name, s, err)
	}

	return s.State
}

func TestUpkeepCallsHost(t *testing.T) {
	t.Parallel()

	h := newHost(t, nil)
	h.leases = []web.DevkubeRow{{Namespace: "ns-1"}}

	put(t, h, &session.Session{Name: "run-1", Kind: session.KindPlanner, State: session.StateRunning, Workspace: "ws:1"})
	put(t, h, &session.Session{Name: "run-2", Kind: session.KindChat, State: session.StateRunning})
	put(t, h, &session.Session{Name: "park-1", Kind: session.KindChat, State: session.StateParked})

	if err := New(h, Config{Work: t.TempDir()}).upkeep(t.Context()); err != nil {
		t.Fatal(err)
	}

	want := []string{"Sweep", "Redeliver", "PublishTasks", "RefreshHolds", "CheckStale", "CheckLeases"}
	if !slices.Equal(h.calls, want) {
		t.Errorf("calls %v, want %v", h.calls, want)
	}

	if len(h.held) != 1 || h.held[0].Key != "DEMO-1" {
		t.Errorf("holds saw %+v, want the published tasks", h.held)
	}

	h.board.View(func(n *dashboard.Board) {
		if len(n.Sessions) != 1 || n.Sessions[0].Name != "run-1" || len(n.Parked) != 1 || n.Parked[0].Name != "park-1" ||
			len(n.Devkubes) != 1 {
			t.Errorf("board sessions %v, parked %v, devkubes %v", n.Sessions, n.Parked, n.Devkubes)
		}
	})
}

func TestUpkeepAgentChats(t *testing.T) {
	t.Parallel()

	h := newHost(t, nil)

	put(t, h, &session.Session{Name: "chat-agent-keeper", Kind: session.KindChat, State: session.StateEnded, ClaudeID: "conv-1"})
	put(t, h, &session.Session{Name: "chat-agent-coder", Kind: session.KindChat, State: session.StateEnded})
	put(t, h, &session.Session{Name: "chat-DEMO-1", Kind: session.KindChat, State: session.StateEnded, ClaudeID: "conv-2"})

	if err := New(h, Config{Work: t.TempDir()}).upkeep(t.Context()); err != nil {
		t.Fatal(err)
	}

	h.board.View(func(n *dashboard.Board) {
		if !slices.Equal(n.AgentChats, []string{"keeper"}) {
			t.Errorf("agent chats %v, want [keeper]", n.AgentChats)
		}
	})
}

func TestUpkeepResearchContinue(t *testing.T) {
	t.Parallel()

	cfg, work := t.TempDir(), t.TempDir()
	h := newHost(t, func(pp *paths.Paths, db *sql.DB) *session.Sessions {
		return session.NewWith(pp, db, nil, session.NewModels(), &session.Profiles{Dirs: map[string]session.Profile{"work": {ConfigDir: cfg}}})
	})

	for _, slug := range []string{"kept", "gone", "old"} {
		dir := filepath.Join(work, "tasks", "research", slug)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}

		if err := os.WriteFile(filepath.Join(dir, "report.md"), []byte("# "+slug+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	for _, slug := range []string{"kept", "gone"} {
		s := &session.Session{Name: "chat-" + slug, Kind: session.KindChat, ClaudeID: "conv-" + slug, Profile: "work", Cwd: work}
		if err := h.sessions.KeepReport(t.Context(), slug, s); err != nil {
			t.Fatal(err)
		}
	}

	log := h.sessions.Transcript(&session.Session{Kind: session.KindChat, ClaudeID: "conv-kept", Profile: "work", Cwd: work})
	if err := os.MkdirAll(filepath.Dir(log), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(log, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	if err := New(h, Config{Work: work}).upkeep(t.Context()); err != nil {
		t.Fatal(err)
	}

	h.board.View(func(n *dashboard.Board) {
		if len(n.Research) != 3 {
			t.Fatalf("reports %+v", n.Research)
		}

		for _, r := range n.Research {
			if r.Continue != (r.Slug == "kept") {
				t.Errorf("%s: continue %v", r.Slug, r.Continue)
			}
		}
	})
}

// recordTopics returns the topics of each board update of h from now on.
func recordTopics(h *fakeHost) *[][]features.Topic {
	var calls [][]features.Topic

	h.board.OnChange(func(topics ...features.Topic) { calls = append(calls, topics) })

	return &calls
}

func TestUpkeepSessionTopic(t *testing.T) {
	t.Parallel()

	h := newHost(t, nil)
	m := New(h, Config{Work: t.TempDir()})
	calls := recordTopics(h)

	put(t, h, &session.Session{Name: "run-1", Kind: session.KindPlanner, State: session.StateRunning, Workspace: "ws:1"})

	if err := m.upkeep(t.Context()); err != nil {
		t.Fatal(err)
	}

	want := [][]features.Topic{{features.TopicSessions}}
	if !slices.EqualFunc(*calls, want, slices.Equal) {
		t.Fatalf("a changed session made updates %v, want %v", *calls, want)
	}

	*calls = nil

	if err := m.upkeep(t.Context()); err != nil {
		t.Fatal(err)
	}

	if len(*calls) != 0 {
		t.Errorf("an unchanged upkeep made updates %v", *calls)
	}

	put(t, h, &session.Session{Name: "park-1", Kind: session.KindChat, State: session.StateParked})

	if err := m.upkeep(t.Context()); err != nil {
		t.Fatal(err)
	}

	if !slices.EqualFunc(*calls, want, slices.Equal) {
		t.Errorf("a parked session made updates %v, want %v", *calls, want)
	}

	reads := Declaration().Sections[0]
	if reads.Key != "sessions" || !reads.MovedByTopics([]features.Topic{features.TopicSessions}) || reads.MovedByTopics([]features.Topic{features.TopicTasks}) {
		t.Errorf("section %s reads %v, want the sessions topic and not the tasks one", reads.Key, reads.Reads)
	}
}

func TestUpkeepDevkubesTopic(t *testing.T) {
	t.Parallel()

	h := newHost(t, nil)
	m := New(h, Config{Work: t.TempDir()})
	calls := recordTopics(h)
	h.leases = []web.DevkubeRow{{Namespace: "ns-1"}}

	if err := m.upkeep(t.Context()); err != nil {
		t.Fatal(err)
	}

	want := [][]features.Topic{{features.TopicDevkubes}}
	if !slices.EqualFunc(*calls, want, slices.Equal) {
		t.Fatalf("changed devkubes made updates %v, want %v", *calls, want)
	}

	*calls = nil

	if err := m.upkeep(t.Context()); err != nil {
		t.Fatal(err)
	}

	if len(*calls) != 0 {
		t.Errorf("unchanged devkubes made updates %v", *calls)
	}

	sessions := Declaration().Sections[0]
	if sessions.MovedByTopics([]features.Topic{features.TopicDevkubes}) {
		t.Errorf("section %s reads %v, and the devkubes topic marks it", sessions.Key, sessions.Reads)
	}
}

func TestUpkeepWhileStoppingSkipsTheTend(t *testing.T) {
	t.Parallel()

	h := newHost(t, nil)
	h.stopping = true

	if err := New(h, Config{Work: t.TempDir()}).upkeep(t.Context()); err != nil {
		t.Fatal(err)
	}

	want := []string{"PublishTasks", "RefreshHolds", "CheckStale", "CheckLeases"}
	if !slices.Equal(h.calls, want) {
		t.Errorf("calls %v, want %v", h.calls, want)
	}
}

func TestUpkeepStopsOnSweepError(t *testing.T) {
	t.Parallel()

	h := newHost(t, nil)
	h.sweepErr = errBoom

	if err := New(h, Config{Work: t.TempDir()}).upkeep(t.Context()); !errors.Is(err, errBoom) {
		t.Errorf("a sweep error: %v", err)
	}

	if !slices.Equal(h.calls, []string{"Sweep"}) {
		t.Errorf("calls %v, want the sweep alone", h.calls)
	}

	h = newHost(t, nil)
	h.redeliverErr = errBoom

	if err := New(h, Config{Work: t.TempDir()}).upkeep(t.Context()); err != nil {
		t.Errorf("a redeliver error stopped the run: %v", err)
	}

	if !slices.Equal(h.failed, []string{"redeliver"}) || len(h.calls) != 6 {
		t.Errorf("failed %v after calls %v, want redeliver listed and the run done", h.failed, h.calls)
	}
}

func TestClearIdle(t *testing.T) {
	t.Parallel()

	h := newHost(t, nil)

	var started []string

	h.sessions.SetClearStarter(func(name string) error {
		started = append(started, name)

		return nil
	})

	add := func(name string, busyAt, idleAt int64, wind string) {
		put(t, h, &session.Session{
			Name: name, Kind: session.KindPlanner, Task: name, State: session.StateRunning, Workspace: "ws:" + name,
			Clear: "ready", BusyAt: busyAt, IdleAt: idleAt, Wind: wind,
		})
	}

	add("IDLE", 1, 2, "")
	add("BUSY", 3, 2, "")
	add("WIND", 1, 2, session.WindHeld)

	s := New(h, Config{})
	if err := s.clearIdle(t.Context()); err != nil {
		t.Fatal(err)
	}

	if !slices.Equal(started, []string{"IDLE"}) {
		t.Errorf("started %v, want only IDLE", started)
	}

	for name, want := range map[string]string{"IDLE": "clearing", "BUSY": "ready", "WIND": "ready"} {
		if got, _ := h.sessions.Get(t.Context(), name); got.Clear != want {
			t.Errorf("%s clear %q, want %q", name, got.Clear, want)
		}
	}

	if err := s.clearIdle(t.Context()); err != nil {
		t.Fatal(err)
	}

	if len(started) != 1 {
		t.Errorf("started %v, a claimed clear must not start again", started)
	}
}

// putInterrupted puts the ready planner CUT, whose transcript under the config dir cfg ends in an interrupted turn.
func putInterrupted(t *testing.T, h *fakeHost, cfg string) {
	t.Helper()

	cut := &session.Session{
		Name: "CUT", Kind: session.KindPlanner, Task: "CUT", State: session.StateRunning, Workspace: "ws:CUT",
		Clear: "ready", BusyAt: 1, IdleAt: 0, Cwd: "/tmp/a.b/cut", ClaudeID: "idcut",
	}
	put(t, h, cut)

	stamp := time.Now().Add(-5 * time.Minute).UTC().Format(time.RFC3339Nano)
	path := cut.TranscriptPath(filepath.Join(cfg, "projects"))
	lines := []string{
		`{"type":"assistant","timestamp":"x","message":{"content":[{"type":"tool_use"}]}}`,
		`{"type":"user","message":{"content":[{"type":"text","text":"[Request interrupted by user for tool use]"}]}}`,
		`{"type":"system","subtype":"turn_duration","timestamp":"` + stamp + `"}`,
	}

	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestClearIdleInterrupted(t *testing.T) {
	t.Parallel()

	cfg := filepath.Join(t.TempDir(), "claude")
	h := newHost(t, func(pp *paths.Paths, db *sql.DB) *session.Sessions {
		return session.NewWith(pp, db, nil, session.NewModels(), &session.Profiles{Dirs: map[string]session.Profile{"work": {ConfigDir: cfg}}})
	})

	var started []string

	h.sessions.SetClearStarter(func(name string) error {
		started = append(started, name)

		return nil
	})

	putInterrupted(t, h, cfg)

	s := New(h, Config{})
	if err := s.clearIdle(t.Context()); err != nil {
		t.Fatal(err)
	}

	if len(started) != 0 {
		t.Fatalf("started %v while the interrupted turn still counted as busy", started)
	}

	got, err := h.sessions.Interrupted(t.Context())
	if err != nil || len(got) != 1 || got[0].Name != "CUT" {
		t.Fatalf("interrupted: %+v, %v", got, err)
	}

	if err = s.clearIdle(t.Context()); err != nil {
		t.Fatal(err)
	}

	if !slices.Equal(started, []string{"CUT"}) {
		t.Errorf("started %v, want CUT", started)
	}

	if c, _ := h.sessions.Get(t.Context(), "CUT"); c.Clear != "clearing" {
		t.Errorf("clear %q, want clearing", c.Clear)
	}
}

// contextHost is a host with a chat and two planners that are alive.
func contextHost(t *testing.T) *fakeHost {
	t.Helper()

	h := newHost(t, nil)
	pid := fakeClaude(t, t.TempDir())

	list := []session.Session{
		{Name: "chat-1", Kind: session.KindChat, State: session.StateRunning, PID: pid},
		{Name: "DEMO-1", Kind: session.KindPlanner, State: session.StateRunning, PID: pid, Workspace: "ws:DEMO-1"},
		{Name: "DEMO-2", Kind: session.KindPlanner, Task: "DEMO-2", State: session.StateRunning, PID: pid},
	}

	for i := range list {
		put(t, h, &list[i])
	}

	return h
}

func TestAskToSaveLeavesAChat(t *testing.T) {
	t.Parallel()

	h := contextHost(t)
	ctx := t.Context()

	if err := New(h, Config{ContextSave: 60}).askToSave(ctx, usage.Usage{Ctx: map[string]int{"chat-1": 80, "DEMO-1": 30}}); err != nil {
		t.Fatal(err)
	}

	s, err := h.sessions.Get(ctx, "chat-1")
	if err != nil {
		t.Fatal(err)
	}

	events, err := h.sessions.Pending(ctx, "chat-1")
	if err != nil {
		t.Fatal(err)
	}

	if s.Clear != "" || len(events) != 0 {
		t.Errorf("a chat past the limit: clear %q, %d queued", s.Clear, len(events))
	}
}

// An on-call planner has no tab to ask, so past the limit it is left alone.
func TestCheckContextSkipsNoWorkspace(t *testing.T) {
	t.Parallel()

	h := contextHost(t)
	ctx := t.Context()

	if err := New(h, Config{ContextSave: 60}).askToSave(ctx, usage.Usage{Ctx: map[string]int{"DEMO-2": 80}}); err != nil {
		t.Fatal(err)
	}

	s, err := h.sessions.Get(ctx, "DEMO-2")
	if err != nil || s.Clear != "" {
		t.Errorf("clear %q, %v", s.Clear, err)
	}
}

// failsAs says err is nil when neither is given, else is target and holds text.
func failsAs(err, target error, text string) bool {
	if target == nil && text == "" {
		return err == nil
	}

	return err != nil && (target == nil || errors.Is(err, target)) && strings.Contains(err.Error(), text)
}

func TestSessionStopDispatch(t *testing.T) {
	t.Parallel()

	h := newHost(t, nil)
	ctx := t.Context()

	rollout := "rollout:svc:prod:v1"

	put(t, h, &session.Session{Name: "AB-1", Kind: session.KindPlanner, Task: "AB-1", State: session.StateRunning})
	put(t, h, &session.Session{Name: "ask:sage:3", Kind: session.KindStep, State: session.StateRunning})
	put(t, h, &session.Session{Name: rollout, Kind: session.KindRollout, State: session.StateRunning})

	h.stopWork = func(sess *session.Session) (bool, error) { return sess.Name == "AB-1", errBoom }

	for _, c := range []struct {
		name, arg, errText string
		wantErr            error
		state              session.State
	}{
		{name: "work the host stopped", arg: "AB-1", wantErr: errBoom, state: session.StateRunning},
		{name: "a session the host leaves", arg: "ask:sage:3", state: session.StateEnded},
		{name: "a rollout", arg: rollout, errText: "rollout", state: session.StateRunning},
		{name: "an unknown session", arg: "gone", errText: "no session"},
		{name: "a bad name", arg: "a b", errText: "bad argument"},
	} {
		err := New(h, Config{}).run(ctx, CmdStop, c.arg)

		if !failsAs(err, c.wantErr, c.errText) {
			t.Errorf("%s: %v", c.name, err)
		}

		if c.state != "" && stateOf(t, h, c.arg) != c.state {
			t.Errorf("%s: session %s, want %s", c.name, stateOf(t, h, c.arg), c.state)
		}
	}

	want := slices.Repeat([]string{dispatch.JobSessionUpkeep, dispatch.JobWorkspacesDock, dispatch.JobItemSteps}, 5)
	if !slices.Equal(h.ran, want) {
		t.Errorf("ran %v, want %v", h.ran, want)
	}
}

func classOf(t *testing.T, h *fakeHost, name string) features.Reclaim {
	t.Helper()

	m := New(h, Config{Work: t.TempDir()}).Module()

	i := slices.IndexFunc(m.Reclaim, func(c features.Reclaim) bool { return c.Class == name })
	if i < 0 {
		t.Fatalf("no class %s", name)
	}

	return m.Reclaim[i]
}

func TestEndedSessionsKeepResumable(t *testing.T) {
	t.Parallel()

	h := newHost(t, nil)
	c := classOf(t, h, classEnded)
	old, now := time.Now().Add(-40*24*time.Hour).Unix(), time.Now().Unix()

	for _, q := range []string{
		`INSERT INTO task (key) VALUES ('T-1')`,
		`INSERT INTO item (id, created, updated, kind, category, origin, title, state) VALUES (5, 1, 1, 'issue', 'friction', 'user', 't', 'working')`,
		`INSERT INTO item (id, created, updated, kind, category, origin, title, state) VALUES (6, 1, 1, 'issue', 'friction', 'user', 't', 'done')`,
	} {
		if _, err := h.db.ExecContext(t.Context(), q); err != nil {
			t.Fatal(err)
		}
	}

	rows := map[string]*session.Session{
		"chat-old":       {Name: "chat-old", Kind: session.KindChat, State: session.StateEnded, EndedAt: old},
		"T-1":            {Name: "T-1", Kind: session.KindPlanner, Task: "T-1", State: session.StateEnded, EndedAt: old},
		"T-2":            {Name: "T-2", Kind: session.KindPlanner, Task: "T-2", State: session.StateEnded, EndedAt: old},
		"item:5:coder:1": {Name: "item:5:coder:1", Kind: session.KindStep, State: session.StateEnded, EndedAt: old},
		"item:6:coder:1": {Name: "item:6:coder:1", Kind: session.KindStep, State: session.StateEnded, EndedAt: old},
		"item:7:coder:1": {Name: "item:7:coder:1", Kind: session.KindStep, State: session.StateEnded, EndedAt: old},
		"chat-new":       {Name: "chat-new", Kind: session.KindChat, State: session.StateEnded, EndedAt: now},
		"chat-T-1":       {Name: "chat-T-1", Kind: session.KindChat, Task: "T-1", State: session.StateEnded, EndedAt: old},
		"chat-agent-x":   {Name: "chat-agent-x", Kind: session.KindChat, State: session.StateEnded, EndedAt: old},
		"chat-live":      {Name: "chat-live", Kind: session.KindChat, State: session.StateRunning},
	}

	for _, s := range rows {
		s.StartedAt = 1
		put(t, h, s)
	}

	if got, err := c.Held(t.Context(), time.Now(), c.Keep); err != nil || got.Count != 4 {
		t.Fatalf("held %+v, %v; want chat-old, T-2 and the steps of items 6 and 7; the chats of a task and an agent stay", got, err)
	}

	if _, err := c.Drop(t.Context(), time.Now(), c.Keep); err != nil {
		t.Fatal(err)
	}

	for name, want := range map[string]bool{"chat-old": false, "T-1": true, "T-2": false, "item:5:coder:1": true, "item:6:coder:1": false,
		"item:7:coder:1": false, "chat-new": true, "chat-live": true, "chat-T-1": true, "chat-agent-x": true} {
		if got, _ := h.sessions.Get(t.Context(), name); (got != nil) != want {
			t.Errorf("session %s kept %t, want %t", name, got != nil, want)
		}
	}
}

// addLaunch stores a done launch of session whose transcript is path and conversation id, last written at the unix time.
func addLaunch(t *testing.T, h *fakeHost, sess, id, path string, last int64) {
	t.Helper()

	_, err := h.db.ExecContext(t.Context(), `INSERT INTO launch (session, kind, claude_id, transcript, started, last, done)
		VALUES (?, 'step', ?, ?, 1, ?, 1)`, sess, id, path, last)
	if err != nil {
		t.Fatal(err)
	}
}

// writeTranscript writes the transcript of conversation id under projects and a subagent file in the dir beside it.
func writeTranscript(t *testing.T, projects, id string) string {
	t.Helper()

	path := filepath.Join(projects, id+".jsonl")
	sub := filepath.Join(projects, id, "subagents")

	if err := os.MkdirAll(sub, 0o750); err != nil {
		t.Fatal(err)
	}

	for _, f := range []string{path, filepath.Join(sub, "a.jsonl")} {
		if err := os.WriteFile(f, []byte("{}\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	return path
}

func TestTranscriptsOnlyOfEndedLaunches(t *testing.T) {
	t.Parallel()

	h := newHost(t, nil)
	c := classOf(t, h, classTranscripts)
	old, now := time.Now().Add(-40*24*time.Hour).Unix(), time.Now().Unix()
	projects := filepath.Join(t.TempDir(), "claude", "projects", "-x")
	gone, running := writeTranscript(t, projects, "gone"), writeTranscript(t, projects, "running")
	recent, held := writeTranscript(t, projects, "recent"), writeTranscript(t, projects, "held")
	outside := filepath.Join(t.TempDir(), "outside.jsonl")

	if err := os.WriteFile(outside, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	put(t, h, &session.Session{Name: "chat-run", Kind: session.KindChat, State: session.StateRunning, StartedAt: 1, ClaudeID: "running"})
	put(t, h, &session.Session{Name: "chat-held", Kind: session.KindChat, State: session.StateEnded, StartedAt: 1, EndedAt: old, ClaudeID: "held"})

	addLaunch(t, h, "chat-gone", "gone", gone, old)
	addLaunch(t, h, "chat-run", "running", running, old)
	addLaunch(t, h, "chat-recent", "recent", recent, now)
	addLaunch(t, h, "chat-other", "held", held, old)
	addLaunch(t, h, "chat-outside", "outside", outside, old)

	if got, err := c.Held(t.Context(), time.Now(), c.Keep); err != nil || got.Count != 1 || got.Bytes == 0 {
		t.Fatalf("held %+v, %v; want the gone session's transcript and its subagent dir", got, err)
	}

	if _, err := c.Drop(t.Context(), time.Now(), c.Keep); err != nil {
		t.Fatal(err)
	}

	for path, want := range map[string]bool{gone: false, strings.TrimSuffix(gone, ".jsonl"): false, running: true, recent: true, held: true,
		outside: true} {
		if _, err := os.Stat(path); (err == nil) != want {
			t.Errorf("%s kept %t, want %t", path, err == nil, want)
		}
	}

	wantIdleLaunchesDropped(t, h)
}

// readOnly moves h's data to its read handle and leaves DB() a closed one, so a read that reaches the writer fails.
func readOnly(t *testing.T, h *fakeHost) {
	t.Helper()

	h.read = h.db

	dir := t.TempDir()

	closed, err := storetest.Open(t, &paths.Paths{Root: dir, Work: filepath.Join(dir, "_work"), Run: filepath.Join(dir, ".run"), DB: filepath.Join(dir, "patrol.db")})
	if err != nil {
		t.Fatal(err)
	}

	if err = closed.Close(); err != nil {
		t.Fatal(err)
	}

	h.db = closed
}

func TestEndedTranscriptsReadsReadDB(t *testing.T) {
	t.Parallel()

	h := newHost(t, nil)
	c := classOf(t, h, classTranscripts)
	old := time.Now().Add(-40 * 24 * time.Hour).Unix()
	gone := writeTranscript(t, filepath.Join(t.TempDir(), "claude", "projects", "-x"), "gone")

	addLaunch(t, h, "chat-gone", "gone", gone, old)
	readOnly(t, h)

	if got, err := c.Held(t.Context(), time.Now(), c.Keep); err != nil || got.Count != 1 {
		t.Fatalf("held %+v, %v; want the ended transcript counted through ReadDB", got, err)
	}

	if _, err := c.Drop(t.Context(), time.Now(), c.Keep); err != nil {
		t.Fatal(err)
	}

	if _, err := os.Stat(gone); err == nil {
		t.Error("transcript kept, want it dropped")
	}
}

func TestLaunchStaleRowsReadsReadDB(t *testing.T) {
	t.Parallel()

	h := newHost(t, nil)
	c := classOf(t, h, classLaunches)
	old := time.Now().Add(-40 * 24 * time.Hour).Unix()

	addLaunch(t, h, "chat-a", "a", "", old)
	addLaunch(t, h, "chat-b", "b", "", old)
	readOnly(t, h)

	if got, err := c.Held(t.Context(), time.Now(), features.RowKeep); err != nil || got.Count != 2 {
		t.Fatalf("held %+v, %v; want both idle launches counted through ReadDB", got, err)
	}
}

// wantIdleLaunchesDropped drops the launches class at the row keep: the launch of a running session and the recent one stay.
func wantIdleLaunchesDropped(t *testing.T, h *fakeHost) {
	t.Helper()

	c := classOf(t, h, classLaunches)

	if _, err := c.Drop(t.Context(), time.Now(), features.RowKeep); err != nil {
		t.Fatal(err)
	}

	var left int
	if err := h.db.QueryRowContext(t.Context(), `SELECT count(*) FROM launch`).Scan(&left); err != nil || left != 2 {
		t.Errorf("%d launches left, %v; want the running session's and the recent one", left, err)
	}
}

// fakeClaude starts sleep under the name claude and returns its pid; it skips the test where that cannot work.
func fakeClaude(t *testing.T, dir string) int {
	t.Helper()

	sleep, err := exec.LookPath("sleep")
	if err != nil {
		t.Skip(err)
	}

	bin := filepath.Join(dir, "claude")
	if err = os.Symlink(sleep, bin); err != nil {
		t.Fatal(err)
	}

	cmd := exec.CommandContext(t.Context(), bin, "60")
	if err = cmd.Start(); err != nil {
		t.Skip(err)
	}

	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })

	if !(&session.Session{PID: cmd.Process.Pid}).Alive() {
		t.Skip("ps cannot see the fake claude")
	}

	return cmd.Process.Pid
}

func TestStatuslineKeepIsConfigured(t *testing.T) {
	t.Parallel()

	run := t.TempDir()
	dir := filepath.Join(run, "usage")

	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}

	file := filepath.Join(dir, usage.File("chat-old"))
	if err := os.WriteFile(file, []byte(`{"ctx":10}`), 0o600); err != nil {
		t.Fatal(err)
	}

	old := time.Now().Add(-3 * time.Hour)
	if err := os.Chtimes(file, old, old); err != nil {
		t.Fatal(err)
	}

	h := newHost(t, nil)

	s := New(h, Config{Run: run, StatuslineKeep: 100 * time.Hour, LaunchRowKeep: 48 * time.Hour})
	if err := s.refreshContext(t.Context()); err != nil {
		t.Fatal(err)
	}

	if _, err := os.Stat(file); err != nil {
		t.Fatalf("a reading younger than statusline_keep is gone: %v", err)
	}

	s = New(h, Config{Run: run, StatuslineKeep: time.Hour, LaunchRowKeep: 48 * time.Hour})
	if err := s.refreshContext(t.Context()); err != nil {
		t.Fatal(err)
	}

	if _, err := os.Stat(file); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a reading older than statusline_keep stays: %v", err)
	}
}

func TestLaunchRowKeepIsConfigured(t *testing.T) {
	t.Parallel()

	s := New(newHost(t, nil), Config{LaunchRowKeep: 48 * time.Hour})

	for _, rec := range s.Module().Reclaim {
		if rec.Class == classLaunches && rec.Keep != 48*time.Hour {
			t.Errorf("the launch rows class keeps %v, want launch_row_keep", rec.Keep)
		}
	}
}
