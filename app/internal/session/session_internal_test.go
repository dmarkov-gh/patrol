package session

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"patrol/internal/bus"
	"patrol/internal/cmux"
	"patrol/internal/launch"
	"patrol/internal/paths"
	"patrol/internal/proc"
	"patrol/internal/supervise"
	"patrol/internal/testkit"
)

func TestOtherTerminal(t *testing.T) {
	t.Parallel()

	own := cmux.Surface{ID: "s1", Type: "terminal"}
	web := cmux.Surface{ID: "b1", Type: "browser"}
	two := cmux.Surface{ID: "s2", Type: "terminal"}

	if otherTerminal(nil, "s1") {
		t.Error("empty list: want false")
	}

	if otherTerminal([]cmux.Surface{own, web, {ID: "b2", Type: "browser"}}, "s1") {
		t.Error("own tab plus browsers: want false")
	}

	if !otherTerminal([]cmux.Surface{own, web, two}, "s1") {
		t.Error("second terminal: want true")
	}
}

// The launch script must hand claude its arguments verbatim, quotes and newlines included.
func TestScript(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	m := &Sessions{paths: &paths.Paths{Root: dir, Work: filepath.Join(dir, "_work"), Run: filepath.Join(dir, ".run")}}
	args := []string{"printf", `%s|`, "it's", "a\nb", "$HOME", "--append-system-prompt", "`x`"}

	file, err := m.script("KEY:pictures:ui", "", dir, args)
	if err != nil {
		t.Fatal(err)
	}

	if filepath.Base(file) != "KEY_pictures_ui.zsh" {
		t.Errorf("file %s", file)
	}

	data, _ := os.ReadFile(file)
	if !strings.HasSuffix(strings.SplitN(string(data), "\n", 2)[0], " 'KEY:pictures:ui' $$") {
		t.Errorf("script reports %q", data)
	}

	// Skip the pid report, which needs bin/patrol.
	body := strings.SplitN(string(data), "\n", 2)[1]

	out, err := exec.CommandContext(t.Context(), "zsh", "-c", body).Output()
	if err != nil {
		t.Fatal(err)
	}

	if got, want := string(out), "it's|a\nb|$HOME|--append-system-prompt|`x`|"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestTarget(t *testing.T) {
	t.Parallel()

	if got := (&Session{Workspace: "w1", Surface: "s1"}).Target(); got != "s1" {
		t.Errorf("with a surface: %q", got)
	}

	if got := (&Session{Workspace: "w1"}).Target(); got != "w1" {
		t.Errorf("without a surface: %q", got)
	}
}

func TestPutRejectsUnknownKind(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	f := newFake(t)

	if err := f.m.Put(ctx, &Session{Name: "s", Kind: "zzz", State: StateEnded}); !errors.Is(err, ErrKind) {
		t.Fatalf("unknown kind: %v", err)
	}

	if got, err := f.m.Get(ctx, "s"); err != nil || got != nil {
		t.Fatalf("session stored: %+v, %v", got, err)
	}
}

func TestPutKeepsCaller(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	f := newFake(t)

	if err := f.m.Put(ctx, &Session{Name: "ask:sage:1", Kind: KindStep, State: StateEnded, Caller: "item:3:coder:1"}); err != nil {
		t.Fatal(err)
	}

	got, err := f.m.Get(ctx, "ask:sage:1")
	if err != nil || got == nil || got.Caller != "item:3:coder:1" {
		t.Fatalf("get: %+v, %v", got, err)
	}

	list, err := f.m.List(ctx, "")
	if err != nil || len(list) != 1 || list[0].Caller != "item:3:coder:1" {
		t.Fatalf("list: %+v, %v", list, err)
	}
}

func TestPutStoresConfiguredProfile(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	f := newFake(t)
	repos := t.TempDir()
	f.m.profiles = &Profiles{Dirs: map[string]Profile{"third": {}}, Repos: repos}

	if err := f.m.profiles.SetFolders([]Folder{{Path: repos, Profile: "third"}}); err != nil {
		t.Fatal(err)
	}

	for name, given := range map[string]string{"routed": "", "unknown": "nope"} {
		if err := f.m.Put(ctx, &Session{Name: name, Kind: KindChat, State: StateEnded, Profile: given}); err != nil {
			t.Fatal(err)
		}

		if got, err := f.m.Get(ctx, name); err != nil || got == nil || got.Profile != "third" {
			t.Errorf("%s: %+v, %v", name, got, err)
		}
	}
}

func TestDeleteRowClosesSessionRows(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	f := newFake(t)

	if err := f.m.Put(ctx, &Session{Name: "K-1", Kind: KindPlanner, State: StateEnded}); err != nil {
		t.Fatal(err)
	}

	ids := make([]int64, 0, 2)

	for _, to := range []string{"K-1", "K-2"} {
		id, err := bus.Insert(ctx, f.m.db, &bus.Row{At: 1, Channel: bus.ChannelSession, Recipient: to, Sender: "s", Blocks: bus.TextBlocks("b"),
			Expects: bus.ExpectsAnswer})
		if err != nil {
			t.Fatal(err)
		}

		ids = append(ids, id)
	}

	if err := f.m.DeleteRow(ctx, "K-1"); err != nil {
		t.Fatal(err)
	}

	for i, want := range []string{"read recipient gone patrol", "queued  "} {
		var got string

		err := f.m.db.QueryRowContext(ctx, `SELECT transport||' '||reason||' '||closed_by FROM delivery WHERE id = ?`, ids[i]).Scan(&got)
		if err != nil || got != want {
			t.Errorf("row %d: %q, %v; want %q", ids[i], got, err, want)
		}
	}

	if got, err := f.m.Get(ctx, "K-1"); err != nil || got != nil {
		t.Errorf("session row stays: %+v, %v", got, err)
	}
}

func TestSayFilesOnly(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	f := newFake(t)

	id, handed, err := f.m.SayFiles(ctx, &bus.Row{Recipient: "K-1", Sender: "user", Expects: bus.ExpectsAnswer},
		[]bus.Upload{{Kind: bus.UploadImage, Name: "a.png", Data: []byte("png")}})
	if err != nil || handed {
		t.Fatalf("say %d, handed %v, %v; want a stored row", id, handed, err)
	}

	events, err := f.m.Pending(ctx, "K-1")
	want := "Files: " + filepath.Join("_work", "bus", "deliveries", strconv.FormatInt(id, 10), "1-a.png")

	if err != nil || len(events) != 1 || events[0].Text != want {
		t.Fatalf("pending %+v, %v; want the Files line %q", events, err, want)
	}

	files, err := bus.Files(ctx, f.m.db, id)
	if err != nil || len(files) != 1 || files[0] != (bus.File{Kind: bus.UploadImage, Name: "a.png", File: "1-a.png"}) {
		t.Errorf("files %+v, %v", files, err)
	}
}

func TestStopAndEndedLeavePlannerRowsQueued(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	f := newFake(t)

	if err := f.m.Put(ctx, &Session{Name: "K-1", Kind: KindPlanner, State: StateRunning}); err != nil {
		t.Fatal(err)
	}

	id, err := bus.Insert(ctx, f.m.db, &bus.Row{At: 1, Channel: bus.ChannelSession, Recipient: "K-1", Sender: "s", Blocks: bus.TextBlocks("b"),
		Expects: bus.ExpectsAnswer})
	if err != nil {
		t.Fatal(err)
	}

	for name, end := range map[string]func() error{
		"Stop":  func() error { return f.m.Stop(ctx, "K-1") },
		"Ended": func() error { return f.m.Ended(ctx, "K-1") },
	} {
		if err = end(); err != nil {
			t.Fatalf("%s: %v", name, err)
		}

		var got string
		if err = f.m.db.QueryRowContext(ctx, `SELECT transport||' '||reason FROM delivery WHERE id = ?`, id).Scan(&got); err != nil || got != "queued " {
			t.Errorf("after %s: %q, %v; want a queued row with no reason", name, got, err)
		}
	}
}

func TestStartedRecordsSurface(t *testing.T) {
	ctx := t.Context()
	f := newFake(t)

	if err := f.m.Put(ctx, &Session{Name: "s", Kind: KindChat, State: StateEnded}); err != nil {
		t.Fatal(err)
	}

	t.Setenv("CMUX_WORKSPACE_ID", "ws-x")
	t.Setenv("CMUX_SURFACE_ID", "sf-x")

	if err := f.m.Started(ctx, "s", 1); err != nil {
		t.Fatal(err)
	}

	got, err := f.m.Get(ctx, "s")
	if err != nil {
		t.Fatal(err)
	}

	if got.Workspace != "ws-x" || got.Surface != "sf-x" || got.Target() != "sf-x" {
		t.Errorf("workspace %q, surface %q, target %q", got.Workspace, got.Surface, got.Target())
	}
}

func TestStartedKeepsSurfaceWithoutEnv(t *testing.T) {
	ctx := t.Context()
	f := newFake(t)

	if err := f.m.Put(ctx, &Session{Name: "s", Kind: KindChat, Surface: "sf-old", State: StateEnded}); err != nil {
		t.Fatal(err)
	}

	t.Setenv("CMUX_SURFACE_ID", "")

	if err := f.m.Started(ctx, "s", 1); err != nil {
		t.Fatal(err)
	}

	got, err := f.m.Get(ctx, "s")
	if err != nil {
		t.Fatal(err)
	}

	if got.Surface != "sf-old" {
		t.Errorf("surface %q", got.Surface)
	}
}

var errCmux = errors.New("cmux down")

// A failed start must not leave the previous run's tab in the row.
func TestStartDropsOldSurface(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	f := newFake(t)
	f.m.create = func(context.Context, *cmux.NewWorkspace) (string, error) { return "", errCmux }
	s := &Session{Name: "s", Kind: KindChat, Cwd: t.TempDir(), Workspace: "ws-gone", Surface: "sf-old", State: StateEnded}

	if err := f.m.Put(ctx, s); err != nil {
		t.Fatal(err)
	}

	if err := f.m.Start(ctx, s, &Launch{}, ""); !errors.Is(err, errCmux) {
		t.Fatalf("Start error %v, want %v", err, errCmux)
	}

	got, err := f.m.Get(ctx, "s")
	if err != nil {
		t.Fatal(err)
	}

	if got.Surface != "" {
		t.Errorf("surface %q kept from the previous run", got.Surface)
	}
}

// patrolCmux is a cmux with patrol's workspace P, holding its own terminal and the tab mine, and a workspace w; log is
// its call log.
func patrolCmux(t *testing.T) (ctx context.Context, log string) {
	t.Helper()

	log = filepath.Join(t.TempDir(), "calls")

	return testkit.FakeBin(t.Context(), t, "cmux", `#!/bin/sh
echo "$*" >> '`+log+`'
case "$*" in
'--json workspace list') echo '[{"id":"P","title":"patrol","description":"{\"name\":\"patrol\",\"beat\":1}"},{"id":"w","title":"w"}]';;
*surface.list*) echo '{"surfaces":[{"id":"app","type":"terminal"},{"id":"mine","type":"terminal"}]}';;
esac
`), log
}

func TestCloseViewKeepsPatrol(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		name     string
		s        Session
		closed   string
		noCloses bool
	}{
		{"chat", Session{Kind: KindChat, Workspace: "P", Surface: "mine"}, `surface.close {"surface_id":"mine"}`, false},
		{"planner", Session{Kind: KindPlanner, Workspace: "P", Surface: "mine"}, `surface.close {"surface_id":"mine"}`, false},
		{"tab unknown", Session{Kind: KindChat, Workspace: "P"}, "", true},
		{"tab unknown in its own workspace", Session{Kind: KindChat, Workspace: "w"}, "workspace close --workspace w", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			ctx, log := patrolCmux(t)
			newFake(t).m.closeView(ctx, &c.s)

			calls, _ := os.ReadFile(log)
			if strings.Contains(string(calls), "close --workspace P") || !strings.Contains(string(calls), c.closed) ||
				c.noCloses && strings.Contains(string(calls), "close") {
				t.Errorf("calls: %s", calls)
			}
		})
	}
}

