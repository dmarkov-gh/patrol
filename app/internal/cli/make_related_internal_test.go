package cli

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"patrol/internal/devkube"
	"patrol/internal/gate"
)

const narrowTarget = "check-tests"

func TestRelatedTests(t *testing.T) {
	t.Parallel()

	tests := []string{
		"src/a/__tests__/x.test.ts", "src/a/y.spec.jsx", "src/b/deep/z.test.tsx", "root.test.js",
	}
	underA := []string{"src/a/__tests__/x.test.ts", "src/a/y.spec.jsx"}

	for _, tc := range []struct {
		name          string
		changed, want []string
		why           string
	}{
		{"changed test", []string{"src/a/y.spec.jsx"}, []string{"src/a/y.spec.jsx"}, ""},
		{"source beside tests", []string{"src/a/m.ts"}, underA, ""},
		{"source beside __tests__", []string{"src/b/deep/m.ts"}, []string{"src/b/deep/z.test.tsx"}, ""},
		{"helper inside __tests__", []string{"src/a/__tests__/fix/data.json"}, underA, ""},
		{"walk up", []string{"src/a/sub/more/m.ts"}, underA, ""},
		{"deleted file", []string{"src/a/gone.test.ts"}, underA, ""},
		{"reaches the root", []string{"src/a/m.ts", "package.json"}, nil, "package.json"},
		{"only md", []string{"src/a/README.md"}, nil, "no test file"},
		{"empty diff", nil, nil, "no test file"},
		{"duplicates", []string{"src/a/m.ts", "src/a/n.ts", "src/a/y.spec.jsx"}, underA, ""},
	} {
		got, why := relatedTests(tc.changed, tests)
		if !slices.Equal(got, tc.want) || (tc.why == "") != (why == "") || !strings.Contains(why, tc.why) {
			t.Errorf("%s: got %v, %q; want %v, %q", tc.name, got, why, tc.want, tc.why)
		}
	}
}

