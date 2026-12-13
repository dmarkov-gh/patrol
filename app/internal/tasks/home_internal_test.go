package tasks

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"patrol/internal/card"
	"patrol/internal/paths"
	"patrol/internal/session"
	"patrol/internal/store/storetest"
	"patrol/internal/tasktracker"
	"patrol/internal/testkit"
)

const listReply = `{"workspaces":[{"id":"P","ref":"workspace:1"},{"id":"A","ref":"workspace:2"}]}`

// homeFixture fakes cmux with workspaces P and A, whose one tab is terminal T, and a task K-1 with a card; it returns
// the context that names the fake, the Tasks and the call log.
func homeFixture(t *testing.T) (ctx context.Context, tk *Tasks, log string) {
	t.Helper()

	return homeFixtureOf(t, "K-1")
}

func homeFixtureOf(t *testing.T, key string) (ctx context.Context, tk *Tasks, log string) {
	t.Helper()

	dir := t.TempDir()

	log = filepath.Join(dir, "calls")
	script := "#!/bin/sh\necho \"$*\" >> '" + log + "'\ncase \"$*\" in\n" +
		"'--json workspace list') echo '" + listReply + "';;\n" +
		"'rpc surface.list'*) echo '{\"surfaces\":[{\"id\":\"T\",\"pane_id\":\"pane:1\",\"index\":0,\"type\":\"terminal\"}]}';;\n" +
		"new-workspace*) echo 'OK workspace:2';;\nesac\nexit 0\n"
	ctx = testkit.FakeBin(t.Context(), t, "cmux", script)

	p := &paths.Paths{Root: dir, Work: filepath.Join(dir, "_work"), Run: filepath.Join(dir, ".run"), DB: filepath.Join(dir, "patrol.db")}
	sh(t, dir, "mkdir -p _work/tasks/"+key+" && git -C _work init -q && touch _work/tasks/"+key+"/task.md")

	db, err := storetest.Open(t, p)
	if err != nil {
		t.Fatal(err)
	}

	tk = New(p, db, session.New(p, db), nil, card.New(&card.Config{Tracker: tasktracker.Settings{Site: "https://x"}}, p, db))

	return ctx, tk, log
}

func calls(t *testing.T, log string) string {
	t.Helper()

	b, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}

	return string(b)
}

func wantIn(t *testing.T, got string, want ...string) {
	t.Helper()

	for _, w := range want {
		if !strings.Contains(got, w) {
			t.Errorf("calls lack %q:\n%s", w, got)
		}
	}
}

func wantNot(t *testing.T, got string, not ...string) {
	t.Helper()

	for _, n := range not {
		if strings.Contains(got, n) {
			t.Errorf("calls hold %q:\n%s", n, got)
		}
	}
}

func TestShowCardWithoutHQ(t *testing.T) {
	t.Parallel()

	ctx, tk, log := homeFixture(t)

	if err := tk.Show(ctx, "K-1", true, "P"); err != nil {
		t.Fatal(err)
	}

	wantIn(t, calls(t, log), `rpc file.open {"focus":true,"pane_id":"pane:1","path":"`+tk.cardPath("K-1")+`","workspace_id":"P"}`,
		`rpc workspace.select {"workspace_id":"P"}`)
}

func TestShowWithoutHQRefused(t *testing.T) {
	t.Parallel()

	ctx, tk, log := homeFixture(t)

	if err := tk.Show(ctx, "K-1", false, "P"); !errors.Is(err, ErrNoPlannerTab) {
		t.Fatalf("show: %v", err)
	}

	if _, err := os.Stat(log); err == nil {
		t.Errorf("cmux called:\n%s", calls(t, log))
	}
}

func TestPurgeAndDropTouchNoGroup(t *testing.T) {
	t.Parallel()

	ctx, tk, log := homeFixture(t)

	if err := tk.purgeDelete(ctx, "K-1", nil); err != nil {
		t.Fatal(err)
	}

	ctx, tk, _ = homeFixtureOf(t, "NOTASK-x")

	if err := tk.Drop(ctx, "NOTASK-x"); err != nil {
		t.Fatal(err)
	}

	if _, err := os.Stat(log); err == nil {
		wantNot(t, calls(t, log), "workspace-group", "workspace close")
	}
}