// The tab the launch script reports survives Start's closing write when the new workspace's tabs cannot be listed.
func TestStartKeepsReportedSurface(t *testing.T) { //nolint:paralleltest // sets env
	ctx := t.Context()
	f := newFake(t)
	f.m.surfaces = func(context.Context, string) ([]cmux.Surface, error) { return nil, errCmux }
	f.m.create = func(ctx context.Context, _ *cmux.NewWorkspace) (string, error) {
		t.Setenv("CMUX_WORKSPACE_ID", "")
		t.Setenv("CMUX_SURFACE_ID", "sf-new")

		return "ws-new", f.m.Started(ctx, "s", 1)
	}
	s := &Session{Name: "s", Kind: KindChat, Cwd: t.TempDir(), Surface: "sf-old", State: StateEnded}

	if err := f.m.Put(ctx, s); err != nil {
		t.Fatal(err)
	}

	if err := f.m.Start(ctx, s, &Launch{}, ""); !errors.Is(err, ErrStart) {
		t.Fatalf("Start error %v, want %v", err, ErrStart)
	}

	got, err := f.m.Get(ctx, "s")
	if err != nil {
		t.Fatal(err)
	}

	if got.Surface != "sf-new" || got.Workspace != "ws-new" {
		t.Errorf("workspace %q, surface %q", got.Workspace, got.Surface)
	}
}

