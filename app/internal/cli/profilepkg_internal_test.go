package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"patrol/internal/app"
	"patrol/internal/checkprofile"
	"patrol/internal/devkube"
	"patrol/internal/issueflow"
	"patrol/internal/proc"
	"patrol/internal/session"
	"patrol/internal/tracker"
)

func profileGit(t *testing.T, dir string, args ...string) string {
	t.Helper()

	full := append([]string{"-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false"}, args...)

	out, err := proc.Git(t.Context(), dir, full...)
	if err != nil {
		t.Fatal(err)
	}

	return out
}

func TestChecksProfileArgs(t *testing.T) {
	t.Parallel()

	if err := profilePkg("./internal/cli"); err != nil {
		t.Errorf("a plain package refused: %v", err)
	}

	for _, p := range []string{"./...", "./internal/...", "..", "-exec=x"} {
		if err := profilePkg(p); !errors.Is(err, errUsage) {
			t.Errorf("%q: got %v, want usage error", p, err)
		}
	}

	dir := t.TempDir()
	profileGit(t, dir, "init", "-q", "-b", "main")
	profileGit(t, dir, "commit", "-q", "--allow-empty", "-m", "init")
	main := profileGit(t, dir, "rev-parse", "HEAD")
	profileGit(t, dir, "checkout", "-q", "-b", "side")
	profileGit(t, dir, "commit", "-q", "--allow-empty", "-m", "side")
	side := profileGit(t, dir, "rev-parse", "HEAD")

	for _, sha := range []string{main, main[:8]} {
		if base, err := profileBase(t.Context(), dir, sha); err != nil || base != main {
			t.Errorf("%q: %q, %v", sha, base, err)
		}
	}

	for _, sha := range []string{"", side, "main", "HEAD~1", "--all", "0000000"} {
		if _, err := profileBase(t.Context(), dir, sha); !errors.Is(err, errUsage) {
			t.Errorf("%q: got %v, want usage error", sha, err)
		}
	}
}

func profileApp(t *testing.T) (a *app.App, lane string) {
	t.Helper()

	a = stewardApp(t, "")
	lane = issueflow.LaneDir(a.Paths.Work, 5)

	if err := os.MkdirAll(lane, 0o750); err != nil {
		t.Fatal(err)
	}

	putSessions(t, a.Sessions,
		session.Session{Name: "item:5:coder:1", Kind: session.KindStep, State: session.StateRunning},
		session.Session{Name: "item:5:architect:2", Kind: session.KindStep, State: session.StateRunning},
		session.Session{Name: "item:6:coder:1", Kind: session.KindStep, Task: "T-1", Repo: "r", Branch: "T-1", Cwd: lane, State: session.StateRunning},
		session.Session{Name: "item:6:architect:2", Kind: session.KindStep, Task: "T-1", Repo: "r", Branch: "T-1", Cwd: lane, State: session.StateRunning})

	return a, lane
}

func TestChecksProfileCaller(t *testing.T) {
	t.Parallel()

	a, lane := profileApp(t)

	for name, role := range map[string]string{"item:5:coder:1": "coder", "item:5:architect:2": "architect"} {
		if got, r, err := profileStepDir(t.Context(), a, caller{session: name}); err != nil || got != lane || r != role {
			t.Errorf("%q: %q, %q, %v", name, got, r, err)
		}
	}

	for _, name := range []string{
		"item:6:coder:1", "item:6:architect:2", "item:5:reviewer:1", "item:5:lead:1", "item:7:coder:1",
		"ask:architect:1", "chat-a", "",
	} {
		if _, _, err := profileStepDir(t.Context(), a, caller{session: name}); !errors.Is(err, errUsage) {
			t.Errorf("%q: got %v, want usage error", name, err)
		}
	}
}

const profileTest = "package p\n\nimport \"testing\"\n\nfunc TestKept(t *testing.T) {}\n"

