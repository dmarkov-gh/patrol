package app

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"patrol/internal/dispatch"
	"patrol/internal/testkit"
)

// fakeHost is patrol's workspace P and its log; the loop's own commands do nothing.
type fakeHost struct{ log string }

func (*fakeHost) Workspace() string                        { return "P" }
func (h *fakeHost) LogPath() string                        { return h.log }
func (*fakeHost) Refresh(context.Context, []string) error  { return nil }
func (*fakeHost) RunCheck(context.Context, string) error   { return nil }
func (*fakeHost) RunChecks(context.Context) error          { return nil }
func (*fakeHost) Reload(context.Context) error             { return nil }
func (*fakeHost) Switch(context.Context, string) error     { return nil }
func (*fakeHost) ForceTask(context.Context, string) error  { return nil }
func (*fakeHost) Stop(context.Context, string) error       { return nil }
func (*fakeHost) Quit(context.Context) error               { return nil }
func (*fakeHost) ServeRuntimeReads(context.Context) error  { return nil }
func (*fakeHost) CheckConfigFile(context.Context) error    { return nil }
func (*fakeHost) EditConfig(context.Context, string) error { return nil }

// logFixture is the module on a fake cmux whose surface.list answers tabs (a JSON array); calls holds the calls.
func logFixture(t *testing.T, tabs string) (run func() error, log, calls string) {
	t.Helper()

	dir := t.TempDir()
	calls = filepath.Join(dir, "calls")
	script := "#!/bin/sh\necho \"$2 $3\" >> '" + calls + "'\n" +
		"[ \"$2\" = surface.list ] && echo '{\"surfaces\":" + tabs + "}'\nexit 0\n"
	ctx := testkit.FakeBin(t.Context(), t, "cmux", script)

	log = filepath.Join(dir, "_work", "_tasks", "patrol.log")
	m := New(&fakeHost{log: log}).Module()

	for _, c := range m.Commands {
		if c.Name == dispatch.CmdLog {
			return func() error {
				_, err := c.Run(ctx, "")

				return err
			}, log, calls
		}
	}

	t.Fatal("no log command")

	return nil, "", ""
}

func TestLogCommandOpensFile(t *testing.T) {
	t.Parallel()

	run, log, calls := logFixture(t, `[{"id":"s1","title":"zsh","type":"terminal"}]`)

	if err := run(); err != nil {
		t.Fatal(err)
	}

	got, _ := os.ReadFile(calls)
	for _, want := range []string{`workspace.select {"workspace_id":"P"}`, `file.open {"focus":true,"path":` + strconv.Quote(log)} {
		if !strings.Contains(string(got), want) {
			t.Errorf("calls lack %q: %s", want, got)
		}
	}
}

func TestLogCommandFocusesOpenTab(t *testing.T) {
	t.Parallel()

	run, _, calls := logFixture(t, `[{"id":"s1","title":"zsh","type":"terminal"},{"id":"s2","title":"patrol.log","type":"markdown"}]`)

	if err := run(); err != nil {
		t.Fatal(err)
	}

	got, _ := os.ReadFile(calls)
	if !strings.Contains(string(got), `surface.focus {"surface_id":"s2","workspace_id":"P"}`) {
		t.Errorf("open tab not focused: %s", got)
	}

	if strings.Contains(string(got), "file.open") {
		t.Errorf("second tab opened: %s", got)
	}
}