func TestDetachedOnExit(t *testing.T) {
	t.Parallel()

	m := newSessions(t)
	m.Sup = new(supervise.Node)
	ctx := t.Context()
	exited := make(chan struct{}, 2)
	s := &Session{Name: "item:1:coder:1", Kind: KindStep, Cwd: t.TempDir()}

	err := m.Detached(ctx, s, []string{"sh", "-c", "exit 0"}, "prompt", filepath.Join(t.TempDir(), "log"), func() { exited <- struct{}{} })
	if err != nil {
		t.Fatal(err)
	}

	waitExit(t, exited)

	got, err := m.Get(ctx, s.Name)
	if err != nil || got == nil || got.State != StateEnded {
		t.Fatalf("row after exit %+v, %v", got, err)
	}

	m.Sup.Wait()

	select {
	case <-exited:
		t.Fatal("onExit ran twice")
	default:
	}
}

func TestDetachedHoldsAwake(t *testing.T) {
	t.Parallel()

	m := newSessions(t)
	log := filepath.Join(t.TempDir(), "log")
	exited := make(chan struct{}, 1)
	onExit := func() { exited <- struct{}{} }

	var held, released []int

	take := func(pid int) (func(), error) {
		held = append(held, pid)

		return func() { released = append(released, pid) }, nil
	}
	m.holdRun = take
	m.holdPID = func(int) (func(), error) { return nil, os.ErrInvalid }

	s := &Session{Name: "item:1:coder:1", Kind: KindStep, Cwd: t.TempDir()}
	pidFile := filepath.Join(t.TempDir(), "pid")

	if err := m.Detached(t.Context(), s, []string{"sh", "-c", "echo $$ > " + pidFile}, "prompt", log, onExit); err != nil {
		t.Fatal(err)
	}

	waitExit(t, exited)

	if pid := readPID(t, pidFile); !slices.Equal(held, []int{pid}) || released != nil {
		t.Fatalf("pid %d: held %v, released %v", pid, held, released)
	}

	held, released = nil, nil
	m.holdPID, m.holdRun = take, nil

	if err := m.Exec(t.Context(), &Session{Name: "chat-x", Kind: KindChat, Cwd: t.TempDir()}, []string{"sh", "-c", "exit 1"}, "p"); err == nil {
		t.Fatal("a failed command ran fine")
	}

	if len(held) != 1 || !slices.Equal(released, held) {
		t.Fatalf("exec: held %v, released %v", held, released)
	}

	m.holdRun = func(int) (func(), error) { return nil, os.ErrNotExist }

	if err := m.Detached(t.Context(), s, []string{"sh", "-c", "exit 0"}, "prompt", log, onExit); err != nil {
		t.Fatal(err)
	}

	waitExit(t, exited)
}

