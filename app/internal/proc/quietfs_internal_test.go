package proc

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRealPathMatchesEvalSymlinks(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	must := func(err error) {
		t.Helper()

		if err != nil {
			t.Fatal(err)
		}
	}

	must(os.MkdirAll(filepath.Join(dir, "a", "b"), 0o750))
	must(os.WriteFile(filepath.Join(dir, "a", "f"), nil, 0o600))
	must(os.Symlink("a/b", filepath.Join(dir, "rel")))
	must(os.Symlink(filepath.Join(dir, "a"), filepath.Join(dir, "abs")))
	must(os.Symlink("../abs/b", filepath.Join(dir, "a", "up")))
	must(os.Symlink("loop", filepath.Join(dir, "loop")))

	for _, p := range []string{
		dir, "/", dir + "/a/b", dir + "/rel", dir + "/rel/../f", dir + "/abs/b/.", dir + "/a/up", dir + "//a/./b/",
		dir + "/a/f", dir + "/a/f/x", dir + "/missing", dir + "/rel/missing", dir + "/loop", dir + "/a/b/../../abs/up",
	} {
		want, werr := filepath.EvalSymlinks(p)
		got, gerr := realPath(p)

		if got != want || (werr == nil) != (gerr == nil) {
			t.Errorf("realPath(%q) = %q, %v; EvalSymlinks %q, %v", p, got, gerr, want, werr)
		}
	}
}
