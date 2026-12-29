package patrol

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"patrol/internal/area"
	"patrol/internal/dashboard"
	"patrol/internal/issueflow"
	"patrol/internal/paths"
	"patrol/internal/roles/rolestest"
	"patrol/internal/session"
	"patrol/internal/store/storetest"
	"patrol/internal/tasks"
)

func TestSweepHandsInDeadChat(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	pp := &paths.Paths{Root: dir, Work: filepath.Join(dir, "_work"), Run: filepath.Join(dir, ".run"), DB: filepath.Join(dir, "patrol.db")}

	db, err := storetest.Open(t, pp)
	if err != nil {
		t.Fatal(err)
	}

	ctx := t.Context()
	sessions := session.New(pp, db).WithRoles(rolestest.Must())
	p := &Patrol{manifest: testManifest(), cfg: &Config{Tuning: *DefaultTuning()}, db: db, sessions: sessions, tasks: tasks.New(pp, db, sessions, nil, nil), board: dashboard.NewKeeper("", testManifest(), jobSpecs())}

	var started []string

	sessions.SetHandInStarter(func(name, how string) error {
		started = append(started, name+" "+how)

		return nil
	})

	if _, err = db.ExecContext(ctx, `INSERT INTO task (key) VALUES ('DEMO-1')`); err != nil {
		t.Fatal(err)
	}

	run, err := p.areaRuns().Start(ctx, "keeper", area.KindChat, "h", nil)
	if err != nil {
		t.Fatal(err)
	}

	chats := []session.Session{
		{Name: "chat-DEMO-1", Kind: session.KindChat, Task: "DEMO-1", ClaudeID: "a", State: session.StateRunning, StartedAt: 1},
		{Name: "chat-agent-keeper", Kind: session.KindChat, ClaudeID: "b", State: session.StateRunning, StartedAt: 1},
		{Name: "chat-0102-1504", Kind: session.KindChat, ClaudeID: "c", State: session.StateRunning, StartedAt: 1},
	}

	for i := range chats {
		if err = sessions.Put(ctx, &chats[i]); err == nil {
			err = p.sweepSession(ctx, &chats[i])
		}

		if err != nil {
			t.Fatal(err)
		}
	}

	if want := []string{"chat-DEMO-1 found dead", "chat-agent-keeper found dead"}; !slices.Equal(started, want) {
		t.Errorf("hand-ins %q, want %q (run #%d is open)", started, want, run.ID)
	}

	for name, state := range map[string]session.State{"chat-DEMO-1": session.StateRunning, "chat-agent-keeper": session.StateRunning,
		"chat-0102-1504": session.StateEnded} {
		if got, gerr := sessions.Get(ctx, name); gerr != nil || got.State != state {
			t.Errorf("%s is %+v, %v, want %s", name, got, gerr, state)
		}
	}

	// A hand-in row that stays dead past the grace is ended and journaled with no result.
	late, err := sessions.Get(ctx, "chat-DEMO-1")
	if err != nil {
		t.Fatal(err)
	}

	late.StartedAt = 1

	if err = sessions.Put(ctx, late); err != nil {
		t.Fatal(err)
	}

	if err = p.sweepSession(ctx, late); err != nil {
		t.Fatal(err)
	}

	got, err := p.tasks.Journal(ctx, "DEMO-1", 10)
	if err != nil || len(got) == 0 || got[len(got)-1].Text != "research chat found dead: closed without a result" {
		t.Errorf("journal %+v, %v", got, err)
	}

	if now, gerr := sessions.Get(ctx, "chat-DEMO-1"); gerr != nil || now.State != session.StateEnded || len(started) != 2 {
		t.Errorf("dead hand-in row %+v, %v, hand-ins %q", now, gerr, started)
	}
}

func TestSweepJournalsDeadSessions(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	pp := &paths.Paths{Root: dir, Work: filepath.Join(dir, "_work"), Run: filepath.Join(dir, ".run"), DB: filepath.Join(dir, "patrol.db")}

	db, err := storetest.Open(t, pp)
	if err != nil {
		t.Fatal(err)
	}

	ctx := t.Context()
	sessions := session.New(pp, db).WithRoles(rolestest.Must())
	p := &Patrol{manifest: testManifest(), cfg: &Config{Tuning: *DefaultTuning()}, db: db, sessions: sessions, tasks: tasks.New(pp, db, sessions, nil, nil), board: dashboard.NewKeeper("", testManifest(), jobSpecs())}

	for _, s := range []session.Session{
		{Name: "DEMO-1", Kind: session.KindPlanner, Task: "DEMO-1", State: session.StateRunning, StartedAt: 1},
		{Name: "chat-a", Kind: session.KindChat, State: session.StateRunning, StartedAt: 1},
	} {
		if err = sessions.Put(ctx, &s); err == nil {
			err = p.sweepSession(ctx, &s)
		}

		if err != nil {
			t.Fatal(err)
		}
	}

	got, err := p.tasks.Journal(ctx, "DEMO-1", 10)
	if err != nil {
		t.Fatal(err)
	}

	lines := make([]string, 0, len(got))

	for _, e := range got {
		lines = append(lines, e.Kind+" "+e.Who+": "+e.Text)
	}

	want := []string{
		"session.running patrol: ", "session.ended patrol: ", "task.session patrol: Planner found dead",
	}
	if !slices.Equal(lines, want) {
		t.Errorf("journal %q, want %q", lines, want)
	}
}