func TestSetLowPowerHoldsRuns(t *testing.T) {
	t.Parallel()

	m := newSessions(t)
	ctx := t.Context()

	held := map[int]int{}
	m.holdRun = func(pid int) (func(), error) {
		held[pid]++

		return func() { held[pid]-- }, nil
	}
	m.alive = func(s *Session) bool { return s.PID != 13 }

	for _, s := range []Session{
		{Name: "live", State: StateRunning, PID: 11},
		{Name: "chat", State: StateRunning, PID: 12, Workspace: "ws"},
		{Name: "gone", State: StateRunning, PID: 13},
		{Name: "ended", State: StateEnded, PID: 14},
	} {
		s.Kind = KindStep
		if err := m.Put(ctx, &s); err != nil {
			t.Fatal(err)
		}
	}

	set := func(on bool, want map[int]int) {
		t.Helper()

		if err := m.SetLowPower(ctx, on); err != nil {
			t.Fatal(err)
		}

		maps.DeleteFunc(held, func(_, n int) bool { return n == 0 })

		if !maps.Equal(held, want) {
			t.Fatalf("low power %v: held %v, want %v", on, held, want)
		}
	}

	set(false, map[int]int{11: 1})
	set(false, map[int]int{11: 1})
	set(true, map[int]int{})

	exited := make(chan struct{}, 1)
	run := &Session{Name: "item:1:coder:1", Kind: KindStep, Cwd: t.TempDir()}

	err := m.Detached(ctx, run, []string{"sh", "-c", "exit 0"}, "p", filepath.Join(t.TempDir(), "log"),
		func() { exited <- struct{}{} })
	if err != nil {
		t.Fatal(err)
	}

	waitExit(t, exited)

	if len(held) != 0 {
		t.Fatalf("a run started in low power: held %v", held)
	}

	set(false, map[int]int{11: 1})
}

// A CLI process gets no SetLowPower: each launch reads the mode.
func TestCLILaunchSkipsHoldInLowPower(t *testing.T) {
	t.Parallel()

	m := newSessions(t)

	takes := 0
	take := func(int) (func(), error) {
		takes++

		return func() {}, nil
	}
	m.holdPID, m.holdRun = take, take

	exited := make(chan struct{}, 1)

	for i, c := range []struct {
		on    bool
		takes int
	}{{true, 0}, {false, 2}} {
		m.readLowPower = func(context.Context) bool { return c.on }
		hand := &Session{Name: fmt.Sprintf("chat-%d", i), Kind: KindChat, Cwd: t.TempDir()}
		run := &Session{Name: fmt.Sprintf("item:1:coder:%d", i), Kind: KindStep, Cwd: t.TempDir()}

		if err := m.Exec(t.Context(), hand, []string{"sh", "-c", "exit 0"}, "p"); err != nil {
			t.Fatal(err)
		}

		err := m.Detached(t.Context(), run, []string{"sh", "-c", "exit 0"}, "p", filepath.Join(t.TempDir(), "log"),
			func() { exited <- struct{}{} })
		if err != nil {
			t.Fatal(err)
		}

		waitExit(t, exited)

		if takes != c.takes {
			t.Fatalf("low power %v: %d takes, want %d", c.on, takes, c.takes)
		}
	}
}

