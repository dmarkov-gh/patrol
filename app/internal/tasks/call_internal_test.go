package tasks

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"patrol/internal/agents"
	"patrol/internal/bus"
	"patrol/internal/card"
	"patrol/internal/paths"
	"patrol/internal/session"
	"patrol/internal/store/storetest"
	"patrol/internal/tasktracker"
	"patrol/internal/testkit"
	"patrol/internal/tracker"
)

// claudeCtx is t's context naming a claude that exits at once; a run that starts claude goes under it.
func claudeCtx(t *testing.T) context.Context {
	t.Helper()

	return testkit.FakeBin(t.Context(), t, "claude", "#!/bin/sh\nexit 0\n")
}

// callFixture is a task K-1 whose the planner row is ended, with HOME set so a run reads a transcript under the test's dir.
func callFixture(t *testing.T) (tk *Tasks, ss *session.Sessions, planner *session.Session) {
	t.Helper()

	return callFixtureOn(t, nil)
}

// callFixtureOn is callFixture with the sessions on profiles.
func callFixtureOn(t *testing.T, profiles *session.Profiles) (tk *Tasks, ss *session.Sessions, planner *session.Session) {
	t.Helper()

	dir := t.TempDir()
	t.Setenv("HOME", filepath.Join(dir, "home"))

	if err := os.MkdirAll(filepath.Join(dir, ".claude"), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(dir, ".claude", "settings.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}

	p := &paths.Paths{Root: dir, Work: filepath.Join(dir, "_work"), Run: filepath.Join(dir, ".run"), DB: filepath.Join(dir, "patrol.db")}
	sh(t, dir, "mkdir -p _work/tasks/K-1 && git -C _work init -q && touch _work/tasks/K-1/task.md")

	db, err := storetest.Open(t, p)
	if err != nil {
		t.Fatal(err)
	}

	ss = session.NewWith(p, db, testRoles, nil, profiles)
	planner = &session.Session{Name: "K-1", Kind: session.KindPlanner, Task: "K-1", Cwd: dir, ClaudeID: "conv-1", Chrome: true,
		State: session.StateEnded, StartedAt: 1}

	if err = ss.Put(t.Context(), planner); err != nil {
		t.Fatal(err)
	}

	tk = New(p, db, ss, nil, card.New(&card.Config{Tracker: tasktracker.Settings{Site: "https://x"}}, p, db))

	return tk, ss, planner
}

// fakeClaude starts a process whose executable path holds "claude" and returns its pid; it skips the test where that
// cannot work.
func fakeClaude(t *testing.T) int {
	t.Helper()

	sleep, err := exec.LookPath("sleep")
	if err != nil {
		t.Skip(err)
	}

	bin := filepath.Join(t.TempDir(), "claude")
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

func TestCallArgs(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	m := session.Model{Model: "opus", Effort: "medium"}

	mcp, err := session.LaunchMCP(root, &session.LaunchSpec{Servers: m.MCP})
	if err != nil {
		t.Fatal(err)
	}

	args := callArgs(testRoles, m, "K-1", "{}", mcp)
	line := strings.Join(args, " ")

	for _, want := range []string{"claude -p", "--model opus", "--effort medium", "--disallowedTools AskUserQuestion",
		"--permission-prompts none", "--output-format stream-json", "-n K-1", "--settings {}", "--strict-mcp-config"} {
		if !strings.Contains(line, want) {
			t.Errorf("no %q in %q", want, line)
		}
	}

	if slices.Contains(args, "--mcp-config") || slices.Contains(args, "--chrome") {
		t.Errorf("a server or browser in %q", line)
	}
}

func TestCallArgsListedServers(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	m := session.Model{Model: "opus", Effort: "medium"}

	cfg := `{"mcpServers": {"jira": {"type": "http", "url": "https://jira.example/mcp"}, "other": {"command": "x"}}}`
	if err := os.WriteFile(filepath.Join(root, ".mcp.json"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}

	m.MCP = []string{"jira"}

	mcp, err := session.LaunchMCP(root, &session.LaunchSpec{Servers: m.MCP})
	if err != nil {
		t.Fatal(err)
	}

	args := callArgs(testRoles, m, "K-1", "{}", mcp)
	i := slices.Index(args, "--mcp-config")

	if !slices.Contains(args, "--strict-mcp-config") || i < 0 || !strings.Contains(args[i+1], `"jira"`) ||
		strings.Contains(args[i+1], "other") {
		t.Errorf("listed server: %q", strings.Join(args, " "))
	}
}

// waitEnded waits for the run's row to end, as its process exits at once.
func waitEnded(t *testing.T, ss *session.Sessions, name string) {
	t.Helper()

	deadline := time.Now().Add(time.Minute)

	for {
		s, err := ss.Get(t.Context(), name)
		if err == nil && s != nil && s.State == session.StateEnded {
			return
		}

		if time.Now().After(deadline) {
			t.Fatalf("%s did not end: row %+v, %v", name, s, err)
		}

		time.Sleep(10 * time.Millisecond)
	}
}

// writeUsage gives planner a transcript that fills 100000 of the default 200000 tokens.
func writeUsage(t *testing.T, ss *session.Sessions, planner *session.Session) {
	t.Helper()

	path := ss.Transcript(planner)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}

	line := `{"type":"assistant","message":{"usage":{"input_tokens":1,"cache_read_input_tokens":99999,"cache_creation_input_tokens":0}}}` + "\n"
	if err := os.WriteFile(path, []byte(line), 0o600); err != nil {
		t.Fatal(err)
	}
}

// onCall runs the call under ctx with contextSave and returns the row it left, once the run has ended.
func onCall(ctx context.Context, t *testing.T, tk *Tasks, ss *session.Sessions, contextSave int) *session.Session {
	t.Helper()

	if err := tk.Call(ctx, "K-1", contextSave); err != nil {
		t.Fatal(err)
	}

	got, err := ss.Get(t.Context(), "K-1")
	if err != nil || got == nil {
		t.Fatalf("row after the call: %+v, %v", got, err)
	}

	waitEnded(t, ss, "K-1")

	return got
}

// Below contextSave percent the row's conversation is resumed; at it a new one starts. No tab opens.
//
//nolint:paralleltest // the fixture sets the environment
func TestCallResumesBelowContextSave(t *testing.T) {
	tk, ss, planner := callFixture(t)
	ctx := claudeCtx(t)
	writeUsage(t, ss, planner)

	below := onCall(ctx, t, tk, ss, 60)
	if below.ClaudeID != "conv-1" || below.Chrome || below.Workspace != "" || below.Kind != session.KindPlanner {
		t.Errorf("below the limit: %+v", below)
	}

	at := onCall(ctx, t, tk, ss, 50)
	if at.ClaudeID == "" || at.ClaudeID == "conv-1" || at.Chrome || at.Workspace != "" {
		t.Errorf("at the limit: %+v", at)
	}

	if _, err := os.Stat(filepath.Join(tk.paths.Work, "tasks", "K-1", callLogDir, callLog)); err != nil {
		t.Errorf("no run log: %v", err)
	}
}

// A planner row on the patrol profile, where Route's default for the planner is work, resumes its conversation from that profile's dir.
//
//nolint:paralleltest // the fixture sets the environment
func TestCallResumesStoredProfile(t *testing.T) {
	cfg := t.TempDir()
	profiles := &session.Profiles{Dirs: map[string]session.Profile{
		session.RoutePatrol: {ConfigDir: filepath.Join(cfg, "patrol")}, session.RouteWork: {ConfigDir: filepath.Join(cfg, "work")}}}

	tk, ss, planner := callFixtureOn(t, profiles)
	planner.Profile = session.RoutePatrol

	if err := ss.Put(t.Context(), planner); err != nil {
		t.Fatal(err)
	}

	writeUsage(t, ss, planner)

	got := onCall(claudeCtx(t), t, tk, ss, 60)
	if got.ClaudeID != "conv-1" || got.Profile != session.RoutePatrol {
		t.Errorf("the call left %q on %q", got.ClaudeID, got.Profile)
	}

	l, ok, err := ss.Launches().Latest(t.Context(), "K-1")
	if err != nil || !ok || l.Profile != session.RoutePatrol || l.ClaudeID != "conv-1" ||
		!strings.HasPrefix(l.Transcript, profiles.Dirs[session.RoutePatrol].ConfigDir) {
		t.Errorf("launch %+v, %t, %v", l, ok, err)
	}
}

//nolint:paralleltest // the fixture sets the environment
func TestCallState(t *testing.T) {
	tk, ss, planner := callFixture(t)
	ctx := t.Context()

	if _, err := tk.db.ExecContext(ctx, `INSERT INTO task (key) VALUES ('K-1')`); err != nil {
		t.Fatal(err)
	}

	put := func(state session.State, workspace string) error {
		planner.State, planner.Workspace = state, workspace

		return ss.Put(ctx, planner)
	}

	// Each step changes what the one before left.
	for _, c := range []struct {
		name string
		key  string
		step func() error
		want string
	}{
		{"ended", "K-1", func() error { return nil }, CallReady},
		{"no row", "NONE-1", func() error { return nil }, ""},
		{"stopped", "K-1", func() error { return tk.SetRun(ctx, "K-1", tracker.RunStop, "user") }, ""},
		{"on call", "K-1", func() error {
			return errors.Join(tk.SetRun(ctx, "K-1", tracker.RunAuto, "user"), put(session.StateRunning, ""))
		}, CallRunning},
		{"asking", "K-1", func() error {
			_, err := tk.Ask(ctx, "K-1", "Which one?", nil)

			return err
		}, CallWaiting},
		{"answered", "K-1", func() error { return tk.Answer(ctx, "K-1", 1, "", "this one") }, CallRunning},
		{"ended again", "K-1", func() error { return put(session.StateEnded, "") }, CallReady},
	} {
		if err := c.step(); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}

		if got, err := tk.CallState(ctx, c.key); err != nil || got != c.want {
			t.Errorf("%s: %q, %v; want %q", c.name, got, err, c.want)
		}
	}
}

func TestPlannerLaunchUsesRegistrySkill(t *testing.T) {
	t.Parallel()

	if got, want := PlannerCommand(), "/"+agents.Skill("planner"); got != want || got != "/task-start" {
		t.Errorf("planner command %q, want %q from the registry", got, want)
	}
}

// eventCounts counts the task's journal events by kind.
func eventCounts(t *testing.T, tk *Tasks, key string) map[string]int {
	t.Helper()

	rows, err := tk.db.QueryContext(t.Context(), `SELECT kind FROM event WHERE task = ?`, key)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()

	counts := map[string]int{}

	for rows.Next() {
		var kind string
		if err = rows.Scan(&kind); err != nil {
			t.Fatal(err)
		}

		counts[kind]++
	}

	if err = rows.Err(); err != nil {
		t.Fatal(err)
	}

	return counts
}

// A note is one comment and one say, and reaches a planner without a tab only as a waiting message.
//
//nolint:paralleltest // the fixture sets the environment
func TestNoteJournalsCommentAndSay(t *testing.T) {
	tk, ss, _ := callFixture(t)
	ctx := t.Context()

	now, err := tk.Note(ctx, "K-1", "what is the status?")
	if err != nil || now {
		t.Fatalf("note: now %v, %v", now, err)
	}

	counts := eventCounts(t, tk, "K-1")
	if counts["comment"] != 1 || counts["say"] != 1 {
		t.Errorf("events %v, want one comment and one say", counts)
	}

	pending, err := ss.Pending(ctx, "K-1")
	if err != nil || len(pending) != 1 || pending[0].Sender != "user" {
		t.Errorf("pending %+v, %v", pending, err)
	}
}

// A note with a file keeps it on the note's delivery; the planner's body names its path and the comment names the delivery.
//
//nolint:paralleltest // the fixture sets the environment
func TestNoteCarriesFiles(t *testing.T) {
	tk, ss, _ := callFixture(t)
	ctx := t.Context()

	_, err := tk.Note(ctx, "K-1", "see the shot", bus.Upload{Kind: "image", Name: "shot.png", Data: []byte("png")})
	if err != nil {
		t.Fatal(err)
	}

	pending, err := ss.Pending(ctx, "K-1")
	if err != nil || len(pending) != 1 {
		t.Fatalf("pending %+v, %v", pending, err)
	}

	id := pending[0].ID
	path := filepath.Join("_work", "bus", "deliveries", strconv.FormatInt(id, 10), "1-shot.png")

	if want := "see the shot\n\nFiles: " + path; pending[0].Text != want {
		t.Errorf("body %q; want %q", pending[0].Text, want)
	}

	if b, rerr := os.ReadFile(filepath.Join(tk.paths.Work, "bus", "deliveries", strconv.FormatInt(id, 10), "1-shot.png")); rerr != nil ||
		string(b) != "png" {
		t.Errorf("stored file %q, %v", b, rerr)
	}

	var task string
	if err = tk.db.QueryRowContext(ctx, `SELECT task FROM delivery WHERE id = ?`, id).Scan(&task); err != nil || task != "K-1" {
		t.Errorf("note task %q, %v", task, err)
	}

	if got := messageOf(t, tk, EventComment); got != id {
		t.Errorf("comment names delivery %d; want %d", got, id)
	}
}

// messageOf is the delivery the task's newest journal event of kind names.
func messageOf(t *testing.T, tk *Tasks, kind string) int64 {
	t.Helper()

	journal, err := tk.Journal(t.Context(), "K-1", 10)
	if err != nil {
		t.Fatal(err)
	}

	var got int64

	for _, e := range journal {
		if e.Kind == kind {
			got = e.Message
		}
	}

	return got
}

func TestAddSessionsCountsALiveHQ(t *testing.T) {
	t.Parallel()

	planner := session.Session{Name: "K-1", Kind: session.KindPlanner, Task: "K-1", State: session.StateRunning, PID: fakeClaude(t)}

	task := Task{Key: "K-1"}
	addSessions(&task, nil)

	if task.Planner || task.PlannerRan {
		t.Error("a task with no planner row has run planner")
	}

	task = Task{Key: "K-1"}
	addSessions(&task, []session.Session{planner})

	if !task.Planner || !task.PlannerRan {
		t.Error("a live headless planner did not count")
	}

	planner.PID = 0
	task = Task{Key: "K-1"}
	addSessions(&task, []session.Session{planner})

	if task.Planner {
		t.Error("a dead planner counted")
	}

	if !task.PlannerRan {
		t.Error("an ended planner row did not count as a run")
	}
}

// Start and Call refuse while the planner row runs alive.
//
//nolint:paralleltest // the fixture sets the environment
func TestStartRefusesLiveHQ(t *testing.T) {
	tk, ss, planner := callFixture(t)
	ctx := t.Context()

	if _, err := tk.db.ExecContext(ctx, `INSERT INTO task (key) VALUES ('K-1')`); err != nil {
		t.Fatal(err)
	}

	planner.State, planner.PID = session.StateRunning, fakeClaude(t)
	if err := ss.Put(ctx, planner); err != nil {
		t.Fatal(err)
	}

	if err := tk.start(ctx, "K-1", "go"); !errors.Is(err, session.ErrRunning) {
		t.Fatalf("start during a run: %v", err)
	}

	if err := tk.Call(ctx, "K-1", 60); !errors.Is(err, session.ErrRunning) {
		t.Fatalf("call during a run: %v", err)
	}
}

// Once the row ended, Start runs the planner headless: no workspace.
//
//nolint:paralleltest // the fixture sets the environment
func TestStartRunsHeadless(t *testing.T) {
	tk, ss, _ := callFixture(t)
	ctx := claudeCtx(t)

	if _, err := tk.db.ExecContext(ctx, `INSERT INTO task (key) VALUES ('K-1')`); err != nil {
		t.Fatal(err)
	}

	if err := tk.start(ctx, "K-1", "go"); err != nil {
		t.Fatalf("start: %v", err)
	}

	waitEnded(t, ss, "K-1")

	got, err := ss.Get(ctx, "K-1")
	if err != nil || got == nil || got.Workspace != "" || got.Kind != session.KindPlanner {
		t.Fatalf("row after start: %+v, %v", got, err)
	}
}
