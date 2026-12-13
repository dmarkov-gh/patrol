package patrol

import (
	"path/filepath"
	"testing"

	"patrol/internal/dashboard"
	"patrol/internal/paths"
	"patrol/internal/roles/rolestest"
	"patrol/internal/session"
	"patrol/internal/store/storetest"
	"patrol/internal/testkit"
	"patrol/internal/web"
)

func TestFocusRoute(t *testing.T) {
	t.Parallel()

	for _, c := range []struct{ group, kind, name, want string }{
		{"DEMO-7", "", "", "task/DEMO-7"},
		{"DEMO-7", "chat", "chat-DEMO-7", "task/DEMO-7"},
		{"", "chat", "chat-x", "chats"},
		{"", "chat", "chat-agent-renovator", "patrol/feature/team/renovator"},
		{"", "patrol", "", "patrol"},
		{"", "", "", ""},
	} {
		if got := focusRoute(c.group, c.kind, c.name); got != c.want {
			t.Errorf("focusRoute(%q, %q, %q) = %q, want %q", c.group, c.kind, c.name, got, c.want)
		}
	}
}

func TestWorkspaceRoute(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()

	script := "#!/bin/sh\ncase \"$1 $2 $3\" in\n" +
		"'--json workspace list') echo '[{\"id\":\"T\"},{\"id\":\"N\"}]';;\nesac\nexit 0\n"
	ctx := testkit.FakeBin(t.Context(), t, "cmux", script)

	pp := &paths.Paths{Root: dir, Work: filepath.Join(dir, "_work"), Run: filepath.Join(dir, ".run"), DB: filepath.Join(dir, "patrol.db")}

	db, err := storetest.Open(t, pp)
	if err != nil {
		t.Fatal(err)
	}

	p := &Patrol{manifest: testManifest(), cfg: &Config{Tuning: *DefaultTuning()}, web: &web.Server{}, sessions: session.New(pp, db).WithRoles(rolestest.Must()), board: dashboard.NewKeeper("", testManifest(), jobSpecs()), workspace: "P"}

	for _, s := range []session.Session{
		{Name: "chat-ab", Kind: session.KindChat, Workspace: "C", State: session.StateRunning},
	} {
		if err := p.sessions.Put(ctx, &s); err != nil {
			t.Fatal(err)
		}
	}

	for ws, want := range map[string]string{
		"P": "patrol", "C": "chats", "T": "", "N": "", "gone": "", "": "",
	} {
		if got := p.workspaceRoute(ctx, ws); got != want {
			t.Errorf("workspaceRoute(%q) = %q, want %q", ws, got, want)
		}
	}
}