func TestSweepHangsUpClosedChat(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	pp := &paths.Paths{Root: dir, Work: filepath.Join(dir, "_work"), Run: filepath.Join(dir, ".run"), DB: filepath.Join(dir, "patrol.db")}

	db, err := storetest.Open(t, pp)
	if err != nil {
		t.Fatal(err)
	}

	ctx := t.Context()
	profiles := &session.Profiles{Dirs: map[string]session.Profile{"work": {ConfigDir: dir}}}
	sessions := session.NewWith(pp, db, rolestest.Must(), nil, profiles)
	// The test is the fake claude's parent: the unreaped zombie makes kill sit out the stop wait.
	sessions.Configure(&session.Config{StopWait: 10 * time.Millisecond})

	p := &Patrol{manifest: testManifest(), cfg: &Config{Tuning: *DefaultTuning()}, db: db, sessions: sessions, board: dashboard.NewKeeper("", testManifest(), jobSpecs())}

	record := `{"type":"system","subtype":"informational","content":"(code 4090)","timestamp":"` +
		time.Now().UTC().Format(time.RFC3339Nano) + `"}`

	for _, c := range []struct {
		name         string
		busyAt       int64
		wantSurvived bool
	}{
		{"chat-idle", 0, false},
		{"chat-mid-turn", 2, true},
	} {
		s := session.Session{Name: c.name, Kind: session.KindChat, Profile: "work", Cwd: dir, ClaudeID: c.name, Remote: true,
			PID: fakeClaude(t, t.TempDir()), State: session.StateRunning, StartedAt: 1, BusyAt: c.busyAt}
		path := s.TranscriptPath(filepath.Join(dir, "projects"))

		if err = os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}

		if err = os.WriteFile(path, []byte(record+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}

		if err = sessions.Put(ctx, &s); err != nil {
			t.Fatal(err)
		}

		if err = p.sweepSession(ctx, &s); err != nil {
			t.Fatal(err)
		}

		got, gerr := sessions.Get(ctx, c.name)
		if gerr != nil || got.State != session.StateRunning || got.Alive() != c.wantSurvived {
			t.Errorf("%s: %+v, %v", c.name, got, gerr)
		}
	}
}

func TestSweepOf(t *testing.T) {
	t.Parallel()

	exit := errors.New("exit status 1")
	same := "3 routes: 3 same, 0 differs, 0 failed\n/w/preview-diff.txt\n"
	differs := "differs #/a line 1\n3 routes: 2 same, 1 differs, 0 failed\n/w/preview-diff.txt\n"
	still := "3 routes: 0 shifted or failed\n"

	for _, c := range []struct {
		name               string
		diff, shift        string
		diffErr, shiftErr  error
		wantErr, wantEmpty bool
		wantUnread         string
	}{
		{"both pass", same, still, nil, nil, false, true, ""},
		{"a route differs", differs, still, exit, nil, false, false, ""},
		{"a panel shifted", same, "shift #/a\n  #b: 0,0 1x1 -> 0,9 1x1\n3 routes: 1 shifted or failed\n", nil, exit, false, false, ""},
		{"unmeasured", same, "unmeasured #/a: none\n3 routes: 0 shifted or failed, 1 unmeasured\n", nil, nil, false, false, ""},
		{"diff refused", "patrol: preview diff: cmux is unavailable\n", still, exit, nil, true, false, ""},
		{"shift refused", same, "patrol: preview shift: cmux is unavailable\n", nil, exit, true, false, ""},
		{"a few routes unread", "failed #/a line 1\nfailed #/b line 3\n4 routes: 2 same, 0 differs, 2 failed\n",
			"failed #/b: t\nfailed #/c: t: u\n4 routes: 2 shifted or failed\n", exit, exit, false, false,
			"design sweep: 3 of 4 routes not read: #/a, #/b, #/c"},
		{"most diff routes unread", "3 routes: 1 same, 0 differs, 2 failed\n", still, exit, nil, true, false, ""},
		{"most shift routes unread", same, "failed #/a: t\nfailed #/b: t\n3 routes: 2 shifted or failed\n", nil, exit, true, false, ""},
	} {
		sw, err := sweepOf([]byte(c.diff), []byte(c.shift), c.diffErr, c.shiftErr, "/w/preview-diff.txt")
		if (err != nil) != c.wantErr || err == nil && sw.Empty != c.wantEmpty {
			t.Errorf("%s: %+v %v", c.name, sw, err)
		}

		if unread := strings.HasPrefix(c.name, "most "); errors.Is(err, issueflow.ErrSweepUnread) != unread {
			t.Errorf("%s: unread %v, got %v", c.name, unread, err)
		}

		if err == nil && sw.File != "/w/preview-diff.txt" {
			t.Errorf("%s: file %q", c.name, sw.File)
		}

		if sw.Unread != c.wantUnread || !strings.Contains(sw.Report, c.wantUnread) {
			t.Errorf("%s: unread %q, report %q", c.name, sw.Unread, sw.Report)
		}
	}
}

func TestSweepUnreadLine(t *testing.T) {
	t.Parallel()

	up := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(up.Close)

	down := httptest.NewServer(http.NotFoundHandler())
	down.Close()

	partial := issueflow.Sweep{Unread: "1 of 3"}
	over := fmt.Errorf("2 of 3 %w", issueflow.ErrSweepUnread)

	for _, c := range []struct {
		name  string
		sw    issueflow.Sweep
		err   error
		after string
		want  string
	}{
		{"all read", issueflow.Sweep{}, nil, up.URL, ""},
		{"partial", partial, nil, up.URL, "1 of 3; lane page answers, main page silent"},
		{"over half", issueflow.Sweep{}, over, down.URL, over.Error() + "; lane page silent, main page silent"},
	} {
		if got := unreadLine(t.Context(), &c.sw, c.err, c.after, down.URL); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}
