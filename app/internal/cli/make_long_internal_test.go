package cli

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"patrol/internal/devkube"
	"patrol/internal/tracker"
)

const testKey = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

// fakeLong runs each started build in a goroutine of the test process, ending with what result returns once release
// closes; starts counts them.
type fakeLong struct {
	lb      longBuilds
	out     *bytes.Buffer
	starts  atomic.Int32
	release chan struct{}
	result  func() error
	own     map[string]fakeBuild // by key; another key gets release and result
	builds  sync.WaitGroup
}

type fakeBuild struct {
	release chan struct{}
	result  func() error
}

func newFakeLong(t *testing.T, wait time.Duration) *fakeLong {
	t.Helper()

	f := &fakeLong{out: &bytes.Buffer{}, release: make(chan struct{}), result: func() error { return nil }}
	f.lb = longBuilds{dir: filepath.Join(t.TempDir(), "shared", "make"), wait: wait, poll: 10 * time.Millisecond, out: f.out}
	f.lb.start = func(key string) error {
		f.starts.Add(1)

		ready := make(chan struct{})
		signal := sync.OnceFunc(func() { close(ready) })

		f.builds.Go(func() {
			defer signal()

			_ = runLongBuild(t.Context(), devkube.LongBuildDir(f.lb.dir, key), func(_ *devkube.LongBuild, lr *longRun) error {
				lr.logged("/steps/make-1.log")
				signal()

				if own, ok := f.own[key]; ok {
					<-own.release

					return own.result()
				}

				<-f.release

				return f.result()
			}, func() string { return "make log: /steps/make-1.log\nexit code: 0\n" })
		})

		<-ready

		return nil
	}

	t.Cleanup(func() {
		select {
		case <-f.release:
		default:
			close(f.release)
		}

		f.builds.Wait()
	})

	return f
}

func (f *fakeLong) call(t *testing.T, sess string) error {
	t.Helper()

	return f.lb.run(t.Context(), &devkube.LongBuild{Key: testKey, Worktree: "/w", Target: "docker-build",
		Limit: 3 * time.Hour}, sess)
}

func (f *fakeLong) state(t *testing.T) *devkube.LongBuild {
	t.Helper()

	b, err := devkube.ReadLongBuild(devkube.LongBuildDir(f.lb.dir, testKey))
	if err != nil || b == nil {
		t.Fatalf("state: %v %v", b, err)
	}

	return b
}

func (f *fakeLong) finish(t *testing.T) {
	t.Helper()

	close(f.release)
	f.builds.Wait()

	f.release = make(chan struct{})
}

func wantExit(t *testing.T, err error, code int) {
	t.Helper()

	got := 0
	if ec, ok := errors.AsType[exitError](err); ok {
		got = ec.code
	} else if err != nil {
		got = -1
	}

	if got != code {
		t.Fatalf("exit %d (%v), want %d", got, err, code)
	}
}

func TestMakeLongStillRunning(t *testing.T) {
	t.Parallel()

	f := newFakeLong(t, 100*time.Millisecond)

	err := f.call(t, "checks:7")
	wantExit(t, err, exitMakeRunning)

	for _, want := range []string{"make docker-build still running since", "limit 3h0m0s", "config tasks.make.long.docker-build",
		"log: /steps/make-1.log", "run the same command again"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("%q lacks %q", err, want)
		}
	}

	if b := f.state(t); !b.Running(time.Now()) || b.PID != os.Getpid() {
		t.Errorf("the build does not run on after the call: %+v", b)
	}

	f.finish(t)

	wantExit(t, f.call(t, "checks:7"), 0)

	if !strings.Contains(f.out.String(), "exit code: 0") {
		t.Errorf("printed %q", f.out)
	}
}

func TestMakeLongJoinsRunning(t *testing.T) {
	t.Parallel()

	f := newFakeLong(t, 50*time.Millisecond)

	wantExit(t, f.call(t, "item:7:coder:1"), exitMakeRunning)
	wantExit(t, f.call(t, "checks:7"), exitMakeRunning)

	if n := f.starts.Load(); n != 1 {
		t.Errorf("%d builds, want 1", n)
	}

	b := f.state(t)
	if _, ok := b.Joined["item:7:coder:1"]; !ok || len(b.Joined) != 2 {
		t.Errorf("joined %v", b.Joined)
	}
}

func TestMakeLongResultReuse(t *testing.T) {
	t.Parallel()

	f := newFakeLong(t, time.Minute)
	close(f.release)

	wantExit(t, f.call(t, "checks:7"), 0)
	f.builds.Wait()
	wantExit(t, f.call(t, "checks:8"), 0)

	if n := f.starts.Load(); n != 1 {
		t.Errorf("a passed result: %d builds, want 1", n)
	}

	f.result = func() error { return exitError{errBoom, 3} }

	if err := os.RemoveAll(devkube.LongBuildDir(f.lb.dir, testKey)); err != nil {
		t.Fatal(err)
	}

	wantExit(t, f.call(t, "checks:9"), 3)
	f.builds.Wait()

	if n := f.starts.Load(); n != 2 {
		t.Fatalf("%d builds, want 2", n)
	}

	if b := f.state(t); !strings.Contains(b.Err, errBoom.Error()) || b.Exit != 3 {
		t.Errorf("failed result %+v", b)
	}

	wantExit(t, f.call(t, "checks:9"), 3)
	f.builds.Wait()

	if n := f.starts.Load(); n != 3 {
		t.Errorf("a failed result read once: %d builds, want 3", n)
	}
}