func waitExit(t *testing.T, exited <-chan struct{}) {
	t.Helper()

	if !testkit.Await(t, "onExit runs", exited) {
		t.FailNow()
	}
}

func readPID(t *testing.T, file string) int {
	t.Helper()

	out, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}

	pid, err := strconv.Atoi(strings.TrimSpace(string(out)))
	if err != nil {
		t.Fatal(err)
	}

	return pid
}

func TestDetachedLongPrompt(t *testing.T) {
	t.Parallel()

	m := newSessions(t)
	exited := make(chan struct{})
	s := &Session{Name: "item:1:coder:1", Kind: KindStep, Cwd: t.TempDir()}
	log := filepath.Join(t.TempDir(), "log")
	prompt := strings.Repeat("x", maxArgBytes+1)

	// The resume flags take $0 and $1, so a third argument would be the prompt.
	err := m.Detached(t.Context(), s, []string{"sh", "-c", `echo "$# $(wc -c)"`}, prompt, log, func() { close(exited) })
	if err != nil {
		t.Fatal(err)
	}

	waitExit(t, exited)

	out, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}

	if got, want := strings.Fields(string(out)), []string{"1", strconv.Itoa(len(prompt))}; !slices.Equal(got, want) {
		t.Fatalf("args and stdin bytes %q, want %q", got, want)
	}
}

func TestStartArgsSeparatesPrompt(t *testing.T) {
	t.Parallel()

	m := newSessions(t)

	for _, prompt := range []string{"-p --help", ""} {
		started := m.startArgs(t.Context(), &Session{Name: "s", Kind: KindChat, Cwd: t.TempDir()}, []string{"claude"}, prompt)
		headless, stdin := withPrompt([]string{"claude"}, prompt)

		for _, args := range [][]string{started, headless} {
			if prompt == "" {
				if slices.Contains(args, "--") || slices.Contains(args, "") {
					t.Errorf("empty prompt: %q", args)
				}
			} else if !slices.Equal(args[len(args)-2:], []string{"--", prompt}) {
				t.Errorf("prompt %q: %q", prompt, args)
			}
		}

		if stdin != "" {
			t.Errorf("stdin %q", stdin)
		}
	}
}

// A run that exits after the SessionEnd hook freed its row leaves the newer run that took the row running.
func TestDetachedExitLeavesNewerRun(t *testing.T) {
	t.Parallel()

	m := newSessions(t)
	ctx := t.Context()
	exited := make(chan struct{}, 1)
	s := &Session{Name: "KEY", Kind: KindPlanner, Task: "KEY", Cwd: t.TempDir()}

	dir := t.TempDir()
	release := filepath.Join(dir, "release")
	// The directory check ends the process of a test that failed before the release.
	script := `while [ -d "$0" ] && [ ! -e "$0/release" ]; do sleep 0.01; done`

	err := m.Detached(ctx, s, []string{"sh", "-c", script, dir}, "prompt", filepath.Join(t.TempDir(), "log"),
		func() { exited <- struct{}{} })
	if err != nil {
		t.Fatal(err)
	}

	const newer = 424242
	if err = m.Set(ctx, "KEY", map[string]any{colPID: newer}); err != nil {
		t.Fatal(err)
	}

	if err = os.WriteFile(release, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	waitExit(t, exited)

	got, err := m.Get(ctx, "KEY")
	if err != nil || got == nil || got.State != StateRunning || got.PID != newer {
		t.Fatalf("row after the old run exited %+v, %v", got, err)
	}
}

func TestEndRun(t *testing.T) {
	t.Parallel()

	m := newSessions(t)
	ctx := t.Context()

	const own, other = 41, 42

	for _, c := range []struct {
		name      string
		state     State
		pid       int
		wantState State
		wantPID   int
	}{
		{"freed", StateRunning, 0, StateEnded, 0},
		{"parked", StateParked, own, StateParked, 0},
		{"newer", StateRunning, other, StateRunning, other},
	} {
		if err := m.Put(ctx, &Session{Name: c.name, Kind: KindChat, State: c.state, PID: c.pid, Surface: "sf"}); err != nil {
			t.Fatal(err)
		}

		m.endRun(ctx, c.name, own)

		got, err := m.Get(ctx, c.name)
		if err != nil || got == nil || got.State != c.wantState || got.PID != c.wantPID {
			t.Fatalf("%s: row %+v, %v", c.name, got, err)
		}

		if ended := c.wantPID == 0; ended != (got.EndedAt > 0) || ended != (got.Surface == "") {
			t.Errorf("%s: ended_at %d, surface %q", c.name, got.EndedAt, got.Surface)
		}
	}
}

// fakeClaude starts a process named claude and returns its pid; the test skips where ps cannot see it.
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

	if !(&Session{PID: cmd.Process.Pid}).Alive() {
		t.Skip("ps cannot see the fake claude")
	}

	return cmd.Process.Pid
}

