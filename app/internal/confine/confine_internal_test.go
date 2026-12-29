package confine

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func noErr(t *testing.T, err error) {
	t.Helper()

	if err != nil {
		t.Fatal(err)
	}
}

// realTemp is t's temp dir by its real path.
func realTemp(t *testing.T) string {
	t.Helper()

	dir, err := filepath.EvalSymlinks(t.TempDir())
	noErr(t, err)

	return dir
}

func write(t *testing.T, path, text string) {
	t.Helper()

	noErr(t, os.MkdirAll(filepath.Dir(path), 0o755))
	noErr(t, os.WriteFile(path, []byte(text), 0o600))
}

func TestWrapRefuses(t *testing.T) {
	t.Parallel()

	dir := realTemp(t)
	tree, linked, tmp := filepath.Join(dir, "tree"), filepath.Join(dir, "linked"), filepath.Join(dir, "tmp")
	noErr(t, os.MkdirAll(filepath.Join(dir, "outside"), 0o755))
	noErr(t, os.MkdirAll(filepath.Join(tree, "in"), 0o755))
	noErr(t, os.Symlink(tree, linked))
	noErr(t, os.Symlink(filepath.Join(dir, "outside"), filepath.Join(tree, "out")))
	noErr(t, os.Symlink(filepath.Join(dir, "none"), filepath.Join(tree, "dangling")))

	mark := filepath.Join(dir, "mark")

	for name, c := range map[string]struct {
		box *Box
		run Run
	}{
		"no box":                  {nil, Run{Tmp: tmp}},
		"no temp dir":             {&Box{}, Run{}},
		"a linked tree":           {&Box{}, Run{Tree: linked, Write: []string{filepath.Join(linked, "in")}, Tmp: tmp}},
		"a root linked out":       {&Box{}, Run{Tree: tree, Write: []string{filepath.Join(tree, "out", "x")}, Tmp: tmp}},
		"a root linked nowhere":   {&Box{}, Run{Tree: tree, Write: []string{filepath.Join(tree, "dangling")}, Tmp: tmp}},
		"a root beside the tree":  {&Box{}, Run{Tree: tree, Write: []string{filepath.Join(dir, "outside")}, Tmp: tmp}},
		"the whole tree":          {&Box{}, Run{Tree: tree, Write: []string{tree}, Tmp: tmp}},
		"a root without a tree":   {&Box{}, Run{Write: []string{filepath.Join(tree, "in")}, Tmp: tmp}},
		"a linked cache":          {&Box{}, Run{Cache: filepath.Join(tree, "out"), Tmp: tmp}},
		"a linked temp dir":       {&Box{}, Run{Tmp: filepath.Join(tree, "out")}},
		"a port that is not one":  {&Box{}, Run{Tmp: tmp, Listen: []int{0}}},
		"a dial port that is not": {&Box{}, Run{Tmp: tmp, Dial: []int{70000}}},
	} {
		cmd := exec.CommandContext(t.Context(), "/usr/bin/touch", mark)

		if err := c.box.Wrap(cmd, &c.run); !errors.Is(err, ErrConfine) {
			t.Errorf("%s: %v, want ErrConfine", name, err)
		}

		if err := cmd.Start(); err == nil {
			_ = cmd.Wait()

			t.Errorf("%s: the refused command started", name)
		}
	}
}

func TestWrapEnv(t *testing.T) {
	t.Parallel()

	tmp := filepath.Join(realTemp(t), "tmp")
	cmd := exec.CommandContext(t.Context(), "/bin/echo", "a", "b")
	cmd.Env = []string{"PATH=/bin", "HOME=/h", "LC_ALL=C", "GITLAB_TOKEN=x", "NODE_OPTIONS=--require=x", "KEPT=1", "TMPDIR=/shared"}

	noErr(t, (&Box{}).Wrap(cmd, &Run{Tmp: tmp, Env: []string{"KEPT"}}))

	cmd.Env = append(cmd.Environ(), "LATER=1")

	want := []string{"HOME=/h", "KEPT=1", "LATER=1", "LC_ALL=C", "PATH=/bin", "TMPDIR=" + tmp}
	if got := slices.Sorted(slices.Values(cmd.Environ())); !slices.Equal(got, want) {
		t.Errorf("env %q, want %q", got, want)
	}

	if got := cmd.Args[programArg:]; cmd.Path != sandboxExec || !slices.Equal(got, []string{"/bin/echo", "a", "b"}) {
		t.Errorf("runs %s ... %q", cmd.Path, got)
	}

	if got := Name(cmd); got != "echo" {
		t.Errorf("name %q, want the program's", got)
	}

	if st, err := os.Stat(tmp); err != nil || st.Mode().Perm() != tmpMode {
		t.Errorf("temp dir %v, %v", st, err)
	}
}

// sandbox-exec compiles a profile before it applies it, so this holds in a session's sandbox too.
func TestProfileCompiles(t *testing.T) {
	t.Parallel()

	if runtime.GOOS != "darwin" {
		t.Skip("sandbox-exec is macOS only")
	}

	dir := realTemp(t)
	tree := dir + `/a "quoted" \ tree`
	noErr(t, os.MkdirAll(tree, 0o755))

	all := Run{Tree: tree, Write: []string{filepath.Join(tree, "out")}, Lock: []string{filepath.Join(tree, "out", "lock")},
		Read: []string{filepath.Join(dir, "read")}, Cache: filepath.Join(dir, "cache"), Tmp: filepath.Join(dir, "tmp"),
		Listen: []int{7311}, Dial: []int{7312}, Registry: true, Watch: true}

	for name, c := range map[string]struct {
		run  *Run
		expr []string
		ok   bool
	}{
		"bare":              {&Run{Tmp: filepath.Join(dir, "tmp")}, nil, true},
		"every right":       {&all, []string{`^/a\.b/(.*/)?[^/]*"\+x(/.*)?$`}, true},
		"a broken deny one": {&all, []string{"("}, false},
	} {
		mark := filepath.Join(dir, "tmp", "mark")
		cmd := exec.CommandContext(t.Context(), "/usr/bin/touch", mark)
		noErr(t, (&Box{Deny: []string{filepath.Join(dir, "deny")}, DenyExpr: c.expr}).Wrap(cmd, c.run))

		out, err := cmd.CombinedOutput()
		// A session's sandbox refuses to apply the compiled profile.
		applied := err == nil || strings.Contains(string(out), "sandbox_apply")

		if applied != c.ok || err != nil && !Refused(string(out)) {
			t.Errorf("%s: %v: %s", name, err, out)
		}

		if _, serr := os.Stat(mark); err != nil && serr == nil {
			t.Errorf("%s: the refused program ran", name)
		}

		_ = os.Remove(mark)
	}
}