func TestMakeLongLost(t *testing.T) {
	t.Parallel()

	f := newFakeLong(t, time.Minute)
	dir := devkube.LongBuildDir(f.lb.dir, testKey)
	now := time.Now()

	err := devkube.WriteLongBuild(dir, &devkube.LongBuild{Key: testKey, Target: "docker-build", PID: os.Getpid(), PIDStart: 1,
		Started: now, Joined: map[string]time.Time{"checks:7": now}})
	if err != nil {
		t.Fatal(err)
	}

	err = f.lb.await(t.Context(), dir, "checks:7")
	wantExit(t, err, 2)

	if !strings.Contains(err.Error(), errMakeLost.Error()) {
		t.Errorf("err = %v", err)
	}
}

func TestLongKeyTree(t *testing.T) {
	t.Parallel()

	w := t.TempDir()
	gitIn(t, w, "init", "-q")
	putFile(t, filepath.Join(w, "a.txt"), "one\n")
	putFile(t, filepath.Join(w, ".gitignore"), "/ignored\n")
	gitIn(t, w, "add", ".")
	gitIn(t, w, "-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false", "commit", "-q", "-m", "one")

	outputs := []string{"vendor", "go.sum"}

	key := func() string {
		t.Helper()

		k, err := longKey(t.Context(), w, "docker-build", []string{"NAME=php", "A=1"}, outputs)
		if err != nil {
			t.Fatal(err)
		}

		return k
	}

	first := key()

	if k, _ := longKey(t.Context(), w, "docker-build", []string{"A=1", "NAME=php"}, outputs); k != first {
		t.Error("the order of vars changed the key")
	}

	if k, _ := longKey(t.Context(), w, "docker-build", []string{"NAME=go"}, outputs); k == first {
		t.Error("other vars kept the key")
	}

	for _, rel := range []string{"vendor/m/x.go", "go.sum", "ignored"} {
		putFile(t, filepath.Join(w, rel), "out\n")

		if key() != first {
			t.Errorf("%s changed the key", rel)
		}
	}

	putFile(t, filepath.Join(w, "new.txt"), "one\n")

	untracked := key()
	if untracked == first {
		t.Error("an untracked file kept the key")
	}

	putFile(t, filepath.Join(w, "new.txt"), "two\n")

	if key() == untracked {
		t.Error("an untracked edit kept the key")
	}

	putFile(t, filepath.Join(w, "a.txt"), "edited\n")

	if k := key(); k == untracked || k == first {
		t.Error("a tracked edit kept the key")
	}
}

func TestMakeLongOnlyListedStep(t *testing.T) {
	t.Parallel()

	long := map[string]time.Duration{"docker-build": time.Hour}

	for _, c := range []struct {
		who    caller
		target string
		want   bool
	}{
		{caller{checks: 7}, "docker-build", true},
		{caller{session: tracker.StepSession(7, tracker.RoleCoder, 2)}, "docker-build", true},
		{caller{checks: 7}, "vendor", false},
		{caller{session: tracker.StepSession(7, tracker.RoleReviewer, 2)}, "docker-build", false},
		{caller{session: "chat-KEY"}, "docker-build", false},
		{caller{}, "docker-build", false},
	} {
		if limit, got := longTarget(long, c.target, t.TempDir(), c.who); got != c.want || (got && limit != time.Hour) {
			t.Errorf("%+v %s: %v %s, want %v", c.who, c.target, got, limit, c.want)
		}

		if err := refuseFreshLong(true, long, c.target, t.TempDir(), c.who); errors.Is(err, errUsage) != c.want {
			t.Errorf("fresh %+v %s: %v", c.who, c.target, err)
		}
	}
}

type fakeItems map[int64]tracker.Item

func (f fakeItems) Get(_ context.Context, id int64) (tracker.Item, error) {
	i, ok := f[id]
	if !ok {
		return i, tracker.ErrNoItem
	}

	return i, nil
}

func TestLongHalt(t *testing.T) {
	t.Parallel()

	w := t.TempDir()
	items := fakeItems{1: {State: tracker.StateWorking}, 2: {State: tracker.StateDone}, 3: {State: tracker.StateWorking, Run: tracker.RunStop}}

	for _, c := range []struct {
		b    devkube.LongBuild
		want string
	}{
		{devkube.LongBuild{Worktree: w, Item: 1}, ""},
		{devkube.LongBuild{Worktree: w}, ""},
		{devkube.LongBuild{Worktree: w, Item: 2}, "item #2 is done"},
		{devkube.LongBuild{Worktree: w, Item: 3}, "item #3 is stopped"},
		{devkube.LongBuild{Worktree: w, Item: 4}, "item #4 is gone"},
		{devkube.LongBuild{Worktree: filepath.Join(w, "gone"), Item: 1}, "is gone"},
	} {
		if got := longHalt(t.Context(), items, &c.b); (c.want == "") != (got == "") || !strings.Contains(got, c.want) {
			t.Errorf("%+v: %q, want %q", c.b, got, c.want)
		}
	}
}
