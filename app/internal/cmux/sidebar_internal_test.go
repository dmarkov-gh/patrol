package cmux

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"patrol/internal/repotest"
)

const sidebarSrc = "// head\nconst ROOT = \"\"; // note\nconst ROOT_PARENT = 1;\nrest\n"

func checkout(t *testing.T, src string) (home, root string) {
	t.Helper()

	home, root = t.TempDir(), t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "cmux"), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(root, "cmux", "patrol.js"), []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}

	return home, root
}

func mkdir(t *testing.T, dir string) {
	t.Helper()

	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
}

func writeFile(t *testing.T, path, text string) {
	t.Helper()

	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func symlink(t *testing.T, target, link string) {
	t.Helper()

	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
}

func remove(t *testing.T, path string) {
	t.Helper()

	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
}

func TestRenderSidebar(t *testing.T) {
	t.Parallel()

	out, err := RenderSidebar("/a/b", []byte(sidebarSrc))
	if err != nil {
		t.Fatal(err)
	}

	want := marker("/a/b") + "// head\nconst ROOT = \"/a/b\";\nconst ROOT_PARENT = 1;\nrest\n"
	if string(out) != want {
		t.Errorf("got %q", out)
	}

	for _, src := range []string{"x\n", sidebarSrc + "const ROOT = 1;\n"} {
		if _, err := RenderSidebar("/a", []byte(src)); !errors.Is(err, ErrSidebar) {
			t.Errorf("%q: %v", src, err)
		}
	}
}

func TestInstallSidebar(t *testing.T) {
	t.Parallel()
	home, root := checkout(t, sidebarSrc)
	dst := SidebarPath(home)

	mkdir(t, filepath.Dir(dst))
	symlink(t, filepath.Join(root, "cmux", "patrol.js"), dst)

	for i, want := range []bool{true, false} {
		got, err := InstallSidebar(home, root, false)
		if err != nil || got != want {
			t.Fatalf("install %d: %v %v", i, got, err)
		}
	}

	checkInstalled(t, dst, root)
}

func checkInstalled(t *testing.T, dst, root string) {
	t.Helper()

	fi, err := os.Lstat(dst)
	if err != nil || !fi.Mode().IsRegular() || fi.Mode().Perm() != 0o644 {
		t.Errorf("not a regular 0644 file: %v %v", fi, err)
	}

	if b, _ := os.ReadFile(dst); !strings.HasPrefix(string(b), marker(root)) || !strings.Contains(string(b), `"`+root+`"`) {
		t.Errorf("content %q", b)
	}

	if src, _ := os.ReadFile(filepath.Join(root, "cmux", "patrol.js")); string(src) != sidebarSrc {
		t.Errorf("source changed: %q", src)
	}

	entries, _ := os.ReadDir(filepath.Dir(dst))
	if len(entries) != 1 {
		t.Errorf("leftovers: %v", entries)
	}
}

func TestRefreshSidebar(t *testing.T) {
	t.Parallel()
	home, root := checkout(t, sidebarSrc)
	dst := SidebarPath(home)

	checkRefresh(t, home, root, false, "missing")

	mkdir(t, filepath.Dir(dst))
	writeFile(t, dst, "// mine\n")
	checkRefresh(t, home, root, false, "foreign file")

	if b, _ := os.ReadFile(dst); string(b) != "// mine\n" {
		t.Errorf("foreign file changed: %q", b)
	}

	writeFile(t, dst, marker(root)+"old\n")
	checkRefresh(t, home, root, true, "own marker")

	other := t.TempDir()
	remove(t, dst)
	writeFile(t, filepath.Join(other, "patrol.js"), "x")
	symlink(t, filepath.Join(other, "patrol.js"), dst)
	checkRefresh(t, home, root, false, "foreign link")

	remove(t, dst)
	symlink(t, filepath.Join(root, "cmux", "patrol.js"), dst)
	checkRefresh(t, home, root, true, "own link")

	_, from := checkout(t, sidebarSrc+"from\n")
	if got, err := RefreshSidebar(home, root, from); !got || err != nil {
		t.Fatalf("other source: %v %v", got, err)
	}

	b, _ := os.ReadFile(dst)
	if !strings.HasPrefix(string(b), marker(root)) || !strings.Contains(string(b), `"`+root+`"`) || !strings.HasSuffix(string(b), "from\n") {
		t.Errorf("other source: %q", b)
	}
}

func checkRefresh(t *testing.T, home, root string, want bool, what string) {
	t.Helper()

	if got, err := RefreshSidebar(home, root, root); got != want || err != nil {
		t.Errorf("%s: %v %v", what, got, err)
	}
}

func TestRepoSidebar(t *testing.T) {
	t.Parallel()

	src, err := os.ReadFile(repotest.Path("cmux", "patrol.js"))
	if err != nil {
		t.Fatal(err)
	}

	out, err := RenderSidebar("/x/planner", src)
	if err != nil {
		t.Fatal(err)
	}

	if !strings.Contains(string(out), "\nconst ROOT = \"/x/planner\";\n") || strings.Contains(string(src), "/Users/") {
		t.Error("repo sidebar does not render cleanly")
	}
}

func TestInstallSidebarForce(t *testing.T) {
	t.Parallel()
	home, root := checkout(t, sidebarSrc)
	dst := SidebarPath(home)

	mkdir(t, filepath.Dir(dst))
	writeFile(t, dst, "// mine\n")

	if _, err := InstallSidebar(home, root, false); !errors.Is(err, ErrSidebar) || !strings.Contains(err.Error(), "--force") || !strings.Contains(err.Error(), dst) {
		t.Fatalf("foreign file: %v", err)
	}

	if b, _ := os.ReadFile(dst); string(b) != "// mine\n" {
		t.Errorf("foreign file changed: %q", b)
	}

	if got, err := InstallSidebar(home, root, true); !got || err != nil {
		t.Errorf("force: %v %v", got, err)
	}

	if got, err := InstallSidebar(home, root, false); got || err != nil {
		t.Errorf("own copy: %v %v", got, err)
	}
}

func TestInstallSidebarUnsafeRoot(t *testing.T) {
	t.Parallel()
	home := t.TempDir()

	if _, err := RenderSidebar("/a b", []byte(sidebarSrc)); !errors.Is(err, ErrSidebar) {
		t.Errorf("render: %v", err)
	}

	root := filepath.Join(t.TempDir(), "a b")
	if err := os.MkdirAll(filepath.Join(root, "cmux"), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(root, "cmux", "patrol.js"), []byte(sidebarSrc), 0o600); err != nil {
		t.Fatal(err)
	}

	if _, err := InstallSidebar(home, root, true); !errors.Is(err, ErrSidebar) {
		t.Errorf("install: %v", err)
	}
}

func TestInstallDemoRendersRoot(t *testing.T) {
	t.Parallel()

	home, root := checkout(t, "// root\nconst ROOT = \"\";\n")
	writeFile(t, filepath.Join(root, "cmux", "demo.js"), "function patrolDemo(signal) {}\n")

	out := filepath.Join(t.TempDir(), "patrol-demo.js")

	if linked, err := InstallDemo(home, root, out); err != nil || !linked {
		t.Fatalf("install: %v %v", linked, err)
	}

	got, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}

	text := string(got)
	if !strings.Contains(text, "// root") || !strings.Contains(text, "patrolDemo") || !strings.Contains(text, `const ROOT = "`+root+`";`) {
		t.Errorf("demo built from %.300s", text)
	}

	if link, err := os.Readlink(DemoSidebarPath(home)); err != nil || link != out {
		t.Errorf("link %q %v, want %q", link, err, out)
	}
}

