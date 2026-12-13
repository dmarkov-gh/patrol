package cli

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"patrol/internal/devkube"
)

func TestMakeSets(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name    string
		vars    []string
		changed []string
		want    [][]string
		list    bool
		exit    int
	}{
		{name: "none", want: [][]string{nil}},
		{name: "plain", vars: []string{"NAME=a", "X=1"}, want: [][]string{{"NAME=a", "X=1"}}},
		{name: "filter comma", vars: []string{"FILTER=a,b"}, want: [][]string{{"FILTER=a,b"}}},
		{name: "list", vars: []string{"NAME=b,a,b", "FILTER=x,y"}, list: true,
			want: [][]string{{"FILTER=x,y", "NAME=b"}, {"FILTER=x,y", "NAME=a"}}},
		{name: "last wins", vars: []string{"NAME=z", "NAME=a,b"}, list: true, want: [][]string{{"NAME=a"}, {"NAME=b"}}},
		{name: "last plain", vars: []string{"NAME=a,b", "NAME=z"}, want: [][]string{{"NAME=a,b", "NAME=z"}}},
		{name: "empty item", vars: []string{"NAME=a,,b"}, list: true, exit: exitUsage},
		{name: "changed in a list", vars: []string{"NAME=a,changed"}, list: true, exit: exitUsage},
		{name: "changed", vars: []string{"NAME=changed"}, changed: []string{"go", "php"}, list: true,
			want: [][]string{{"NAME=go"}, {"NAME=php"}}},
		{name: "nothing changed", vars: []string{"NAME=changed"}, list: true},
	} {
		sets, list, err := makeSets(tc.vars, func() ([]string, error) { return tc.changed, nil })
		wantExit(t, err, tc.exit)

		if list != tc.list || !slices.EqualFunc(sets, tc.want, slices.Equal[[]string]) {
			t.Errorf("%s: %q, list %v; want %q, %v", tc.name, sets, list, tc.want, tc.list)
		}
	}

	_, _, err := makeSets([]string{"NAME=changed"}, func() ([]string, error) { return nil, exitError{errBoom, 2} })
	wantExit(t, err, 2)
}

func TestCheckMakeSets(t *testing.T) {
	t.Parallel()

	allowed := []string{"docker-build"}

	if err := checkMakeSets("/w", "docker-build", allowed, [][]string{{"NAME=a"}, {"NAME=b"}}); err != nil {
		t.Error(err)
	}

	if err := checkMakeSets("/w", "docker-build", allowed, [][]string{{"NAME=a"}, {"NAME=$(x)"}}); err == nil {
		t.Error("a bad value in a later set passed")
	}

	if err := checkMakeSets("/w", "deploy", allowed, nil); err == nil {
		t.Error("a refused target passed with no set")
	}
}