func profileWrite(t *testing.T, path, text string) {
	t.Helper()

	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

// profileRepo makes the app's root a repo with the module app/ and the issue's lane a worktree of it.
func profileRepo(t *testing.T) (a *app.App, lane string) {
	t.Helper()

	a = stewardApp(t, "")
	root := a.Paths.Root
	lane = issueflow.LaneDir(a.Paths.Work, 5)

	profileWrite(t, filepath.Join(root, ".gitignore"), "*_ignored_test.go\n")
	profileWrite(t, filepath.Join(root, "app", "go.mod"), "module fixture\n\ngo 1.24\n")
	profileWrite(t, filepath.Join(root, "app", "p", "p_test.go"), profileTest)
	profileGit(t, root, "init", "-q", "-b", "main")
	profileGit(t, root, "add", ".gitignore", "app")
	profileGit(t, root, "commit", "-q", "-m", "init")
	profileGit(t, root, "worktree", "add", "-q", "--detach", lane)

	putSessions(t, a.Sessions,
		session.Session{Name: "item:5:coder:1", Kind: session.KindStep, State: session.StateRunning},
		session.Session{Name: "item:5:architect:2", Kind: session.KindStep, State: session.StateRunning})

	return a, lane
}

func TestChecksProfileArchitectIgnoresLane(t *testing.T) {
	t.Parallel()

	a, lane := profileRepo(t)

	profileGit(t, a.Paths.Root, "commit", "-q", "--allow-empty", "-m", "next")
	head := profileGit(t, a.Paths.Root, "rev-parse", "HEAD")

	marker := filepath.Join(t.TempDir(), "marker")
	profileWrite(t, filepath.Join(lane, "app", "p", "x_ignored_test.go"), fmt.Sprintf(
		"package p\n\nimport (\n\t\"os\"\n\t\"testing\"\n)\n\nfunc TestMarker(t *testing.T) { _ = os.WriteFile(%q, nil, 0o600) }\n", marker))

	c := &ChecksProfile{Package: "./p", Mode: "serial", Runs: 1}

	o, err := c.options(t.Context(), a, caller{session: "item:5:architect:2"})
	if err != nil || o.Lane != "" || o.Head != head || !o.OneSide {
		t.Fatalf("options: %+v, %v, want main's %s alone", o, err, head)
	}

	var out bytes.Buffer
	if err = checkprofile.Run(t.Context(), o, &out); err != nil || !strings.Contains(out.String(), "TestKept") {
		t.Fatalf("run: %v\n%s", err, out.String())
	}

	if _, err = os.Stat(marker); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the lane's ignored test ran: %v\n%s", err, out.String())
	}
}

func TestChecksProfileCoderCommonDir(t *testing.T) {
	t.Parallel()

	a, lane := profileRepo(t)
	mergeBase := profileGit(t, lane, "rev-parse", "HEAD")
	file := filepath.Join(lane, "app", "p", "p_test.go")
	c := &ChecksProfile{Package: "./p", Mode: modeBoth, Runs: 3}

	who := caller{session: "item:5:coder:1"}

	options := func(name string, oneSide bool) {
		t.Helper()

		o, err := c.options(t.Context(), a, who)
		if err != nil || o.Lane != lane || o.Base != mergeBase || o.OneSide != oneSide || len(o.Modes) != 2 || o.Runs != 3 {
			t.Errorf("%s: %+v, %v", name, o, err)
		}
	}

	options("clean", true)
	profileWrite(t, file, profileTest+"\n")
	options("tracked change", false)
	profileWrite(t, file, profileTest)
	profileWrite(t, filepath.Join(lane, "new.txt"), "new")
	options("untracked change", false)

	other := t.TempDir()
	profileGit(t, other, "init", "-q", "-b", "main")
	profileWrite(t, filepath.Join(lane, ".git"), "gitdir: "+filepath.Join(other, ".git")+"\n")

	if _, err := c.options(t.Context(), a, who); !errors.Is(err, proc.ErrCommonDir) {
		t.Errorf("foreign git dir: got %v, want ErrCommonDir", err)
	}
}