func TestAliveWrongPIDStart(t *testing.T) {
	t.Parallel()

	pid := fakeClaude(t)

	start, err := proc.StartTime(pid)
	if err != nil {
		t.Fatal(err)
	}

	if !(&Session{PID: pid, PIDStart: start}).Alive() {
		t.Error("the real start is alive")
	}

	if (&Session{PID: pid, PIDStart: start + 1}).Alive() {
		t.Error("a wrong start is dead")
	}
}

func TestWaitCancelledCtx(t *testing.T) {
	t.Parallel()

	m := newSessions(t)
	m.waits.Start = time.Minute

	if err := m.Put(t.Context(), &Session{Name: "KEY", Kind: KindPlanner, Task: "KEY", Cwd: t.TempDir()}); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	begin := time.Now()

	err := m.wait(ctx, &Session{Name: "KEY"})
	if !errors.Is(err, context.Canceled) || time.Since(begin) > testkit.Bound(5*time.Second) {
		t.Fatalf("wait = %v after %s", err, time.Since(begin))
	}
}

func TestStartedRecordsPIDStart(t *testing.T) {
	t.Parallel()

	m := newSessions(t)
	ctx := t.Context()
	pid := fakeClaude(t)

	if err := m.Put(ctx, &Session{Name: "KEY", Kind: KindPlanner, Task: "KEY", Cwd: t.TempDir(), State: StateRunning}); err != nil {
		t.Fatal(err)
	}

	if err := m.Started(ctx, "KEY", pid); err != nil {
		t.Fatal(err)
	}

	want, err := proc.StartTime(pid)
	if err != nil {
		t.Fatal(err)
	}

	got, err := m.Get(ctx, "KEY")
	if err != nil || got == nil || got.PID != pid || got.PIDStart != want || want == 0 {
		t.Fatalf("row after Started %+v, %v, want start %d", got, err, want)
	}
}

func TestEndedResetsPIDStart(t *testing.T) {
	t.Parallel()

	m := newSessions(t)
	ctx := t.Context()

	if err := m.Put(ctx, &Session{Name: "KEY", Kind: KindPlanner, Task: "KEY", Cwd: t.TempDir(), State: StateRunning, PID: 99, PIDStart: 7}); err != nil {
		t.Fatal(err)
	}

	if err := m.Ended(ctx, "KEY"); err != nil {
		t.Fatal(err)
	}

	got, err := m.Get(ctx, "KEY")
	if err != nil || got == nil || got.PID != 0 || got.PIDStart != 0 {
		t.Fatalf("row after Ended %+v, %v", got, err)
	}
}

// A start in a tab during a headless run starts nothing and leaves its row alone.
func TestStartRefusesLiveHQWithoutWorkspace(t *testing.T) {
	t.Parallel()

	m := newSessions(t)
	ctx := t.Context()
	dir := t.TempDir()
	row := &Session{Name: "KEY", Kind: KindPlanner, Task: "KEY", Cwd: dir, State: StateRunning, PID: fakeClaude(t), StartedAt: 5}

	if err := m.Put(ctx, row); err != nil {
		t.Fatal(err)
	}

	err := m.Start(ctx, &Session{Name: "KEY", Kind: KindPlanner, Task: "KEY", Cwd: dir}, &Launch{Args: []string{"claude"}}, "p")
	if !errors.Is(err, ErrRunning) {
		t.Fatalf("start during a run: %v", err)
	}

	got, err := m.Get(ctx, "KEY")
	if err != nil || got == nil || got.State != StateRunning || got.PID != row.PID || got.StartedAt != 5 || got.Workspace != "" {
		t.Fatalf("row after the refusal %+v, %v", got, err)
	}
}

func TestDetachedRefusesLiveRow(t *testing.T) {
	t.Parallel()

	m := newSessions(t)
	m.alive = func(*Session) bool { return true }

	ctx := t.Context()
	dir := t.TempDir()
	row := &Session{Name: "KEY", Kind: KindPlanner, Task: "KEY", Cwd: dir, State: StateRunning, PID: 4242, StartedAt: 5}

	if err := m.Put(ctx, row); err != nil {
		t.Fatal(err)
	}

	err := m.Detached(ctx, &Session{Name: "KEY", Kind: KindPlanner, Task: "KEY", Cwd: dir}, []string{"claude"}, "p", filepath.Join(dir, "log"), nil)
	if !errors.Is(err, ErrRunning) {
		t.Fatalf("detached during a run: %v", err)
	}

	got, err := m.Get(ctx, "KEY")
	if err != nil || got == nil || got.PID != 4242 || got.StartedAt != 5 {
		t.Fatalf("row after the refusal %+v, %v", got, err)
	}
}