func TestChangedImageDirs(t *testing.T) {
	t.Parallel()

	w := gitRepoWith(t, "Makefile", "docker-build:\n")
	file := func(name, text string) { putFile(t, filepath.Join(w, name), text) }
	commit := func(msg string) {
		gitIn(t, w, "add", ".")
		gitIn(t, w, "-c", "commit.gpgsign=false", "commit", "-q", "-m", msg)
	}

	for _, dir := range []string{"committed", "uncommitted", "untracked", "mains", "gone"} {
		file(dir+"/Dockerfile", "FROM "+dir+"\n")
	}

	file("uncommitted/a.sh", "one\n")
	file("docs/a.txt", "one\n")
	commit("base")

	if _, _, err := changedImageDirs(t.Context(), w); err == nil {
		t.Error("no origin/HEAD passed")
	}

	gitIn(t, w, "checkout", "-q", "-b", "main-tip")
	file("mains/a.sh", "main\n")
	commit("main goes on")
	gitIn(t, w, "update-ref", "refs/remotes/origin/main", "HEAD")
	gitIn(t, w, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
	gitIn(t, w, "checkout", "-q", "-b", "branch", "HEAD~1")

	file("committed/deep/a.sh", "committed\n")
	file("committed/b.sh", "committed\n")
	file("docs/a.txt", "two\n")
	file("root.txt", "two\n")
	commit("branch")
	file("uncommitted/a.sh", "two\n")
	file("untracked/new.sh", "new\n")

	if err := os.RemoveAll(filepath.Join(w, "gone")); err != nil {
		t.Fatal(err)
	}

	dirs, base, err := changedImageDirs(t.Context(), w)
	if err != nil {
		t.Fatal(err)
	}

	if want := []string{"committed", "uncommitted", "untracked"}; !slices.Equal(dirs, want) || base == "" {
		t.Errorf("dirs %q from %q, want %q", dirs, base, want)
	}
}

//nolint:paralleltest // captures stdout
func TestRunMakeList(t *testing.T) {
	sets := [][]string{{"NAME=a"}, {"NAME=b"}, {"NAME=c"}, {"NAME=d"}}

	run := func(ctx context.Context, results map[string]error) (ran []string, out string, err error) {
		out = captureStdout(t, func() {
			err = runMakeList(ctx, "docker-build", sets, func(vars []string) error {
				ran = append(ran, vars[0])

				return results[vars[0]]
			})
		})

		return ran, out, err
	}

	ran, out, err := run(t.Context(), map[string]error{"NAME=b": exitError{errBoom, 3}, "NAME=c": exitError{errBoom, 2}})
	wantExit(t, err, 3)
	assertHolds(t, err.Error(), "NAME=b, NAME=c")
	assertHolds(t, out, "patrol make: docker-build NAME=a\n", "NAME=a: exit 0\nNAME=b: exit 3\nNAME=c: exit 2\nNAME=d: exit 0\n")

	if len(ran) != len(sets) {
		t.Errorf("ran %q", ran)
	}

	_, _, err = run(t.Context(), nil)
	wantExit(t, err, 0)

	ran, out, err = run(t.Context(), map[string]error{"NAME=b": exitError{errMakeRunning, exitMakeRunning}})
	wantExit(t, err, exitMakeRunning)

	if len(ran) != 2 || strings.Contains(out, ": exit ") {
		t.Errorf("after still running: ran %q, printed %q", ran, out)
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	ran, _, err = run(ctx, nil)
	wantExit(t, err, 2)

	if len(ran) != 0 {
		t.Errorf("a cancelled list ran %q", ran)
	}
}

func TestMakeLongListRerun(t *testing.T) {
	t.Parallel()

	const sess = "checks:7"

	keys := map[string]string{"NAME=a": strings.Repeat("a", 64), "NAME=b": strings.Repeat("b", 64)}
	failed := fakeBuild{release: make(chan struct{}), result: func() error { return exitError{errBoom, 3} }}
	slow := fakeBuild{release: make(chan struct{}), result: func() error { return nil }}
	close(failed.release)

	f := newFakeLong(t, time.Hour)
	f.own = map[string]fakeBuild{keys["NAME=a"]: failed, keys["NAME=b"]: slow}
	release := sync.OnceFunc(func() { close(slow.release) })
	t.Cleanup(release)

	call := func() error {
		lb := f.lb
		lb.list = &longList{until: time.Now().Add(time.Second)}

		err := runMakeList(t.Context(), "docker-build", [][]string{{"NAME=a"}, {"NAME=b"}}, func(vars []string) error {
			return lb.run(t.Context(), &devkube.LongBuild{Key: keys[vars[0]], Worktree: "/w", Target: "docker-build",
				Limit: time.Hour}, sess)
		})

		return lb.list.settle(t.Context(), lb, sess, err)
	}
	starts := func(want int32) {
		t.Helper()

		if n := f.starts.Load(); n != want {
			t.Fatalf("%d builds, want %d", n, want)
		}
	}

	wantExit(t, call(), exitMakeRunning)
	wantExit(t, call(), exitMakeRunning)
	starts(2)

	release()
	f.builds.Wait()

	wantExit(t, call(), 3)
	starts(2)

	wantExit(t, call(), 3)
	f.builds.Wait()
	starts(3)
}