func TestChecksProfileDetached(t *testing.T) {
	t.Parallel()

	a, lane := profileRepo(t)
	f := newFakeLong(t, 100*time.Millisecond)
	items := &stoppedItems{}
	release := make(chan error)

	var cancelled atomic.Bool

	f.lb.start = func(key string) error {
		f.starts.Add(1)

		dir := devkube.LongBuildDir(f.lb.dir, key)
		ready := make(chan struct{})

		f.builds.Go(func() {
			var text bytes.Buffer

			_ = runLongBuild(t.Context(), dir, func(b *devkube.LongBuild, lr *longRun) error {
				lr.logged(filepath.Join(dir, "out"))
				lr.every = 10 * time.Millisecond

				close(ready)

				return profileJob(t.Context(), b, lr, items, &text,
					func(ctx context.Context, o checkprofile.Options, w io.Writer) error {
						_, _ = fmt.Fprintf(w, "table of %s\n", o.Pkg)

						select {
						case err := <-release:
							return err
						case <-ctx.Done():
							cancelled.Store(true)

							return ctx.Err()
						}
					})
			}, text.String)
		})

		<-ready

		return nil
	}

	call := func(sess string) error {
		t.Helper()

		c := &ChecksProfile{Package: "./p", Mode: modeBoth, Runs: 1}

		o, err := c.options(t.Context(), a, caller{session: sess})
		if err != nil {
			t.Fatal(err)
		}

		return profileLong(t.Context(), f.lb, sess, c, lane, &o)
	}

	finish := func(sess string, result error, code int) {
		t.Helper()

		release <- result

		f.builds.Wait()
		f.out.Reset()
		wantExit(t, call(sess), code)

		if !strings.Contains(f.out.String(), "table of ./p") {
			t.Errorf("printed %q", f.out)
		}
	}

	const coder, architect = "item:5:coder:1", "item:5:architect:2"

	err := call(coder)
	wantExit(t, err, exitMakeRunning)

	for _, want := range []string{"checks profile ./p", string(filepath.Separator) + "out"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("%q lacks %q", err, want)
		}
	}

	if strings.Contains(err.Error(), "tasks.make.long") {
		t.Errorf("%q names a make config key", err)
	}

	wantExit(t, call(coder), exitMakeRunning)
	finish(coder, nil, 0)
	wantExit(t, call(coder), exitMakeRunning)
	finish(coder, checkprofile.ErrFailed, 1)

	wantExit(t, call(architect), exitMakeRunning)
	profileGit(t, a.Paths.Root, "commit", "-q", "--allow-empty", "-m", "next")
	wantExit(t, call(architect), exitMakeRunning)

	if n := f.starts.Load(); n != 3 {
		t.Errorf("%d runs, want 3", n)
	}

	items.stopped.Store(true)
	f.builds.Wait()

	if !cancelled.Load() {
		t.Error("a stopped item left the run going")
	}

	err = call(architect)
	wantExit(t, err, 2)

	if !strings.Contains(err.Error(), errMakeHalted.Error()) || !strings.Contains(err.Error(), "#5") {
		t.Errorf("err = %v", err)
	}
}

type stoppedItems struct{ stopped atomic.Bool }

func (s *stoppedItems) Get(context.Context, int64) (tracker.Item, error) {
	i := tracker.Item{State: tracker.StateWorking}
	if s.stopped.Load() {
		i.Run = tracker.RunStop
	}

	return i, nil
}

func TestChecksProfileRunsBounds(t *testing.T) {
	t.Parallel()

	a, _ := profileRepo(t)
	who := caller{session: "item:5:coder:1"}

	for _, n := range []int{0, -1, 11} {
		c := &ChecksProfile{Package: "./p", Mode: modeBoth, Runs: n}
		if _, err := c.options(t.Context(), a, who); !errors.Is(err, errUsage) {
			t.Errorf("--runs %d: got %v, want a usage error", n, err)
		}
	}

	for _, n := range []int{1, 10} {
		c := &ChecksProfile{Package: "./p", Mode: modeBoth, Runs: n}
		if o, err := c.options(t.Context(), a, who); err != nil || o.Runs != n {
			t.Errorf("--runs %d: %+v, %v", n, o, err)
		}
	}
}