func TestInstallReplay(t *testing.T) {
	t.Parallel()

	home := t.TempDir()
	out := filepath.Join(t.TempDir(), "patrol-demo.js")
	s := &Scene{Ops: []SceneOp{{Op: opCreate, ID: "n1", Type: "vstack"}}, Root: "n1"}

	for i, want := range []bool{true, false} {
		if linked, err := InstallReplay(home, out, s, 0); err != nil || linked != want {
			t.Fatalf("install %d: %v %v", i, linked, err)
		}
	}

	got, err := os.ReadFile(out)
	if err != nil || !strings.HasPrefix(string(got), replayHead) {
		t.Errorf("replay %q %v", got, err)
	}

	if link, err := os.Readlink(DemoSidebarPath(home)); err != nil || link != out {
		t.Errorf("link %q %v, want %q", link, err, out)
	}
}

// The demo runs the checkout's sidebar inside the fake cmux of cmux/demo.js.
func TestRepoDemo(t *testing.T) {
	t.Parallel()

	root, err := filepath.Abs(repotest.RootOf("cmux"))
	if err != nil {
		t.Fatal(err)
	}

	src, err := os.ReadFile(filepath.Join(root, "cmux", "patrol.js"))
	if err != nil {
		t.Fatal(err)
	}

	demo, err := os.ReadFile(filepath.Join(root, "cmux", "demo.js"))
	if err != nil {
		t.Fatal(err)
	}

	out, err := RenderDemo(root, src, demo)
	if err != nil {
		t.Fatal(err)
	}

	got := string(out)
	if !strings.HasPrefix(got, marker(root)) || !strings.Contains(got, "function patrolDemo(signal)") ||
		!strings.Contains(got, "})({ clock: () => data.clock(), workspaces: demo.data.workspaces") ||
		!strings.HasSuffix(got, "demo.clipboard, sidebar);\n") {
		t.Fatalf("demo:\n%.400s", got)
	}
}

func TestRenderReplayFrame(t *testing.T) {
	t.Parallel()

	s := &Scene{Ops: []SceneOp{{Op: opCreate, ID: "n1", Type: "vstack"}, {Op: opUpdate, ID: "n1", Key: "width", Value: 10.0}}, Root: "n1"}

	plain, err := RenderReplay(s, 0)
	if err != nil {
		t.Fatal(err)
	}

	framed, err := RenderReplay(s, SidebarWidth)
	if err != nil {
		t.Fatal(err)
	}

	if got := props(t, plain); !reflect.DeepEqual(got, map[string]any{"width": 10.0}) {
		t.Errorf("width 0: %v", got)
	}

	want := map[string]any{"width": SidebarWidth, "maxWidth": "infinity", "alignment": "leading"}
	if got := props(t, framed); !reflect.DeepEqual(got, want) {
		t.Errorf("framed: %v, want %v", got, want)
	}
}

// props are the replay's final prop values, its last op being the root.
func props(t *testing.T, replay []byte) map[string]any {
	t.Helper()

	ops := replayOps(t, replay)
	if ops[len(ops)-1].Op != opRoot {
		t.Errorf("last op %+v", ops[len(ops)-1])
	}

	got := map[string]any{}

	for _, op := range ops {
		if op.Op == opUpdate {
			got[op.Key] = op.Value
		}
	}

	return got
}