func TestDetachedRefusesClaudeOutsideTemp(t *testing.T) {
	t.Parallel()

	m := newSessions(t)
	ctx := proc.WithBinary(t.Context(), "claude", "/usr/bin/true")
	dir := t.TempDir()

	err := m.Detached(ctx, &Session{Name: "KEY", Kind: KindPlanner, Task: "KEY", Cwd: dir}, []string{"claude"}, "p", filepath.Join(dir, "log"), nil)
	if !errors.Is(err, proc.ErrOutsideTemp) {
		t.Fatalf("detached with a claude outside the temp dir: %v, want ErrOutsideTemp", err)
	}

	if got, err := m.Get(ctx, "KEY"); err != nil || got != nil {
		t.Errorf("row after the refusal %+v, %v, want none", got, err)
	}
}

func TestNoteConversationTakesTheLastModel(t *testing.T) {
	t.Parallel()

	m := newSessions(t)
	ctx := t.Context()
	s := &Session{Name: "K-1", Kind: KindPlanner, Task: "K-1", Cwd: t.TempDir(), ClaudeID: "c1"}

	m.noteLaunch(ctx, s, []string{"claude", "--model", "opus", "--effort", "high"}, "")

	s.ClaudeID = "c2"
	if err := m.NoteConversation(ctx, s); err != nil {
		t.Fatal(err)
	}

	l, ok, err := m.Launches().Latest(ctx, "K-1")
	if err != nil || !ok || l.ClaudeID != "c2" || l.Model != "opus" || l.Effort != "high" || l.Task != "K-1" {
		t.Fatalf("launch after a clear %+v %v", l, err)
	}
}

func TestDetachedNotesItsLaunch(t *testing.T) {
	t.Parallel()

	m := newSessions(t)
	ctx := t.Context()
	exited := make(chan struct{}, 1)
	s := &Session{Name: "ask:sage:1", Kind: KindStep, Cwd: t.TempDir()}

	err := m.Detached(ctx, s, []string{"sh", "-c", "exit 0", "--model", "fable"}, "prompt", filepath.Join(t.TempDir(), "log"),
		func() { exited <- struct{}{} })
	if err != nil {
		t.Fatal(err)
	}

	<-exited

	l, ok, err := m.Launches().Latest(ctx, s.Name)
	if err != nil || !ok || l.ClaudeID != s.ClaudeID || l.Kind != string(KindStep) || l.Model != "fable" || l.Transcript != m.Transcript(s) {
		t.Fatalf("launch %+v %t %v", l, ok, err)
	}
}

func TestDetachedNotesALogLaunch(t *testing.T) {
	t.Parallel()

	m := newSessions(t)
	ctx := t.Context()
	cwd, log := t.TempDir(), filepath.Join(t.TempDir(), "log")

	run := func(tokens int) launch.Launch {
		t.Helper()

		exited := make(chan struct{}, 1)
		s := &Session{Name: "ask:sage:1", Kind: KindStep, Cwd: cwd}
		script := fmt.Sprintf(`echo '{"type":"result","duration_ms":120000,"usage":{"input_tokens":%d}}'`, tokens)

		if err := m.Detached(ctx, s, []string{"sh", "-c", script, "--no-session-persistence"}, "prompt", log,
			func() { exited <- struct{}{} }); err != nil {
			t.Fatal(err)
		}

		<-exited

		l, ok, err := m.Launches().Latest(ctx, s.Name)
		if err != nil || !ok || l.Transcript != log || l.Tokens != 0 {
			t.Fatalf("launch %+v %t %v", l, ok, err)
		}

		return l
	}

	first := run(100)
	second := run(30)

	if err := m.CollectLaunches(ctx); err != nil {
		t.Fatal(err)
	}

	for claudeID, want := range map[string]int{first.ClaudeID: 100, second.ClaudeID: 30} {
		l, ok, err := m.Launches().Of(ctx, "ask:sage:1", claudeID)
		if err != nil || !ok || l.Done != (claudeID == first.ClaudeID) || l.Tokens != want || l.Minutes != 2 {
			t.Fatalf("launch of %d tokens: %+v %t %v", want, l, ok, err)
		}
	}
}

const (
	helperEnv     = "PATROL_SESSION_TEST_HELPER"
	helperChild   = "PATROL_SESSION_TEST_CHILD"
	helperOwnPgrp = "PATROL_SESSION_TEST_OWN_GROUP"
	killWait      = 400 * time.Millisecond
)

