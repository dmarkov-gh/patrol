package issueflow

import (
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"

	"patrol/internal/proc"
	"patrol/internal/tracker"
)

func TestPartStateHashGolden(t *testing.T) {
	t.Parallel()

	const golden = "c7b3f7e56a0f5578"

	r, _, _ := newRunner(t)
	partRepos(t, r)

	i := takePart(t, r)
	co := r.checkout(tracker.KindPart)
	wt := co.Dir(&i)

	put(t, filepath.Join(wt, "tracked.txt"), "tracked\n")
	git(t, wt, "add", "tracked.txt")
	noErr(t, os.MkdirAll(filepath.Join(wt, "sub"), 0o750))
	put(t, filepath.Join(wt, "new.txt"), "a\n")
	put(t, filepath.Join(wt, "sub", "b.txt"), "b\n")
	put(t, filepath.Join(wt, "with space.txt"), "c\n")
	put(t, filepath.Join(wt, "z.txt"), "z\n")

	h := proc.NewHost()

	var hashes atomic.Int32

	stop := h.TraceGit(func(dir string, args []string) {
		if dir == wt && args[0] == "hash-object" {
			hashes.Add(1)
		}
	})

	changed, tree, err := co.State(proc.With(t.Context(), h), &i)

	stop()
	noErr(t, err)

	want := []string{"new.txt", "sub/b.txt", "tracked.txt", "with space.txt", "z.txt"}
	if !slices.Equal(changed, want) || tree != golden {
		t.Errorf("state %q %s, want %q %s", changed, tree, want, golden)
	}

	if n := hashes.Load(); n != 1 {
		t.Errorf("%d hash-object processes, want 1", n)
	}
}
