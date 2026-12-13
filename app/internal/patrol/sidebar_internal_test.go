package patrol

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"patrol/internal/dashboard"
	"patrol/internal/paths"
)

var errNoCmux = errors.New("no cmux")

func TestRefreshSidebarReloads(t *testing.T) {
	home, root := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)

	if err := os.MkdirAll(filepath.Join(root, "cmux"), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(root, "cmux", "patrol.js"), []byte("const ROOT = 1;\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	dst := filepath.Join(home, ".config", "cmux", "sidebars", "patrol.js")
	link := func() {
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			t.Fatal(err)
		}

		if err := os.Symlink(filepath.Join(root, "cmux", "patrol.js"), dst); err != nil {
			t.Fatal(err)
		}
	}

	link()

	calls, fail := 0, error(nil)
	stub := func(context.Context) error {
		calls++

		return fail
	}
	p := &Patrol{manifest: testManifest(), cfg: &Config{Tuning: *DefaultTuning()}, paths: &paths.Paths{Root: root}, board: dashboard.NewKeeper("", testManifest(), jobSpecs()), reloadSidebar: stub}

	p.refreshSidebar(t.Context())
	p.refreshSidebar(t.Context())

	if calls != 1 {
		t.Fatalf("reload calls %d, want 1 for one change", calls)
	}

	if got := p.board.LastSaid(); !strings.HasSuffix(got, "sidebar reloaded") {
		t.Errorf("said %q", got)
	}

	if err := os.Remove(dst); err != nil {
		t.Fatal(err)
	}

	link()

	fail = errNoCmux

	p.refreshSidebar(t.Context())

	if got := p.board.LastSaid(); calls != 2 || !strings.Contains(got, "no cmux") {
		t.Errorf("calls %d, said %q", calls, got)
	}
}