// TestHelperProcess is the process the kill tests start: "sleep", "deaf" (ignores SIGTERM), or "spawn", which starts
// a child of mode helperChild and prints its pid.
func TestHelperProcess(t *testing.T) { //nolint:paralleltest // runs as the child process of the kill tests
	mode := os.Getenv(helperEnv)
	if mode == "" {
		t.Skip("helper of the kill tests")
	}

	if mode == "deaf" {
		signal.Ignore(syscall.SIGTERM)
	}

	if mode == "spawn" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestHelperProcess$") //nolint:gosec,noctx // the test binary

		cmd.Env = append(os.Environ(), helperEnv+"="+os.Getenv(helperChild))
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: os.Getenv(helperOwnPgrp) != ""}

		out, err := cmd.StdoutPipe()
		if err != nil || cmd.Start() != nil {
			os.Exit(2)
		}

		_, _ = bufio.NewReader(out).ReadString('\n')

		fmt.Println(cmd.Process.Pid) //nolint:forbidigo // reports the child to the test
	} else {
		fmt.Println("ready") //nolint:forbidigo // reports readiness to the test
	}

	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()

	<-ctx.Done()
}

// helper starts a helper of mode, its child of mode child in a group of its own when own is set, and returns the
// helper's pid and the child's (0 for none); both die with the test.
func helper(t *testing.T, mode, child string, ownGroup, leader bool) (pid, childPID int) {
	t.Helper()

	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestHelperProcess$") //nolint:gosec // the test binary

	cmd.Env = append(os.Environ(), helperEnv+"="+mode, helperChild+"="+child)

	if ownGroup {
		cmd.Env = append(cmd.Env, helperOwnPgrp+"=1")
	}

	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: leader}

	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}

	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}

	go func() { _ = cmd.Wait() }()

	line, err := bufio.NewReader(out).ReadString('\n')
	if err != nil {
		t.Fatalf("helper %s: %v", mode, err)
	}

	pid = cmd.Process.Pid

	if mode == "spawn" {
		childPID, _ = strconv.Atoi(strings.TrimSpace(line))
	}

	t.Cleanup(func() {
		for _, p := range []int{pid, childPID} {
			if p > 0 {
				_ = syscall.Kill(p, syscall.SIGKILL)
			}
		}

		_ = syscall.Kill(-pid, syscall.SIGKILL)
	})

	return pid, childPID
}

func gone(t *testing.T, pids ...int) {
	t.Helper()

	for _, p := range pids {
		testkit.Eventually(t, fmt.Sprintf("pid %d exits", p), func() bool { return !live(p) })
	}
}

func TestKillTreeOutlivingChild(t *testing.T) {
	t.Parallel()

	parent, child := helper(t, "spawn", "sleep", true, false)

	killTree(parent, killWait)
	gone(t, parent, child)
}

func TestKillTreeIgnoresTerm(t *testing.T) {
	t.Parallel()

	parent, child := helper(t, "spawn", "deaf", true, false)

	start := time.Now()

	killTree(parent, killWait)
	gone(t, parent, child)

	if time.Since(start) < killWait {
		t.Errorf("killTree returned after %v, want the wait for SIGTERM first", time.Since(start))
	}
}

func TestKillTreeDeadLeaderGroup(t *testing.T) {
	t.Parallel()

	leader, child := helper(t, "spawn", "sleep", false, true)

	if err := syscall.Kill(leader, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}

	gone(t, leader)

	if !live(child) {
		t.Fatal("the child should outlive its leader")
	}

	killTree(leader, killWait)
	gone(t, child)
}

func TestKillTreeNoGroup(t *testing.T) {
	t.Parallel()

	bystander, _ := helper(t, "sleep", "", false, false)
	parent, child := helper(t, "spawn", "sleep", true, false)

	killTree(parent, killWait)
	gone(t, parent, child)

	if !live(bystander) {
		t.Error("a process outside the tree, in the test's group, was killed")
	}
}

func TestKillSkipsReusedPID(t *testing.T) {
	t.Parallel()

	cmd := exec.CommandContext(t.Context(), "sleep", "60")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })

	kill(&Session{PID: cmd.Process.Pid}, time.Second)
	kill(&Session{PID: 0}, time.Second)
	kill(&Session{PID: 1}, time.Second)

	if !live(cmd.Process.Pid) {
		t.Error("a live pid that is no claude was killed")
	}
}

func TestSessionStarting(t *testing.T) {
	t.Parallel()

	gone := exec.CommandContext(t.Context(), "true")
	if err := gone.Run(); err != nil {
		t.Fatal(err)
	}

	now := time.Now().Unix()
	old := time.Now().Add(-2 * StartGrace).Unix()

	for _, c := range []struct {
		name string
		s    Session
		want bool
	}{
		{"recent and live", Session{State: StateRunning, PID: os.Getpid(), StartedAt: now}, true},
		{"ended", Session{State: StateEnded, PID: os.Getpid(), StartedAt: now}, false},
		{"no pid", Session{State: StateRunning, StartedAt: now}, false},
		{"dead pid", Session{State: StateRunning, PID: gone.Process.Pid, StartedAt: now}, false},
		{"past the grace", Session{State: StateRunning, PID: os.Getpid(), StartedAt: old}, false},
	} {
		if got := c.s.Starting(); got != c.want {
			t.Errorf("%s: Starting() = %t, want %t", c.name, got, c.want)
		}
	}
}