// branchWorktree is a repo whose origin/HEAD is its first commit, with a committed, an uncommitted, an untracked and a
// deleted change after it; before runs while origin/HEAD is still missing.
func branchWorktree(t *testing.T, before func(w string)) string {
	t.Helper()

	w := gitRepoWith(t, "Makefile", "check-tests:\n")
	file := func(dir, name, text string) { putFile(t, filepath.Join(w, dir, name), text) }
	commit := func(msg string) {
		gitIn(t, w, "add", ".")
		gitIn(t, w, "-c", "commit.gpgsign=false", "commit", "-q", "-m", msg)
	}

	file("a", "a.test.ts", "one\n")
	file("b", "b.test.ts", "one\n")
	file("b", "gone.test.ts", "one\n")
	file("c", "c.test.ts", "one\n")
	file("c", "src.ts", "one\n")
	file("d", "d.test.ts", "one\n")
	commit("base")
	before(w)
	gitIn(t, w, "update-ref", "refs/remotes/origin/main", "HEAD")
	gitIn(t, w, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")

	file("a", "a.test.ts", "committed\n")
	commit("branch")
	file("c", "src.ts", "uncommitted\n")
	file("b", "new.test.ts", "untracked\n")
	file("d", "src.ts", "untracked\n")

	if err := os.Remove(filepath.Join(w, "b", "gone.test.ts")); err != nil {
		t.Fatal(err)
	}

	return w
}

func assertHolds(t *testing.T, text string, parts ...string) {
	t.Helper()

	for _, part := range parts {
		if !strings.Contains(text, part) {
			t.Errorf("%q lacks %q", text, part)
		}
	}
}

func TestMakeDiffFilter(t *testing.T) {
	t.Parallel()

	checks := caller{checks: 7}
	run := func(w string, who caller, target string, vars ...string) ([]string, string) {
		return diffFilter(t.Context(), who, w, target, []string{narrowTarget}, vars)
	}

	w := branchWorktree(t, func(w string) {
		filled, note := run(w, checks, narrowTarget)
		if filled != nil || !strings.Contains(note, "full run") || !strings.Contains(note, "origin/HEAD") {
			t.Errorf("no origin/HEAD: %v, %q", filled, note)
		}
	})

	const want = "a/a.test.ts b/b.test.ts b/new.test.ts c/c.test.ts d/d.test.ts"

	filled, note := run(w, checks, narrowTarget, "NAME=x")
	if !slices.Equal(filled, []string{"FILTER=" + want}) {
		t.Errorf("filled = %q, note %q", filled, note)
	}

	assertHolds(t, note, want, "CI", "from ")

	for name, off := range map[string]struct {
		who    caller
		target string
		vars   []string
	}{
		"coder":         {caller{session: "item:7:coder:1"}, narrowTarget, nil},
		"no step":       {caller{}, narrowTarget, nil},
		"other target":  {checks, "check-lints", nil},
		"caller filter": {checks, narrowTarget, []string{"FILTER=a"}},
		"empty filter":  {checks, narrowTarget, []string{"FILTER="}},
	} {
		if filled, note = run(w, off.who, off.target, off.vars...); filled != nil || note != "" {
			t.Errorf("%s: %v, %q", name, filled, note)
		}
	}

	putFile(t, filepath.Join(w, "c", "$(x).test.ts"), "unsafe\n")

	if filled, note = run(w, checks, narrowTarget); filled != nil || !strings.Contains(note, "not safe") {
		t.Errorf("unsafe path: %v, %q", filled, note)
	}
}

func TestMakeInCopyPassesTests(t *testing.T) {
	t.Parallel()

	if runtime.GOOS != "darwin" {
		t.Skip("the copy is an APFS clone")
	}

	w, dir := cacheWorktree(t), filepath.Join(t.TempDir(), "shared", "make")
	putFile(t, filepath.Join(w, "Makefile"), "t:\n\t@test \"$(words $(FILTER))\" = 2\n")

	run := func(vars, filled []string) error {
		t.Helper()

		return makeInCopy(t.Context(), caller{}, w, w, "t", vars, filled, dir, 6*time.Hour, nil, nil, false, nil, nil, nil, "", nil, makeWaits{gate: gate.DefaultConfig()}, false)
	}

	spaced := []string{"FILTER=a.test.ts b.test.ts"}
	if err := run(nil, spaced); err != nil {
		t.Errorf("filled: %v", err)
	}

	if err := run(spaced, nil); err == nil || !strings.Contains(err.Error(), "make variable value") {
		t.Errorf("spaced var: %v", err)
	}
}

// A cancelled run, which SIGTERM and SIGHUP make of MakeCmd's context, removes its copy and releases its lock.
func TestMakeInCopyCancelDropsCopy(t *testing.T) {
	t.Parallel()

	if runtime.GOOS != "darwin" {
		t.Skip("the copy is an APFS clone")
	}

	w, dir := cacheWorktree(t), filepath.Join(t.TempDir(), "shared", "make")
	putFile(t, filepath.Join(w, "Makefile"), "t:\n\t@sleep 60\n")

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})

	go func() {
		defer close(done)

		_ = makeInCopy(ctx, caller{}, w, w, "t", nil, nil, dir, 6*time.Hour, nil, nil, false, nil, nil, nil, "", nil, makeWaits{gate: gate.DefaultConfig()}, false) // cancelled below
	}()

	for range 200 {
		if len(heldCopies(dir)) > 0 {
			break
		}

		time.Sleep(50 * time.Millisecond)
	}

	if len(heldCopies(dir)) == 0 {
		t.Fatal("no copy held while the run is going")
	}

	cancel()
	<-done

	for _, name := range []string{"", ".locks"} {
		for _, left := range leftovers(t, filepath.Join(dir, name)) {
			t.Errorf("%s left after a cancelled run", left)
		}
	}
}

// heldCopies is the copies under dir that a live run holds.
func heldCopies(dir string) []string {
	var out []string

	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if p := filepath.Join(dir, e.Name()); e.Name() != ".locks" && devkube.CopyHeld(p) {
			out = append(out, p)
		}
	}

	return out
}

// leftovers is the entries of dir besides the locks.
func leftovers(t *testing.T, dir string) []string {
	t.Helper()

	entries, err := os.ReadDir(dir)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}

	var out []string

	for _, e := range entries {
		if e.Name() != ".locks" {
			out = append(out, filepath.Join(dir, e.Name()))
		}
	}

	return out
}
